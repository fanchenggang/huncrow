package gitx

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// RebasePlan describes an editable first-parent range. Treat the snapshot and
// its commits as immutable when sharing between goroutines. Empty Base means root.
type RebasePlan struct {
	Base, Head, Branch, Blocked string
	SupportsUpdateRefs          bool
	Commits                     []RebaseCommit
}

// RebaseCommit is a read-only history item with its message and movable refs.
type RebaseCommit struct {
	Commit
	Body, Email string
	Pushed      bool
	Branches    []string
}

// RebaseEntry selects a single action and an optional replacement message.
// Values are safe to share between goroutines.
type RebaseEntry struct{ SHA, Action, Message string }

// PlanRebase reads a pinned range from immediately after base to HEAD, oldest first.
func (r *Repo) PlanRebase(ctx context.Context, base string) (RebasePlan, error) {
	var p RebasePlan
	var err error
	p.Head, err = r.head(ctx)
	if err != nil {
		return p, err
	}
	branch, err := r.currentBranchRef(ctx)
	if err != nil {
		return p, err
	}
	p.Branch = strings.TrimPrefix(branch, localBranchPrefix)
	v := strings.Split(r.git.Version, ".")
	if len(v) >= 2 {
		major, _ := strconv.Atoi(v[0])
		minor, _ := strconv.Atoi(v[1])
		p.SupportsUpdateRefs = major > 2 || major == 2 && minor >= 38
	}
	if p.Branch == "" {
		p.Blocked = "detached"
		return p, nil
	}
	span := p.Head
	if base != "" {
		p.Base, err = r.resolveRevision(ctx, base, "^{commit}")
		if err != nil {
			return p, err
		}
		if p.Base == p.Head {
			p.Blocked = "empty"
			return p, nil
		}
		_, err = r.run(ctx, "merge-base", "--is-ancestor", p.Base, p.Head)
		if hasExitCode(err, 1) {
			p.Blocked = "not-ancestor"
			return p, nil
		}
		if err != nil {
			return p, err
		}
		span = p.Base + ".." + p.Head
	}
	count, err := r.run(ctx, "rev-list", "--max-count=501", span, "--")
	if err != nil {
		return p, err
	}
	if len(strings.Fields(string(count))) > 500 {
		p.Blocked = "too-many"
		return p, nil
	}
	merges, err := r.run(ctx, "rev-list", "--max-count=1", "--merges", span, "--")
	if err != nil {
		return p, err
	}
	if len(merges) > 0 {
		p.Blocked = "merge-commit"
		return p, nil
	}
	unpushed, err := r.run(ctx, "rev-list", span, "--not", "--remotes", "--")
	if err != nil {
		return p, err
	}
	local := map[string]bool{}
	for _, oid := range strings.Fields(string(unpushed)) {
		local[oid] = true
	}
	refs := map[string][]string{}
	raw, err := r.run(ctx, "for-each-ref", "--format=%(objectname)%00%(refname)%00%(worktreepath)", "refs/heads")
	if err != nil {
		return p, err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		a := strings.SplitN(line, "\x00", 3)
		if len(a) == 3 && a[2] == "" {
			refs[a[0]] = append(refs[a[0]], strings.TrimPrefix(a[1], localBranchPrefix))
		}
	}
	out, err := r.run(ctx, "log", "--no-show-signature", "-z", "--reverse", "--format=%H%x00%h%x00%an%x00%ae%x00%at%x00%s%x00%B", span, "--")
	if err != nil {
		return p, err
	}
	a := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	if len(a)%7 != 0 {
		return p, errors.New("gitx: malformed rebase log")
	}
	for len(a) > 0 {
		ts, err := strconv.ParseInt(a[4], 10, 64)
		if err != nil {
			return p, err
		}
		p.Commits = append(p.Commits, RebaseCommit{Commit: Commit{Hash: a[0], Short: a[1], Author: a[2], When: time.Unix(ts, 0), Subject: a[5]}, Body: a[6], Email: a[3], Pushed: !local[a[0]], Branches: refs[a[0]]})
		a = a[7:]
	}
	return p, nil
}

// InteractiveRebase validates the full permutation against fresh history before
// handing the edited sequence to Git. Edit and conflict stops return Open=true.
func (r *Repo) InteractiveRebase(ctx context.Context, plan RebasePlan, entries []RebaseEntry, updateRefs, stash bool) (IntegrationResult, error) {
	var out IntegrationResult
	err := r.write(ctx, func() error {
		p, err := r.PlanRebase(ctx, plan.Base)
		if err != nil {
			return err
		}
		if p.Head != plan.Head || p.Branch != plan.Branch {
			return errors.New("gitx: rebase plan is stale")
		}
		if p.Blocked != "" {
			return fmt.Errorf("gitx: rebase blocked: %s", p.Blocked)
		}
		if updateRefs && !p.SupportsUpdateRefs {
			return errors.New("gitx: updating branches requires Git 2.38 or newer")
		}
		todo, err := r.rebaseTodo(ctx, p, entries, updateRefs, true)
		if err != nil {
			return err
		}
		args := []string{"-c", "rebase.updateRefs=false", "-c", "rebase.autoSquash=false", "rebase", "-i", "--no-autostash"}
		if updateRefs {
			args = append(args, "--update-refs")
		}
		if p.Base == "" {
			args = append(args, "--root")
		} else {
			args = append(args, p.Base)
		}
		out, err = r.runIntegration(ctx, "rebase", stash, false, commandOptions{env: []string{"GIT_SEQUENCE_EDITOR=cat >"}, stdin: strings.NewReader(todo)}, args...)
		return err
	})
	return out, err
}

// PreviewRebase returns the validated Git todo for display. Message object IDs
// are computed without creating objects or changing the checkout.
func (r *Repo) PreviewRebase(ctx context.Context, p RebasePlan, entries []RebaseEntry, updateRefs bool) (string, error) {
	if p.Blocked != "" || updateRefs && !p.SupportsUpdateRefs {
		return "", errors.New("gitx: rebase plan unavailable")
	}
	return r.rebaseTodo(ctx, p, entries, updateRefs, false)
}

func (r *Repo) rebaseTodo(ctx context.Context, p RebasePlan, entries []RebaseEntry, updateRefs, storeMessages bool) (string, error) {
	byID := map[string]RebaseCommit{}
	for _, c := range p.Commits {
		byID[c.Hash] = c
	}
	if len(entries) != len(byID) || len(entries) == 0 {
		return "", errors.New("gitx: incomplete rebase plan")
	}
	var todo strings.Builder
	var groupRefs []string
	var msg string
	haveGroup := false
	flush := func() error {
		if msg != "" {
			// Only a Git-generated object ID enters the command. Message bytes stay on stdin.
			args := []string{"hash-object", "--stdin"}
			if storeMessages {
				args = append(args, "-w")
			}
			raw, err := r.runWith(ctx, commandOptions{stdin: strings.NewReader(msg)}, args...)
			if err != nil {
				return err
			}
			id := strings.TrimSpace(string(raw))
			if !validObjectID(id) {
				return errors.New("gitx: invalid message blob id")
			}
			fmt.Fprintf(&todo, "exec git cat-file blob %s | git commit --amend --allow-empty -F -\n", id)
			msg = ""
		}
		for _, ref := range groupRefs {
			fmt.Fprintf(&todo, "update-ref refs/heads/%s\n", ref)
		}
		groupRefs = nil
		return nil
	}
	for _, e := range entries {
		c, ok := byID[e.SHA]
		if !ok {
			return "", errors.New("gitx: missing or repeated rebase commit")
		}
		delete(byID, e.SHA)
		if !slices.Contains([]string{"pick", "reword", "edit", "squash", "fixup", "drop"}, e.Action) {
			return "", errors.New("gitx: unknown rebase action")
		}
		if e.Action == "reword" && strings.TrimSpace(e.Message) == "" || e.Message != "" && e.Action != "pick" && e.Action != "reword" || strings.ContainsRune(e.Message, 0) {
			return "", errors.New("gitx: invalid rebase message")
		}
		action := e.Action
		switch action {
		case "pick", "reword", "edit":
			if err := flush(); err != nil {
				return "", err
			}
			msg = e.Message
			haveGroup = true
			if action == "reword" {
				action = "pick"
			}
		case "squash", "fixup":
			if !haveGroup {
				return "", errors.New("gitx: nothing to fold into")
			}
			if msg != "" {
				action = "fixup"
			}
		}
		fmt.Fprintf(&todo, "%s %s\n", action, c.Hash)
		if updateRefs && (haveGroup || p.Base != "") {
			groupRefs = append(groupRefs, c.Branches...)
		}
	}
	if err := flush(); err != nil {
		return "", err
	}
	return todo.String(), nil
}
