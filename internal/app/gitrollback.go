package app

import (
	"context"
	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/locales"
	"github.com/egoist/mygo/ui"
	"slices"
)

type rollbackDialog struct {
	open      bool
	files     []gitx.FileStatus
	confirmed map[string]bool
	list      ui.ListState
}

func (w *Workbench) changeActions(paths []string) []menuEntry {
	g := &w.git
	untracked := slices.DeleteFunc(slices.Clone(paths), func(path string) bool { return g.byRel[path].Index != '?' })
	return []menuEntry{
		{Icon: icons.Files, Label: locales.GitShelveSelected(), Disabled: g.busy || len(paths) == 0, Do: func() { w.shelveForm(paths) }},
		{Icon: icons.Recent, Label: locales.GitStashSelected(), Disabled: g.busy || len(paths) == 0, Do: func() { w.stashForm(paths) }},
		{Icon: icons.Discard, Label: locales.GitRollbackSelected(), Danger: true, Disabled: g.busy || len(paths) == 0, Do: func() {
			d := &rollbackDialog{open: true, confirmed: map[string]bool{}}
			for _, path := range paths {
				if f, ok := g.byRel[path]; ok && !f.Conflict {
					d.files = append(d.files, f)
				}
			}
			g.rollback = d
		}},
		{Icon: icons.Add, Label: locales.GitTrackSelected(), Disabled: g.busy || len(untracked) == 0, Do: func() {
			g.busy = true
			w.gitWrite(func(ctx context.Context, r *gitx.Repo) error { return r.AddToVCS(ctx, untracked...) }, func(err error) {
				g.busy = false
				if err != nil {
					w.gitFailed(err, "add")
				} else {
					w.toast(locales.GitTrackedFiles(len(untracked)))
				}
			})
		}},
	}
}

func (w *Workbench) rollbackDialog(c *ui.Context, p *theme.Palette) {
	d := w.git.rollback
	if d == nil || !d.open {
		return
	}
	ui.DialogBase(c.Key("git-rollback"), &d.open, func(backdrop, panel ui.Element) {
		backdrop.Background(p.Shadow.Alpha(theme.ScrimAlpha))
		theme.ShadowDialog.On(panel, p).Width(theme.SetupDialogWidth).MaxWidthPercent(theme.SetupDialogMaxWidthPercent).Padding(theme.Space16).Gap(theme.Space8).
			Radius(theme.RadiusXL).Background(p.Elev).Border(theme.Hairline, p.Line).AlignItems(ui.Stretch).Role(ui.RoleAlertDialog).Label(locales.GitRollbackSelected())
		panel.Children(func() {
			ui.Text(c, locales.GitRollbackSelected()).FontSize(theme.FontTitle).TextColor(p.Text)
			ui.Text(c, locales.GitRollbackHint()).FontSize(theme.FontUI).TextColor(p.Text2)
			d.list.Key = func(i int) any { return d.files[i].Path }
			d.list.Label = func(i int) string { return d.files[i].Path }
			ui.List(c.Key("rollback-files"), &d.list, len(d.files)).Height(theme.DialogListMax).Label(locales.GitRollbackSelected()).Rows(func(row ui.ListRow) {
				f := d.files[row.Index]
				rc := row.Context
				if f.Index == '?' {
					yes := d.confirmed[f.Path]
					b := ui.Checkbox(rc.Key("remove-untracked"), &yes, locales.GitRollbackUntracked(f.Path)).Cursor(ui.CursorPointer)
					if b.Changed() {
						d.confirmed[f.Path] = yes
					}
					return
				}
				label := f.Path
				if f.Index != '.' {
					label = locales.GitRollbackStagedFile(f.Path)
				}
				ui.Text(rc, label).FontSize(theme.FontUI).TextColor(p.Text2).SingleLine().Tooltip(label)
			})
			ui.Row(c).Gap(theme.Space6).Children(func() {
				ui.Spacer(c)
				textButton(c.Key("cancel"), p, locales.ActionCancel(), buttonNormal).AutoFocus().OnClick(func() { d.open = false })
				textButton(c.Key("rollback"), p, locales.GitRollbackSelected(), buttonDanger).OnClick(func() { w.submitRollback(d) })
			})
		})
	})
}

func (w *Workbench) submitRollback(d *rollbackDialog) {
	g := &w.git
	if g.rollback != d || g.busy {
		return
	}
	g.rollback = nil
	g.busy = true
	var paths, confirmed []string
	for _, f := range d.files {
		paths = append(paths, f.Path)
		if d.confirmed[f.Path] {
			confirmed = append(confirmed, f.Path)
		}
	}
	var res gitx.RollbackResult
	w.gitWrite(func(ctx context.Context, r *gitx.Repo) error {
		var err error
		res, err = r.Rollback(ctx, paths, confirmed)
		return err
	}, func(err error) {
		g.busy = false
		for _, path := range paths {
			if tab := w.tabFor(g.absPath(path)); tab != nil {
				w.check(tab)
			}
		}
		msg := locales.GitRollbackResult(len(res.Restored), len(res.Deleted), len(res.KeptStaged), len(res.Skipped))
		if err != nil {
			w.gitFailed(err, "restore")
		}
		if !res.Undo.Empty() {
			gen := g.gen
			w.toastAction(msg, locales.ActionUndo(), func() {
				if gen == g.gen {
					w.restore(res.Undo)
				}
			})
		} else if err == nil {
			w.toast(msg)
		}
	})
}
