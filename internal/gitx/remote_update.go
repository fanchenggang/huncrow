package gitx

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

type UpstreamRewritten struct {
	Ref, OldSHA, NewSHA string
	LocalAhead          int
}

func (e *UpstreamRewritten) Error() string {
	return fmt.Sprintf("gitx: upstream %s changed from %s to %s", e.Ref, e.OldSHA, e.NewSHA)
}

var ErrNoUpstream = errors.New("gitx: branch has no configured upstream")

// FetchRemotes fetches all remotes when remote is empty. The count is -1
// when the installed Git predates fetch --porcelain.
func (r *Repo) FetchRemotes(ctx context.Context, remote string, prune bool) (int, error) {
	updated := 0
	err := r.write(ctx, func() error {
		args := []string{"fetch", "--no-recurse-submodules"}
		if prune {
			args = append(args, "--prune")
		}
		if remote == "" {
			args = append(args, "--all")
		} else {
			if err := r.requireRemote(ctx, remote); err != nil {
				return err
			}
			args = append(args, "--", remote)
		}
		modern := slices.Insert(slices.Clone(args), 1, "--porcelain")
		out, err := r.runNetwork(ctx, modern...)
		if hasExitCode(err, 129) && strings.Contains(err.Error(), "porcelain") {
			updated = -1
			_, err = r.runNetwork(ctx, args...)
			return remoteFailure(err)
		}
		if err != nil {
			return remoteFailure(err)
		}
		for line := range strings.Lines(string(out)) {
			if len(line) > 1 && line[1] == ' ' && line[0] != '=' {
				updated++
			}
		}
		return nil
	})
	return updated, err
}

func (r *Repo) checkPullReady(ctx context.Context, mode string, stash bool) error {
	if mode != "merge" && mode != "rebase" {
		return errors.New("gitx: unsupported pull mode")
	}
	if err := r.checkNoGitOperation(ctx); err != nil {
		return err
	}
	if !stash {
		return r.checkTrackedClean(ctx)
	}
	return nil
}
func (r *Repo) checkTrackedClean(ctx context.Context) error {
	status, err := r.run(ctx, "status", "--porcelain=v1", "--untracked-files=no", "-z")
	if err != nil {
		return err
	}
	if len(status) > 0 {
		return ErrLocalChanges
	}
	return nil
}
func (r *Repo) integrateRemoteTip(ctx context.Context, kind, mode, tip string, stash bool) (IntegrationResult, error) {
	args := []string{mode}
	if mode == "merge" {
		args = append(args, "--no-edit")
	}
	return r.runIntegration(ctx, kind, stash, false, commandOptions{}, append(args, tip)...)
}
func (r *Repo) PullFrom(ctx context.Context, remote, branch, mode string, stash bool) (IntegrationResult, error) {
	var result IntegrationResult
	err := r.write(ctx, func() error {
		var err error
		result, err = r.pullFrom(ctx, remote, branch, mode, stash)
		return err
	})
	return result, err
}

func (r *Repo) pullFrom(ctx context.Context, remote, branch, mode string, stash bool) (IntegrationResult, error) {
	var result IntegrationResult
	if err := r.checkPullReady(ctx, mode, stash); err != nil {
		return result, err
	}
	if err := r.requireRemote(ctx, remote); err != nil {
		return result, err
	}
	if !r.ValidRefName(ctx, branch) {
		return result, errors.New("gitx: invalid pull branch")
	}
	tip, err := r.fetchRemoteBranch(ctx, remote, branch)
	if err != nil {
		return result, err
	}
	return r.integrateRemoteTip(ctx, "pull", mode, tip, stash)
}
func (r *Repo) requireUpstream(ctx context.Context) (branchTracking, error) {
	tracking, err := r.currentTracking(ctx)
	if err != nil {
		return tracking, err
	}
	if tracking.Branch == "" || tracking.Remote == "" || tracking.Ref == "" || !strings.HasPrefix(tracking.RemoteRef, localBranchPrefix) {
		return tracking, ErrNoUpstream
	}
	return tracking, nil
}
func (r *Repo) UpdateProject(ctx context.Context, mode string, stash bool) (IntegrationResult, error) {
	var result IntegrationResult
	err := r.write(ctx, func() error {
		if err := r.checkPullReady(ctx, mode, stash); err != nil {
			return err
		}
		tracking, err := r.requireUpstream(ctx)
		if err != nil {
			return err
		}
		if tracking.Remote != "." {
			if err = r.requireRemote(ctx, tracking.Remote); err != nil {
				return err
			}
			previous, err := r.run(ctx, "rev-parse", "--quiet", "--verify", tracking.Ref)
			if err != nil && !hasExitCode(err, 1) {
				return err
			}
			if _, err = r.runNetwork(ctx, "fetch", "--quiet", "--no-tags", "--no-recurse-submodules", "--", tracking.Remote, "+"+tracking.RemoteRef+":"+tracking.Ref); err != nil {
				return remoteFailure(err)
			}
			target, err := r.resolveRevision(ctx, tracking.Ref, "^{commit}")
			if err != nil {
				return err
			}
			if err = r.checkUpstreamRewrite(ctx, tracking.Ref, strings.TrimSpace(string(previous)), target); err != nil {
				return err
			}
			result, err = r.integrateRemoteTip(ctx, "update", mode, target, stash)
			return err
		}
		tip, err := r.resolveRevision(ctx, tracking.Ref, "^{commit}")
		if err != nil {
			return err
		}
		result, err = r.integrateRemoteTip(ctx, "update", mode, tip, stash)
		return err
	})
	return result, err
}
func (r *Repo) checkUpstreamRewrite(ctx context.Context, ref, old, target string) error {
	candidates := []string{old}
	fork, err := r.run(ctx, "merge-base", "--fork-point", ref, "HEAD")
	if err != nil && !hasExitCode(err, 1) {
		return err
	}
	if s := strings.TrimSpace(string(fork)); s != "" && s != old {
		candidates = append(candidates, s)
	}
	for _, previous := range candidates {
		if previous == "" || previous == target {
			continue
		}
		ok, err := r.isCommitAncestor(ctx, previous, target)
		if err != nil {
			return err
		}
		if !ok {
			raw, err := r.run(ctx, "rev-list", "--count", "HEAD", "--not", target, "--")
			if err != nil {
				return err
			}
			count, err := strconv.Atoi(strings.TrimSpace(string(raw)))
			if err != nil {
				return err
			}
			return &UpstreamRewritten{Ref: ref, OldSHA: previous, NewSHA: target, LocalAhead: count}
		}
	}
	return nil
}

func (r *Repo) resetObstructions(ctx context.Context, head, target string) ([]string, error) {
	added, err := r.run(ctx, "diff", "--name-only", "--no-renames", "--diff-filter=A", "-z", head, target, "--")
	if err != nil || len(added) == 0 {
		return nil, err
	}
	other, err := r.run(ctx, "ls-files", "--others", "-z", "--")
	if err != nil || len(other) == 0 {
		return nil, err
	}
	flag, err := r.run(ctx, "config", "--bool", "--get", "core.ignorecase")
	if err != nil && !hasExitCode(err, 1) {
		return nil, err
	}
	key := func(s string) string {
		s = strings.TrimSuffix(s, "/")
		if strings.TrimSpace(string(flag)) == "true" {
			return strings.ToLower(s)
		}
		return s
	}
	wanted := make(map[string]bool)
	parentDirs := make(map[string]bool)
	for path := range strings.SplitSeq(strings.TrimSuffix(string(added), "\x00"), "\x00") {
		path = key(path)
		wanted[path] = true
		for i := strings.LastIndexByte(path, '/'); i >= 0; i = strings.LastIndexByte(path, '/') {
			path = path[:i]
			parentDirs[path] = true
		}
	}
	var blockers []string
	for path := range strings.SplitSeq(strings.TrimSuffix(string(other), "\x00"), "\x00") {
		part := key(path)
		found := parentDirs[part]
		for !found {
			if wanted[part] {
				found = true
				break
			}
			i := strings.LastIndexByte(part, '/')
			if i < 0 {
				break
			}
			part = part[:i]
		}
		if found {
			blockers = append(blockers, path)
		}
	}
	return blockers, nil
}

// ResetToRemote checks the selected upstream SHA again before resetting.
// With backup enabled the returned branch retains the previous HEAD even if reset fails.
func (r *Repo) ResetToRemote(ctx context.Context, expectedSHA string, backup bool) (string, error) {
	var backupBranch string
	err := r.write(ctx, func() error {
		if err := r.checkNoGitOperation(ctx); err != nil {
			return err
		}
		tracking, err := r.requireUpstream(ctx)
		if err != nil {
			return err
		}
		if err = r.checkTrackedClean(ctx); err != nil {
			return err
		}
		head, err := r.head(ctx)
		if err != nil {
			return err
		}
		target, err := r.resolveRevision(ctx, tracking.Ref, "^{commit}")
		if err != nil {
			return err
		}
		if expectedSHA != "" && expectedSHA != target {
			return errors.New("gitx: upstream moved since preview")
		}
		blockers, err := r.resetObstructions(ctx, head, target)
		if err != nil {
			return err
		}
		if len(blockers) > 0 {
			return &LocalChangesError{Files: blockers}
		}
		if backup {
			base := "backup/" + tracking.Branch + "-" + time.Now().Format("20060102-150405")
			for i := 1; i <= 100; i++ {
				name := base
				if i > 1 {
					name += "-" + strconv.Itoa(i)
				}
				exists, err := r.branchExists(ctx, localBranchPrefix+name)
				if err != nil {
					return err
				}
				if exists {
					continue
				}
				if _, err = r.run(ctx, "branch", "--no-track", "--", name, head); err != nil {
					return err
				}
				backupBranch = name
				break
			}
			if backupBranch == "" {
				return errors.New("gitx: no available backup branch name")
			}
		}
		_, err = r.run(ctx, "reset", "--hard", "--no-recurse-submodules", target, "--")
		return err
	})
	return backupBranch, err
}
