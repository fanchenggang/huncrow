package gitx

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
)

func TestChangelistsSyncAndPersist(t *testing.T) {
	repo := newTestRepo(t)
	dir := t.TempDir()
	ctx := t.Context()
	var group string
	path := "raw-\xff-filename"
	_, err := repo.EditChangelists(ctx, dir, func(s *ChangelistState) error {
		if err := s.Sync([]string{"one", "two", "three"}); err != nil {
			return err
		}
		var err error
		group, err = s.Add(" 调试 ")
		if err != nil {
			return err
		}
		if err := s.SetActive(group); err != nil {
			return err
		}
		if err := s.Move([]string{"one", "two"}, group); err != nil {
			return err
		}
		if err := s.Sync([]string{"one", "two", "three", path}); err != nil {
			return err
		}
		if err := s.Rename(group, "排查"); err != nil {
			return err
		}
		return s.Sync(nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	other, err := repo.git.Open(repo.Root())
	if err != nil {
		t.Fatal(err)
	}
	got, err := other.Changelists(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Active != group || len(got.Lists) != 2 || got.Lists[1].Name != "排查" || len(got.Assignment) != 4 || got.ListOf(path) != group || got.ListOf("two") != group || got.ListOf("three") != DefaultChangelist {
		t.Fatalf("reopened: %+v", got)
	}
	_, err = other.EditChangelists(ctx, dir, func(s *ChangelistState) error {
		if err := s.Move([]string{"one", "missing"}, DefaultChangelist); err == nil {
			t.Fatal("stale move accepted")
		}
		if s.ListOf("one") != group {
			t.Fatal("stale selection partly moved")
		}
		if err := s.Move([]string{"one"}, DefaultChangelist); err != nil {
			return err
		}
		return errors.New("cancel edit")
	})
	if err == nil {
		t.Fatal("callback error hidden")
	}
	got, err = repo.EditChangelists(ctx, dir, func(s *ChangelistState) error {
		if s.ListOf("one") != group {
			t.Fatal("aborted edit was persisted")
		}
		if err := s.Sync([]string{"one", "three"}); err != nil {
			return err
		}
		return s.Remove(group)
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Active != DefaultChangelist || len(got.Lists) != 1 || len(got.Assignment) != 2 || got.Assignment["one"] != DefaultChangelist {
		t.Fatalf("removed: %+v", got)
	}
	got, err = repo.EditChangelists(ctx, dir, func(s *ChangelistState) error { return s.Sync([]string{}) })
	if err != nil || len(got.Assignment) != 0 {
		t.Fatalf("clean: %+v %v", got, err)
	}
}

func TestChangelistsConcurrentAndWorktreeIsolated(t *testing.T) {
	repo := newTestRepo(t)
	dir := t.TempDir()
	ctx := t.Context()
	other, err := repo.git.Open(repo.Root())
	if err != nil {
		t.Fatal(err)
	}
	const count = 10
	result := make(chan error, count)
	for i := range count {
		go func() {
			target := repo
			if i%2 == 0 {
				target = other
			}
			_, err := target.EditChangelists(ctx, dir, func(s *ChangelistState) error { _, err := s.Add(fmt.Sprintf("list %d", i)); return err })
			result <- err
		}()
	}
	for range count {
		if err := <-result; err != nil {
			t.Fatal(err)
		}
	}
	state, err := other.Changelists(ctx, dir)
	if err != nil || len(state.Lists) != count+1 {
		t.Fatalf("concurrent edits: %+v %v", state, err)
	}
	if err := repo.Commit(ctx, "root", CommitOptions{AllowEmpty: true}); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(t.TempDir(), "linked")
	repoGit(t, repo, "worktree", "add", "--detach", linked)
	worktree, err := repo.git.Open(linked)
	if err != nil {
		t.Fatal(err)
	}
	state, err = worktree.Changelists(ctx, dir)
	if err != nil || len(state.Lists) != 1 || state.Active != DefaultChangelist {
		t.Fatalf("isolated worktree: %+v %v", state, err)
	}
}
