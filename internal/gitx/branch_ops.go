package gitx

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// ErrNotMerged indicates a branch cannot be deleted without force.
var ErrNotMerged = errors.New("gitx: the branch is not fully merged")
var ErrBranchExists = errors.New("gitx: branch already exists")
var ErrBranchChanged = errors.New("gitx: branch changed since confirmation")

// RecentBranches returns up to n local branches visited in HEAD's reflog,
// newest first, excluding the current branch and branches that no longer exist.
func (r *Repo) RecentBranches(ctx context.Context, n int) ([]string, error) {
	if n <= 0 {
		return nil, nil
	}
	_, err := r.run(ctx, "reflog", "exists", "HEAD")
	if hasExitCode(err, 1) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out, err := r.run(ctx, "for-each-ref", "--format=%(refname)", "--", "refs/heads")
	if err != nil {
		return nil, err
	}
	current, err := r.currentBranchRef(ctx)
	if err != nil {
		return nil, err
	}
	local := map[string]bool{}
	for ref := range strings.SplitSeq(string(out), "\n") {
		if name, ok := strings.CutPrefix(ref, localBranchPrefix); ok && ref != current {
			local[name] = true
		}
	}
	out, err = r.run(ctx, "log", "-g", "-z", "--format=%gs", "HEAD", "--")
	if err != nil {
		return nil, err
	}
	var recent []string
	for entry := range strings.SplitSeq(string(out), "\x00") {
		movement, ok := strings.CutPrefix(entry, "checkout: moving from ")
		if !ok {
			continue
		}
		from, to, ok := strings.Cut(movement, " to ")
		if !ok {
			continue
		}
		// The source records a visit even when the branch was initially
		// checked out when the repository was created.
		for _, name := range []string{to, from} {
			if local[name] {
				recent = append(recent, name)
				delete(local, name)
			}
			if len(recent) == n {
				return recent, nil
			}
		}
	}
	return recent, nil
}

// RenameBranch renames an existing local branch.
func (r *Repo) RenameBranch(ctx context.Context, old, new string) error {
	if err := validateBranchArgument(old); err != nil {
		return err
	}
	if err := validateBranchArgument(new); err != nil {
		return err
	}
	return r.write(ctx, func() error {
		if old != new {
			exists, err := r.branchExists(ctx, localBranchPrefix+new)
			if err != nil {
				return err
			}
			if exists {
				return fmt.Errorf("%w: %s", ErrBranchExists, new)
			}
		}
		_, err := r.run(ctx, "branch", "-m", "--", old, new)
		return err
	})
}

// DeleteBranch deletes a local branch. A branch that is not merged into
// its upstream or, without an upstream, into HEAD requires force.
func (r *Repo) DeleteBranch(ctx context.Context, name string, force bool) error {
	return r.DeleteBranchAt(ctx, name, force, "")
}

// DeleteBranchAt rechecks the tip shown at confirmation before invoking Git's
// branch deletion, including its checked-out worktree and merge checks.
func (r *Repo) DeleteBranchAt(ctx context.Context, name string, force bool, expected string) error {
	if expected != "" && !validObjectID(expected) {
		return errors.New("gitx: invalid expected branch tip")
	}
	if err := validateBranchArgument(name); err != nil {
		return err
	}
	return r.write(ctx, func() error {
		current, err := r.currentBranchRef(ctx)
		if err != nil {
			return err
		}
		if current == localBranchPrefix+name {
			return fmt.Errorf("gitx: cannot delete the current branch %q", name)
		}
		if expected != "" {
			actual, err := r.resolveRevision(ctx, localBranchPrefix+name, "^{commit}")
			if err != nil {
				return err
			}
			if actual != expected {
				return fmt.Errorf("%w: %s", ErrBranchChanged, name)
			}
		}
		flag := "-d"
		if force {
			flag = "-D"
		}
		_, err = r.run(ctx, "branch", flag, "--", name)
		var exit *exec.ExitError
		if hasExitCode(err, 1) && errors.As(err, &exit) && strings.Contains(string(exit.Stderr), "not fully merged") {
			return fmt.Errorf("%w: %w", ErrNotMerged, err)
		}
		return err
	})
}

// SetUpstream sets a local branch's upstream. An empty upstream unsets it.
func (r *Repo) SetUpstream(ctx context.Context, branch, upstream string) error {
	if err := validateBranchArgument(branch); err != nil {
		return err
	}
	flag := "--unset-upstream"
	if upstream != "" {
		if err := validateRefArgument(upstream); err != nil {
			return err
		}
		flag = "--set-upstream-to=" + upstream
	}
	return r.write(ctx, func() error {
		_, err := r.run(ctx, "branch", flag, "--", branch)
		return err
	})
}

func validateRefArgument(value string) error {
	if value == "" || strings.HasPrefix(value, "-") || strings.IndexByte(value, 0) != -1 {
		return fmt.Errorf("gitx: invalid ref argument %q", value)
	}
	return nil
}

func validateBranchArgument(name string) error {
	if strings.HasPrefix(name, "@{-") {
		return fmt.Errorf("gitx: invalid branch name %q", name)
	}
	return validateRefArgument(name)
}

// resolveRevision verifies a single revision and returns a full object ID.
func (r *Repo) resolveRevision(ctx context.Context, rev, peel string) (string, error) {
	if err := validateRefArgument(rev); err != nil {
		return "", err
	}
	// Git 2.25 does not support --end-of-options for rev-parse.
	out, err := r.run(ctx, "rev-parse", "--verify", rev+peel, "--")
	if err != nil {
		return "", err
	}
	hash := strings.TrimSuffix(string(out), "\n")
	if !validObjectID(hash) {
		return "", fmt.Errorf("gitx: invalid object ID for %q: %q", rev, hash)
	}
	return hash, nil
}
