package gitx

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// PushForm holds a single open dialog's values. A confirmed lease belongs to its
// exact destination. Treat ConfirmedLease as immutable when sharing a snapshot.
type PushForm struct {
	Remote, Branch                    string
	SetUpstream, ForceWithLease, Tags bool
	ConfirmedLease                    *PushLease
}

type pushMemory struct{ Remote, Branch, LocalBranch string }

func (r *Repo) pushMemoryFile(stateDir string) string {
	root := filepath.Clean(r.root)
	if runtime.GOOS == "windows" {
		root = strings.ToLower(root)
	}
	return gitFormFile(stateDir, fmt.Sprintf("push-%x", sha256.Sum256([]byte(root))))
}

// OpenPushForm loads the current target and last successful destination. An
// inaccessible preferences directory does not prevent opening a Git operation.
func (r *Repo) OpenPushForm(ctx context.Context, stateDir, revision string) (PushPreview, PushForm, error) {
	preview, err := r.PushPreview(ctx, revision)
	if err != nil {
		return preview, PushForm{}, err
	}
	form := PushForm{Remote: preview.DefaultRemote}
	var memory pushMemory
	remembered := stateDir != "" && readGitFormState(r.pushMemoryFile(stateDir), &memory) == nil && slices.Contains(preview.Remotes, memory.Remote)
	if remembered {
		form.Remote = memory.Remote
	}
	if preview.Detached {
		return preview, form, nil
	}
	if preview.UpstreamRemote != "" {
		form.Remote, form.Branch = preview.UpstreamRemote, preview.UpstreamBranch
		return preview, form, nil
	}
	form.Branch, form.SetUpstream = preview.Branch, true
	if remembered && memory.LocalBranch == preview.Branch && strings.TrimSpace(memory.Branch) != "" {
		form.Branch = memory.Branch
	}
	return preview, form, nil
}

// BlockReason is a stable user-interface reason code, or empty when submittable.
func (f PushForm) BlockReason(p PushPreview) string {
	branch := strings.TrimSpace(f.Branch)
	switch {
	case !slices.Contains(p.Remotes, f.Remote) || f.Remote == "":
		return "no-remote"
	case branch == "" && p.Detached:
		return "detached-branch"
	case branch == "":
		return "no-branch"
	case p.Revision != "" && p.Revision != "HEAD" && len(p.Commits) == 0:
		return "nothing-to-push"
	case p.Revision != "" && p.Revision != "HEAD" && f.ForceWithLease:
		return "force-revision"
	case f.ForceWithLease && (f.ConfirmedLease == nil || f.ConfirmedLease.Remote != f.Remote || f.ConfirmedLease.Branch != branch):
		return "risk-unconfirmed"
	default:
		return ""
	}
}

// Choices returns the recovery actions in display order, with the default first.
func (e *PushRejected) Choices(revision string) []string {
	if e == nil || e.Branch == "" || (revision != "" && revision != "HEAD") {
		return nil
	}
	if e.Reason == "protected" {
		return []string{"rebase", "merge"}
	}
	return []string{"rebase", "merge", "force"}
}

// RejectionForceLease pins the object the server reported, or the local tracking
// snapshot of the rejected branch. Pass its result back only after confirmation.
func (r *Repo) RejectionForceLease(ctx context.Context, e *PushRejected) (PushLease, error) {
	if !slices.Contains(e.Choices(""), "force") {
		return PushLease{}, errors.New("gitx: rejection cannot be forced")
	}
	if validObjectID(e.RemoteSHA) {
		return PushLease{e.Remote, e.Branch, e.RemoteSHA}, nil
	}
	return r.PreviewPushLease(ctx, e.Remote, e.Branch)
}

// PushFormResult holds the outcome of one submission. Treat Rejection as immutable.
type PushFormResult struct {
	Updated, Retried bool
	Integration      IntegrationResult
	Rejection        *PushRejected
	MemoryError      error
}

func (r *Repo) checkPushCheckout(ctx context.Context, p PushPreview) error {
	head, err := r.checkoutHead(ctx)
	if err != nil {
		return err
	}
	if strings.TrimPrefix(head.ref, localBranchPrefix) != p.Branch || head.hash != p.Head {
		return errors.New("gitx: checkout changed since push preview")
	}
	return nil
}

func (r *Repo) sendPushForm(ctx context.Context, stateDir string, p PushPreview, f PushForm, result *PushFormResult) error {
	f.Branch = strings.TrimSpace(f.Branch)
	if reason := f.BlockReason(p); reason != "" {
		return fmt.Errorf("gitx: push blocked: %s", reason)
	}
	req := PushRequest{Remote: f.Remote, Branch: f.Branch, Revision: p.Revision, SetUpstream: f.SetUpstream && !p.Detached, ForceWithLease: f.ForceWithLease, Tags: f.Tags}
	if f.ForceWithLease {
		req.TrackingLease = f.ConfirmedLease
	}
	var err error
	result.Updated, err = r.pushTo(ctx, req)
	if err != nil {
		errors.As(err, &result.Rejection)
		return err
	}
	if stateDir != "" && !p.Detached {
		result.MemoryError = writeGitFormState(r.pushMemoryFile(stateDir), pushMemory{f.Remote, f.Branch, p.Branch})
	}
	return nil
}

// SubmitPushForm uses the checkout and revision shown in the preview. Preference
// storage failures are reported separately after the remote operation succeeds.
func (r *Repo) SubmitPushForm(ctx context.Context, stateDir string, p PushPreview, f PushForm) (PushFormResult, error) {
	var result PushFormResult
	err := r.write(ctx, func() error {
		if err := r.checkPushCheckout(ctx, p); err != nil {
			return err
		}
		return r.sendPushForm(ctx, stateDir, p, f, &result)
	})
	return result, err
}

// ResolvePushRejection performs one confirmed recovery. Merge/rebase smart-stashes
// tracked edits and retries once without force. Force requires a freshly confirmed
// lease passed separately from the original form's confirmation.
func (r *Repo) ResolvePushRejection(ctx context.Context, stateDir string, p PushPreview, f PushForm, e *PushRejected, choice string, confirmed *PushLease) (PushFormResult, error) {
	var result PushFormResult
	if !slices.Contains(e.Choices(p.Revision), choice) {
		return result, errors.New("gitx: unavailable push recovery")
	}
	f.Remote, f.Branch = e.Remote, e.Branch
	f.ForceWithLease, f.ConfirmedLease = choice == "force", confirmed
	if f.ForceWithLease && validObjectID(e.RemoteSHA) && (confirmed == nil || confirmed.SHA != e.RemoteSHA) {
		return result, errors.New("gitx: lease differs from rejected remote tip")
	}
	if reason := f.BlockReason(p); reason != "" {
		return result, fmt.Errorf("gitx: push blocked: %s", reason)
	}
	err := r.write(ctx, func() error {
		if err := r.checkPushCheckout(ctx, p); err != nil {
			return err
		}
		if choice != "force" {
			var err error
			result.Integration, err = r.pullFrom(ctx, f.Remote, f.Branch, choice, true)
			if err != nil || result.Integration.Open || result.Integration.StashID != "" {
				return err
			}
			result.Retried = true
		}
		return r.sendPushForm(ctx, stateDir, p, f, &result)
	})
	return result, err
}
