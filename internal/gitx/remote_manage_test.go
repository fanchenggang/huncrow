package gitx

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// clonePair uses a local bare server and two independently cloned worktrees.
func clonePair(t *testing.T) (*Repo, *Repo) {
	t.Helper()
	g := newTestGit(t)
	base := t.TempDir()
	bare := filepath.Join(base, "server.git")
	command := func(dir string, args ...string) {
		t.Helper()
		if _, err := g.run(t.Context(), dir, commandOptions{}, args...); err != nil {
			t.Fatal(err)
		}
	}
	command("", "init", "--bare", "--", bare)
	command(bare, "symbolic-ref", "HEAD", "refs/heads/main")
	clone := func(name string) *Repo {
		path := filepath.Join(base, name)
		command("", "clone", "--", bare, path)
		repo, err := g.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		repoGit(t, repo, "config", "user.name", "Tester")
		repoGit(t, repo, "config", "user.email", "test@example.test")
		repoGit(t, repo, "config", "commit.gpgSign", "false")
		return repo
	}
	left := clone("left")
	// Older Git defaults to master when cloning an empty server, even when
	// the bare repository advertises main as its unborn HEAD.
	repoGit(t, left, "symbolic-ref", "HEAD", "refs/heads/main")
	commitEmptyBranchTest(t, left, "initial")
	repoGit(t, left, "push", "-u", "origin", "main")
	return left, clone("right")
}

func TestRemoteManagementAndTags(t *testing.T) {
	r, _ := clonePair(t)
	ctx := t.Context()
	for _, edit := range []RemoteEdit{{Action: "add", Name: "mirror", URL: "https://user:secret@example.test/private?token=secret"}, {Action: "rename", Name: "mirror", NewName: "peer"}} {
		if err := r.EditRemote(ctx, edit); err != nil {
			t.Fatal(err)
		}
	}
	list, err := r.Remotes(ctx)
	if err != nil || len(list) != 2 || list[1].Name != "peer" || strings.Contains(list[1].FetchURL, "secret") || strings.Contains(list[1].PushURL, "secret") {
		t.Fatalf("remotes %v: %v", list, err)
	}
	if err = r.EditRemote(ctx, RemoteEdit{Action: "setUrl", Name: "peer", URL: "https://example.test/repo"}); err != nil {
		t.Fatal(err)
	}
	if err = r.EditRemote(ctx, RemoteEdit{Action: "remove", Name: "peer"}); err != nil {
		t.Fatal(err)
	}
	if err = r.EditRemote(ctx, RemoteEdit{Action: "add", Name: "--bad", URL: "any"}); err == nil {
		t.Fatal("accepted flag")
	}
	repoGit(t, r, "tag", "v1")
	if err = r.PushTag(ctx, "origin", "v1", false); err != nil {
		t.Fatal(err)
	}
	commitEmptyBranchTest(t, r, "next")
	repoGit(t, r, "tag", "-f", "v1")
	if err = r.PushTag(ctx, "origin", "v1", false); err == nil {
		t.Fatal("replaced existing tag without force")
	}
	if err = r.PushTag(ctx, "origin", "v1", true); err != nil {
		t.Fatal(err)
	}
	if err = r.DeleteRemoteTag(ctx, "origin", "v1"); err != nil {
		t.Fatal(err)
	}
	if got := repoGit(t, r, "ls-remote", "--refs", "origin", "refs/tags/v1"); len(got) != 0 {
		t.Fatalf("remote tag remains: %s", got)
	}
	repoGit(t, r, "push", "origin", "HEAD:refs/heads/topic")
	if err = r.DeleteRemoteBranch(ctx, "origin", "topic"); err != nil {
		t.Fatal(err)
	}
	if err = r.DeleteRemoteBranch(ctx, "origin", "topic"); !errors.Is(err, ErrRemoteRefMissing) {
		t.Fatal(err)
	}
	if got := repoGit(t, r, "ls-remote", "--refs", "origin", "refs/heads/topic"); len(got) != 0 {
		t.Fatalf("remote branch remains: %s", got)
	}
}

func TestPushFollowTagsPartialSuccess(t *testing.T) {
	left, right := clonePair(t)
	ctx := t.Context()
	server := strings.TrimSpace(string(repoGit(t, left, "remote", "get-url", "origin")))
	hook := filepath.Join(server, "hooks", "update")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ncase \"$1\" in refs/tags/*) exit 1;; esac\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	tip := commitEmptyBranchTest(t, left, "new release")
	repoGit(t, left, "tag", "-a", "v3", "-m", "release")
	updated, err := left.PushTo(ctx, PushRequest{Remote: "origin", Branch: "main", Tags: true})
	var rejected *PushRejected
	if !updated || !errors.As(err, &rejected) || rejected.Ref != "refs/tags/v3" || rejected.Branch != "" || rejected.Reason != "hook-declined" || rejected.RemoteSHA != "" || len(rejected.Results) != 2 {
		t.Fatalf("partial push updated=%t rejection=%+v err=%v", updated, rejected, err)
	}
	if actual := repoGit(t, right, "ls-remote", "--refs", "origin", "refs/heads/main", "refs/tags/v3"); string(actual) != tip+"\trefs/heads/main\n" {
		t.Fatalf("partial push on server: %s", actual)
	}
}

func TestTagWorkflowPreservesLocalOnRejection(t *testing.T) {
	r, _ := clonePair(t)
	ctx := t.Context()
	repoGit(t, r, "tag", "-a", "release", "-m", "release")
	if err := r.PushTag(ctx, "origin", "release", false); err != nil {
		t.Fatal(err)
	}
	server := strings.TrimSpace(string(repoGit(t, r, "remote", "get-url", "origin")))
	hook := filepath.Join(server, "hooks", "update")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho 'tag protected https://user:private@example.test/repo?token=private' >&2\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	result, err := r.DeleteTagWithRemote(ctx, "release", "origin")
	var rejected *PushRejected
	if result.LocalDeleted || result.RemoteDeleted || !errors.As(err, &rejected) || rejected.Ref != "refs/tags/release" || !strings.Contains(rejected.RemoteMessage, "tag protected") || strings.Contains(rejected.RemoteMessage, "private") {
		t.Fatalf("rejected result %+v, %+v, %v", result, rejected, err)
	}
	if ok, err := r.branchExists(ctx, "refs/tags/release"); !ok || err != nil {
		t.Fatalf("lost local tag: %v", err)
	}
	repoGit(t, r, "tag", "pending")
	if err := r.PushTag(ctx, "origin", "pending", false); !errors.As(err, &rejected) || rejected.Ref != "refs/tags/pending" || strings.Contains(rejected.RemoteMessage, "private") {
		t.Fatalf("tag push rejection %+v %v", rejected, err)
	}
	if err = os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	result, err = r.DeleteTagWithRemote(ctx, "release", "origin")
	if err != nil || !result.LocalDeleted || !result.RemoteDeleted {
		t.Fatalf("deletion %+v %v", result, err)
	}
	if actual := repoGit(t, r, "ls-remote", "--refs", "origin", "refs/tags/release"); len(actual) > 0 {
		t.Fatalf("server retained tag: %s", actual)
	}
	if ok, err := r.branchExists(ctx, "refs/tags/release"); ok || err != nil {
		t.Fatalf("local tag retained: %v", err)
	}
}

func TestPushWithPreviewedTrackingLease(t *testing.T) {
	left, right := clonePair(t)
	ctx := t.Context()
	local := commitEmptyBranchTest(t, left, "local")
	peer := commitEmptyBranchTest(t, right, "peer")
	repoGit(t, right, "push", "origin", "HEAD:refs/heads/topic")
	// The differently named destination uses a custom tracking namespace.
	repoGit(t, left, "config", "remote.origin.fetch", "+refs/heads/*:refs/custom/*")
	lease, err := left.PreviewPushLease(ctx, "origin", "topic")
	if err != nil || lease != (PushLease{Remote: "origin", Branch: "topic"}) {
		t.Fatalf("never-fetched lease: %+v %v", lease, err)
	}
	repoGit(t, left, "fetch", "origin")
	request := PushRequest{Remote: "origin", Branch: "topic", ForceWithLease: true, TrackingLease: &lease}
	var rejected *PushRejected
	if changed, err := left.PushTo(ctx, request); changed || !errors.As(err, &rejected) || rejected.RemoteSHA != peer {
		t.Fatalf("overwriting an unknown branch: %t %+v %v", changed, rejected, err)
	}
	lease, err = left.PreviewPushLease(ctx, "origin", "topic")
	if err != nil || lease.SHA != peer {
		t.Fatalf("custom tracking ref: %+v %v", lease, err)
	}
	newer := commitEmptyBranchTest(t, right, "peer again")
	repoGit(t, right, "push", "origin", "HEAD:refs/heads/topic")
	repoGit(t, left, "fetch", "origin")
	if changed, err := left.PushTo(ctx, request); changed || !errors.As(err, &rejected) || rejected.RemoteSHA != newer {
		t.Fatalf("fetch after preview: %t %+v %v", changed, rejected, err)
	}
	request.Branch = "new"
	if changed, err := left.PushTo(ctx, request); err == nil || changed {
		t.Fatal("accepted a snapshot for another destination")
	}
	lease, err = left.PreviewPushLease(ctx, "origin", "new")
	if err != nil || lease.SHA != "" {
		t.Fatalf("new destination: %+v %v", lease, err)
	}
	if changed, err := left.PushTo(ctx, request); !changed || err != nil {
		t.Fatalf("create with absent lease: %t %v", changed, err)
	}
	request.Branch, request.TrackingLease = "topic", nil
	if changed, err := left.PushTo(ctx, request); !changed || err != nil {
		t.Fatalf("implicit lease using current tracking ref: %t %v", changed, err)
	}
	if actual := string(repoGit(t, right, "ls-remote", "--heads", "origin", "topic", "new")); strings.Count(actual, local+"\t") != 2 {
		t.Fatalf("server tips after leased pushes: %s", actual)
	}
}

func TestPushPreviewUntilAndPinnedLease(t *testing.T) {
	left, right := clonePair(t)
	ctx := t.Context()
	second := commitEmptyBranchTest(t, left, "second")
	third := commitEmptyBranchTest(t, left, "third")
	preview, err := left.PushPreview(ctx, second)
	if err != nil || len(preview.Commits) != 1 || preview.Commits[0].Hash != second || preview.Branch != "main" || preview.Upstream != "origin/main" || preview.DefaultRemote != "origin" {
		t.Fatalf("preview %+v: %v", preview, err)
	}
	if changed, err := left.PushTo(ctx, PushRequest{Remote: "origin", Branch: "main", Revision: second}); err != nil || !changed {
		t.Fatalf("push until %t: %v", changed, err)
	}
	repoGit(t, right, "pull", "--ff-only")
	if remoteHead(t, right) != second {
		t.Fatal("pushed beyond requested commit")
	}
	remote := commitEmptyBranchTest(t, right, "concurrent")
	repoGit(t, right, "push", "origin", "main")
	_, err = left.PushTo(ctx, PushRequest{Remote: "origin", Branch: "main"})
	var rejected *PushRejected
	if !errors.As(err, &rejected) || rejected.RemoteSHA != remote || len(rejected.RemoteCommits) != 1 || rejected.RemoteCommits[0].Hash != remote {
		t.Fatalf("rejection %+v: %v", rejected, err)
	}
	if _, err = left.PushPreview(ctx, remote); err == nil {
		t.Fatal("accepted unrelated revision")
	}
	newer := commitEmptyBranchTest(t, right, "concurrent again")
	repoGit(t, right, "push", "origin", "main")
	repoGit(t, left, "fetch", "origin")
	retry := PushRequest{Remote: "origin", Branch: "main", ForceWithLease: true, ExpectedRemoteSHA: remote}
	_, err = left.PushTo(ctx, retry)
	if !errors.As(err, &rejected) || rejected.Reason != "stale-lease" || rejected.RemoteSHA != newer {
		t.Fatalf("stale rejection %+v: %v", rejected, err)
	}
	retry.ExpectedRemoteSHA = newer
	repoGit(t, left, "tag", "-a", "v2", "-m", "release")
	retry.Tags = true
	if changed, err := left.PushTo(ctx, retry); err != nil || !changed {
		t.Fatalf("explicit retry %t: %v", changed, err)
	}
	if tip := repoGit(t, right, "ls-remote", "origin", "refs/heads/main"); !strings.HasPrefix(string(tip), third+"\t") {
		t.Fatalf("unexpected tip %s", tip)
	}
	if tip := repoGit(t, right, "ls-remote", "origin", "refs/tags/v2"); len(tip) == 0 {
		t.Fatalf("follow-tags omitted release")
	}
}
