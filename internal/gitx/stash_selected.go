package gitx

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
)

// StashApplyResult describes which parts of a selected stash were restored.
// It is safe to pass between goroutines by value.
type StashApplyResult struct{ IndexRestored, Dropped bool }

func (r *Repo) stashIndexByID(ctx context.Context, hash string) (int, error) {
	if !validObjectID(hash) {
		return 0, errors.New("gitx: invalid stash id")
	}
	out, err := r.run(ctx, "stash", "list", "--no-show-signature", "--format=%H")
	if err != nil {
		return 0, err
	}
	for i, line := range strings.Split(string(out), "\n") {
		if line == hash {
			return i, nil
		}
	}
	return 0, fmt.Errorf("gitx: stash %s: %w", hash, fs.ErrNotExist)
}

// ApplyStashID restores the selected stash by object ID, even if its displayed row
// has moved. If Git cannot reapply the index cleanly it retries content-only.
// After a successful application Dropped reports whether a requested pop removed it.
func (r *Repo) ApplyStashID(ctx context.Context, hash string, pop bool) (StashApplyResult, error) {
	var result StashApplyResult
	err := r.write(ctx, func() error {
		if err := r.checkNoGitOperation(ctx); err != nil {
			return err
		}
		index, err := r.stashIndexByID(ctx, hash)
		if err != nil {
			return err
		}
		out, err := r.run(ctx, "ls-files", "--unmerged", "-z")
		if err != nil {
			return err
		}
		if len(out) > 0 {
			return ErrStashConflict
		}
		err = r.stashRestore(ctx, index, hash, false, true)
		if err != nil {
			if !strings.Contains(strings.ToLower(stashStderr(err)), "conflicts in index") {
				return err
			}
			out, readErr := r.run(ctx, "ls-files", "--unmerged", "-z")
			if readErr != nil || len(out) > 0 {
				return errors.Join(err, readErr)
			}
			index, err = r.stashIndexByID(ctx, hash)
			if err != nil {
				return err
			}
			if err := r.stashRestore(ctx, index, hash, false, false); err != nil {
				return err
			}
		} else {
			result.IndexRestored = true
		}
		if pop {
			index, err = r.stashIndexByID(ctx, hash)
			result.Dropped = err == nil && r.stashDrop(ctx, index, hash) == nil
		}
		return nil
	})
	return result, err
}

// DropStashID drops the selected entry and refuses a stale object ID.
func (r *Repo) DropStashID(ctx context.Context, hash string) error {
	return r.write(ctx, func() error {
		index, err := r.stashIndexByID(ctx, hash)
		if err != nil {
			return err
		}
		return r.stashDrop(ctx, index, hash)
	})
}
