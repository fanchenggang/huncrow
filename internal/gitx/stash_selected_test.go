package gitx

import (
	"errors"
	"io/fs"
	"testing"
)

func TestApplyStashIDPinsShiftedEntry(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	putGitFile(t, r, "a", "base")
	repoGit(t, r, "add", "-A")
	repoGit(t, r, "commit", "-m", "base")
	putGitFile(t, r, "a", "staged")
	repoGit(t, r, "add", "a")
	putGitFile(t, r, "a", "working")
	if err := r.StashPush(ctx, StashOptions{Message: "chosen"}); err != nil {
		t.Fatal(err)
	}
	items, err := r.Stashes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	chosen := items[0].Hash
	putGitFile(t, r, "b", "new")
	if err := r.StashPush(ctx, StashOptions{IncludeUntracked: true}); err != nil {
		t.Fatal(err)
	}
	applied, err := r.ApplyStashID(ctx, chosen, true)
	if err != nil || !applied.Dropped || !applied.IndexRestored {
		t.Fatalf("result: %+v %v", applied, err)
	}
	if got := string(repoGit(t, r, "show", ":a")); got != "staged" {
		t.Errorf("index: %q", got)
	}
	if err := r.DropStashID(ctx, chosen); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stale stash: %v", err)
	}
	items, err = r.Stashes(ctx)
	if err != nil || len(items) != 1 || items[0].Hash == chosen {
		t.Fatalf("remaining: %+v %v", items, err)
	}
}
