package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/locales"
	"strconv"
	"strings"
)

func (w *Workbench) stashLabel() string {
	if w.git.stashCount < 0 {
		return locales.GitStashes()
	}
	return fmt.Sprintf("%s (%d)", locales.GitStashes(), w.git.stashCount)
}

type browserRef struct {
	gitx.CommitRef
	full, hash, subject, upstream string
}

func (w *Workbench) openRefBrowser() {
	r := w.git.repo
	w.showMutableReview("refs", locales.GitRefsTitle(), w.refsSource(r))
}

func (w *Workbench) refsSource(r *gitx.Repo) reviewSource {
	return func(ctx context.Context) (res reviewResult, err error) {
		branches, err := r.Branches(ctx)
		if err != nil {
			return res, err
		}
		tags, err := r.Tags(ctx)
		if err != nil {
			return res, err
		}
		recent, err := r.RecentBranches(ctx, 10)
		if err != nil {
			return res, err
		}
		op, err := r.OperationState(ctx)
		if err != nil {
			return res, err
		}
		opts := gitx.RefActionOptions{Operation: op, Writable: true, Remotes: true, Worktrees: true}
		for _, b := range branches {
			if b.Current {
				opts.CurrentBranch = b.Name
			}
		}
		groups := map[string][]browserRef{}
		known := map[string]browserRef{}
		for _, b := range branches {
			kind, group, prefix := gitx.RefLocal, locales.GitRefLocal(), "refs/heads/"
			if b.Remote {
				kind, group, prefix = gitx.RefRemote, locales.GitRefRemote(), "refs/remotes/"
			}
			ref := browserRef{gitx.CommitRef{Name: b.Name, Kind: kind}, prefix + b.Name, b.Commit, b.Subject, b.Upstream}
			groups[group] = append(groups[group], ref)
			if !b.Remote {
				known[b.Name] = ref
			}
		}
		for _, name := range recent {
			if ref, ok := known[name]; ok {
				g := locales.GitRefRecent()
				groups[g] = append(groups[g], ref)
			}
		}
		for _, tag := range tags {
			g := locales.GitRefTagGroup()
			groups[g] = append(groups[g], browserRef{gitx.CommitRef{Name: tag.Name, Kind: gitx.RefTag}, "refs/tags/" + tag.Name, tag.Commit, tag.Subject, ""})
		}
		for _, g := range []string{locales.GitRefRecent(), locales.GitRefLocal(), locales.GitRefRemote(), locales.GitRefTagGroup()} {
			if len(groups[g]) == 0 {
				continue
			}
			res.rows = append(res.rows, reviewRow{title: g})
			for _, ref := range groups[g] {
				row := reviewRow{title: ref.Name, note: ref.subject}
				if ref.Kind == gitx.RefLocal && ref.Name == opts.CurrentBranch {
					row.note = "HEAD · " + row.note
				}
				opt := opts
				opt.Upstream = ref.upstream
				row.menu = w.refMenu(gitx.RefActions(ref.CommitRef, opt), ref, op)
				if ref.hash != "" {
					row.open = func() {
						w.openCommitTab(gitx.LogCommit{Hash: ref.hash, Short: shortRevision(ref.hash), Subject: ref.subject})
					}
				}
				res.rows = append(res.rows, row)
			}
		}
		res.actions = w.refMenu(gitx.BranchQuickActions(opts), browserRef{}, op)
		res.actions = append(res.actions, menuEntry{Icon: icons.KindField, Label: locales.GitRefNewTag(), Disabled: op.Kind != "", Do: func() { w.newTagForm("HEAD") }})
		return res, nil
	}
}
func (w *Workbench) refMenu(items []gitx.GitActionItem, ref browserRef, op gitx.OperationState) []menuEntry {
	var entries []menuEntry
	section := 0
	for _, item := range items {
		label := refLabel(item.ID)
		if label == "" {
			continue
		}
		if section != 0 && section != item.Section {
			entries = append(entries, menuEntry{Sep: true})
		}
		section = item.Section
		icon := icons.Branch
		switch item.ID {
		case "copyName", "copyRef":
			icon = icons.Copy
		case "push", "pushTag":
			icon = icons.Push
		case "delete", "deleteTag", "deleteRemoteBranch", "abort":
			icon = icons.Delete
		case "pull", "update":
			icon = icons.Pull
		case "showInLog", "filterLog":
			icon = icons.Recent
		case "newFrom", "newBranch":
			icon = icons.NewBranch
		case "compareWithCurrent", "compareWithWorktree":
			icon = icons.Diff
		case "commit":
			icon = icons.Commit
		}
		entries = append(entries, menuEntry{Icon: icon, Label: label, Disabled: item.DisabledReason != "", Note: refReason(item.DisabledReason), Danger: item.Danger, Do: func() { w.refAction(item.ID, ref, op) }})
	}
	return entries
}
func refReason(code string) string {
	switch code {
	case "readOnly":
		return locales.GitRefReasonRead()
	case "operation":
		return locales.GitRefReasonOp()
	case "isCurrent", "deleteCurrent":
		return locales.GitRefReasonCurrent()
	case "detached":
		return locales.GitRefReasonDetached()
	case "noUpstream":
		return locales.GitRefReasonTracking()
	}
	return ""
}
func refLabel(id string) string {
	switch id {
	case "checkout":
		return locales.GitRefCheckout()
	case "newFrom":
		return locales.GitRefNewFrom()
	case "merge":
		return locales.GitRefMerge()
	case "rebaseOnto":
		return locales.GitRefRebase()
	case "pull":
		return locales.GitPull()
	case "push":
		return locales.GitPush()
	case "rename":
		return locales.GitRefRename()
	case "delete":
		return locales.GitRefDelete()
	case "copyName":
		return locales.GitRefCopyName()
	case "copyRef":
		return locales.GitRefCopyRef()
	case "filterLog":
		return locales.GitRefLog()
	case "showInLog":
		return locales.GitRefShow()
	case "compareWithCurrent":
		return locales.GitRefCompare()
	case "compareWithWorktree":
		return locales.GitCompareWorking()
	case "pushTag":
		return locales.GitRefPushTag()
	case "deleteTag":
		return locales.GitRefDeleteTag()
	case "deleteRemoteBranch":
		return locales.GitRefDeleteRemote()
	case "setUpstream":
		return locales.GitRefUpstream()
	case "unsetUpstream":
		return locales.GitRefUnsetUpstream()
	case "checkoutInWorktree":
		return locales.GitRefWorktree()
	case "update":
		return locales.GitRefUpdate()
	case "commit":
		return locales.GitCommitMessage()
	case "newBranch":
		return locales.GitRefNew()
	case "checkoutRevision":
		return locales.GitRefCheckoutRevision()
	case "continue":
		return locales.GitRefContinue()
	case "abort":
		return locales.GitRefAbort()
	}
	return ""
}
func (w *Workbench) refAction(id string, f browserRef, op gitx.OperationState) {
	label := refLabel(id)
	switch id {
	case "checkout":
		target := gitx.CheckoutTarget{Branch: f.Name}
		switch f.Kind {
		case gitx.RefTag:
			target = gitx.CheckoutTarget{Revision: f.full}
		case gitx.RefRemote:
			gitReadUI(w, func(ctx context.Context, r *gitx.Repo) (gitx.RemoteBranch, error) {
				return remoteTarget(ctx, r, f.Name)
			}, func(t gitx.RemoteBranch) {
				w.oneGitField(label, locales.GitBranchName(), t.Branch, func(local string) { w.checkoutRef(gitx.CheckoutTarget{RemoteBranch: f.Name, Branch: local}) })
			})
			return
		}
		w.checkoutRef(target)
	case "checkoutRevision":
		w.oneGitField(label, locales.GitRefRevision(), "", func(s string) { w.checkoutRef(gitx.CheckoutTarget{Revision: s}) })
	case "newFrom", "newBranch":
		w.newBranchForm(f.full)
	case "merge", "rebaseOnto":
		w.integrateRef(id, f.full)
	case "pull":
		ref := f.Name
		if f.Kind != gitx.RefRemote {
			ref = f.upstream
		}
		w.pullForm(ref, false)
	case "push":
		w.runRemote(remotePush)
	case "update":
		w.pullForm("", true)
	case "rename":
		w.oneGitField(label, locales.GitBranchName(), f.Name, func(name string) {
			w.gitMutation("branch", func(ctx context.Context, r *gitx.Repo) error { return r.RenameBranch(ctx, f.Name, name) })
		})
	case "delete":
		w.deleteBranch(f)
	case "copyName":
		w.services.WriteClipboard(f.Name)
	case "copyRef":
		w.services.WriteClipboard(f.full)
	case "showInLog":
		if t := w.activeTab(); t != nil && t.desk != nil {
			w.jumpDeskLog(t, f.hash)
			return
		}
		w.locateLogSHA(f.hash)
	case "filterLog":
		if t := w.activeTab(); t != nil && t.desk != nil {
			w.selectDeskPage(t, "log")
			filter := t.desk.log.filter
			filter.Branches = []string{f.full}
			w.filterDeskLog(t, filter)
			return
		}
		w.showView(viewGit)
		filter := w.git.historyFilter
		filter.Branches = []string{f.full}
		w.setHistoryFilter(filter)
	case "compareWithCurrent":
		w.openComparison(f.full, "HEAD")
	case "compareWithWorktree":
		w.openComparison(f.full, "")
	case "commit":
		if t := w.activeTab(); t != nil && t.desk != nil {
			w.selectDeskPage(t, "commit")
			t.desk.msgInput.Focus()
			return
		}
		w.showView(viewGit)
		w.git.focusMsg = true
	case "continue", "abort":
		w.confirmGit(label, op.Kind+" · "+op.Branch, id == "abort", func() {
			w.gitMutation(op.Kind, func(ctx context.Context, r *gitx.Repo) error { return r.ControlOperation(ctx, op, id) })
		})
	case "setUpstream":
		w.oneGitField(label, locales.GitRefTrack(), f.upstream, func(s string) {
			w.gitMutation("branch", func(ctx context.Context, r *gitx.Repo) error { return r.SetUpstream(ctx, f.Name, s) })
		})
	case "unsetUpstream":
		w.confirmGit(label, f.Name+" → "+f.upstream, false, func() {
			w.gitMutation("branch", func(ctx context.Context, r *gitx.Repo) error { return r.SetUpstream(ctx, f.Name, "") })
		})
	case "deleteRemoteBranch":
		w.confirmGit(label, f.Name, true, func() {
			w.gitMutation("push", func(ctx context.Context, r *gitx.Repo) error {
				target, err := remoteTarget(ctx, r, f.Name)
				if err != nil {
					return err
				}
				return r.DeleteRemoteBranch(ctx, target.Remote, target.Branch)
			})
		})
	case "deleteTag":
		w.askGitForm(gitForm{title: label, hint: f.Name, accept: label, danger: true, fields: []gitField{{label: locales.GitRefRemoteOptional(), optional: true}}, submit: func(a []string) {
			w.gitMutation("tag", func(ctx context.Context, r *gitx.Repo) error {
				_, err := r.DeleteTagWithRemote(ctx, f.Name, a[0])
				return err
			})
		}})
	case "pushTag":
		w.oneGitField(label, locales.GitRefRemoteName(), "", func(s string) {
			w.gitMutation("push", func(ctx context.Context, r *gitx.Repo) error { return r.PushTag(ctx, s, f.Name, false) })
		})
	case "checkoutInWorktree":
		w.worktreeForm(f.Name)

	}
}
func (w *Workbench) oneGitField(title, label, value string, action func(string)) {
	w.askGitForm(gitForm{title: title, accept: title, fields: []gitField{{label: label, value: value}}, submit: func(a []string) { action(a[0]) }})
}
func (w *Workbench) newBranchForm(from string) {
	if from == "" {
		from = "HEAD"
	}
	label := locales.GitRefNew()
	w.askGitForm(gitForm{title: label, accept: label, fields: []gitField{{label: locales.GitBranchName()}, {label: locales.GitRefRevision(), value: from}, {label: locales.GitRefCheckoutNew(), check: true, value: "true"}}, submit: func(a []string) {
		w.gitMutation("branch", func(ctx context.Context, r *gitx.Repo) error { return r.CreateBranch(ctx, a[0], a[1], a[2] == "true") })
	}})
}
func (w *Workbench) newTagForm(from string) {
	label := locales.GitRefNewTag()
	w.askGitForm(gitForm{title: label, accept: label, fields: []gitField{{label: locales.GitRefTagName()}, {label: locales.GitRefRevision(), value: from}, {label: locales.GitRefTagMessage(), optional: true, multiline: true}}, submit: func(a []string) {
		w.gitMutation("tag", func(ctx context.Context, r *gitx.Repo) error { return r.CreateTag(ctx, a[0], a[1], a[2]) })
	}})
}
func (w *Workbench) deleteBranch(f browserRef) {
	label := locales.GitRefDelete()
	w.confirmGit(label, f.Name+" · "+shortRevision(f.hash), true, func() {
		w.mutateGitThen(func(ctx context.Context, r *gitx.Repo) error { return r.DeleteBranchAt(ctx, f.Name, false, f.hash) }, func(err error) {
			if errors.Is(err, gitx.ErrNotMerged) {
				w.confirmGit(locales.GitRefForceDelete(), f.Name+" · "+shortRevision(f.hash), true, func() {
					w.gitMutation("branch", func(ctx context.Context, r *gitx.Repo) error { return r.DeleteBranchAt(ctx, f.Name, true, f.hash) })
				})
				return
			}
			w.gitFailed(err, "branch")
		})
	})
}
func (w *Workbench) checkoutRef(t gitx.CheckoutTarget) {
	switchTo := func(ctx context.Context, r *gitx.Repo) error { return r.SwitchTo(ctx, t, gitx.CheckoutNormal) }
	w.mutateGitThen(switchTo, func(err error) {
		var local *gitx.LocalChangesError
		if !errors.As(err, &local) {
			w.gitFailed(err, "checkout")
			return
		}
		label := locales.GitRefCheckout()
		hint := strings.Join(local.Files, "\n")
		w.askGitForm(gitForm{title: label, hint: hint, accept: label, fields: []gitField{{label: locales.GitRefStrategy(), value: "stash", choices: []string{"stash", "force"}, display: strategyName}}, submit: func(a []string) {
			mode := gitx.CheckoutStash
			if a[0] == "force" {
				mode = gitx.CheckoutForce
			}
			run := func() {
				w.gitMutation("checkout", func(ctx context.Context, r *gitx.Repo) error { return r.SwitchTo(ctx, t, mode) })
			}
			if mode == gitx.CheckoutForce {
				w.confirmGit(locales.GitRefCheckoutForce(), hint, true, run)
			} else {
				run()
			}
		}})
	})
}
func strategyName(id string) string {
	switch id {
	case "stash":
		return locales.GitRefCheckoutSmart()
	case "force":
		return locales.GitRefCheckoutForce()
	case "merge":
		return locales.GitRefMerge()
	case "rebase":
		return locales.GitRefRebase()
	case "default":
		return locales.GitRefDefault()
	case "squash":
		return locales.GitRefSquash()
	case "noFf":
		return locales.GitRefNoFF()
	case "noCommit":
		return locales.GitRefNoCommit()
	}
	return id
}
func (w *Workbench) integrateRef(kind, rev string) {
	dir := w.stateDir()
	label := refLabel(kind)
	gitReadUI(w, func(ctx context.Context, r *gitx.Repo) (gitx.IntegrationPrefs, error) {
		return gitx.LoadIntegrationPrefs(dir)
	}, func(p gitx.IntegrationPrefs) {
		fields := []gitField{{label: locales.GitRefSmartStash(), check: true}}
		if kind == "merge" {
			fields = append(fields, gitField{label: locales.GitRefStrategy(), value: p.Merge, choices: []string{"default", "noFf", "squash", "noCommit"}, display: strategyName})
		}
		w.askGitForm(gitForm{title: label, hint: rev, accept: label, fields: fields, submit: func(a []string) {
			w.integrateGit(kind, func(ctx context.Context, r *gitx.Repo) (gitx.IntegrationResult, error) {
				req := gitx.IntegrationRequest{Operation: "rebase", Revision: rev, Stash: a[0] == "true"}
				if kind == "merge" {
					var err error
					req, err = gitx.MergeRequest(rev, a[1], req.Stash)
					if err != nil {
						return gitx.IntegrationResult{}, err
					}
					if err = gitx.RememberIntegrationOption(dir, "merge", a[1]); err != nil {
						return gitx.IntegrationResult{}, err
					}
				}
				return r.Integrate(ctx, req)
			})
		}})
	})
}
func remoteTarget(ctx context.Context, r *gitx.Repo, ref string) (gitx.RemoteBranch, error) {
	remote, branch, _ := strings.Cut(ref, "/")
	return r.DefaultPullTarget(ctx, gitx.RemoteBranch{Remote: remote, Branch: branch})
}
func (w *Workbench) pullForm(ref string, update bool) {
	dir := w.stateDir()
	label, kind := locales.GitPull(), "pull"
	if update {
		label, kind = locales.GitRefUpdate(), "update"
	}
	type preset struct {
		gitx.RemoteBranch
		mode string
	}
	gitReadUI(w, func(ctx context.Context, r *gitx.Repo) (preset, error) {
		p, err := gitx.LoadIntegrationPrefs(dir)
		if err != nil {
			return preset{}, err
		}
		t, err := remoteTarget(ctx, r, ref)
		mode := p.Pull
		if update {
			mode = p.Update
		}
		return preset{t, mode}, err
	}, func(p preset) {
		fields := []gitField{{label: locales.GitRefStrategy(), value: p.mode, choices: []string{"merge", "rebase"}, display: strategyName}, {label: locales.GitRefSmartStash(), check: true, value: strconv.FormatBool(w.git.status.HasTrackedChanges())}}
		if !update {
			fields = append(fields, gitField{label: locales.GitRefRemoteName(), value: p.Remote}, gitField{label: locales.GitBranchName(), value: p.Branch})
		}
		w.askGitForm(gitForm{title: label, accept: label, fields: fields, submit: func(a []string) {
			w.integrateGit("pull", func(ctx context.Context, r *gitx.Repo) (gitx.IntegrationResult, error) {
				if err := gitx.RememberIntegrationOption(dir, kind, a[0]); err != nil {
					return gitx.IntegrationResult{}, err
				}
				if update {
					return r.UpdateProject(ctx, a[0], a[1] == "true")
				}
				return r.PullFrom(ctx, a[2], a[3], a[0], a[1] == "true")
			})
		}})
	})
}
