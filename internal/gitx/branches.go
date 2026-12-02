package gitx

import (
	"context"
	"fmt"
	"io/fs"
	"strconv"
	"strings"
	"time"
)

const (
	localBranchPrefix  = "refs/heads/"
	remoteBranchPrefix = "refs/remotes/"
)

// Branch describes a local or remote-tracking branch. It is safe to copy and
// share between goroutines.
type Branch struct {
	Name, Upstream  string
	Current, Remote bool
	Ahead, Behind   int
	Commit          string
	Gone            bool
	Subject         string
	When            time.Time
}

// Branches lists branches with the most recently committed branches first.
func (r *Repo) Branches(ctx context.Context) ([]Branch, error) {
	const format = "--format=%(refname)%00%(upstream)%00%(HEAD)%00%(upstream:track,nobracket)%00%(objectname)%00%(subject)%00%(committerdate:iso8601-strict)"
	out, err := r.run(ctx, "for-each-ref", "--sort=-committerdate", format, "--", "refs/heads", "refs/remotes")
	if err != nil || len(out) == 0 {
		return nil, err
	}
	var branches []Branch
	for line := range strings.SplitSeq(strings.TrimSuffix(string(out), "\n"), "\n") {
		branch, err := parseBranchRecord(line)
		if err != nil {
			return nil, err
		}
		if !branch.Remote || !strings.HasSuffix(branch.Name, "/HEAD") {
			branches = append(branches, branch)
		}
	}
	return branches, nil
}

func parseBranchRecord(line string) (Branch, error) {
	fields := strings.Split(line, "\x00")
	if len(fields) != 7 || (fields[2] != "*" && fields[2] != " ") || !validObjectID(fields[4]) {
		return Branch{}, fmt.Errorf("gitx: invalid branch record %q", line)
	}
	name, remote := strings.CutPrefix(fields[0], remoteBranchPrefix)
	if !remote {
		var local bool
		name, local = strings.CutPrefix(fields[0], localBranchPrefix)
		if !local {
			return Branch{}, fmt.Errorf("gitx: invalid branch ref %q", fields[0])
		}
	}
	if name == "" {
		return Branch{}, fmt.Errorf("gitx: empty branch name in %q", line)
	}
	ahead, behind, err := parseTrackingCounts(fields[3])
	if err != nil {
		return Branch{}, err
	}
	when, err := time.Parse(time.RFC3339, fields[6])
	if err != nil {
		return Branch{}, fmt.Errorf("gitx: parse branch commit date: %w", err)
	}
	upstream, local := strings.CutPrefix(fields[1], localBranchPrefix)
	if !local {
		upstream = strings.TrimPrefix(upstream, remoteBranchPrefix)
	}
	return Branch{
		Name: name, Upstream: upstream, Current: fields[2] == "*", Remote: remote,
		Ahead: ahead, Behind: behind, Commit: fields[4],
		Gone: fields[3] == "gone", Subject: fields[5], When: when,
	}, nil
}

func parseTrackingCounts(value string) (ahead, behind int, err error) {
	if value == "" || value == "gone" {
		return 0, 0, nil
	}
	for part := range strings.SplitSeq(value, ", ") {
		kind, count, _ := strings.Cut(part, " ")
		n, err := strconv.Atoi(count)
		if err != nil || n <= 0 {
			return 0, 0, fmt.Errorf("gitx: invalid upstream status %q", value)
		}
		switch {
		case kind == "ahead" && ahead == 0 && behind == 0:
			ahead = n
		case kind == "behind" && behind == 0:
			behind = n
		default:
			return 0, 0, fmt.Errorf("gitx: invalid upstream status %q", value)
		}
	}
	return ahead, behind, nil
}

// Checkout switches to an exact local branch, or creates a local tracking
// branch from an exact remote-tracking ref.
func (r *Repo) Checkout(ctx context.Context, name string) error {
	if err := validateRefArgument(name); err != nil {
		return err
	}
	return r.write(ctx, func() error {
		localName := strings.TrimPrefix(name, localBranchPrefix)
		exists, err := r.branchExists(ctx, localBranchPrefix+localName)
		if err != nil {
			return err
		}
		if exists {
			return r.switchLocal(ctx, localName)
		}

		remoteRef := remoteBranchPrefix + strings.TrimPrefix(name, remoteBranchPrefix)
		exists, err = r.branchExists(ctx, remoteRef)
		if err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("gitx: branch %q: %w", name, fs.ErrNotExist)
		}
		_, err = r.run(ctx, "switch", "--track", "--", remoteRef)
		return localChangesError(err)
	})
}

func (r *Repo) branchExists(ctx context.Context, ref string) (bool, error) {
	_, err := r.run(ctx, "show-ref", "--verify", "--quiet", "--", ref)
	if hasExitCode(err, 1) {
		return false, nil
	}
	return err == nil, err
}

// CreateBranch creates a branch from the given start point, or HEAD when it
// is empty, and optionally checks out the new branch.
func (r *Repo) CreateBranch(ctx context.Context, name, from string, checkout bool) error {
	if err := validateBranchArgument(name); err != nil {
		return err
	}
	args := []string{"branch", "--", name}
	if checkout {
		args = []string{"switch", "-c", name, "--"}
	}
	if from != "" {
		if err := validateRefArgument(from); err != nil {
			return err
		}
		args = append(args, from)
	}
	return r.write(ctx, func() error {
		exists, err := r.branchExists(ctx, localBranchPrefix+name)
		if err != nil {
			return err
		}
		if exists {
			return fmt.Errorf("%w: %s", ErrBranchExists, name)
		}
		if checkout {
			if err := r.checkNoGitOperation(ctx); err != nil {
				return err
			}
		}
		_, err = r.run(ctx, args...)
		if checkout {
			return localChangesError(err)
		}
		return err
	})
}
