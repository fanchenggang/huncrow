package gitx

import (
	"errors"
	"strings"
	"testing"
)

func TestAmendMessageGuardsAndPreservesTree(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	putGitFile(t, r, "a", "old")
	repoGit(t, r, "add", "a")
	repoGit(t, r, "commit", "-m", "old subject", "-m", "old body")
	p, err := r.PreviewAmend(ctx)
	if err != nil || p.Message != "old subject\n\nold body" || p.Staged || p.Pushed {
		t.Fatalf("%+v %v", p, err)
	}
	tree := string(repoGit(t, r, "rev-parse", "HEAD^{tree}"))
	putGitFile(t, r, "a", "new")
	repoGit(t, r, "add", "a")
	if err := r.AmendMessage(ctx, p.Head, "changed", true); !errors.Is(err, ErrStagedChanges) {
		t.Fatal(err)
	}
	repoGit(t, r, "reset", "-q", "HEAD", "--", "a")
	repoGit(t, r, "update-ref", "refs/remotes/origin/main", p.Head)
	repoGit(t, r, "config", "remote.origin.url", ".")
	repoGit(t, r, "config", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")
	repoGit(t, r, "branch", "--set-upstream-to", "origin/main", "main")
	if err := r.AmendMessage(ctx, p.Head, "changed", false); !errors.Is(err, ErrPushed) {
		t.Fatal(err)
	}
	if err := r.AmendMessage(ctx, p.Head, "changed", true); err != nil {
		t.Fatal(err)
	}
	if err := r.AmendMessage(ctx, p.Head, "stale", true); err == nil {
		t.Fatal("stale preview accepted")
	}
	if string(repoGit(t, r, "rev-parse", "HEAD^{tree}")) != tree || strings.TrimSpace(string(repoGit(t, r, "diff", "--name-only"))) != "a" {
		t.Fatal("amend changed content")
	}
}
