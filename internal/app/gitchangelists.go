package app

import (
	"maps"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/locales"
)

type changelistPanel struct {
	open, busy, again bool
	renameFocus       bool
	deleting          string
	view, name, err   string
	state             gitx.ChangelistState
	paths             []string
	files             ui.ListState
	groups            ui.ListState
	collapsed         map[string]bool
	groupRows         []changelistRow
	members           map[string][]gitx.FileStatus
}

func (w *Workbench) syncChangelists(force bool) {
	g := &w.git
	if g.repo == nil || g.ctx == nil || w.stateDir() == "" {
		return
	}
	d := &g.changelists
	paths := make([]string, 0, len(g.status.Files))
	for _, f := range g.status.Files {
		paths = append(paths, f.Path)
	}
	if !force && d.paths != nil && slices.Equal(paths, d.paths) {
		return
	}
	if d.busy {
		d.again = true
		return
	}
	d.paths = paths
	w.editChangelists(func(s *gitx.ChangelistState) error { return s.Sync(paths) }, nil)
}

func (w *Workbench) editChangelists(edit func(*gitx.ChangelistState) error, done func()) {
	g := &w.git
	d := &g.changelists
	if g.repo == nil || d.busy {
		return
	}
	repo, gen, ctx, dir := g.repo, g.gen, g.ctx, w.stateDir()
	d.busy = true
	go func() {
		next, err := repo.EditChangelists(ctx, dir, edit)
		w.update(func() {
			if gen != g.gen {
				return
			}
			d.busy = false
			if err != nil {
				d.err = gitMessage(err)
				d.paths = nil
			} else {
				d.state = next
				d.rebuildGroups(g.status.Files)
				d.err = ""
				if done != nil {
					done()
				}
				if !slices.ContainsFunc(next.Lists, func(l gitx.Changelist) bool { return l.ID == d.view }) {
					d.view = next.Active
				}
			}
			if d.again {
				d.again = false
				w.syncChangelists(true)
			}
		})
	}()
}

func (d *changelistPanel) nameOf(id string) string {
	if id == gitx.DefaultChangelist {
		return locales.GitDefaultChangelist()
	}
	for _, list := range d.state.Lists {
		if list.ID == id {
			return list.Name
		}
	}
	return ""
}

func (w *Workbench) changelistsDialog(c *ui.Context, p *theme.Palette) {
	d := &w.git.changelists
	if !d.open {
		return
	}
	ui.DialogBase(c.Key("git-changelist-dialog"), &d.open, func(backdrop, panel ui.Element) {
		backdrop.Background(p.Shadow.Alpha(theme.ScrimAlpha))
		theme.ShadowDialog.On(panel, p).Width(theme.SetupDialogWidth).MaxWidthPercent(theme.SetupDialogMaxWidthPercent).Padding(theme.Space16).Gap(theme.Space8).
			Radius(theme.RadiusXL).Background(p.Elev).Border(theme.Hairline, p.Line).AlignItems(ui.Stretch).Label(locales.GitChangelists())
		panel.Children(func() {
			ui.Text(c, locales.GitChangelists()).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(p.Text)
			if d.err != "" {
				ui.Text(c, d.err).FontSize(theme.FontUI).TextColor(p.Deleted)
				textButton(c.Key("retry"), p, locales.GitGraphRefresh(), buttonNormal).OnClick(func() { w.syncChangelists(true) })
			}
			if d.state.Assignment != nil {
				w.changelistControls(c, p)
			}
			ui.Row(c).Children(func() {
				ui.Spacer(c)
				textButton(c.Key("close"), p, locales.ActionClose(), buttonNormal).OnClick(func() { d.open = false; d.deleting = ""; d.renameFocus = false })
			})
		})
	})
}

func (w *Workbench) changelistControls(c *ui.Context, p *theme.Palette) {
	g := &w.git
	d := &g.changelists
	var ids []string
	for _, list := range d.state.Lists {
		ids = append(ids, list.ID)
	}
	ui.Row(c).Gap(theme.Space8).Children(func() {
		old := d.view
		trigger := selectControl(c.Key("list"), p, locales.GitCurrentChangelist(d.nameOf(d.view)), &d.view, ids, d.nameOf, d.busy)
		if !d.renameFocus && d.deleting == "" {
			trigger.AutoFocus()
		}
		if trigger.Changed() || old != d.view {
			d.deleting = ""
			d.files.ScrollTo(0, ui.Start)
		}
		active := d.view == d.state.Active
		label := locales.GitMakeActive()
		if active {
			label = locales.GitActiveChangelist()
		}
		id := d.view
		setButtonDisabled(textButton(c.Key("active"), p, label, buttonNormal), d.busy || active).OnClick(func() {
			w.editChangelists(func(s *gitx.ChangelistState) error { return s.SetActive(id) }, nil)
		})
	})
	id := d.view
	ui.Row(c).Gap(theme.Space6).Children(func() {
		input := ui.TextInputBase(c.Key("changelist-name"), &d.name).Grow(1).MinWidth(0).Height(theme.ButtonHeight)
		if d.renameFocus {
			input.AutoFocus()
		}
		input.Padding(theme.Space6).Background(p.Base).Border(theme.Hairline, p.Line).Radius(theme.RadiusM).
			TextColor(p.Text).Label(locales.GitChangelistName()).Placeholder(locales.GitChangelistName()).PlaceholderColor(p.Text3)
		name := strings.TrimSpace(d.name)
		IconButton{Icon: icons.Add, Label: locales.GitAddChangelist(), Disabled: d.busy || name == ""}.Build(c.Key("add")).OnClick(func() {
			var created string
			w.editChangelists(func(s *gitx.ChangelistState) error {
				var err error
				created, err = s.Add(name)
				return err
			}, func() {
				d.view, d.name = created, ""
			})
		})
		IconButton{Icon: icons.Edit, Label: locales.ActionRename(), Disabled: d.busy || name == "" || id == gitx.DefaultChangelist}.Build(c.Key("rename")).OnClick(func() {
			w.editChangelists(func(s *gitx.ChangelistState) error { return s.Rename(id, name) }, func() { d.name = "" })
		})
		IconButton{Icon: icons.Delete, Label: locales.ActionDelete(), Danger: true, Disabled: d.busy || id == gitx.DefaultChangelist}.Build(c.Key("remove")).OnClick(func() { d.deleting = id })
	})
	if target := d.deleting; target != "" {
		ui.Text(c, locales.GitRemoveChangelist(d.nameOf(target))).FontSize(theme.FontUI).TextColor(p.Text)
		ui.Row(c).Gap(theme.Space6).Children(func() {
			textButton(c.Key("cancel-remove"), p, locales.ActionCancel(), buttonNormal).AutoFocus().OnClick(func() { d.deleting = "" })
			setButtonDisabled(textButton(c.Key("confirm-remove"), p, locales.ActionDelete(), buttonDanger), d.busy).OnClick(func() {
				w.editChangelists(func(s *gitx.ChangelistState) error { return s.Remove(target) }, func() { d.deleting = "" })
			})
		})
	}
	members := d.members[id]
	all := groupCheck(g.selectedFiles, members) == ui.CheckOn
	ui.Row(c).Gap(theme.Space6).Children(func() {
		label := locales.GitSelectChangelist()
		if all && len(members) > 0 {
			label = locales.GitDeselectChangelist()
		}
		setButtonDisabled(textButton(c.Key("select-list"), p, label, buttonNormal), g.busy || d.busy || len(members) == 0).OnClick(func() {
			g.selectGroup(members, !all)
		})
		setButtonDisabled(textButton(c.Key("move-selected"), p, locales.GitMoveChangelist(len(g.selectedFiles)), buttonNormal), d.busy || len(g.selectedFiles) == 0).OnClick(func() {
			paths := slices.Sorted(maps.Keys(g.selectedFiles))
			w.editChangelists(func(s *gitx.ChangelistState) error { return s.Move(paths, id) }, nil)
		})
	})
	d.files.Key = func(i int) any { return members[i].Path }
	d.files.Label = func(i int) string { return members[i].Path }
	ui.List(c.Key("members"), &d.files, len(members)).Height(theme.DialogListMax).Label(d.nameOf(id)).Rows(func(row ui.ListRow) {
		f := members[row.Index]
		ui.Row(row.Context).Height(theme.GitRowHeight).Gap(theme.Space6).Children(func() {
			w.selectionBox(row.Context, p, f)
			ui.Text(row.Context, f.Path).SingleLine().Tooltip(f.Path).FontSize(theme.FontUI).TextColor(p.Text)
		})
	})
}
