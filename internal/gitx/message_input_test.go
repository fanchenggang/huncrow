package gitx

import (
	"strings"
	"testing"
)

func TestFileCommitAcceptsLongMessageAndRejectsInvalidInputBeforeStaging(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	putGitFile(t, r, "new", "1")
	for _, m := range []string{" ", "a\x00b", strings.Repeat("a", 65537)} {
		if err := r.CommitFiles(ctx, []string{"new"}, m, CommitOptions{}); err == nil {
			t.Fatal("accepted malformed message")
		}
		if got := string(repoGit(t, r, "status", "--porcelain")); got != "?? new\n" {
			t.Fatal(got)
		}
	}
	long := "Subject\n\n" + strings.Repeat("a", 60000)
	if err := r.CommitFiles(ctx, []string{"new"}, long+"   \n", CommitOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSuffix(string(repoGit(t, r, "show", "-s", "--format=format:%B", "HEAD")), "\n"); got != long {
		t.Fatalf("commit body length %d (want %d)", len(got), len(long))
	}
}
