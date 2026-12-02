package gitx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInteractiveRebaseEditsSquashesAndUpdatesRefs(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	root := commitGitFile(t, r, "root", "root")
	a := commitGitFile(t, r, "a", "a")
	b := commitGitFile(t, r, "b", "b")
	repoGit(t, r, "branch", "also-b")
	c := commitGitFile(t, r, "c", "c")
	d := commitGitFile(t, r, "d", "d")
	e := commitGitFile(t, r, "e", "e")
	f := commitGitFile(t, r, "f", "f")
	repoGit(t, r, "update-ref", "refs/remotes/origin/base", b)
	p, err := r.PlanRebase(ctx, root)
	if err != nil || p.Blocked != "" || len(p.Commits) != 6 || !p.Commits[0].Pushed || p.Commits[5].Pushed {
		t.Fatalf("plan %+v %v", p, err)
	}
	msg := "renamed\n\nPreserve $HOME and quotes ' literally"
	entries := []RebaseEntry{{d, "drop", ""}, {b, "reword", msg}, {a, "squash", ""}, {e, "fixup", ""}, {c, "edit", ""}, {f, "pick", ""}}
	preview, err := r.PreviewRebase(ctx, p, entries, p.SupportsUpdateRefs)
	if err != nil || !strings.Contains(preview, "edit "+c) || strings.Contains(preview, msg) {
		t.Fatalf("todo %s: %v", preview, err)
	}
	if _, err := r.InteractiveRebase(ctx, p, []RebaseEntry{{a, "edit", ""}}, false, false); err == nil {
		t.Fatal("partial permutation")
	}
	res, err := r.InteractiveRebase(ctx, p, entries, p.SupportsUpdateRefs, false)
	if err != nil || !res.Open {
		t.Fatalf("edit stop %+v %v", res, err)
	}
	state, err := r.OperationState(ctx)
	if err != nil || state.RebaseStop != "edit" {
		t.Fatal(state, err)
	}
	if err := r.ControlOperation(ctx, state, "continue"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(repoGit(t, r, "log", "--format=%B", "--all")), msg) {
		t.Fatal("rewritten message missing")
	}
	if got := string(repoGit(t, r, "ls-tree", "--name-only", "HEAD")); got != "a\nb\nc\ne\nf\nroot\n" {
		t.Fatalf("tree: %s", got)
	}
	if p.SupportsUpdateRefs && strings.TrimSpace(string(repoGit(t, r, "rev-parse", "also-b"))) == b {
		t.Fatal("secondary branch did not move")
	}
	if _, err := r.InteractiveRebase(ctx, p, entries, false, false); err == nil {
		t.Fatal("accepted stale plan")
	}
}

func TestFixupHookFailureRestoresHistory(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	target := commitGitFile(t, r, "one", "old")
	head := commitGitFile(t, r, "two", "old")
	putGitFile(t, r, "one", "revised")
	hooks := t.TempDir()
	repoGit(t, r, "config", "core.hooksPath", hooks)
	if err := os.WriteFile(filepath.Join(hooks, "pre-rebase"), []byte("#!/bin/sh\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := r.FixupCommit(ctx, target, []string{"one"}, "fixup", "", false); err == nil {
		t.Fatal("hook rejection hidden")
	}
	if got := readLastCommit(t, r).Hash; got != head {
		t.Fatalf("wrong tip: %s", got)
	}
	if got := string(repoGit(t, r, "show", ":one")); got != "revised" {
		t.Fatalf("lost fixup changes: %q", got)
	}
}
func TestFixupCommitIntoRoot(t *testing.T) {
	for _, kind := range []string{"fixup", "squash"} {
		t.Run(kind, func(t *testing.T) {
			r := newTestRepo(t)
			ctx := t.Context()
			target := commitGitFile(t, r, "one", "base")
			commitGitFile(t, r, "two", "later")
			putGitFile(t, r, "one", "revised")
			putGitFile(t, r, "unrelated", "saved")
			repoGit(t, r, "add", "unrelated")
			if _, err := r.FixupCommit(ctx, target, []string{"one"}, kind, "", false); err == nil {
				t.Fatal("dirty remainder accepted")
			}
			res, err := r.FixupCommit(ctx, target, []string{"one"}, kind, "more detail", true)
			if err != nil || res.Open {
				t.Fatal(res, err)
			}
			if got := string(repoGit(t, r, "show", "HEAD^:one")); got != "revised" {
				t.Fatalf("root=%s", got)
			}
			if got := string(repoGit(t, r, "show", ":unrelated")); got != "saved" {
				t.Fatalf("index=%s", got)
			}
			if got := string(repoGit(t, r, "rev-list", "--count", "HEAD")); got != "2\n" {
				t.Fatal(got)
			}
		})
	}
}
