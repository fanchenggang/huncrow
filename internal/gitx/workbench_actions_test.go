package gitx

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAddToVCSAndPinnedBranchDeletion(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	putGitFile(t, r, "old", "before")
	repoGit(t, r, "add", "old")
	repoGit(t, r, "commit", "-m", "first")
	first := readLastCommit(t, r)
	putGitFile(t, r, "old", "after")
	putGitFile(t, r, "new", "new")
	dir := filepath.Join(r.root, "dir")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	putGitFile(t, r, "dir/file", "new")
	for _, bad := range []string{"old", "dir", "no-longer-here"} {
		if err := r.AddToVCS(ctx, "new", bad); err == nil {
			t.Fatal(bad)
		}
	}
	if staged := repoGit(t, r, "diff", "--cached", "--name-only"); len(staged) != 0 {
		t.Fatalf("stale request staged %s", staged)
	}
	if err := r.AddToVCS(ctx, "new", "dir/file"); err != nil {
		t.Fatal(err)
	}
	repoGit(t, r, "commit", "-m", "second")
	second := readLastCommit(t, r)
	repoGit(t, r, "branch", "side")
	if err := r.CreateBranch(ctx, "side", "", true); !errors.Is(err, ErrBranchExists) {
		t.Fatal(err)
	}
	if err := r.RenameBranch(ctx, "side", "main"); !errors.Is(err, ErrBranchExists) {
		t.Fatal(err)
	}
	if err := r.DeleteBranchAt(ctx, "side", true, first.Hash); !errors.Is(err, ErrBranchChanged) {
		t.Fatal("deleted stale branch")
	}
	if got := strings.TrimSpace(string(repoGit(t, r, "rev-parse", "side"))); got != second.Hash {
		t.Fatal(got)
	}
	if err := r.DeleteBranchAt(ctx, "side", false, second.Hash); err != nil {
		t.Fatal(err)
	}
}
func TestPublicRefIndexPeelsTagsAndOmitsSymbols(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	repoGit(t, r, "commit", "--allow-empty", "-m", "root")
	head := readLastCommit(t, r)
	repoGit(t, r, "tag", "-a", "v1", "-m", "tag")
	repoGit(t, r, "tag", "-a", "wrapper", "v1", "-m", "nested")
	repoGit(t, r, "update-ref", "refs/remotes/origin/main", head.Hash)
	repoGit(t, r, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	repoGit(t, r, "update-ref", "refs/worktree/private/x", head.Hash)
	entries, truncated, err := r.RefIndex(ctx, 0)
	if err != nil || truncated || len(entries) != 4 {
		t.Fatalf("%+v %v %v", entries, truncated, err)
	}
	for _, e := range entries {
		if e.Target != head.Hash || strings.Contains(e.Ref, "private") || strings.Contains(e.Ref, "HEAD") {
			t.Fatal(e)
		}
	}
	entries, truncated, err = r.RefIndex(ctx, 1)
	if err != nil || !truncated || len(entries) != 1 || entries[0].Kind != RefLocal {
		t.Fatalf("%+v %v %v", entries, truncated, err)
	}
}
