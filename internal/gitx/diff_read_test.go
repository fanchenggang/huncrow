package gitx

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestBoundedDiffSelectors(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	first := commitGitFile(t, r, "old.txt", "one\ntwo\nthree\nfour\n")
	repoGit(t, r, "mv", "old.txt", "new.txt")
	putGitFile(t, r, "new.txt", "one\nchanged\nthree\nfour\n")
	repoGit(t, r, "add", "new.txt")
	staged, err := r.ReadDiff(ctx, DiffQuery{Scope: "staged", Path: "new.txt"})
	if err != nil || staged.OldPath != "old.txt" || staged.NewPath != "new.txt" || len(staged.Hunks) != 1 || len(staged.Hunks[0].Lines) != 5 {
		t.Fatalf("staged rename %+v %v", staged, err)
	}
	putGitFile(t, r, "new.txt", "  one\nchanged\nthree\nfour\n")
	unstaged, err := r.ReadDiff(ctx, DiffQuery{Scope: "unstaged", Path: "new.txt", IgnoreWhitespace: true})
	if err != nil || len(unstaged.Hunks) != 0 {
		t.Fatalf("whitespace %+v %v", unstaged, err)
	}
	repoGit(t, r, "commit", "-m", "rename")
	second := remoteHead(t, r)
	id, err := InspectWorkspace(r.root)
	if err != nil {
		t.Fatal(err)
	}
	trusted, err := r.git.OpenTrusted(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []DiffQuery{{Scope: "commit", Path: "new.txt", To: second}, {Scope: "range", From: first, To: second, OrigPath: "old.txt", Path: "new.txt", MergeBase: true}} {
		got, err := trusted.ReadDiff(ctx, q)
		if err != nil || got.OldOID != staged.OldOID || got.NewOID != staged.NewOID || len(got.Hunks) != 1 || got.Hunks[0].Lines[2].Kind != '+' || got.Hunks[0].Lines[2].NewLine != 2 {
			t.Fatalf("%s %+v %v", q.Scope, got, err)
		}
	}
	putGitFile(t, r, "new file", "文字\n")
	fresh, err := r.ReadDiff(ctx, DiffQuery{Scope: "working", Path: "new file"})
	if err != nil || fresh.OldSize != 0 || fresh.NewSize != 7 || len(fresh.Hunks) != 1 {
		t.Fatalf("untracked %+v, %v", fresh, err)
	}
	repoGit(t, r, "config", "diff.bad.textconv", "this-must-never-run")
	putGitFile(t, r, ".gitattributes", "*.txt diff=bad\n")
	got, err := r.ReadDiff(ctx, DiffQuery{Scope: "working", Path: "new.txt"})
	if err != nil || got.Binary || len(got.Hunks) == 0 {
		t.Fatalf("textconv disabled %+v %v", got, err)
	}
	for _, path := range []string{"../outside", ".git/config", "./new.txt", "new//file"} {
		if _, err := r.ReadDiff(ctx, DiffQuery{Scope: "working", Path: path}); err == nil {
			t.Fatalf("accepted %s", path)
		}
	}
	if _, err := r.ShowLimited(ctx, "HEAD", "absent", 100); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestBoundedDiffLimitsAndBinary(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	r.git.Commands = NewCommandLog(200)
	// Size checks use cat-file -s before requesting any blob bytes.
	prefix := strings.Repeat("a", 4095) + "\n"
	bytesText := strings.Repeat(prefix, 100)
	rev := commitGitFile(t, r, "bytes.txt", bytesText)
	got, err := r.ReadDiff(ctx, DiffQuery{Scope: "commit", Path: "bytes.txt", To: rev})
	if err != nil || got.TruncatedReason != "bytes" || len(got.Hunks) != 1 || len(got.Hunks[0].Lines) != 64 || got.NewSize != int64(len(bytesText)) {
		t.Fatalf("byte cutoff: %s size=%d hunks=%d %v", got.TruncatedReason, got.NewSize, len(got.Hunks), err)
	}
	if _, err = r.ShowLimited(ctx, rev, "bytes.txt", DiffFileMaxBytes); !errors.Is(err, ErrDiffTooLarge) {
		t.Fatal(err)
	}
	for _, record := range r.git.Commands.Snapshot() {
		if slices.Contains(record.Args, "cat-file") && slices.Contains(record.Args, "blob") {
			t.Fatal("materialized oversized blob")
		}
	}
	data := strings.Repeat("a\n", DiffFileMaxLines+2)
	lines, err := r.DiffBuffers(ctx, "", data, false, false)
	if err != nil || lines.TruncatedReason != "lines" || len(lines.Hunks) != 1 || len(lines.Hunks[0].Lines) != DiffFileMaxLines {
		t.Fatalf("line cutoff: %s, %v", lines.TruncatedReason, err)
	}
	full, err := r.DiffBuffers(ctx, strings.Repeat("same\n", 6000)+"original\n", strings.Repeat("same\n", 6000)+"changed\n", false, true)
	if err != nil || full.TruncatedReason != "lines" {
		t.Fatalf("full context: %s %v", full.TruncatedReason, err)
	}
	small, err := r.DiffBuffers(ctx, strings.Repeat("same\n", 6000)+"original\n", strings.Repeat("same\n", 6000)+"changed\n", false, false)
	if err != nil || small.TruncatedReason != "" || len(small.Hunks) != 1 || small.Hunks[0].OldStart != 5998 {
		t.Fatalf("sparse patch %+v %v", small, err)
	}
	rev = commitGitFile(t, r, "image.bin", "abcd\x00def")
	binary, err := r.ReadDiff(ctx, DiffQuery{Scope: "commit", Path: "image.bin", To: rev})
	if err != nil || !binary.Binary || binary.NewSize != 8 || !validObjectID(binary.NewOID) || len(binary.Hunks) != 0 {
		t.Fatalf("binary %+v %v", binary, err)
	}
	rev = commitGitFile(t, r, "many.txt", strings.Repeat(prefix, 1026))
	oversize, err := r.ReadDiff(ctx, DiffQuery{Scope: "commit", Path: "many.txt", To: rev})
	if err != nil || oversize.TruncatedReason != "bytes" || len(oversize.Hunks) != 0 {
		t.Fatalf("response overflow %+v %v", oversize, err)
	}
	stop, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = r.ReadDiff(stop, DiffQuery{Scope: "commit", Path: "many.txt", To: rev}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err = r.DiffBuffers(stop, "", "new", false, false); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if got, err := r.ShowLimited(ctx, rev, "image.bin", 8); err != nil || string(got) != "abcd\x00def" {
		t.Fatalf("exact limit %q %v", got, err)
	}
}

func TestUnbornWorkingAndDeletionDiff(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	putGitFile(t, r, "new", "first\n")
	before, err := r.ReadDiff(ctx, DiffQuery{Scope: "working", Path: "new"})
	if err != nil || len(before.Hunks) != 1 {
		t.Fatalf("unborn %+v %v", before, err)
	}
	repoGit(t, r, "add", "new")
	before, err = r.ReadDiff(ctx, DiffQuery{Scope: "staged", Path: "new"})
	if err != nil || len(before.Hunks) != 1 {
		t.Fatalf("staged unborn %+v %v", before, err)
	}
	repoGit(t, r, "commit", "-m", "initial")
	if err = os.Remove(filepath.Join(r.root, "new")); err != nil {
		t.Fatal(err)
	}
	gone, err := r.ReadDiff(ctx, DiffQuery{Scope: "working", Path: "new"})
	if err != nil || gone.NewPath != "" || gone.OldSize != 6 || len(gone.Hunks) != 1 || gone.Hunks[0].Lines[0].Kind != '-' {
		t.Fatalf("deletion %+v %v", gone, err)
	}
}

func TestDiffGitlinksAndUntrackedRange(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	base := commitEmptyBranchTest(t, r, "initial")
	putGitFile(t, r, "untracked.txt", "local only\n")
	got, err := r.ReadDiff(ctx, DiffQuery{Scope: "range", Path: "untracked.txt", From: base})
	if err != nil || len(got.Hunks) != 0 || got.NewPath != "" {
		t.Fatalf("range included untracked file: %+v %v", got, err)
	}
	childDir := filepath.Join(r.root, "child")
	if err = r.git.Init(childDir); err != nil {
		t.Fatal(err)
	}
	child, err := r.git.Open(childDir)
	if err != nil {
		t.Fatal(err)
	}
	repoGit(t, child, "config", "user.name", "Child Author")
	repoGit(t, child, "config", "user.email", "child@example.test")
	first := commitEmptyBranchTest(t, child, "child first")
	repoGit(t, r, "update-index", "--add", "--cacheinfo", "160000,"+first+",child")
	staged, err := r.ReadDiff(ctx, DiffQuery{Scope: "staged", Path: "child"})
	if err != nil || !staged.Gitlink || staged.NewOID != first || len(staged.Hunks) != 1 || staged.Hunks[0].Lines[0].Text != "Subproject commit "+first {
		t.Fatalf("staged gitlink %+v %v", staged, err)
	}
	repoGit(t, r, "commit", "-m", "track module")
	second := commitEmptyBranchTest(t, child, "child second")
	working, err := r.ReadDiff(ctx, DiffQuery{Scope: "working", Path: "child"})
	if err != nil || !working.Gitlink || len(working.Hunks) != 1 || working.OldOID != first || working.Hunks[0].Lines[1].Text != "Subproject commit "+second {
		t.Fatalf("working gitlink %+v %v", working, err)
	}
	historical, err := r.ReadDiff(ctx, DiffQuery{Scope: "commit", Path: "child", To: "HEAD"})
	if err != nil || !historical.Gitlink || historical.NewOID != first || len(historical.Hunks) != 1 {
		t.Fatalf("historical gitlink %+v %v", historical, err)
	}
}
