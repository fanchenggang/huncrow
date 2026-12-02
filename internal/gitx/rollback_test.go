package gitx

import (
	"errors"
	"github.com/Licoy/huncrow/internal/recovery"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestRollbackUsesIndexAndConfirmationAndCanUndo(t *testing.T) {
	r := discardTestRepo(t, "part", "only", "stale")
	ctx := t.Context()
	r.SetBackupDir(t.TempDir())
	trash := t.TempDir()
	r.SetQuarantine(func(root *os.Root, name string, _ fs.FileInfo) (recovery.Item, error) {
		return recovery.Item{}, os.Rename(filepath.Join(root.Name(), name), filepath.Join(trash, name))
	})
	putGitFile(t, r, "part", "staged")
	putGitFile(t, r, "only", "staged only")
	repoGit(t, r, "add", "part", "only")
	putGitFile(t, r, "part", "working")
	putGitFile(t, r, "confirmed", "untracked")
	putGitFile(t, r, "keep", "untracked")
	repoGit(t, r, "rm", "--cached", "stale")
	result, err := r.Rollback(ctx, []string{"part", "only", "confirmed", "keep", "stale", "gone"}, []string{"confirmed"})
	if err != nil {
		t.Fatal(result, err)
	}
	if !slices.Equal(result.Restored, []string{"part"}) || !slices.Equal(result.Deleted, []string{"confirmed"}) || !slices.Equal(result.KeptStaged, []string{"part", "only", "stale"}) || !slices.Equal(result.Skipped, []string{"keep", "stale"}) {
		t.Fatalf("%+v", result)
	}
	wantWorktree(t, r, "part", "staged")
	wantWorktree(t, r, "keep", "untracked")
	wantWorktree(t, r, "stale", "head stale")
	if _, err := os.Stat(filepath.Join(r.root, "confirmed")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("untracked not removed: %v", err)
	}
	if got := string(repoGit(t, r, "show", ":part")); got != "staged" {
		t.Fatal(got)
	}
	if got, err := os.ReadFile(filepath.Join(trash, "confirmed")); err != nil || string(got) != "untracked" {
		t.Fatalf("trash: %q %v", got, err)
	}
	if err := result.Undo.RestoreContext(ctx); err != nil {
		t.Fatal(err)
	}
	wantWorktree(t, r, "part", "working")
}
func TestRollbackBeforeFirstCommitRestoresStagedAddition(t *testing.T) {
	r := newTestRepo(t)
	r.SetBackupDir(t.TempDir())
	putGitFile(t, r, "a", "staged")
	repoGit(t, r, "add", "a")
	putGitFile(t, r, "a", "working")
	res, err := r.Rollback(t.Context(), []string{"a"}, nil)
	if err != nil || len(res.KeptStaged) != 1 {
		t.Fatal(res, err)
	}
	wantWorktree(t, r, "a", "staged")
	if err := res.Undo.Restore(); err != nil {
		t.Fatal(err)
	}
	wantWorktree(t, r, "a", "working")
}
