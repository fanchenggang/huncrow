package gitx

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

// FixupCommit commits the selected working files and folds the new commit into target.
// Kind is fixup or squash. An optional squash message is included in the combined message.
func (r *Repo) FixupCommit(ctx context.Context, target string, paths []string, kind, message string, stash bool) (IntegrationResult, error) {
	var result IntegrationResult
	if !validObjectID(target) || (kind != "fixup" && kind != "squash") {
		return result, errors.New("gitx: invalid autosquash target or kind")
	}
	err := r.write(ctx, func() error {
		if err := r.checkNoGitOperation(ctx); err != nil {
			return err
		}
		if err := r.rejectMergePick(ctx, target); err != nil {
			return err
		}
		out, err := r.run(ctx, "log", "-1", "--no-show-signature", "--format=%P", target, "--")
		if err != nil {
			return err
		}
		base := strings.TrimSpace(string(out))
		plan, err := r.PlanRebase(ctx, base)
		if err != nil {
			return err
		}
		index := slices.IndexFunc(plan.Commits, func(c RebaseCommit) bool { return c.Hash == target })
		if plan.Blocked != "" || index < 0 {
			return errors.New("gitx: target is outside editable branch history")
		}
		for _, c := range plan.Commits {
			if strings.HasPrefix(c.Subject, "fixup! ") || strings.HasPrefix(c.Subject, "squash! ") || strings.HasPrefix(c.Subject, "amend! ") {
				return errors.New("gitx: range already contains pending autosquash commits")
			}
		}
		pending, err := r.pendingStash(ctx)
		if err != nil {
			return err
		}
		if pending.Hash != "" {
			return errors.New("gitx: restore the pending integration stash first")
		}
		status, err := r.commitFileStatus(ctx)
		if err != nil {
			return err
		}
		selected, _, err := commitSelection(status.Files, paths)
		if err != nil {
			return err
		}
		if !stash {
			for _, f := range status.Files {
				if !slices.Contains(selected, f.Path) {
					return ErrLocalChanges
				}
			}
		}
		msg := kind + "! " + plan.Commits[index].Subject
		if message != "" {
			msg += "\n\n" + message
		}
		if err := r.commitFiles(ctx, paths, msg, CommitOptions{}); err != nil {
			return err
		}
		holder, err := r.head(ctx)
		if err != nil {
			return err
		}
		args := []string{"-c", "rebase.updateRefs=false", "rebase", "-i", "--no-autostash", "--autosquash"}
		if base == "" {
			args = append(args, "--root")
		} else {
			args = append(args, base)
		}
		result, err = r.runIntegration(ctx, "rebase", stash, false, commandOptions{env: []string{"GIT_SEQUENCE_EDITOR=true"}}, args...)
		if err != nil {
			// A hook or preflight may have failed before Git started to rewrite
			// history. Undo only our own temporary commit, preserving its files.
			rec, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			open, e := r.integrationOpen(rec)
			if e != nil {
				return errors.Join(err, e)
			}
			head, e := r.head(rec)
			if e != nil {
				return errors.Join(err, e)
			}
			if !open && head == holder {
				_, e = r.run(rec, "reset", "--soft", plan.Head, "--")
				if e == nil {
					result.Head = plan.Head
				}
				return errors.Join(err, e)
			}
		}
		return err
	})
	return result, err
}
