package gitx

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func commitGitFile(t *testing.T, r *Repo, name, content string) string {
	t.Helper()
	putGitFile(t, r, name, content)
	repoGit(t, r, "add", "--", name)
	repoGit(t, r, "commit", "-m", name)
	return readLastCommit(t, r).Hash
}
func TestIntegrateAndReset(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	root := commitGitFile(t, r, "initial", "base")
	repoGit(t, r, "switch", "-c", "other")
	id := commitGitFile(t, r, "another", "added")
	repoGit(t, r, "switch", "main")
	commitGitFile(t, r, "more", "more")
	res, err := r.Integrate(ctx, IntegrationRequest{Operation: "merge", Revision: "other", NoFF: true})
	if err != nil || res.Open {
		t.Fatalf("merge %+v %v", res, err)
	}
	if _, err := r.Integrate(ctx, IntegrationRequest{Operation: "revert", Revision: res.Head}); err == nil {
		t.Fatal("accepted merge commit")
	}
	p, err := r.PreviewReset(ctx, root)
	if err != nil || len(p.Lost) != 3 {
		t.Fatalf("reset preview %+v %v", p, err)
	}
	if err := r.ResetTo(ctx, p, "hard", false); err == nil {
		t.Fatal("unconfirmed reset")
	}
	if err := r.ResetTo(ctx, p, "hard", true); err != nil {
		t.Fatal(err)
	}
	if err := r.ResetTo(ctx, p, "soft", false); err == nil {
		t.Fatal("stale preview accepted")
	}
	if _, err := r.Integrate(ctx, IntegrationRequest{Operation: "cherry-pick", Revision: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Integrate(ctx, IntegrationRequest{Operation: "revert", Revision: "HEAD"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(r.root, "another")); !os.IsNotExist(err) {
		t.Fatal("revert failed", err)
	}
	if _, err := r.Integrate(ctx, IntegrationRequest{Operation: "rebase", Revision: "other"}); err != nil {
		t.Fatal(err)
	}
}
func TestPendingIntegrationStashAfterMergeAbort(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	commitGitFile(t, r, "conflict", "base")
	repoGit(t, r, "switch", "-c", "other")
	commitGitFile(t, r, "conflict", "other")
	repoGit(t, r, "switch", "main")
	commitGitFile(t, r, "conflict", "main")
	putGitFile(t, r, "new staged", "index")
	repoGit(t, r, "add", "new staged")
	putGitFile(t, r, "new staged", "working")
	if _, err := r.Integrate(ctx, IntegrationRequest{Operation: "merge", Revision: "other"}); !errors.Is(err, ErrLocalChanges) {
		t.Fatal(err)
	}
	out, err := r.Integrate(ctx, IntegrationRequest{Operation: "merge", Revision: "other", Stash: true})
	if err == nil || !out.Open || out.StashID == "" {
		t.Fatalf("conflict %+v %v", out, err)
	}
	repoGit(t, r, "merge", "--abort")
	second, err := r.git.Open(r.root)
	if err != nil {
		t.Fatal(err)
	}
	repoGit(t, r, "switch", "other")
	if err := second.RestorePendingIntegrationStash(ctx); err == nil {
		t.Fatal("restored over wrong branch")
	}
	repoGit(t, r, "switch", "main")
	if err := second.RestorePendingIntegrationStash(ctx); err != nil {
		t.Fatal(err)
	}
	if got := string(repoGit(t, r, "show", ":new staged")); got != "index" {
		t.Fatalf("stage %q", got)
	}
	got, err := os.ReadFile(filepath.Join(r.root, "new staged"))
	if err != nil || string(got) != "working" {
		t.Fatal(string(got), err)
	}
	if pending, err := r.pendingStash(ctx); err != nil || pending.Hash != "" {
		t.Fatal(pending, err)
	}
}
