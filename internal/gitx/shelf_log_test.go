package gitx

import (
	"strings"
	"testing"
)

func TestLogAllOmitsPrivateShelfRefs(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	putGitFile(t, r, "file", "base")
	repoGit(t, r, "add", "-A")
	repoGit(t, r, "commit", "-m", "main")
	expected := map[string]bool{"main": true, "branch": true, "tag": true, "remote": true, "detached": true}
	for _, pair := range [][2]string{{"branch", "refs/heads/side"}, {"tag", "refs/tags/release"}, {"remote", "refs/remotes/origin/side"}, {"detached", ""}, {"private", "refs/worktree/huncrow/draft"}} {
		id := strings.TrimSpace(string(repoGit(t, r, "commit-tree", "HEAD^{tree}", "-m", pair[0])))
		if pair[1] == "" {
			repoGit(t, r, "switch", "--detach", id)
		} else {
			repoGit(t, r, "update-ref", pair[1], id)
		}
	}
	repoGit(t, r, "tag", "-a", "annotated", "-m", "release", "release")
	repoGit(t, r, "tag", "blob", "HEAD:file")
	repoGit(t, r, "tag", "tree", "HEAD^{tree}")
	putGitFile(t, r, "file", "shelved")
	if _, err := r.ShelfCreate(ctx, "hidden", []string{"file"}); err != nil {
		t.Fatal(err)
	}
	page, err := r.Log(ctx, LogOptions{Scope: LogAll})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range page.Commits {
		if !expected[c.Subject] {
			t.Errorf("unexpected %s", c.Subject)
		}
		delete(expected, c.Subject)
	}
	if len(expected) > 0 {
		t.Errorf("missing %v", expected)
	}
}
