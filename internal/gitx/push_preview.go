package gitx

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

type PushPreview struct {
	Remotes                                        []string
	Branch, Upstream, DefaultRemote                string
	UpstreamRemote, UpstreamBranch, Revision, Head string
	Detached, Truncated                            bool
	Commits                                        []LogCommit
}
type PushRequest struct {
	Remote, Branch, Revision, ExpectedRemoteSHA string
	SetUpstream, ForceWithLease, Tags           bool
	TrackingLease                               *PushLease
}

// PushLease pins the local tracking state of the exact destination selected
// in the preview. An empty SHA permits creating an absent remote branch.
type PushLease struct {
	Remote, Branch, SHA string
}

// PreviewPushLease resolves the destination's local tracking ref without a fetch.
func (r *Repo) PreviewPushLease(ctx context.Context, remote, branch string) (PushLease, error) {
	if err := r.requireRemote(ctx, remote); err != nil {
		return PushLease{}, err
	}
	if !r.ValidRefName(ctx, branch) {
		return PushLease{}, errors.New("gitx: invalid push branch")
	}
	lease := PushLease{Remote: remote, Branch: branch}
	// Ask Git to map the remote's configured fetch refspec to its local ref.
	// The per-command branch name contains "..", so no local branch can own it.
	const probe = "huncrow..push-preview"
	out, err := r.run(ctx, "-c", "branch."+probe+".remote="+remote,
		"-c", "branch."+probe+".merge="+localBranchPrefix+branch,
		"rev-parse", "--verify", "--quiet", probe+"@{upstream}")
	if hasExitCode(err, 1) {
		return lease, nil
	}
	if err != nil {
		return PushLease{}, err
	}
	lease.SHA = strings.TrimSpace(string(out))
	if !validObjectID(lease.SHA) {
		return PushLease{}, errors.New("gitx: invalid tracking object")
	}
	return lease, nil
}

func (o PushRequest) leaseOption(ref string) (string, error) {
	if !o.ForceWithLease {
		if o.ExpectedRemoteSHA != "" || o.TrackingLease != nil {
			return "", errors.New("gitx: expected commit requires force-with-lease")
		}
		return "", nil
	}
	expected := o.ExpectedRemoteSHA
	if lease := o.TrackingLease; lease != nil {
		if expected != "" || lease.Branch != o.Branch || lease.Remote != o.Remote {
			return "", errors.New("gitx: push destination does not match lease")
		}
		expected = lease.SHA
	} else if expected == "" {
		return "--force-with-lease", nil
	}
	if expected != "" && !validObjectID(expected) {
		return "", errors.New("gitx: invalid expected remote commit")
	}
	return "--force-with-lease=" + ref + ":" + expected, nil
}

// PushRejected carries the observed remote tip to pin a user-approved retry.
type PushRejected struct {
	Reason, Remote, Branch, Ref, Summary, RemoteSHA string
	RemoteCommits                                   []LogCommit
	Results                                         []PushRefResult
	RemoteMessage                                   string // Up to five short, redacted lines reported by the server.
}

type PushRefResult struct{ Flag, From, To, Summary string }

func (e *PushRejected) Error() string {
	return fmt.Sprintf("gitx: push to %s %s rejected (%s): %s", e.Remote, e.Ref, e.Reason, e.Summary)
}

const pushPreviewLimit = 100

type branchTracking struct{ Branch, Ref, Short, Remote, RemoteRef string }

func (r *Repo) currentTracking(ctx context.Context) (branchTracking, error) {
	var tracking branchTracking
	ref, err := r.currentBranchRef(ctx)
	if err != nil || ref == "" {
		return tracking, err
	}
	tracking.Branch = strings.TrimPrefix(ref, localBranchPrefix)
	out, err := r.run(ctx, "for-each-ref", "--format=%(refname)%00%(upstream)%00%(upstream:short)%00%(upstream:remotename)%00%(upstream:remoteref)", "--", ref)
	if err != nil {
		return tracking, err
	}
	for line := range strings.Lines(string(out)) {
		fields := strings.Split(strings.TrimSuffix(line, "\n"), "\x00")
		if len(fields) == 5 && fields[0] == ref {
			tracking.Ref, tracking.Short, tracking.Remote, tracking.RemoteRef = fields[1], fields[2], fields[3], fields[4]
			break
		}
	}
	return tracking, nil
}

func (r *Repo) outgoingLog(ctx context.Context, limit int, revisions ...string) ([]LogCommit, error) {
	args := []string{"log", "--decorate=full", "-z", logFormat, "--max-count=" + strconv.Itoa(limit)}
	args = append(args, revisions...)
	out, err := r.run(ctx, append(args, "--")...)
	if err != nil {
		return nil, err
	}
	return parseLogOutput(out, "")
}

func (r *Repo) PushPreview(ctx context.Context, revision string) (PushPreview, error) {
	var preview PushPreview
	source, err := r.selectedPushSource(ctx, revision)
	if err != nil {
		return preview, err
	}
	tracking, err := r.fillRemoteForm(ctx, &preview)
	if err != nil {
		return preview, err
	}
	preview.Revision = revision
	head, err := r.run(ctx, "rev-parse", "--verify", "--quiet", "HEAD")
	if hasExitCode(err, 1) {
		return preview, nil
	} else if err != nil {
		return preview, err
	}
	preview.Head = strings.TrimSpace(string(head))
	revisions := []string{source, "--not"}
	exists := false
	if tracking.Ref != "" {
		exists, err = r.branchExists(ctx, tracking.Ref)
		if err != nil {
			return preview, err
		}
	}
	if exists {
		revisions = append(revisions, tracking.Ref)
	} else if preview.DefaultRemote != "" {
		revisions = append(revisions, "--remotes="+preview.DefaultRemote)
	}
	preview.Commits, err = r.outgoingLog(ctx, pushPreviewLimit+1, revisions...)
	if len(preview.Commits) > pushPreviewLimit {
		preview.Commits = preview.Commits[:pushPreviewLimit]
		preview.Truncated = true
	}
	return preview, err
}

func (r *Repo) fillRemoteForm(ctx context.Context, preview *PushPreview) (branchTracking, error) {
	list, err := r.Remotes(ctx)
	if err != nil {
		return branchTracking{}, err
	}
	for _, remote := range list {
		preview.Remotes = append(preview.Remotes, remote.Name)
	}
	tracking, err := r.currentTracking(ctx)
	if err != nil {
		return branchTracking{}, err
	}
	preview.Branch, preview.Upstream = tracking.Branch, tracking.Short
	if remoteBranch, ok := strings.CutPrefix(tracking.RemoteRef, localBranchPrefix); ok && slices.Contains(preview.Remotes, tracking.Remote) {
		preview.UpstreamRemote, preview.UpstreamBranch = tracking.Remote, remoteBranch
	}
	preview.Detached = preview.Branch == ""
	switch {
	case slices.Contains(preview.Remotes, tracking.Remote):
		preview.DefaultRemote = tracking.Remote
	case slices.Contains(preview.Remotes, "origin"):
		preview.DefaultRemote = "origin"
	case len(preview.Remotes) > 0:
		preview.DefaultRemote = preview.Remotes[0]
	}
	return tracking, nil
}

func classifyPushRejection(summary, stderr string) string {
	switch {
	case strings.Contains(summary, "stale info"):
		return "stale-lease"
	case strings.Contains(summary, "fetch first"):
		return "fetch-first"
	case strings.Contains(summary, "non-fast-forward"):
		return "non-fast-forward"
	case strings.Contains(summary, "protected") || strings.Contains(stderr, "protected branch"):
		return "protected"
	case strings.Contains(summary, "hook declined"):
		return "hook-declined"
	default:
		return "other"
	}
}

func (r *Repo) PushTo(ctx context.Context, o PushRequest) (bool, error) {
	updated := false
	err := r.write(ctx, func() error {
		var err error
		updated, err = r.pushTo(ctx, o)
		return err
	})
	return updated, err
}

func (r *Repo) pushTo(ctx context.Context, o PushRequest) (bool, error) {
	updated := false
	if err := r.requireRemote(ctx, o.Remote); err != nil {
		return updated, err
	}
	if !r.ValidRefName(ctx, o.Branch) {
		return updated, errors.New("gitx: invalid push branch")
	}
	source, err := r.selectedPushSource(ctx, o.Revision)
	if err != nil {
		return updated, err
	}
	if source != "HEAD" && o.ForceWithLease {
		return updated, errors.New("gitx: pushing a selected revision cannot be forced")
	}
	ref := localBranchPrefix + o.Branch
	args := []string{"push", "--porcelain"}
	lease, err := o.leaseOption(ref)
	if err != nil {
		return updated, err
	}
	if lease != "" {
		args = append(args, lease)
	}
	if o.SetUpstream {
		args = append(args, "--set-upstream")
	}
	if o.Tags {
		args = append(args, "--follow-tags")
	}
	out, pushErr := r.runNetwork(ctx, append(args, "--", o.Remote, source+":"+ref)...)
	if errors.Is(pushErr, ErrAuthRequired) {
		return updated, pushErr
	}
	var rejected *PushRejected
	updated, rejected = parsePushResponse(o.Remote, ref, out, pushErr)
	if rejected != nil {
		if rejected.Ref == ref {
			rejected.Branch = o.Branch
			switch rejected.Reason {
			case "stale-lease", "fetch-first", "non-fast-forward":
				rejected.RemoteSHA, _ = r.fetchRemoteBranch(ctx, o.Remote, o.Branch)
				if rejected.RemoteSHA != "" {
					rejected.RemoteCommits, _ = r.outgoingLog(ctx, pushPreviewLimit, rejected.RemoteSHA, "--not", "HEAD")
				}
			}
		}
		if err := ctx.Err(); err != nil {
			return updated, err
		}
		return updated, rejected
	}
	return updated, remoteFailure(pushErr)
}

func parsePushResponse(remote, ref string, out []byte, pushErr error) (updated bool, rejected *PushRejected) {
	var results []PushRefResult
	for line := range strings.Lines(string(out)) {
		fields := strings.SplitN(strings.TrimSuffix(line, "\n"), "\t", 3)
		if len(fields) != 3 || len(fields[0]) != 1 {
			continue
		}
		from, to, ok := strings.Cut(fields[1], ":")
		if !ok {
			continue
		}
		row := PushRefResult{fields[0], from, to, redactGitText(fields[2])}
		results = append(results, row)
		if row.Flag == "!" && (rejected == nil || to == ref) {
			stderr := ""
			if pushErr != nil {
				stderr = pushErr.Error()
			}
			reason := classifyPushRejection(strings.ToLower(fields[2]), strings.ToLower(stderr))
			rejected = &PushRejected{Reason: reason, Remote: remote, Ref: to, Summary: row.Summary}
		}
		if row.Flag != "!" && row.Flag != "=" {
			updated = true
		}
	}
	if rejected != nil {
		rejected.Results = results
		var exit *exec.ExitError
		if errors.As(pushErr, &exit) {
			var lines []string
			for line := range strings.Lines(string(exit.Stderr)) {
				if value, ok := strings.CutPrefix(line, "remote:"); ok {
					value = strings.TrimSpace(value)
					if value == "" {
						continue
					}
					lines = append(lines, limitedText(redactGitText(value), 200))
					if len(lines) == 5 {
						break
					}
				}
			}
			rejected.RemoteMessage = strings.Join(lines, "\n")
		}
	}
	return updated, rejected
}
