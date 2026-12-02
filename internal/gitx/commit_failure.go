package gitx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// CommitHookError summarizes a rejected commit when an installed blocking hook is present.
type CommitHookError struct {
	ExitCode int
	Summary  string
}

func (e *CommitHookError) Error() string {
	return fmt.Sprintf("gitx: commit hook failed (exit %d): %s", e.ExitCode, e.Summary)
}

func (r *Repo) commitFailure(ctx context.Context, stdout []byte, err error) error {
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || ctx.Err() != nil || errors.Is(err, ErrLocked) || errors.Is(err, ErrAuthRequired) || errors.Is(err, ErrWorkspaceChanged) {
		return err
	}
	output := strings.TrimSpace(string(exit.Stderr) + "\n" + string(stdout))
	lower := strings.ToLower(output)
	for _, native := range []string{"author identity unknown", "unable to auto-detect email address", "empty ident name", "failed to sign", "failed to write commit object", "nothing to commit", "nothing added to commit", "no changes added to commit", "pathspec '", "aborting commit due to empty commit message", "cannot do a partial commit", "unmerged files", "unmerged paths"} {
		if strings.Contains(lower, native) {
			return err
		}
	}
	for _, name := range []string{"pre-commit", "prepare-commit-msg", "commit-msg"} {
		path, readErr := r.run(ctx, "rev-parse", "--git-path", "hooks/"+name)
		if readErr != nil {
			return err
		}
		p := strings.TrimSuffix(string(path), "\n")
		if !filepath.IsAbs(p) {
			p = filepath.Join(r.root, p)
		}
		st, statErr := os.Stat(p)
		if statErr == nil && st.Mode().IsRegular() && (runtime.GOOS == "windows" || st.Mode().Perm()&0111 != 0) {
			return &CommitHookError{ExitCode: exit.ExitCode(), Summary: limitedText(redactGitText(output), 4096)}
		}
	}
	return err
}
