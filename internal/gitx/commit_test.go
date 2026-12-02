package gitx

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReviewedUndoAndAmend(t *testing.T) {
	r, _ := clonePair(t)
	ctx := t.Context()
	published := readLastCommit(t, r).Hash
	putGitFile(t, r, "selected", "working text")
	for _, commit := range []func() error{
		func() error { return r.Commit(ctx, "new message", CommitOptions{Amend: true, AmendHead: published}) },
		func() error {
			return r.CommitFiles(ctx, []string{"selected"}, "new message", CommitOptions{Amend: true, AmendHead: published})
		},
	} {
		if err := commit(); !errors.Is(err, ErrPushed) {
			t.Fatalf("unconfirmed published amendment: %v", err)
		}
	}
	if got := repoGit(t, r, "ls-files", "--", "selected"); len(got) != 0 {
		t.Fatalf("untracked file staged after rejected amendment: %q", got)
	}
	confirm := CommitOptions{Amend: true, AmendHead: published, AllowPushed: true}
	if err := r.CommitFiles(ctx, []string{"selected"}, "confirmed", confirm); err != nil {
		t.Fatal(err)
	}
	amended := readLastCommit(t, r).Hash
	if amended == published {
		t.Fatal("amend left HEAD unchanged")
	}
	if err := r.Commit(ctx, "outdated", confirm); !errors.Is(err, ErrCommitChanged) {
		t.Fatalf("reused amendment approval: %v", err)
	}
	putGitFile(t, r, "one", "committed")
	repoGit(t, r, "add", "--", "one")
	second := commitEmptyBranchTest(t, r, "next")
	putGitFile(t, r, "two", "index")
	repoGit(t, r, "add", "--", "two")
	putGitFile(t, r, "two", "working")
	index := repoGit(t, r, "write-tree")
	if err := r.UndoLastCommitAt(ctx, amended); !errors.Is(err, ErrCommitChanged) {
		t.Fatalf("undo against outdated selection: %v", err)
	}
	if err := r.UndoLastCommitAt(ctx, second); err != nil {
		t.Fatal(err)
	}
	if readLastCommit(t, r).Hash != amended || string(bytes.TrimSpace(repoGit(t, r, "rev-parse", "ORIG_HEAD"))) != second {
		t.Fatal("undo failed to preserve the expected revisions")
	}
	if !bytes.Equal(index, repoGit(t, r, "write-tree")) || !strings.Contains(string(repoGit(t, r, "diff", "--", "two")), "+working") {
		t.Fatal("soft undo lost staged or working-tree changes")
	}
}

func TestCommitOptionsAndUndo(t *testing.T) {
	repo := newTestRepo(t)
	ctx := t.Context()
	if _, err := repo.LastCommit(ctx); !errors.Is(err, ErrNoCommits) {
		t.Fatalf("LastCommit in an unborn repository: %v", err)
	}
	if err := repo.UndoLastCommit(ctx); !errors.Is(err, ErrNoCommits) {
		t.Fatalf("UndoLastCommit in an unborn repository: %v", err)
	}
	repo.git.Env = append(repo.git.Env, "GIT_AUTHOR_DATE=2024-09-12T09:28:00+08:00")
	putGitFile(t, repo, "tracked", "original")
	if err := repo.Stage(ctx, "tracked"); err != nil {
		t.Fatal(err)
	}
	if err := repo.Commit(ctx, "初始提交\n\nbody", CommitOptions{Signoff: true}); err != nil {
		t.Fatal(err)
	}
	first := readLastCommit(t, repo)
	if first.Subject != "初始提交" || first.Author != "Gitx Author" || first.Hash == "" || !strings.HasPrefix(first.Hash, first.Short) || first.When.Format(time.RFC3339) != "2024-09-12T09:28:00+08:00" {
		t.Fatalf("LastCommit = %+v", first)
	}
	message := repoGit(t, repo, "log", "-1", "--format=%B")
	if !strings.Contains(string(message), "body\n\nSigned-off-by: Gitx Author <gitx@example.test>") {
		t.Fatalf("commit message = %q", message)
	}
	putGitFile(t, repo, "tracked", "revised")
	if err := repo.Commit(ctx, "new change", CommitOptions{All: true}); err != nil {
		t.Fatal(err)
	}
	second := readLastCommit(t, repo)
	if err := repo.Commit(ctx, "amended", CommitOptions{Amend: true}); err != nil {
		t.Fatal(err)
	}
	amended := readLastCommit(t, repo)
	if second.Hash == amended.Hash || amended.Subject != "amended" {
		t.Fatalf("amended commit = %+v, old commit = %+v", amended, second)
	}
	if err := repo.UndoLastCommit(ctx); err != nil {
		t.Fatal(err)
	}
	if got := readLastCommit(t, repo); got.Hash != first.Hash {
		t.Fatalf("LastCommit after undo = %+v, want %s", got, first.Hash)
	}
	want := FileStatus{Path: "tracked", Index: 'M', Worktree: '.'}
	if status := readGitStatus(t, repo); len(status.Files) != 1 || status.Files[0] != want {
		t.Fatalf("status after undo = %+v", status)
	}
	if err := repo.UndoLastCommit(ctx); err != nil {
		t.Fatal(err)
	}
	want.Index = 'A'
	if status := readGitStatus(t, repo); status.Head != "" || status.Branch != "main" || len(status.Files) != 1 || status.Files[0] != want {
		t.Fatalf("status after undo of root = %+v", status)
	}
	if got := repoGit(t, repo, "show", ":tracked"); string(got) != "revised" {
		t.Fatalf("index after undo = %q", got)
	}
}

func TestUndoRefusesReachableUpstream(t *testing.T) {
	repo := newTestRepo(t)
	ctx := t.Context()
	for _, subject := range []string{"first", "second"} {
		if err := repo.Commit(ctx, subject, CommitOptions{AllowEmpty: true}); err != nil {
			t.Fatal(err)
		}
	}
	remote := readLastCommit(t, repo)
	repoGit(t, repo, "reset", "--soft", "HEAD~1")
	local := readLastCommit(t, repo)
	repoGit(t, repo, "remote", "add", "origin", filepath.Join(t.TempDir(), "remote"))
	repoGit(t, repo, "config", "branch.main.remote", "origin")
	repoGit(t, repo, "config", "branch.main.merge", "refs/heads/main")
	repoGit(t, repo, "update-ref", "refs/remotes/origin/main", remote.Hash)
	repoGit(t, repo, "config", "status.aheadBehind", "false")
	if status := readGitStatus(t, repo); status.Upstream != "origin/main" || status.Ahead != 0 || status.Behind != 1 {
		t.Fatalf("tracking status = %+v", status)
	}
	if err := repo.UndoLastCommit(ctx); !errors.Is(err, ErrPushed) {
		t.Fatalf("UndoLastCommit = %v, want ErrPushed", err)
	}
	if got := readLastCommit(t, repo); got.Hash != local.Hash {
		t.Fatalf("UndoLastCommit changed HEAD to %s", got.Hash)
	}
	repoGit(t, repo, "update-ref", "-d", "refs/remotes/origin/main")
	if err := repo.UndoLastCommit(ctx); err != nil {
		t.Fatalf("UndoLastCommit with a pruned tracking ref: %v", err)
	}
}

func TestUndoRefusesDetachedRootAndShallowBoundary(t *testing.T) {
	for _, state := range []string{"detached", "shallow"} {
		t.Run(state, func(t *testing.T) {
			repo := newTestRepo(t)
			if err := repo.Commit(t.Context(), "first", CommitOptions{AllowEmpty: true}); err != nil {
				t.Fatal(err)
			}
			if state == "detached" {
				repoGit(t, repo, "checkout", "--detach")
			} else {
				if err := repo.Commit(t.Context(), "second", CommitOptions{AllowEmpty: true}); err != nil {
					t.Fatal(err)
				}
				commit := readLastCommit(t, repo)
				if err := os.WriteFile(filepath.Join(repo.GitDir(), "shallow"), []byte(commit.Hash+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			before := readGitStatus(t, repo)
			if err := repo.UndoLastCommit(t.Context()); err == nil || errors.Is(err, ErrNoCommits) {
				t.Fatalf("UndoLastCommit = %v", err)
			}
			if _, err := os.Stat(filepath.Join(repo.GitDir(), "HEAD")); err != nil {
				t.Fatal(err)
			}
			if after := readGitStatus(t, repo); after.Head != before.Head || after.Detached != before.Detached {
				t.Fatalf("status after failed undo = %+v, before = %+v", after, before)
			}
		})
	}
}

func TestLastCommitPreservesBrokenRefError(t *testing.T) {
	repo := newTestRepo(t)
	branchDir := filepath.Join(repo.GitDir(), "refs", "heads")
	if err := os.WriteFile(filepath.Join(branchDir, "main"), []byte("broken\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.LastCommit(t.Context()); err == nil || errors.Is(err, ErrNoCommits) {
		t.Fatalf("LastCommit with a broken reference = %v", err)
	}
}

func TestParallelStageAndCommit(t *testing.T) {
	repo := newTestRepo(t)
	other, err := repo.git.Open(repo.Root())
	if err != nil {
		t.Fatal(err)
	}
	const workers = 8
	results := make(chan error, workers)
	for i := range workers {
		path := fmt.Sprintf("file-%d", i)
		putGitFile(t, repo, path, "content")
		go func() {
			if err := other.Stage(t.Context(), path); err != nil {
				results <- err
				return
			}
			results <- repo.Commit(t.Context(), path, CommitOptions{AllowEmpty: true})
		}()
	}
	for range workers {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	if count := strings.TrimSpace(string(repoGit(t, repo, "rev-list", "--count", "HEAD"))); count != "8" {
		t.Fatalf("commit count = %s", count)
	}
	if status := readGitStatus(t, repo); len(status.Files) != 0 {
		t.Fatalf("final status = %+v", status)
	}
}

func readLastCommit(t *testing.T, repo *Repo) Commit {
	t.Helper()
	commit, err := repo.LastCommit(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return commit
}
