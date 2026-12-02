package gitx

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPullAndFetchTwoClones(t *testing.T) {
	l, r := clonePair(t)
	ctx := t.Context()
	tracked := commitGitFile(t, l, "local", "base\n")
	repoGit(t, l, "push", "origin", "main")
	repoGit(t, r, "pull", "--ff-only")
	incoming := commitGitFile(t, r, "remote", "incoming\n")
	repoGit(t, r, "push", "origin", "main")
	putGitFile(t, l, "local", "staged\n")
	repoGit(t, l, "add", "local")
	putGitFile(t, l, "local", "unstaged\n")
	putGitFile(t, l, "untracked", "leave here")
	if _, err := l.PullFrom(ctx, "origin", "main", "rebase", false); !errors.Is(err, ErrLocalChanges) {
		t.Fatalf("dirty preflight: %v", err)
	}
	if got := strings.TrimSpace(string(repoGit(t, l, "rev-parse", "origin/main"))); got != tracked {
		t.Fatal("dirty pull fetched before reporting")
	}
	result, err := l.PullFrom(ctx, "origin", "main", "rebase", true)
	if err != nil || result.Head != incoming || result.Open || result.StashID != "" {
		t.Fatalf("pull %+v: %v", result, err)
	}
	if got := string(repoGit(t, l, "show", ":local")); got != "staged\n" {
		t.Fatalf("staged content %q", got)
	}
	if got, err := os.ReadFile(filepath.Join(l.root, "local")); err != nil || string(got) != "unstaged\n" {
		t.Fatalf("working content %q,%v", got, err)
	}
	repoGit(t, l, "restore", "--source=HEAD", "--staged", "--worktree", "--", "local")
	repoGit(t, r, "push", "origin", "HEAD:refs/heads/prune-me")
	if _, err = l.FetchRemotes(ctx, "", true); err != nil {
		t.Fatal(err)
	}
	repoGit(t, r, "push", "origin", ":refs/heads/prune-me")
	if _, err = l.FetchRemotes(ctx, "origin", true); err != nil {
		t.Fatal(err)
	}
	if ok, err := l.branchExists(ctx, "refs/remotes/origin/prune-me"); err != nil || ok {
		t.Fatalf("pruned ref %v: %v", ok, err)
	}
	incoming = commitEmptyBranchTest(t, r, "more")
	repoGit(t, r, "push", "origin", "main")
	result, err = l.UpdateProject(ctx, "merge", false)
	if err != nil || result.Head != incoming {
		t.Fatalf("update %+v: %v", result, err)
	}
	if got, err := os.ReadFile(filepath.Join(l.root, "untracked")); err != nil || string(got) != "leave here" {
		t.Fatalf("untracked content %q, %v", got, err)
	}
	// A local-branch upstream works without contacting any remote.
	repoGit(t, l, "branch", "local-upstream")
	repoGit(t, l, "branch", "--set-upstream-to=local-upstream", "main")
	if _, err = l.UpdateProject(ctx, "rebase", false); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateRewriteAndProtectedReset(t *testing.T) {
	l, r := clonePair(t)
	ctx := t.Context()
	base := remoteHead(t, l)
	old := commitEmptyBranchTest(t, r, "old upstream")
	repoGit(t, r, "push", "origin", "main")
	repoGit(t, l, "pull", "--ff-only")
	local := commitEmptyBranchTest(t, l, "local changes")
	repoGit(t, r, "reset", "--hard", base)
	if err := os.Mkdir(filepath.Join(r.root, "incoming"), 0755); err != nil {
		t.Fatal(err)
	}
	newTip := commitGitFile(t, r, "incoming/child", "remote\n")
	repoGit(t, r, "push", "--force-with-lease", "origin", "main")
	for i := 0; i < 2; i++ {
		_, err := l.UpdateProject(ctx, "merge", false)
		var rewrite *UpstreamRewritten
		if !errors.As(err, &rewrite) || rewrite.OldSHA != old || rewrite.NewSHA != newTip || rewrite.LocalAhead != 2 || remoteHead(t, l) != local {
			t.Fatalf("rewrite %d %+v: %v", i, rewrite, err)
		}
	}
	putGitFile(t, l, "incoming", "ignored and in the way")
	info := filepath.Join(l.commonDir, "info", "exclude")
	file, err := os.OpenFile(info, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.WriteString("\n/incoming\n"); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	if backup, err := l.ResetToRemote(ctx, newTip, true); backup != "" || !errors.Is(err, ErrLocalChanges) {
		t.Fatalf("overwrite ignored file: %s %v", backup, err)
	}
	if got := repoGit(t, l, "branch", "--list", "backup/*"); len(got) != 0 {
		t.Fatalf("premature backup %q", got)
	}
	if err = os.Remove(filepath.Join(l.root, "incoming")); err != nil {
		t.Fatal(err)
	}
	if _, err = l.ResetToRemote(ctx, old, true); err == nil {
		t.Fatal("accepted stale reset target")
	}
	backup, err := l.ResetToRemote(ctx, newTip, true)
	if err != nil || !strings.HasPrefix(backup, "backup/main-") || remoteHead(t, l) != newTip {
		t.Fatalf("reset %q: %v", backup, err)
	}
	if got := strings.TrimSpace(string(repoGit(t, l, "rev-parse", backup))); got != local {
		t.Fatalf("backup %s", got)
	}
	if got, err := os.ReadFile(filepath.Join(l.root, "incoming", "child")); err != nil || string(got) != "remote\n" {
		t.Fatalf("reset contents %q: %v", got, err)
	}
}
