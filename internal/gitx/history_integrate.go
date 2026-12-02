package gitx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"time"
)

// IntegrationRequest selects a named Git operation. It is safe to share by value.
type IntegrationRequest struct {
	Operation, Revision           string // merge, rebase, cherry-pick, or revert
	NoFF, Squash, NoCommit, Stash bool
}

// IntegrationResult describes repository state after a command, including a failed
// command that left conflicts. It is safe to share by value.
type IntegrationResult struct {
	Head    string
	Open    bool
	StashID string
}

func (r *Repo) integrationOpen(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	for _, name := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply", "sequencer"} {
		present, err := r.hasMarker(name)
		if err != nil || present {
			return present, err
		}
	}
	return false, nil
}

// Integrate runs the requested operation against a pinned commit, optionally
// preserving local edits in a recoverable worktree-specific smart stash.
func (r *Repo) Integrate(ctx context.Context, req IntegrationRequest) (IntegrationResult, error) {
	var result IntegrationResult
	err := r.write(ctx, func() error {
		hash, err := r.resolveRevision(ctx, req.Revision, "^{commit}")
		if err != nil {
			return err
		}
		if req.Operation != "merge" && (req.NoFF || req.NoCommit || req.Squash) || req.NoFF && req.Squash {
			return errors.New("gitx: invalid merge options")
		}
		args := []string{req.Operation}
		switch req.Operation {
		case "merge":
			args = append(args, "--no-edit")
			if req.NoFF {
				args = append(args, "--no-ff")
			}
			if req.NoCommit {
				args = append(args, "--no-commit")
			}
			if req.Squash {
				args = append(args, "--squash")
			}
		case "rebase":
		case "cherry-pick", "revert":
			if err := r.rejectMergePick(ctx, hash); err != nil {
				return err
			}
			if req.Operation == "revert" {
				args = append(args, "--no-edit")
			}
		default:
			return errors.New("gitx: unknown integration operation")
		}
		result, err = r.runIntegration(ctx, req.Operation, req.Stash, req.Squash, commandOptions{}, append(args, hash)...)
		return err
	})
	return result, err
}

func (r *Repo) rejectMergePick(ctx context.Context, sha string) error {
	out, err := r.run(ctx, "show", "-s", "--no-show-signature", "--format=%P", sha, "--")
	if err == nil && len(strings.Fields(string(out))) > 1 {
		return errors.New("gitx: merge commits require a mainline parent")
	}
	return err
}

const pendingRef = "refs/worktree/huncrow/pending-stash"
const pendingMetaRef = pendingRef + "-meta"

type integrationStash struct{ Operation, Branch, Head, Hash string }

func (r *Repo) pendingStash(ctx context.Context) (integrationStash, error) {
	var p integrationStash
	raw, err := r.run(ctx, "rev-parse", "-q", "--verify", pendingRef)
	if hasExitCode(err, 1) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	meta, err := r.run(ctx, "cat-file", "blob", pendingMetaRef)
	if err != nil {
		return p, err
	}
	err = json.Unmarshal(meta, &p)
	if err == nil && (!validObjectID(p.Hash) || p.Hash != strings.TrimSpace(string(raw)) || !validObjectID(p.Head)) {
		err = errors.New("gitx: inconsistent pending stash metadata")
	}
	return p, err
}

func (r *Repo) markIntegrationStash(ctx context.Context, p integrationStash) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	obj, err := r.runWith(ctx, commandOptions{stdin: bytes.NewReader(data)}, "hash-object", "-w", "--stdin")
	if err != nil {
		return err
	}
	lines := fmt.Sprintf("create %s %s\ncreate %s %s\n", pendingRef, p.Hash, pendingMetaRef, strings.TrimSpace(string(obj)))
	_, err = r.runWith(ctx, commandOptions{stdin: strings.NewReader(lines)}, "update-ref", "--stdin")
	return err
}

func (r *Repo) clearPendingStash(ctx context.Context, hash string) error {
	lines := fmt.Sprintf("delete %s %s\ndelete %s\n", pendingRef, hash, pendingMetaRef)
	_, err := r.runWith(ctx, commandOptions{stdin: strings.NewReader(lines)}, "update-ref", "--stdin")
	return err
}

// RestorePendingIntegrationStash restores changes after an operation was completed
// outside Huncrow. It refuses to move changes to another checkout.
func (r *Repo) RestorePendingIntegrationStash(ctx context.Context) error {
	return r.write(ctx, func() error { return r.restorePendingIntegrationStash(ctx) })
}

func (r *Repo) restorePendingIntegrationStash(ctx context.Context) error {
	p, err := r.pendingStash(ctx)
	if err != nil || p.Hash == "" {
		return err
	}
	if err := r.checkNoGitOperation(ctx); err != nil {
		return err
	}
	head, err := r.checkoutHead(ctx)
	if err != nil {
		return err
	}
	if head.ref != p.Branch || head.ref == "" && head.hash != p.Head {
		return errors.New("gitx: pending stash belongs to another checkout")
	}
	return r.restoreIntegrationStash(ctx, p.Hash)
}

func (r *Repo) restoreIntegrationStash(ctx context.Context, id string) error {
	index, err := r.stashIndexByID(ctx, id)
	if errors.Is(err, fs.ErrNotExist) {
		return r.clearPendingStash(ctx, id)
	}
	if err != nil {
		return err
	}
	err = r.stashRestore(ctx, index, id, false, true)
	if err != nil && strings.Contains(strings.ToLower(stashStderr(err)), "conflicts in index") {
		unmerged, e := r.run(ctx, "ls-files", "-u", "-z")
		if e != nil {
			return errors.Join(err, e)
		}
		if len(unmerged) == 0 {
			err = r.stashRestore(ctx, index, id, false, false)
		}
	}
	if err != nil {
		return err
	}
	// After applying, disarm automatic recovery before attempting to drop the
	// reflog entry so a failed drop cannot apply the same change a second time.
	if err := r.clearPendingStash(ctx, id); err != nil {
		return err
	}
	return r.stashDrop(ctx, index, id)
}

// Called with the repository writer held.
func (r *Repo) runIntegration(ctx context.Context, kind string, stash, keepStaged bool, opts commandOptions, args ...string) (IntegrationResult, error) {
	var result IntegrationResult
	if err := r.checkNoGitOperation(ctx); err != nil {
		return result, err
	}
	pending, err := r.pendingStash(ctx)
	if err != nil {
		return result, err
	}
	if pending.Hash != "" {
		return result, errors.New("gitx: restore the pending integration stash first")
	}
	before, err := r.checkoutHead(ctx)
	if err != nil {
		return result, err
	}
	status, err := r.Status(ctx)
	if err != nil {
		return result, err
	}
	includeUntracked := kind != "pull" && kind != "update"
	if slices.ContainsFunc(status.Files, func(f FileStatus) bool { return includeUntracked || f.Index != '?' }) {
		if !stash {
			return result, ErrLocalChanges
		}
		result.StashID, err = r.stashPush(ctx, StashOptions{Message: "huncrow: before " + kind, IncludeUntracked: includeUntracked})
		if err != nil {
			return result, err
		}
		if err := r.markIntegrationStash(ctx, integrationStash{kind, before.ref, before.hash, result.StashID}); err != nil {
			return result, err
		}
	}
	opts.env = append(slices.Clone(opts.env), "GIT_EDITOR=true", "GIT_MERGE_AUTOEDIT=no")
	_, cmdErr := r.runWith(ctx, opts, args...)
	restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	result.Head, err = r.head(restoreCtx)
	if err != nil {
		return result, errors.Join(cmdErr, err)
	}
	result.Open, err = r.integrationOpen(restoreCtx)
	if err != nil || result.Open || result.StashID == "" {
		return result, errors.Join(cmdErr, err)
	}
	if keepStaged && cmdErr == nil {
		_, err = r.run(restoreCtx, "diff", "--cached", "--quiet", "HEAD", "--")
		if hasExitCode(err, 1) {
			return result, r.clearPendingStash(restoreCtx, result.StashID)
		}
		if err != nil {
			return result, err
		}
	}
	err = r.restoreIntegrationStash(restoreCtx, result.StashID)
	if err == nil {
		result.StashID = ""
	}
	return result, errors.Join(cmdErr, err)
}

// ResetPreview pins HEAD and target. Treat Lost as immutable when sharing.
type ResetPreview struct {
	Head, Target   string
	TrackedChanges int
	Lost           []Commit
	Truncated      bool
}

// PreviewReset lists commits that cease to be reachable from the current branch.
func (r *Repo) PreviewReset(ctx context.Context, target string) (ResetPreview, error) {
	var p ResetPreview
	var err error
	p.Head, err = r.head(ctx)
	if err != nil {
		return p, err
	}
	p.Target, err = r.resolveRevision(ctx, target, "^{commit}")
	if err != nil {
		return p, err
	}
	raw, err := r.run(ctx, "status", "--porcelain=v1", "--no-renames", "--untracked-files=no", "-z")
	if err != nil {
		return p, err
	}
	p.TrackedChanges = bytes.Count(raw, []byte{0})
	out, err := r.run(ctx, "log", "-51", "--no-show-signature", "-z", "--format=%H%x00%h%x00%an%x00%at%x00%s", p.Target+".."+p.Head, "--")
	if err != nil {
		return p, err
	}
	fields := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	for len(fields) >= 5 {
		ts, err := strconv.ParseInt(fields[3], 10, 64)
		if err != nil {
			return p, err
		}
		p.Lost = append(p.Lost, Commit{Hash: fields[0], Short: fields[1], Author: fields[2], When: time.Unix(ts, 0), Subject: fields[4]})
		fields = fields[5:]
	}
	if len(p.Lost) > 50 {
		p.Truncated = true
		p.Lost = p.Lost[:50]
	}
	return p, nil
}

// ResetTo applies a previously previewed reset. Hard mode needs explicit confirmation.
func (r *Repo) ResetTo(ctx context.Context, p ResetPreview, mode string, confirmHard bool) error {
	if !validObjectID(p.Head) || !validObjectID(p.Target) || !slices.Contains([]string{"soft", "mixed", "hard"}, mode) || mode == "hard" && !confirmHard {
		return errors.New("gitx: invalid or unconfirmed reset")
	}
	return r.write(ctx, func() error {
		if err := r.checkNoGitOperation(ctx); err != nil {
			return err
		}
		head, err := r.head(ctx)
		if err != nil {
			return err
		}
		if head != p.Head {
			return errors.New("gitx: HEAD moved since reset preview")
		}
		_, err = r.run(ctx, "reset", "--"+mode, p.Target, "--")
		return err
	})
}
