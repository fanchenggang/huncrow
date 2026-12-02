package app

import (
	"context"
	"fmt"
	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/locales"
	"strconv"
	"strings"
)

type pushDialogData struct {
	preview gitx.PushPreview
	form    gitx.PushForm
}

func (w *Workbench) openPushForm(rev string) {
	w.reviewPush(rev, false)
}
func (w *Workbench) pushAfterCommit() { w.reviewPush("", true) }
func (w *Workbench) reviewPush(rev string, configured bool) {
	dir := w.stateDir()
	gitReadUI(w, func(ctx context.Context, r *gitx.Repo) (pushDialogData, error) {
		p, f, err := r.OpenPushForm(ctx, dir, rev)
		return pushDialogData{p, f}, err
	}, func(d pushDialogData) {
		p, f := d.preview, d.form
		if configured && p.UpstreamRemote != "" && f.BlockReason(p) == "" {
			w.submitReviewedPush(p, f, nil, "", nil)
			return
		}
		label := locales.GitPush()
		if len(p.Remotes) == 0 {
			w.ask = &askRequest{open: true, title: label, body: locales.GitPushNoRemote()}
			return
		}
		lines := []string{shortRevision(p.Head) + " · " + p.Branch}
		for _, c := range p.Commits {
			lines = append(lines, c.Short+" · "+c.Subject)
		}
		if p.Truncated {
			lines = append(lines, locales.GitResultsTruncated())
		}
		w.askGitForm(gitForm{title: locales.GitPushPreview(), hint: strings.Join(lines, "\n"), accept: label, fields: []gitField{{label: locales.GitRefRemoteName(), value: f.Remote, choices: p.Remotes}, {label: locales.GitBranchName(), value: f.Branch}, {label: locales.GitPushTrack(), check: true, value: strconv.FormatBool(f.SetUpstream)}, {label: locales.GitPushLease(), check: true}, {label: locales.GitPushTags(), check: true}}, submit: func(a []string) {
			f.Remote, f.Branch, f.SetUpstream, f.ForceWithLease, f.Tags = a[0], strings.TrimSpace(a[1]), !p.Detached && a[2] == "true", a[3] == "true", a[4] == "true"
			send := func(f gitx.PushForm) {
				if reason := f.BlockReason(p); reason != "" {
					w.toast(locales.GitPushBlocked())
					return
				}
				w.submitReviewedPush(p, f, nil, "", nil)
			}
			if !f.ForceWithLease {
				send(f)
				return
			}
			gitReadUI(w, func(ctx context.Context, r *gitx.Repo) (gitx.PushLease, error) {
				return r.PreviewPushLease(ctx, f.Remote, f.Branch)
			}, func(lease gitx.PushLease) {
				w.confirmGit(locales.GitPushLease(), lease.Remote+"/"+lease.Branch+" · "+lease.SHA, true, func() { f.ConfirmedLease = &lease; send(f) })
			})
		}})
	})
}
func (w *Workbench) submitReviewedPush(p gitx.PushPreview, f gitx.PushForm, rejected *gitx.PushRejected, choice string, lease *gitx.PushLease) {
	dir := w.stateDir()
	var result gitx.PushFormResult
	w.mutateGitThen(func(ctx context.Context, r *gitx.Repo) error {
		var err error
		if rejected == nil {
			result, err = r.SubmitPushForm(ctx, dir, p, f)
		} else {
			result, err = r.ResolvePushRejection(ctx, dir, p, f, rejected, choice, lease)
		}
		return err
	}, func(err error) {
		if result.Rejection != nil {
			w.pushRejection(p, f, result.Rejection, rejected == nil)
			return
		}
		if result.Integration.Open {
			w.openConflictList()
			return
		}
		if err != nil {
			w.gitFailed(err, "push")
			return
		}
		if result.MemoryError != nil {
			w.gitFailed(result.MemoryError, "")
		}
		w.toast(locales.GitPushDone())
	})
}
func (w *Workbench) pushRejection(p gitx.PushPreview, f gitx.PushForm, e *gitx.PushRejected, retry bool) {
	lines := []string{fmt.Sprintf("%s · %s · %s", e.Remote, e.Ref, e.Summary), e.RemoteMessage}
	for _, ref := range e.Results {
		lines = append(lines, ref.To+" · "+ref.Summary)
	}
	for _, c := range e.RemoteCommits {
		lines = append(lines, c.Short+" · "+c.Subject)
	}
	hint := strings.Join(lines, "\n")
	choices := e.Choices(p.Revision)
	if !retry || len(choices) == 0 {
		w.ask = &askRequest{open: true, title: locales.GitPushRejected(), body: hint}
		return
	}
	w.askGitForm(gitForm{title: locales.GitPushRejected(), hint: hint, accept: locales.ActionRetry(), fields: []gitField{{label: locales.GitRefStrategy(), value: choices[0], choices: choices, display: func(id string) string {
		if id == "force" {
			return locales.GitPushLease()
		}
		return strategyName(id)
	}}}, submit: func(a []string) {
		choice := a[0]
		if choice != "force" {
			w.submitReviewedPush(p, f, e, choice, nil)
			return
		}
		gitReadUI(w, func(ctx context.Context, r *gitx.Repo) (gitx.PushLease, error) { return r.RejectionForceLease(ctx, e) }, func(l gitx.PushLease) {
			w.confirmGit(locales.GitPushLease(), l.Remote+"/"+l.Branch+" · "+l.SHA, true, func() { w.submitReviewedPush(p, f, e, choice, &l) })
		})
	}})
}
