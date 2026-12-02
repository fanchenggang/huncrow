package gitx

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileHistoryAndBlameAcrossRename(t *testing.T) {
	repo := newTestRepo(t)
	ctx := t.Context()
	const old = "old name [1].txt"
	const name = "测试 [1].txt"
	putGitFile(t, repo, old, "one\ntwo\nthree\nfour\n")
	repoGit(t, repo, "add", "--all")
	root := commitEmptyBranchTest(t, repo, "original")
	repoGit(t, repo, "mv", "--", old, name)
	renamed := commitEmptyBranchTest(t, repo, "rename")
	putGitFile(t, repo, name, "one\nnew line\nthree\nfour\n")
	repoGit(t, repo, "add", "--all")
	last := commitEmptyBranchTest(t, repo, "change")
	p, err := repo.FileHistory(ctx, name, "", 0, 1)
	if err != nil || len(p.Entries) != 1 || p.Entries[0].Hash != last || p.Entries[0].Additions != 1 || p.Entries[0].Deletions != 1 || p.Next != 1 {
		t.Fatalf("first page=%+v err=%v", p, err)
	}
	repoGit(t, repo, "commit", "--allow-empty", "-m", "moved tip")
	p, err = repo.FileHistory(ctx, name, p.Revision, p.Next, 2)
	if err != nil || len(p.Entries) != 2 || !p.FollowedRename || p.Next != 0 {
		t.Fatalf("second page=%+v err=%v", p, err)
	}
	if p.Entries[0].Hash != renamed || p.Entries[0].OrigPath != old || p.Entries[1].Hash != root || p.Entries[1].Path != old {
		t.Fatal(p.Entries)
	}
	putGitFile(t, repo, name, "one\nworking copy\nthree\nfour\n")
	b, err := repo.Blame(ctx, name, "", 1, 2)
	if err != nil || len(b.Lines) != 2 || b.TotalLines != 4 || b.Next != 3 {
		t.Fatalf("blame page=%+v err=%v", b, err)
	}
	if b.Lines[0].OriginalPath != old || b.Lines[0].Hash != root || b.Commits[root].Boundary || b.Commits[root].Author != "Gitx Author" || b.Commits[root].Email != "gitx@example.test" || b.Commits[root].Subject != "original" {
		t.Fatalf("root annotation=%+v lines=%+v", b.Commits[root], b.Lines)
	}
	if b.Lines[1].Text != "working copy" || !b.Commits[b.Lines[1].Hash].Uncommitted {
		t.Fatal(b)
	}
	at, err := repo.Blame(ctx, name, last, 2, 1)
	if err != nil || len(at.Lines) != 1 || at.Lines[0].Hash != last || at.Lines[0].Text != "new line" || at.Lines[0].OriginalLine != 2 || at.Commits[last].PreviousHash != renamed {
		t.Fatalf("revision page=%+v err=%v", at, err)
	}
}

func TestBlameLimitsAndMissing(t *testing.T) {
	repo := newTestRepo(t)
	ctx := t.Context()
	if p, err := repo.Blame(ctx, "absent", "", 0, 0); err != nil || p.Unavailable != "missing" {
		t.Fatalf("unborn, missing: page=%+v err=%v", p, err)
	}
	putGitFile(t, repo, "binary", "abc\x00\x01")
	putGitFile(t, repo, "empty", "")
	putGitFile(t, repo, "large", "x")
	repoGit(t, repo, "add", "--all")
	commitEmptyBranchTest(t, repo, "content")
	putGitFile(t, repo, "untracked", "new")
	if err := os.Truncate(filepath.Join(repo.root, "large"), blameMaxBytes+1); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, rev, reason string
		binary, large     bool
	}{
		{"empty", "", "", false, false}, {"binary", "HEAD", "", true, false}, {"large", "", "", false, true}, {"untracked", "", "untracked", false, false}, {"missing", "", "missing", false, false}, {"missing", "HEAD", "missing", false, false},
	} {
		p, err := repo.Blame(ctx, tt.name, tt.rev, 0, 0)
		if err != nil || p.Binary != tt.binary || p.TooLarge != tt.large || p.Unavailable != tt.reason || len(p.Lines) != 0 {
			t.Fatalf("%+v => %+v %v", tt, p, err)
		}
		if tt.large && strings.Join(p.TerminalArgs, " ") != "git blame -- large" {
			t.Fatalf("large file continuation: %v", p.TerminalArgs)
		}
	}
	if _, err := repo.Blame(ctx, "../escape", "", 0, 0); !errors.Is(err, ErrOutsideRepo) {
		t.Fatal(err)
	}
	if _, err := repo.Blame(ctx, "empty", "", 2, 1); err == nil {
		t.Fatal("accepted out-of-range start")
	}
}

func TestBlameContinuationUsesTheSameSnapshot(t *testing.T) {
	repo := newTestRepo(t)
	ctx := t.Context()
	const name = "notes.txt"
	const original = "one\ntwo\nthree\nfour\n"
	putGitFile(t, repo, name, original)
	repoGit(t, repo, "add", "--", name)
	first := commitEmptyBranchTest(t, repo, "original")
	working, err := repo.Blame(ctx, name, "", 1, 2)
	if err != nil || working.Next != 3 {
		t.Fatalf("first page: %+v, %v", working, err)
	}
	history, err := repo.Blame(ctx, name, "HEAD", 1, 2)
	if err != nil || history.Revision != first {
		t.Fatalf("historical first page: %+v, %v", history, err)
	}
	next, err := repo.ContinueBlame(ctx, working, 2)
	if err != nil || next.Start != 3 || next.Next != 0 || next.Lines[0].Text != "three" {
		t.Fatalf("unchanged: %+v, %v", next, err)
	}
	if _, err := repo.ContinueBlame(ctx, next, 2); err == nil {
		t.Fatal("accepted continuation past last page")
	}
	// The size and line count stay constant, only the earlier page changes.
	putGitFile(t, repo, name, "ONE\ntwo\nthree\nfour\n")
	next, err = repo.ContinueBlame(ctx, working, 2)
	if err != nil || next.Start != 1 || next.Lines[0].Text != "ONE" || !next.Commits[next.Lines[0].Hash].Uncommitted {
		t.Fatalf("edited: %+v, %v", next, err)
	}
	repoGit(t, repo, "add", "--", name)
	second := commitEmptyBranchTest(t, repo, "commit same working bytes")
	next, err = repo.ContinueBlame(ctx, next, 2)
	if err != nil || next.Start != 1 || next.Lines[0].Hash != second {
		t.Fatalf("attribution changed: %+v, %v", next, err)
	}
	putGitFile(t, repo, name, "short\n")
	next, err = repo.ContinueBlame(ctx, next, 2)
	if err != nil || next.Start != 1 || next.TotalLines != 1 || next.Next != 0 {
		t.Fatalf("shortened: %+v, %v", next, err)
	}
	next, err = repo.ContinueBlame(ctx, history, 2)
	if err != nil || next.Start != 3 || next.Revision != first || next.Lines[0].Hash != first {
		t.Fatalf("pinned revision: %+v, %v", next, err)
	}
	if err := os.Remove(filepath.Join(repo.Root(), name)); err != nil {
		t.Fatal(err)
	}
	next, err = repo.ContinueBlame(ctx, working, 2)
	if err != nil || next.Start != 1 || next.Unavailable != "missing" {
		t.Fatalf("removed: %+v, %v", next, err)
	}
}

func TestBlameShallowBoundary(t *testing.T) {
	repo := newTestRepo(t)
	putGitFile(t, repo, "file", "original\n")
	repoGit(t, repo, "add", "--all")
	commitEmptyBranchTest(t, repo, "original")
	boundary := commitEmptyBranchTest(t, repo, "boundary")
	destination := filepath.Join(t.TempDir(), "shallow")
	repoGit(t, repo, "clone", "--no-local", "--depth=1", "--", repo.Root(), destination)
	shallow, err := repo.git.Open(destination)
	if err != nil {
		t.Fatal(err)
	}
	p, err := shallow.Blame(t.Context(), "file", "HEAD", 0, 0)
	if err != nil || len(p.Lines) != 1 || p.Lines[0].Hash != boundary || !p.Commits[boundary].Boundary {
		t.Fatalf("shallow blame: %+v err=%v", p, err)
	}
}
