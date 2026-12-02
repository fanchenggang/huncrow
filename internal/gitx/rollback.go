package gitx

import (
	"context"
	"fmt"
)

// RollbackResult describes completed restorations and removals plus files kept or skipped.
// Undo recovers the edits through the same mechanisms as Discard, including after partial failure.
type RollbackResult struct {
	Undo                                   Undo
	Restored, Deleted, KeptStaged, Skipped []string
}

// Rollback restores unstaged changes from the index and retains all staged content.
// Only explicitly confirmed untracked paths may be moved to trash or quarantine.
func (r *Repo) Rollback(ctx context.Context, paths, confirmedUntracked []string) (result RollbackResult, err error) {
	err = r.write(ctx, func() error {
		status, err := r.commitFileStatus(ctx)
		if err != nil {
			return err
		}
		files := make(map[string]FileStatus)
		staged := make(map[string]bool)
		for _, f := range status.Files {
			if f.Index != '?' && f.Index != '.' {
				staged[f.Path] = true
			}
			if f.Index == '?' || files[f.Path].Index != '?' {
				files[f.Path] = f
			}
		}
		confirmed := make(map[string]bool)
		for _, p := range confirmedUntracked {
			confirmed[p] = true
		}
		expected := make(map[string]bool)
		seen := make(map[string]bool)
		var targets []string
		for _, p := range paths {
			if seen[p] {
				continue
			}
			seen[p] = true
			f, ok := files[p]
			if !ok {
				continue
			}
			if f.Conflict {
				return fmt.Errorf("gitx: cannot roll back unresolved path %q", p)
			}
			if staged[p] {
				result.KeptStaged = append(result.KeptStaged, p)
			}
			if f.Index == '?' {
				if !confirmed[p] {
					result.Skipped = append(result.Skipped, p)
					continue
				}
			} else if f.Worktree == '.' {
				continue
			}
			expected[p] = f.Index != '?'
			targets = append(targets, p)
		}
		if len(targets) == 0 {
			return nil
		}
		return r.discard(ctx, targets, expected, &result.Undo, &result)
	})
	return result, err
}
