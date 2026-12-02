package gitx

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// WorkbenchStatus is a caller-owned display snapshot. StashCount is -1 when unavailable.
type WorkbenchStatus struct {
	Status
	Operation     OperationState
	StashCount    int
	PendingWrites int
	Truncated     bool
}

// WorkbenchStatus reads a bounded display list together with operation, progress and stash facts.
// Use Status for callers requiring all changed paths such as changelist reconciliation.
func (r *Repo) WorkbenchStatus(ctx context.Context, limit int) (s WorkbenchStatus, err error) {
	s.StashCount = -1
	s.Status, err = r.Status(ctx)
	if err != nil {
		return s, err
	}
	s.Operation, err = r.OperationState(ctx)
	if err != nil {
		return s, err
	}
	if limit <= 0 {
		limit = 500
	}
	if len(s.Files) > limit {
		s.Files = s.Files[:limit]
		s.Truncated = true
	}
	raw, err := r.run(ctx, "stash", "list", "--format=%H")
	if err == nil {
		s.StashCount = bytes.Count(raw, []byte{'\n'})
	}
	s.PendingWrites = r.PendingWrites()
	return s, ctx.Err()
}

func (r *Repo) rebaseStop(conflicts bool) (string, error) {
	if conflicts {
		return "conflict", nil
	}
	done, err := os.ReadFile(filepath.Join(r.gitDir, "rebase-merge", "done"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var action string
	for line := range strings.SplitSeq(string(done), "\n") {
		f := strings.Fields(line)
		if len(f) > 0 && !strings.HasPrefix(f[0], "#") {
			action = f[0]
		}
	}
	switch action {
	case "exec", "x":
		return "exec-failed", nil
	case "edit", "e":
		amend, err := r.hasMarker(filepath.Join("rebase-merge", "amend"))
		if err != nil {
			return "", err
		}
		if amend {
			return "edit", nil
		}
	}
	return "", nil
}

// ConflictCommand returns a copyable command for POSIX sh or PowerShell.
// The shell runs the user's configured merge tool only after a successful status.
func (r *Repo) ConflictCommand(powerShell bool) string {
	git := terminalCommand([]string{r.git.Path, "-C", r.root}, powerShell)
	if powerShell {
		return git + " status; if ($LASTEXITCODE -eq 0) { " + git + " mergetool }"
	}
	return git + " status && " + git + " mergetool"
}

func terminalCommand(argv []string, powerShell bool) string {
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	if powerShell {
		quote = func(s string) string {
			// PowerShell treats curly quotation marks as delimiters too.
			return "'" + strings.NewReplacer("'", "''", "‘", "'‘", "’", "'’", "‚", "'‚", "‛", "'‛").Replace(s) + "'"
		}
	}
	words := make([]string, 0, len(argv)+1)
	if powerShell {
		words = append(words, "&")
	}
	for _, a := range argv {
		words = append(words, quote(a))
	}
	return strings.Join(words, " ")
}
