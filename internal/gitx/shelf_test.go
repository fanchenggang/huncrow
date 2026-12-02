package gitx

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestShelfPartialBinaryAndIndex(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	for _, p := range []string{"file", "other"} {
		putGitFile(t, r, p, "base")
	}
	repoGit(t, r, "add", "-A")
	repoGit(t, r, "commit", "-m", "base")
	putGitFile(t, r, "file", "staged")
	putGitFile(t, r, "other", "unrelated staged")
	repoGit(t, r, "add", "-A")
	putGitFile(t, r, "file", "working")
	putGitFile(t, r, "new [b]", string([]byte{0, 1, 0xff}))
	entry, err := r.ShelfCreate(ctx, "排查", []string{"new [b]", "file"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(r.root, "new [b]")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("untracked file still present: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(r.root, "file")); err != nil || string(data) != "base" {
		t.Fatalf("rollback: %q %v", data, err)
	}
	if got := string(repoGit(t, r, "diff", "--cached", "--name-only")); got != "other\n" {
		t.Fatalf("unrelated index: %q", got)
	}
	entries, err := r.Shelves(ctx)
	if err != nil || len(entries) != 1 || entries[0].Name != "排查" {
		t.Fatalf("shelves: %+v %v", entries, err)
	}
	patch, err := r.ShelfPatch(ctx, entry.ID)
	if err != nil || !bytes.Contains(patch, []byte("GIT binary patch")) {
		t.Fatalf("patch: %s %v", patch, err)
	}
	linked := filepath.Join(t.TempDir(), "linked")
	repoGit(t, r, "worktree", "add", "--detach", linked)
	other, err := r.git.Open(linked)
	if err != nil {
		t.Fatal(err)
	}
	items, err := other.Shelves(ctx)
	if err != nil || len(items) != 0 {
		t.Fatalf("linked shelves: %+v %v", items, err)
	}
	result, err := r.ShelfApply(ctx, entry.ID, false, false)
	if err != nil || result.Kept {
		t.Fatalf("apply: %+v %v", result, err)
	}
	for p, want := range map[string]string{"file": "working", "new [b]": string([]byte{0, 1, 0xff})} {
		data, err := os.ReadFile(filepath.Join(r.root, p))
		if err != nil || string(data) != want {
			t.Errorf("worktree %s: %q %v", p, data, err)
		}
	}
	if got := string(repoGit(t, r, "show", ":file")); got != "staged" {
		t.Errorf("restored index: %q", got)
	}
	if err := r.ShelfDrop(ctx, entry.ID); err == nil {
		t.Fatal("stale shelf accepted")
	}
}

func TestShelfConflictsAndCleanThreeWay(t *testing.T) {
	for _, conflict := range []bool{true, false} {
		r := newTestRepo(t)
		ctx := t.Context()
		putGitFile(t, r, "file", "first\nline 2\nline 3\nline 4\nlast\n")
		repoGit(t, r, "add", "-A")
		repoGit(t, r, "commit", "-m", "base")
		putGitFile(t, r, "file", "shelved\nline 2\nline 3\nline 4\nlast\n")
		entry, err := r.ShelfCreate(ctx, "wip", []string{"file"})
		if err != nil {
			t.Fatal(err)
		}
		current := "first\nline 2\nline 3\nline 4\ncurrent\n"
		if conflict {
			current = "conflict\nline 2\nline 3\nline 4\nlast\n"
		}
		putGitFile(t, r, "file", current)
		if _, err := r.ShelfApply(ctx, entry.ID, false, false); !errors.Is(err, ErrLocalChanges) {
			t.Fatalf("expected overwrite refusal: %v", err)
		}
		result, err := r.ShelfApply(ctx, entry.ID, false, true)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(r.root, "file"))
		if err != nil {
			t.Fatal(err)
		}
		if conflict {
			if !result.Kept || len(result.Conflicts) != 1 || !bytes.Contains(data, []byte("<<<<<<< current")) {
				t.Fatalf("conflict: %+v %q", result, data)
			}
			for _, stage := range []string{":1:file", ":2:file", ":3:file"} {
				repoGit(t, r, "show", stage)
			}
			if err := r.ShelfDrop(ctx, entry.ID); err != nil {
				t.Fatal(err)
			}
		} else if result.Kept || len(result.Conflicts) != 0 || string(data) != "shelved\nline 2\nline 3\nline 4\ncurrent\n" {
			t.Fatalf("merge: %+v %q", result, data)
		}
	}
}

func TestShelfCreationFailedCleanupKeepsRecovery(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	putGitFile(t, r, "file", "base")
	repoGit(t, r, "add", "-A")
	repoGit(t, r, "commit", "-m", "base")
	putGitFile(t, r, "file", "unsaved")
	putGitFile(t, r, "new", "new")
	lock := filepath.Join(r.gitDir, "index.lock")
	if err := os.WriteFile(lock, nil, 0600); err != nil {
		t.Fatal(err)
	}
	entry, err := r.ShelfCreate(ctx, "recover", []string{"file", "new"})
	if !errors.Is(err, ErrLocked) || entry.ID == "" {
		t.Fatalf("shelf failure: %+v %v", entry, err)
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]string{"file": "unsaved", "new": "new"} {
		data, err := os.ReadFile(filepath.Join(r.root, p))
		if err != nil || string(data) != want {
			t.Fatalf("rollback %s: %q %v", p, data, err)
		}
	}
	shelves, err := r.Shelves(ctx)
	if err != nil || len(shelves) != 1 || shelves[0].ID != entry.ID {
		t.Fatalf("missing recovery: %+v %v", shelves, err)
	}
}
