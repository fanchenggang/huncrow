package gitx

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWorkbenchStatusAndTerminalRecoveryCommand(t *testing.T) {
	g := newTestGit(t)
	dir := filepath.Join(t.TempDir(), "repo' $host & ’")
	if err := g.Init(dir); err != nil {
		t.Fatal(err)
	}
	r, err := g.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	repoGit(t, r, "config", "user.name", "Test")
	repoGit(t, r, "config", "user.email", "test@example.test")
	repoGit(t, r, "commit", "--allow-empty", "-m", "root")
	putGitFile(t, r, "stashed", "a")
	repoGit(t, r, "stash", "push", "-u")
	putGitFile(t, r, "a", "a")
	putGitFile(t, r, "b", "b")
	s, err := r.WorkbenchStatus(t.Context(), 1)
	if err != nil || s.StashCount != 1 || !s.Truncated || len(s.Files) != 1 || s.Operation.Kind != "" {
		t.Fatal(s, err)
	}
	shell := "sh"
	params := []string{"-c"}
	ps := runtime.GOOS == "windows"
	if ps {
		shell = "powershell"
		params = []string{"-NoProfile", "-NonInteractive", "-Command"}
	}
	cmd := exec.CommandContext(t.Context(), shell, append(params, r.ConflictCommand(ps))...)
	cmd.Env = g.Env
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "No files need merging") {
		t.Fatalf("recovery command %v: %s", err, out)
	}
}
