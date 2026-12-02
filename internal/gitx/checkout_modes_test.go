package gitx

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSwitchToStashPreservesIndexOnDetachedTarget(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	putGitFile(t, r, "a", "one")
	repoGit(t, r, "add", "-A")
	repoGit(t, r, "commit", "-m", "base")
	repoGit(t, r, "tag", "mark")
	putGitFile(t, r, "a", "staged")
	repoGit(t, r, "add", "a")
	putGitFile(t, r, "a", "working")
	putGitFile(t, r, "new", "new")
	if err := r.SwitchTo(ctx, CheckoutTarget{Revision: "refs/tags/mark"}, CheckoutStash); err != nil {
		t.Fatal(err)
	}
	status := readGitStatus(t, r)
	if !status.Detached || string(repoGit(t, r, "show", ":a")) != "staged" {
		t.Fatalf("status: %+v", status)
	}
	if out, err := os.ReadFile(filepath.Join(r.root, "a")); err != nil || string(out) != "working" {
		t.Fatalf("a: %q %v", out, err)
	}
	if got := repoGit(t, r, "stash", "list"); len(got) > 0 {
		t.Fatalf("stash remained: %q", got)
	}
	if err := r.SwitchTo(ctx, CheckoutTarget{Branch: "main"}, CheckoutForce); err != nil {
		t.Fatal(err)
	}
	if status := readGitStatus(t, r); status.Detached || len(status.Files) != 1 || status.Files[0].Path != "new" {
		t.Fatalf("after forced switch: %+v", status)
	}
}
