package gitx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Licoy/huncrow/internal/recovery"
)

// SetTrasher sets the platform trash outside Windows recovery.
func (r *Repo) SetTrasher(trasher Trasher) {
	r.settingsMu.Lock()
	defer r.settingsMu.Unlock()
	r.trasher = trasher
}

// SetQuarantine sets the safe adapter for removing untracked files.
func (r *Repo) SetQuarantine(quarantine recovery.QuarantineFunc) {
	r.settingsMu.Lock()
	defer r.settingsMu.Unlock()
	r.quarantine = quarantine
}

// SetBackupDir sets the private persistent directory for tracked-file backups.
func (r *Repo) SetBackupDir(dir string) {
	r.settingsMu.Lock()
	defer r.settingsMu.Unlock()
	r.backupDir = dir
}

// Discard restores tracked working-tree files from HEAD and trashes untracked
// files. The tracked changes already attempted can be recovered even on error.
func (r *Repo) Discard(ctx context.Context, paths ...string) (Undo, error) {
	if len(paths) == 0 {
		return Undo{}, nil
	}
	var undo Undo
	err := r.write(ctx, func() error { return r.discard(ctx, paths, nil, &undo, nil) })
	return undo, err
}

// discard runs under the repository write lock. expectedTracked is present for an
// index-based rollback already classified by porcelain; refuse changed path types.
func (r *Repo) discard(ctx context.Context, paths []string, expectedTracked map[string]bool, undo *Undo, receipt *RollbackResult) (err error) {
	r.settingsMu.RLock()
	trasher, backupDir, quarantine := r.trasher, r.backupDir, r.quarantine
	r.settingsMu.RUnlock()
	if quarantine == nil && recovery.Enabled {
		quarantine = recovery.Quarantine
	}
	root, err := os.OpenRoot(r.root)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	targets, err := r.discardTargets(ctx, root, paths, trasher != nil || quarantine != nil, expectedTracked)
	if err != nil {
		return err
	}
	state := &discardUndo{repo: r}
	backups, err := state.backupTargets(ctx, root, targets, backupDir)
	if err == nil {
		err = r.applyDiscard(ctx, root, targets, backups, trasher, quarantine, state, receipt)
	}
	if len(state.backups) == 0 {
		err = errors.Join(err, state.cleanup())
		if len(state.trashed) == 0 && len(state.quarantined) == 0 {
			return err
		}
	}
	*undo = Undo{state: state}
	return state.recoveryError(err)
}

func (r *Repo) applyDiscard(ctx context.Context, root *os.Root, targets []discardTarget, backups map[string]discardBackup, trasher Trasher, quarantine recovery.QuarantineFunc, undo *discardUndo, receipt *RollbackResult) error {
	for _, target := range targets {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := r.verifyDiscardFile(root, target.name, target.info); err != nil {
			return err
		}
		if target.tracked {
			if err := r.discardTracked(ctx, root, target, backups[target.name], undo); err != nil {
				return err
			}
			if receipt != nil {
				receipt.Restored = append(receipt.Restored, target.name)
			}
			continue
		}
		if err := undo.trashUntracked(root, target, trasher, quarantine); err != nil {
			return err
		}
		if receipt != nil {
			receipt.Deleted = append(receipt.Deleted, target.name)
		}
	}
	return nil
}

func (u *discardUndo) trashUntracked(root *os.Root, target discardTarget, trasher Trasher, quarantine recovery.QuarantineFunc) error {
	name := filepath.FromSlash(target.name)
	if quarantine != nil {
		item, err := quarantine(root, name, target.info)
		if item.ID != "" {
			u.quarantined = append(u.quarantined, item)
		}
		if err != nil {
			return fmt.Errorf("gitx: trash %q: %w", target.name, err)
		}
		return nil
	}
	if err := trasher.Trash(filepath.Join(root.Name(), name)); err != nil {
		return fmt.Errorf("gitx: trash %q: %w", target.name, err)
	}
	u.trashed = append(u.trashed, target.name)
	return nil
}

func (r *Repo) discardTracked(ctx context.Context, root *os.Root, target discardTarget, backup discardBackup, undo *discardUndo) error {
	next := append(undo.backups, backup)
	if err := undo.saveManifest(next); err != nil {
		return err
	}
	undo.backups = next
	if err := r.verifyDiscardFile(root, target.name, target.info); err != nil {
		return err
	}
	args := []string{"--literal-pathspecs", "restore", "--worktree"}
	if !target.fromIndex {
		args = append(args, "--source=HEAD")
	}
	if _, err := r.run(ctx, append(args, "--", target.name)...); err != nil {
		return err
	}
	info, err := r.discardFile(root, target.name)
	if err != nil {
		return err
	}
	after, err := fingerprintDiscardFile(root, target.name, info, io.Discard)
	if err != nil {
		return err
	}
	last := &undo.backups[len(undo.backups)-1]
	last.After = &after
	if err := undo.saveManifest(undo.backups); err != nil {
		last.After = nil
		return err
	}
	return nil
}

// Empty reports whether there are any tracked or Windows recovery backups left.
func (u Undo) Empty() bool {
	if u.state == nil {
		return true
	}
	u.state.mu.Lock()
	defer u.state.mu.Unlock()
	return len(u.state.backups) == 0 && len(u.state.quarantined) == 0
}

// Restore writes back tracked backups and Windows recovery items. It reports
// files moved to the platform trash and retries remaining entries on another call.
func (u Undo) Restore() error {
	return u.RestoreContext(context.Background())
}

// RestoreContext waits for the repository writer and then restores the backup.
func (u Undo) RestoreContext(ctx context.Context) error {
	if u.state == nil {
		return nil
	}
	state := u.state
	return state.repo.write(ctx, func() error {
		if state.repo.trust != nil {
			if err := state.repo.trust.Validate(); err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return state.restore()
	})
}

func (u *discardUndo) restore() error {
	u.mu.Lock()
	defer u.mu.Unlock()

	err := u.restoreTracked()
	for i := 0; i < len(u.quarantined); {
		restoreErr := recovery.Restore(u.repo.root, u.quarantined[i].ID)
		if restoreErr != nil {
			err = errors.Join(err, restoreErr)
			i++
			continue
		}
		u.quarantined = append(u.quarantined[:i], u.quarantined[i+1:]...)
	}
	if len(u.trashed) > 0 {
		err = errors.Join(err, fmt.Errorf("gitx: recover these files from the platform trash: %s", strings.Join(u.trashed, ", ")))
	}
	return u.recoveryError(err)
}
