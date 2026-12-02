package app

import (
	"context"
	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/locales"
	"github.com/egoist/mygo/ui"
	"slices"
	"strings"
)

type rebaseWorkspace struct {
	edit  *gitx.RebaseEditor
	list  ui.ListState
	stash bool
	rows  []gitx.RebaseRow
	draft gitx.RebaseDraft
}
type rebaseDrag struct {
	sha   string
	owner *rebaseWorkspace
}

var rebaseActions = []string{"pick", "reword", "edit", "squash", "fixup", "drop"}

func (w *Workbench) setRebaseAction(v *rebaseWorkspace, action string) {
	if err := v.edit.SetAction(action); err != nil {
		w.gitFailed(err, "rebase")
	}
	v.changed()
}
func (v *rebaseWorkspace) step(d int) {
	v.edit.StepSelection(d)
	v.changed()
	v.list.ScrollTo(v.edit.FocusedIndex(), ui.Start)
}
func (v *rebaseWorkspace) changed() { v.rows = v.edit.Rows(); v.draft = v.edit.Draft() }
func (w *Workbench) openRebase(base string, preset gitx.RebasePreset) {
	r := w.git.repo
	key := "rebase:" + base + ":" + preset.Kind + ":" + strings.Join(preset.SHAs, ",")
	w.showGitReview(key, locales.GitHistoryRebase(), func(ctx context.Context) (reviewResult, error) {
		e, err := r.OpenRebaseEditor(ctx, base, preset)
		if err != nil {
			return reviewResult{}, err
		}
		v := &rebaseWorkspace{edit: e}
		v.changed()
		return reviewResult{rebase: v}, nil
	})
	if t := w.activeTab(); t != nil {
		t.preview = false
	}
}
func (w *Workbench) rebaseWorkspaceView(c *ui.Context, p *theme.Palette, t *docTab, v *rebaseWorkspace) {
	e, draft := v.edit, v.draft
	rows := v.rows
	disabled := w.git.busy
	ui.Row(c).Padding(theme.Space4, theme.Space8).Gap(theme.Space6).Children(func() {
		ui.Text(c, locales.GitHistoryRebase()+" · "+draft.Plan.Branch).Grow(1).MinWidth(0).SingleLine().FontSize(theme.FontTitle).TextColor(p.Text)
		for _, d := range []int{-1, 1} {
			icon, label := icons.ArrowLeft, locales.GitRebaseEarlier()
			if d > 0 {
				icon, label = icons.ArrowRight, locales.GitRebaseLater()
			}
			action := "git.rebaseEarlier"
			if d > 0 {
				action = "git.rebaseLater"
			}
			IconButton{Icon: icon, Label: label, Keys: w.shortcut(action), Disabled: disabled || len(rows) == 0}.Build(c.Key(label)).OnClick(func() { v.step(d) })
		}
		b := IconButton{Icon: icons.Edit, Label: locales.GitRebaseAction(), Disabled: disabled || len(rows) == 0}.Build(c.Key("actions"))
		w.popupMenu(c, p, b, popupMenuOptions{ID: "rebase-actions", At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd}, func() []menuEntry {
			var out []menuEntry
			for _, act := range rebaseActions {
				out = append(out, menuEntry{Icon: icons.Commit, Label: actionNames["git.rebase."+act](), Shortcut: w.shortcut("git.rebase." + act).Text, Do: func() { w.setRebaseAction(v, act) }})
			}
			return out
		})
		idx := e.FocusedIndex()
		msg, canEdit := e.Message(idx)
		IconButton{Icon: icons.Signoff, Label: locales.GitRebaseMessage(), Disabled: disabled || !canEdit}.Build(c.Key("message")).OnClick(func() {
			label := locales.GitRebaseMessage()
			w.askGitForm(gitForm{title: label, accept: locales.ActionSave(), fields: []gitField{{label: locales.GitCommitMessage(), value: msg.Text, multiline: true}}, submit: func(a []string) { e.SetMessage(idx, a[0]); v.changed() }})
		})
	})
	if draft.Invalid != "" {
		ui.Text(c, rebaseReason(draft.Invalid)).Padding(theme.Space4, theme.Space8).TextColor(p.Text2).FontSize(theme.FontCaption)
	}
	v.list.Label = func(i int) string { return rows[i].Subject }
	v.list.Key = func(i int) any { return rows[i].Hash }
	v.list.DragRows = func(index []int) any {
		if disabled || len(index) == 0 {
			return nil
		}
		return rebaseDrag{rows[index[0]].Hash, v}
	}
	listTheme(c, p).Children(func() {
		list := ui.List(c.Key("rebase-rows"), &v.list, len(rows)).Grow(1).MinHeight(0).Label(locales.GitHistoryRebase())
		if list.Focused() && !disabled && len(rows) > 0 {
			if w.gitShortcut("git.rebaseEarlier", list.Shortcut) {
				v.step(-1)
			}
			if w.gitShortcut("git.rebaseLater", list.Shortcut) {
				v.step(1)
			}
			for _, act := range rebaseActions {
				if w.gitShortcut("git.rebase."+act, list.Shortcut) {
					w.setRebaseAction(v, act)
					break
				}
			}
		}
		list.Rows(func(row ui.ListRow) {
			i := row.Index
			r := rows[i]
			rc := row.Context
			line := ui.Row(rc).Height(theme.GitGraphRowHeight).Padding(0, theme.Space8).Gap(theme.Space6).Cursor(ui.CursorPointer).Label(r.Subject)
			if row.Hovered() {
				line.Background(p.Hover)
			}
			color := p.Text
			if r.Selected {
				line.Background(p.Select)
				color = p.AccentText
			}
			if moved, ok := ui.Drop[rebaseDrag](line); ok && moved.owner == v && !disabled {
				from := slices.IndexFunc(rows, func(r gitx.RebaseRow) bool { return r.Hash == moved.sha })
				if from >= 0 {
					if !rows[from].Selected {
						e.Select(from, false, false)
					}
					e.MoveSelection(i)
					v.changed()
				}
			}
			line.Children(func() {
				yes := r.Selected
				if ui.Checkbox(rc.Key("selected"), &yes, r.Short).Cursor(ui.CursorPointer).Changed() {
					e.Select(i, false, true)
					v.changed()
				}
				ui.Text(rc, r.Action).Font(theme.CodeFont).FontSize(theme.FontCaption).TextColor(p.Text2)
				ui.Text(rc, r.Subject).Grow(1).MinWidth(0).SingleLine().Tooltip(r.Subject).TextColor(color).FontSize(theme.FontUI)
				if r.Pushed {
					ui.Text(rc, locales.GitPushedMarker()).TextColor(p.Warning).FontSize(theme.FontCaption)
				}
				if len(r.Branches) > 0 {
					ui.Text(rc, strings.Join(r.Branches, ", ")).TextColor(p.Text2).FontSize(theme.FontCaption)
				}
			})
			if line.RowClicked() {
				mods := rc.Modifiers()
				e.Select(i, mods&ui.Shift != 0, mods&(ui.Ctrl|ui.Super) != 0)
				v.changed()
			}
		})
	})
	if draft.Plan.SupportsUpdateRefs {
		if ui.Checkbox(c.Key("refs"), &e.UpdateRefs, locales.GitRebaseRefs()).Cursor(ui.CursorPointer).Changed() {
			v.changed()
		}
	}
	if len(draft.StayingBranches) > 0 {
		ui.Text(c, locales.GitRebaseStaying()+" · "+strings.Join(draft.StayingBranches, ", ")).TextColor(p.Warning).FontSize(theme.FontCaption)
	}
	if draft.RewritesPushed {
		if ui.Checkbox(c.Key("pushed"), &e.ConfirmPushed, locales.GitRebasePushed()).Cursor(ui.CursorPointer).Changed() {
			v.changed()
		}
	}
	ui.Checkbox(c.Key("stash"), &v.stash, locales.GitRefSmartStash()).Cursor(ui.CursorPointer)
	ui.Row(c).Padding(theme.Space6, theme.Space8).Gap(theme.Space6).Children(func() {
		textButton(c.Key("cancel"), p, locales.ActionCancel(), buttonNormal).OnClick(func() {
			if e.Cancel() {
				w.closeTabs([]int{t.id})
			}
		})
		textButton(c.Key("preview"), p, locales.GitRebasePreview(), buttonNormal).OnClick(func() {
			gitReadUI(w, func(ctx context.Context, r *gitx.Repo) (string, error) { return draft.Preview(ctx, r) }, func(todo string) { w.ask = &askRequest{open: true, title: locales.GitRebasePreview(), body: todo} })
		})
		setButtonDisabled(textButton(c.Key("run"), p, locales.GitRebaseRun(), buttonDanger), disabled || draft.Invalid != "").OnClick(func() {
			stash := v.stash
			gitReadUI(w, func(ctx context.Context, r *gitx.Repo) (string, error) { return draft.Preview(ctx, r) }, func(todo string) {
				if !w.hasTab(t) {
					return
				}
				w.confirmGit(locales.GitRebaseRun(), todo, true, func() {
					if !w.hasTab(t) {
						return
					}
					var result gitx.IntegrationResult
					w.mutateGitThen(func(ctx context.Context, r *gitx.Repo) error {
						var err error
						result, err = draft.Run(ctx, r, stash)
						return err
					}, func(err error) {
						w.gitFailed(err, "rebase")
						if err == nil || result.Open {
							w.closeTabs([]int{t.id})
						}
					})
				})
			})
		})
	})
}
func rebaseReason(id string) string {
	switch id {
	case "detached":
		return locales.GitRefReasonDetached()
	case "not-ancestor":
		return locales.GitHistoryReasonChain()
	case "too-many":
		return locales.GitRebaseTooMany()
	case "merge-commit":
		return locales.GitHistoryReasonMerge()
	case "empty":
		return locales.GitRebaseEmpty()
	case "missing-message", "invalid-message", "misplaced-message":
		return locales.GitRebaseMissing()
	case "leading-squash":
		return locales.GitRebaseLeading()
	case "unchanged":
		return locales.GitRebaseUnchanged()
	case "confirmPushed":
		return locales.GitRebasePushed()
	default:
		return locales.GitRebaseInvalid()
	}
}

func (w *Workbench) activeRebase() *rebaseWorkspace {
	t := w.activeTab()
	if t == nil || t.review == nil || t.review.repo != w.git.repo || w.git.busy || t.review.busy {
		return nil
	}
	return t.review.result.rebase
}
