package gitx

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorktreeLifecycle(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	head := commitEmptyBranchTest(t, r, "init")
	list, err := r.Worktrees(ctx)
	if err != nil || len(list) != 1 || !list[0].Current || !list[0].Main {
		t.Fatalf("main %+v: %v", list, err)
	}
	if err = r.RemoveWorktree(ctx, list[0], true); !errors.Is(err, ErrWorktreeProtected) {
		t.Fatal(err)
	}
	for _, path := range []string{"../outside", ".git/new", "."} {
		if _, err := r.AddWorktree(ctx, WorktreeAddOptions{Path: path, Branch: "bad", CreateBranch: true}); err == nil {
			t.Fatalf("accepted %s", path)
		}
	}
	first, err := r.AddWorktree(ctx, WorktreeAddOptions{Path: "nested/[feature]", Branch: "feature", CreateBranch: true})
	if err != nil || first.Head != head || first.Branch != "feature" {
		t.Fatalf("add %+v: %v", first, err)
	}
	if out := repoGit(t, r, "status", "--porcelain"); len(out) != 0 {
		t.Fatalf("nested worktree exposed: %s", out)
	}
	linked, err := r.git.Open(first.Path)
	if err != nil {
		t.Fatal(err)
	}
	trees, err := linked.Worktrees(ctx)
	if err != nil || !trees[1].Current || trees[1].Main {
		t.Fatalf("linked %+v: %v", trees, err)
	}
	if err = linked.RemoveWorktree(ctx, trees[0], true); !errors.Is(err, ErrWorktreeProtected) {
		t.Fatal(err)
	}
	repoGit(t, r, "worktree", "lock", first.Path)
	if err = r.RemoveWorktree(ctx, first, true); !errors.Is(err, ErrWorktreeProtected) {
		t.Fatal(err)
	}
	repoGit(t, r, "worktree", "unlock", first.Path)
	commitEmptyBranchTest(t, linked, "moved")
	if err = r.RemoveWorktree(ctx, first, true); !errors.Is(err, ErrWorktreeChanged) {
		t.Fatal(err)
	}
	trees, err = r.Worktrees(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(first.Path, "scratch"), []byte("untracked"), 0644); err != nil {
		t.Fatal(err)
	}
	if err = r.RemoveWorktree(ctx, trees[1], false); err == nil {
		t.Fatal("removed dirty worktree")
	}
	if err = r.RemoveWorktree(ctx, trees[1], true); err != nil {
		t.Fatal(err)
	}
	again, err := r.AddWorktree(ctx, WorktreeAddOptions{Path: "nested/[feature]", Branch: "feature"})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.RemoveAll(again.Path); err != nil {
		t.Fatal(err)
	}
	if n, err := r.PruneWorktrees(ctx); n != 1 || err != nil {
		t.Fatalf("pruned %d: %v", n, err)
	}
	excludes, err := os.ReadFile(filepath.Join(r.CommonDir(), "info", "exclude"))
	if err != nil || strings.Count(string(excludes), "/nested/\\[feature]/") != 1 {
		t.Fatalf("exclude %q: %v", excludes, err)
	}
}
