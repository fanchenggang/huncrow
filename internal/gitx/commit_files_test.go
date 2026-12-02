package gitx

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestCommitFilesPreservesUnselectedIndex(t *testing.T) {
	repo := newTestRepo(t)
	for _, path := range []string{"selected", "other", "old", "delete-me", "[ab]", "a"} {
		putGitFile(t, repo, path, path)
	}
	repoGit(t, repo, "add", "-A")
	repoGit(t, repo, "commit", "-m", "root")
	putGitFile(t, repo, "selected", "staged")
	putGitFile(t, repo, "other", "other staged")
	repoGit(t, repo, "add", "-A")
	putGitFile(t, repo, "selected", "selected working")
	putGitFile(t, repo, "other", "other working")
	putGitFile(t, repo, "[ab]", "literal")
	putGitFile(t, repo, "a", "unselected")
	putGitFile(t, repo, "new file", "new")
	repoGit(t, repo, "mv", "old", "renamed")
	if err := os.Remove(filepath.Join(repo.Root(), "delete-me")); err != nil {
		t.Fatal(err)
	}
	err := repo.CommitFiles(t.Context(), []string{"selected", "[ab]", "renamed", "delete-me", "new file"}, "picked", CommitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for revision, want := range map[string]string{
		"HEAD:selected": "selected working", "HEAD:other": "other", ":other": "other staged",
		"HEAD:[ab]": "literal", "HEAD:a": "a", "HEAD:renamed": "old", "HEAD:new file": "new",
	} {
		if got := string(repoGit(t, repo, "show", revision)); got != want {
			t.Errorf("%s = %q, want %q", revision, got, want)
		}
	}
	if got := string(repoGit(t, repo, "ls-tree", "--name-only", "HEAD", "--", "old", "delete-me")); got != "" {
		t.Errorf("deleted paths remain: %s", got)
	}
	if got := string(repoGit(t, repo, "diff", "--cached", "--name-only")); got != "other\n" {
		t.Errorf("staged paths = %q", got)
	}
}

func TestCommitFilesFailureRestoresIndex(t *testing.T) {
	repo := newTestRepo(t)
	putGitFile(t, repo, "other", "staged before first commit")
	repoGit(t, repo, "add", "other")
	putGitFile(t, repo, "new", "new")
	hooks := t.TempDir()
	repoGit(t, repo, "config", "core.hooksPath", hooks)
	if err := os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	index := repoGit(t, repo, "ls-files", "--stage", "-z")
	for _, paths := range [][]string{{"new"}, {"new", "stale"}, {}} {
		if err := repo.CommitFiles(t.Context(), paths, "fail", CommitOptions{}); err == nil {
			t.Fatalf("commit succeeded for %q", paths)
		}
		if got := repoGit(t, repo, "ls-files", "--stage", "-z"); !bytes.Equal(got, index) {
			t.Fatalf("index changed for %q: %q", paths, got)
		}
	}
	repoGit(t, repo, "config", "--unset", "core.hooksPath")
	if err := repo.CommitFiles(t.Context(), []string{"new"}, "first", CommitOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := string(repoGit(t, repo, "ls-tree", "--name-only", "HEAD")); got != "new\n" {
		t.Errorf("first commit tree = %q", got)
	}
}
