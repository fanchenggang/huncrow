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

func (w *Workbench) openWorktrees() {
	r := w.git.repo
	w.showMutableReview("worktrees", locales.GitWorktreePage(), w.worktreesSource(r))
}

func (w *Workbench) worktreesSource(r *gitx.Repo) reviewSource {
	return func(ctx context.Context) (res reviewResult, err error) {
		trees, err := r.Worktrees(ctx)
		if err != nil {
			return res, err
		}
		res.actions = []menuEntry{{Icon: icons.Add, Label: locales.GitNewWorktree(), Do: func() { w.worktreeForm("") }}, {Icon: icons.Clear, Label: locales.GitPruneTrees(), Danger: true, Do: func() {
			w.confirmGit(locales.GitPruneTrees(), r.Root(), true, func() {
				var n int
				w.mutateGitThen(func(ctx context.Context, r *gitx.Repo) error {
					var err error
					n, err = r.PruneWorktrees(ctx)
					return err
				}, func(err error) {
					if err != nil {
						w.gitFailed(err, "worktree")
					} else {
						w.toast(fmt.Sprintf("%s · %d", locales.GitPruneTrees(), n))
					}
				})
			})
		}}}
		for _, tree := range trees {
			label := tree.Branch
			if label == "" {
				label = shortRevision(tree.Head)
			}
			note := tree.Path
			reason := worktreeReason(tree.RemoveBlockReason())
			if reason != "" {
				note += " · " + reason
			}
			open := func() { w.openFolder(tree.Path) }
			menu := []menuEntry{{Icon: icons.FolderOpen, Label: locales.ActionOpen(), Disabled: tree.Bare || tree.Prunable, Do: open}, {Icon: icons.Copy, Label: locales.ActionCopyPath(), Do: func() { w.services.WriteClipboard(tree.Path) }}, {Icon: icons.Delete, Label: locales.GitRemoveTree(), Danger: true, Disabled: reason != "", Note: reason, Do: func() { w.removeTree(tree) }}}
			row := reviewRow{title: label, note: note, menu: menu}
			if !tree.Bare && !tree.Prunable {
				row.open = open
			}
			res.rows = append(res.rows, row)
		}
		return res, nil
	}
}
func worktreeReason(id string) string {
	switch id {
	case "main-worktree":
		return locales.GitTreeMain()
	case "current-worktree":
		return locales.GitTreeCurrent()
	case "worktree-locked":
		return locales.GitTreeLocked()
	}
	return ""
}
func (w *Workbench) worktreeForm(branch string) {
	label := locales.GitNewWorktree()
	f := gitForm{title: label, accept: label, fields: []gitField{{label: locales.GitBranchName(), value: branch}, {label: locales.GitRefDirectory(), value: gitx.DefaultWorktreePath(branch), optional: true}, {label: locales.GitCreateWorktreeBranch(), check: true}, {label: locales.GitRefRevision(), value: "HEAD", optional: true}}, submit: func(a []string) {
		o := gitx.WorktreeAddOptions{Path: a[1], CreateBranch: a[2] == "true", Branch: a[0]}
		if o.CreateBranch {
			o.StartPoint = a[3]
		}
		if o.Path == "" {
			o.Path = gitx.DefaultWorktreePath(o.Branch)
		}
		w.gitMutation("worktree", func(ctx context.Context, r *gitx.Repo) error { _, err := r.AddWorktree(ctx, o); return err })
	}}
	w.askGitForm(f)
}
func (w *Workbench) removeTree(tree gitx.Worktree) {
	label := locales.GitRemoveTree()
	body := tree.Path + " · " + tree.Head
	w.confirmGit(label, body, true, func() {
		w.mutateGitThen(func(ctx context.Context, r *gitx.Repo) error { return r.RemoveWorktree(ctx, tree, false) }, func(err error) {
			if errors.Is(err, gitx.ErrWorktreeDirty) {
				w.confirmGit(locales.GitForceRemoveTree(), body, true, func() {
					w.gitMutation("worktree", func(ctx context.Context, r *gitx.Repo) error { return r.RemoveWorktree(ctx, tree, true) })
				})
				return
			}
			w.gitFailed(err, "worktree")
		})
	})
}
func (w *Workbench) openRemotes() {
	r := w.git.repo
	w.showMutableReview("remotes", locales.GitRemotePage(), func(ctx context.Context) (res reviewResult, err error) {
		remotes, err := r.Remotes(ctx)
		if err != nil {
			return res, err
		}
		res.actions = []menuEntry{{Icon: icons.Add, Label: locales.GitRemoteAdd(), Do: func() { w.remoteForm("add", gitx.Remote{}) }}, {Icon: icons.Pull, Label: locales.GitFetch(), Do: func() { w.fetchForm("") }}}
		for _, rm := range remotes {
			edit := func() { w.remoteForm("setUrl", rm) }
			row := reviewRow{title: rm.Name, note: rm.FetchURL, open: edit, menu: []menuEntry{
				{Icon: icons.Edit, Label: locales.GitRemoteURL(), Do: edit}, {Icon: icons.Edit, Label: locales.GitRemoteRename(), Do: func() { w.remoteForm("rename", rm) }}, {Icon: icons.Copy, Label: locales.GitRemoteCopy(), Do: func() { w.services.WriteClipboard(rm.PushURL) }}, {Icon: icons.Pull, Label: locales.GitFetch(), Do: func() { w.fetchForm(rm.Name) }}, {Icon: icons.Delete, Label: locales.GitRemoteRemove(), Danger: true, Do: func() {
					w.confirmGit(locales.GitRemoteRemove(), rm.Name+" · "+rm.FetchURL, true, func() {
						w.gitMutation("remote", func(ctx context.Context, r *gitx.Repo) error {
							return r.EditRemote(ctx, gitx.RemoteEdit{Action: "remove", Name: rm.Name})
						})
					})
				}}}}
			res.rows = append(res.rows, row)
		}
		return res, nil
	})
}
func (w *Workbench) remoteForm(action string, rm gitx.Remote) {
	label := locales.GitRemoteAdd()
	fields := []gitField{{label: locales.GitRefRemoteName()}, {label: locales.GitRemoteURL()}}
	switch action {
	case "rename":
		label = locales.GitRemoteRename()
		fields = []gitField{{label: locales.GitRefRemoteName(), value: rm.Name}}
	case "setUrl":
		label = locales.GitRemoteURL()
		fields = []gitField{{label: label, value: rm.FetchURL}}
	}
	w.askGitForm(gitForm{title: label, accept: label, hint: rm.Name, fields: fields, submit: func(a []string) {
		o := gitx.RemoteEdit{Action: action, Name: rm.Name}
		switch action {
		case "rename":
			o.NewName = a[0]
		case "setUrl":
			o.URL = a[0]
		case "add":
			o.Name, o.URL = a[0], a[1]
		}
		w.gitMutation("remote", func(ctx context.Context, r *gitx.Repo) error { return r.EditRemote(ctx, o) })
	}})
}
func (w *Workbench) fetchForm(remote string) {
	dir := w.stateDir()
	gitReadUI(w, func(ctx context.Context, r *gitx.Repo) (gitx.IntegrationPrefs, error) {
		return gitx.LoadIntegrationPrefs(dir)
	}, func(p gitx.IntegrationPrefs) {
		label := locales.GitFetch()
		w.askGitForm(gitForm{title: label, accept: label, fields: []gitField{{label: locales.GitFetchTarget(), value: remote, optional: true}, {label: locales.GitFetchPrune(), check: true, value: strconv.FormatBool(p.Prune)}}, submit: func(a []string) {
			var n int
			w.mutateGitThen(func(ctx context.Context, r *gitx.Repo) error {
				prune := a[1] == "true"
				if err := gitx.RememberIntegrationOption(dir, "prune", strconv.FormatBool(prune)); err != nil {
					return err
				}
				var err error
				n, err = r.FetchRemotes(ctx, strings.TrimSpace(a[0]), prune)
				return err
			}, func(err error) {
				if err != nil {
					w.gitFailed(err, "fetch")
					return
				}
				if n >= 0 {
					w.toast(fmt.Sprintf("%s · %d", locales.GitFetchDone(), n))
				} else {
					w.toast(locales.GitFetchDone())
				}
			})
		}})
	})
}
