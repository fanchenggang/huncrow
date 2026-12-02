package app

import (
	"context"
	"fmt"
	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/locales"
	"github.com/egoist/mygo/ui"
	"maps"
	"slices"
	"strings"
)

func (w *Workbench) showGitLog() {
	w.showView(viewGit)
	w.git.graphCollapsed = false
	w.git.focusHistory = true
}
func (w *Workbench) locateLogSHA(sha string) {
	w.showGitLog()
	g := &w.git
	g.historyJump, g.historyJumpError = strings.TrimSpace(sha), ""
	w.continueLogJump()
}

func matchesLogTarget(cm gitx.LogCommit, target string) bool {
	if strings.HasPrefix(strings.ToLower(cm.Hash), strings.ToLower(target)) || cm.IsHead && strings.EqualFold(target, "HEAD") {
		return true
	}
	for _, ref := range cm.Refs {
		prefix := "refs/heads/"
		switch ref.Kind {
		case gitx.RefRemote:
			prefix = "refs/remotes/"
		case gitx.RefTag:
			prefix = "refs/tags/"
		}
		if strings.EqualFold(ref.Name, target) || strings.EqualFold(prefix+ref.Name, target) {
			return true
		}
	}
	return false
}

func (w *Workbench) continueLogJump() {
	g := &w.git
	target := g.historyJump
	if target == "" || g.historyLoading || g.historyMoreBusy {
		return
	}
	for i, row := range g.graphRows {
		if row.kind == graphRowCommit && matchesLogTarget(g.history[row.commitIdx], target) {
			g.historyJump = ""
			g.logSelection.Clear()
			g.logSelection.Add("c:" + row.hash)
			*keyboardRows(&g.historyList) = i
			g.historyList.ScrollTo(i, ui.Start)
			return
		}
	}
	// Keep automatic navigation bounded on repositories with long history.
	const jumpRowLimit = 2000
	if g.historyMore && len(g.history) < jumpRowLimit {
		w.loadGitHistory(false)
		return
	}
	g.historyJump = ""
	g.historyJumpError = locales.GitJumpNotFound() + " · " + target
}
func (w *Workbench) commitContextMenuEntries(cm gitx.LogCommit) []menuEntry {
	g := &w.git
	ids := []string{cm.Hash}
	if g.logSelection.Has("c:" + cm.Hash) {
		ids = nil
		for _, c := range g.history {
			if g.logSelection.Has("c:" + c.Hash) {
				ids = append(ids, c.Hash)
			}
		}
	}
	st := gitx.CommitActions(g.history, cm, gitx.CommitActionOptions{Writable: !g.busy, Operation: g.operation, HeadSHA: g.status.Head, Selection: ids, CheckedCount: len(g.selectedFiles), InteractiveRebase: true})
	entries := []menuEntry{{Icon: icons.Commit, Label: locales.GitOpenCommitDetails(), Do: func() { w.openCommitTab(cm) }}, {Icon: icons.Files, Label: locales.GitSidebarCommitFiles(), Checked: g.expandedHash == cm.Hash, Do: func() { w.toggleCommitExpand(cm.Hash) }}, {Icon: icons.Diff, Label: locales.GitCompareRefs(), Do: func() { w.compareForm(cm.Hash, "HEAD") }}}
	section := 0
	for _, item := range st.Items {
		if item.Section != section {
			section = item.Section
			entries = append(entries, menuEntry{Sep: true})
		}
		icon := icons.Commit
		switch item.ID {
		case "copyHash", "copyShortHash", "copyMessage", "createPatch":
			icon = icons.Copy
		case "compareSelected", "compareWorktree":
			icon = icons.Diff
		case "pushUpTo":
			icon = icons.Push
		case "checkout", "newBranch":
			icon = icons.Branch
		case "resetTo", "drop", "undoCommit":
			icon = icons.Discard
		}
		shortcut := ""
		if item.ID == "reword" {
			shortcut = w.shortcut("git.logReword").Text
		}
		entries = append(entries, menuEntry{Icon: icon, Shortcut: shortcut, Label: historyActionName(item.ID), Disabled: item.DisabledReason != "", Note: historyReason(item.DisabledReason), Danger: item.Danger, Do: func() { w.historyAction(item.ID, cm, st, ids) }})
	}
	return entries
}
func historyActionName(id string) string {
	switch id {
	case "copyHash":
		return locales.GitCopyHash()
	case "copyShortHash":
		return locales.GitHistoryCopyShort()
	case "copyMessage":
		return locales.GitCopyMessage()
	case "checkout":
		return locales.GitRefCheckoutRevision()
	case "newBranch":
		return locales.GitRefNewFrom()
	case "cherryPick":
		return locales.GitHistoryPick()
	case "revert":
		return locales.GitHistoryRevert()
	case "resetTo":
		return locales.GitHistoryReset()
	case "goParent":
		return locales.GitHistoryParent()
	case "goChild":
		return locales.GitHistoryChild()
	case "compareWorktree":
		return locales.GitCompareWorking()
	case "compareSelected":
		return locales.GitHistoryCompare()
	case "interactiveRebaseFrom":
		return locales.GitHistoryRebase()
	case "reword":
		return locales.GitHistoryReword()
	case "drop":
		return locales.GitHistoryDrop()
	case "squashSelected":
		return locales.GitHistorySquash()
	case "undoCommit":
		return locales.GitUndoCommitLabel()
	case "pushUpTo":
		return locales.GitHistoryPush()
	case "createTag":
		return locales.GitRefNewTag()
	case "fixupInto":
		return locales.GitHistoryFixup()
	case "squashInto":
		return locales.GitHistoryFold()
	case "createPatch":
		return locales.GitExportPatch()
	}
	return id
}
func historyReason(id string) string {
	switch id {
	case "mergeParent", "rebaseMerge":
		return locales.GitHistoryReasonMerge()
	case "noParent", "parentNotLoaded":
		return locales.GitHistoryReasonParent()
	case "noChild":
		return locales.GitHistoryReasonChild()
	case "compareTooMany", "compareNeedsTwo":
		return locales.GitHistoryReasonTwo()
	case "rebaseOffBranch":
		return locales.GitHistoryReasonChain()
	case "undoNotHead":
		return locales.GitHistoryReasonHead()
	case "fixupNeedsFiles":
		return locales.GitHistoryReasonFiles()
	case "squashNeedsAdjacent":
		return locales.GitHistoryReasonAdjacent()
	}
	return refReason(id)
}
func (w *Workbench) historyAction(id string, cm gitx.LogCommit, s gitx.CommitActionState, ids []string) {
	label := historyActionName(id)
	subject := cm.Short + " · " + cm.Subject
	switch id {
	case "copyHash":
		w.services.WriteClipboard(cm.Hash)
	case "copyShortHash":
		w.services.WriteClipboard(cm.Short)
	case "copyMessage":
		gitReadUI(w, func(ctx context.Context, r *gitx.Repo) (gitx.CommitDetail, error) {
			return r.CommitDetailsLimit(ctx, cm.Hash, 1)
		}, func(d gitx.CommitDetail) {
			msg := d.Subject
			if d.Body != "" {
				msg += "\n\n" + d.Body
			}
			w.services.WriteClipboard(msg)
		})
	case "checkout":
		w.checkoutRef(gitx.CheckoutTarget{Revision: cm.Hash})
	case "newBranch":
		w.newBranchForm(cm.Hash)
	case "cherryPick", "revert":
		op := "revert"
		if id == "cherryPick" {
			op = "cherry-pick"
		}
		w.askGitForm(gitForm{title: label, hint: subject, accept: label, fields: []gitField{{label: locales.GitRefSmartStash(), check: true}}, submit: func(a []string) {
			w.gitMutation(op, func(ctx context.Context, r *gitx.Repo) error {
				_, err := r.Integrate(ctx, gitx.IntegrationRequest{Operation: op, Revision: cm.Hash, Stash: a[0] == "true"})
				return err
			})
		}})
	case "resetTo":
		w.resetToForm(cm)
	case "goParent":
		w.locateLogSHA(s.LoadedParent)
	case "goChild":
		w.locateLogSHA(s.LoadedChild)
	case "compareWorktree":
		w.openComparison(cm.Hash, "")
	case "compareSelected":
		w.openComparison(cm.Hash, s.CompareOther)
	case "interactiveRebaseFrom", "drop", "reword", "squashSelected":
		base := ""
		if len(cm.Parents) > 0 {
			base = cm.Parents[0]
		}
		preset := gitx.RebasePreset{}
		switch id {
		case "drop", "reword":
			preset = gitx.RebasePreset{Kind: id, SHAs: []string{cm.Hash}}
		case "squashSelected":
			base = s.SquashBase
			preset = gitx.RebasePreset{Kind: "squash", SHAs: s.SquashSelection}
		}
		w.openRebase(base, preset)
	case "undoCommit":
		w.askUndoCommit(cm.Hash, cm.Subject, cm.Parents)
	case "pushUpTo":
		w.openPushForm(cm.Hash)
	case "createTag":
		w.newTagForm(cm.Hash)
	case "fixupInto", "squashInto":
		paths := slices.Sorted(maps.Keys(w.git.selectedFiles))
		kind := "fixup"
		fields := []gitField{{label: locales.GitRefSmartStash(), check: true}}
		if id == "squashInto" {
			kind = "squash"
			fields = append(fields, gitField{label: locales.GitCommitMessage(), value: cm.Subject, multiline: true})
		}
		w.askGitForm(gitForm{title: label, hint: subject + "\n" + strings.Join(paths, " · "), accept: label, danger: true, fields: fields, submit: func(a []string) {
			msg := ""
			if len(a) > 1 {
				msg = a[1]
			}
			w.gitMutation("rebase", func(ctx context.Context, r *gitx.Repo) error {
				_, err := r.FixupCommit(ctx, cm.Hash, paths, kind, msg, a[0] == "true")
				return err
			})
		}})
	case "createPatch":
		gitReadUI(w, func(ctx context.Context, r *gitx.Repo) (gitx.CommitPatch, error) { return r.FormatPatch(ctx, ids) }, func(p gitx.CommitPatch) { w.openPatchPreview(p.Name, p.Data) })
	}
}
func (w *Workbench) resetToForm(cm gitx.LogCommit) {
	dir := w.stateDir()
	type reset struct {
		p    gitx.ResetPreview
		mode string
	}
	gitReadUI(w, func(ctx context.Context, r *gitx.Repo) (reset, error) {
		p, err := r.PreviewReset(ctx, cm.Hash)
		if err != nil {
			return reset{}, err
		}
		prefs, err := gitx.LoadIntegrationPrefs(dir)
		return reset{p, prefs.Reset}, err
	}, func(v reset) {
		var lines []string
		lines = append(lines, cm.Short+" · "+cm.Subject, fmt.Sprintf("%s · %d", locales.GitResetTracked(), v.p.TrackedChanges))
		for _, c := range v.p.Lost {
			lines = append(lines, c.Short+" · "+c.Subject)
		}
		if v.p.Truncated {
			lines = append(lines, locales.GitResultsTruncated())
		}
		label := locales.GitHistoryReset()
		w.askGitForm(gitForm{title: label, hint: strings.Join(lines, "\n"), accept: label, fields: []gitField{{label: locales.GitRefStrategy(), value: v.mode, choices: []string{"soft", "mixed", "hard"}}}, submit: func(a []string) {
			hard := a[0] == "hard"
			run := func() {
				w.gitMutation("reset", func(ctx context.Context, r *gitx.Repo) error {
					if err := gitx.RememberIntegrationOption(dir, "reset", a[0]); err != nil {
						return err
					}
					return r.ResetTo(ctx, v.p, a[0], hard)
				})
			}
			if hard {
				w.confirmGit(label, locales.GitResetHard()+"\n"+cm.Short, true, run)
			} else {
				run()
			}
		}})
	})
}
