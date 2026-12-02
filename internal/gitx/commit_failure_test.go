package gitx

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommitFailureClassifiesHookAndRedactsOutput(t *testing.T) {
	r := newTestRepo(t)
	putGitFile(t, r, "a", "1")
	dir := filepath.Join(r.root, "custom hooks")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	repoGit(t, r, "config", "core.hooksPath", dir)
	script := "#!/bin/sh\necho 'fatal: lint https://u:credential@example.com/r?key=credential Authorization: Bearer credential' >&2\necho '" + strings.Repeat("x", 4200) + "'\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "commit-msg"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	err := r.CommitFiles(t.Context(), []string{"a"}, "message", CommitOptions{})
	var hook *CommitHookError
	if !errors.As(err, &hook) || hook.ExitCode != 1 || len(hook.Summary) > 4096 || strings.Contains(err.Error(), "credential") || !strings.Contains(hook.Summary, "lint") {
		t.Fatalf("%v", err)
	}
	repoGit(t, r, "config", "user.name", "")
	repoGit(t, r, "add", "a")
	err = r.Commit(t.Context(), "message", CommitOptions{})
	if err == nil || errors.As(err, &hook) {
		t.Fatalf("identity misclassified: %v", err)
	}
}
