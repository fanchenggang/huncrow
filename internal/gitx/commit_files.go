package gitx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// CommitFiles commits the working-tree contents of the selected repository-relative
// paths, including both sides of staged renames. Other index entries are preserved.
func (r *Repo) CommitFiles(ctx context.Context, paths []string, msg string, options CommitOptions) error {
	return r.write(ctx, func() error { return r.commitFiles(ctx, paths, msg, options) })
}

// commitFiles requires the writer; history operations may combine it with rebase.
func (r *Repo) commitFiles(ctx context.Context, paths []string, msg string, options CommitOptions) error {
	if len(paths) == 0 || options.All {
		return errors.New("gitx: a file commit requires an explicit selection")
	}
	status, err := r.commitFileStatus(ctx)
	if err != nil {
		return err
	}
	if err := r.checkFileCommitOperation(status); err != nil {
		return err
	}
	selected, untracked, err := commitSelection(status.Files, paths)
	if err != nil {
		return err
	}
	if len(untracked) > 0 {
		if err := r.runCommitPaths(ctx, untracked, "add", "--intent-to-add"); err != nil {
			return err
		}
	}
	args := []string{"commit", "--only", "-m", msg}
	if options.Amend {
		args = append(args, "--amend")
	}
	if options.Signoff {
		args = append(args, "--signoff")
	}
	if options.AllowEmpty {
		args = append(args, "--allow-empty")
	}
	err = r.runCommitPaths(ctx, selected, args...)
	if err == nil || len(untracked) == 0 {
		return err
	}
	restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	return errors.Join(err, r.removeCommitIntents(restoreCtx, untracked))
}

func (r *Repo) commitFileStatus(ctx context.Context) (Status, error) {
	out, err := r.runWith(ctx, commandOptions{env: []string{"GIT_OPTIONAL_LOCKS=0"}},
		"status", "--porcelain=v2", "--renames", "-z", "--untracked-files=all")
	if err != nil {
		return Status{}, err
	}
	return parseStatus(out)
}

func (r *Repo) checkFileCommitOperation(status Status) error {
	for _, marker := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-apply", "rebase-merge"} {
		active, err := r.hasMarker(marker)
		if err != nil {
			return err
		}
		if !active {
			continue
		}
		if marker == "rebase-merge" {
			for _, f := range status.Files {
				if f.Conflict {
					return errors.New("gitx: resolve rebase conflicts before a file commit")
				}
			}
			done, err := os.ReadFile(filepath.Join(r.gitDir, marker, "done"))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			lines := strings.Split(strings.TrimSpace(string(done)), "\n")
			action := strings.Fields(lines[len(lines)-1])
			if len(action) > 0 && (action[0] == "edit" || action[0] == "e") {
				return nil
			}
		}
		return errors.New("gitx: a Git operation is in progress")
	}
	return nil
}

func commitSelection(files []FileStatus, paths []string) ([]string, []string, error) {
	requested := make(map[string]bool, len(paths))
	for _, path := range paths {
		requested[path] = true
	}
	var selected, untracked []string
	found := make(map[string]bool, len(paths))
	for _, file := range files {
		renamed := file.Index == 'R' || file.Worktree == 'R'
		if !requested[file.Path] && !(renamed && requested[file.OrigPath]) {
			continue
		}
		if renamed && !found[file.OrigPath] {
			selected = append(selected, file.OrigPath)
			found[file.OrigPath] = true
		}
		if !found[file.Path] {
			selected = append(selected, file.Path)
			found[file.Path] = true
		}
		if file.Index == '?' {
			untracked = append(untracked, file.Path)
		}
	}
	for _, path := range paths {
		if !found[path] {
			return nil, nil, fmt.Errorf("gitx: selected path is no longer changed: %q", path)
		}
	}
	return selected, untracked, nil
}

func (r *Repo) runCommitPaths(ctx context.Context, paths []string, args ...string) error {
	cmd := append([]string{"--literal-pathspecs"}, args...)
	out, err := r.runWith(ctx, commandOptions{stdin: strings.NewReader(strings.Join(paths, "\x00") + "\x00")},
		append(cmd, "--pathspec-from-file=-", "--pathspec-file-nul")...)
	if err != nil && args[0] == "commit" {
		return r.commitFailure(ctx, out, err)
	}
	return err
}

// Remove only entries still marked intent-to-add; a hook may have staged them.
func (r *Repo) removeCommitIntents(ctx context.Context, paths []string) error {
	out, err := r.run(ctx, "diff", "--name-only", "--diff-filter=A", "--no-renames", "--no-ext-diff", "-z")
	if err != nil {
		return err
	}
	intent := make(map[string]bool)
	for _, path := range strings.Split(string(out), "\x00") {
		intent[path] = true
	}
	var remove []string
	for _, path := range paths {
		if intent[path] {
			remove = append(remove, path)
		}
	}
	if len(remove) == 0 {
		return nil
	}
	input := strings.NewReader(strings.Join(remove, "\x00") + "\x00")
	_, err = r.runWith(ctx, commandOptions{stdin: input}, "update-index", "--force-remove", "-z", "--stdin")
	return err
}
