package app

import (
	"maps"
	"slices"
	"strconv"

	"github.com/egoist/mygo/ui"

	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/locales"
)

type changelistRow struct {
	id     string
	header bool
	file   gitx.FileStatus
}

type changelistDrag []string

func (d *changelistPanel) rebuildGroups(files []gitx.FileStatus) {
	d.members = make(map[string][]gitx.FileStatus, len(d.state.Lists))
	for _, f := range files {
		if !f.Conflict {
			id := d.state.ListOf(f.Path)
			d.members[id] = append(d.members[id], f)
		}
	}
	d.rebuildGroupRows()
}

func (d *changelistPanel) rebuildGroupRows() {
	d.groupRows = nil
	lists := d.state.Lists
	if len(lists) == 0 {
		lists = []gitx.Changelist{{ID: gitx.DefaultChangelist}}
	}
	for _, list := range lists {
		d.groupRows = append(d.groupRows, changelistRow{id: list.ID, header: true})
		if !d.collapsed[list.ID] {
			for _, f := range d.members[list.ID] {
				d.groupRows = append(d.groupRows, changelistRow{id: list.ID, file: f})
			}
		}
	}
}

func (d *changelistPanel) toggleGroup(id string) {
	if d.collapsed == nil {
		d.collapsed = make(map[string]bool)
	}
	d.collapsed[id] = !d.collapsed[id]
	d.rebuildGroupRows()
}

func groupCheck(selected map[string]bool, members []gitx.FileStatus) ui.CheckState {
	var count int
	for _, f := range members {
		if selected[f.Path] {
			count++
		}
	}
	switch {
	case count == 0:
		return ui.CheckOff
	case count == len(members):
		return ui.CheckOn
	default:
		return ui.CheckMixed
	}
}

func (g *gitState) selectGroup(members []gitx.FileStatus, selectAll bool) {
	if g.selectedFiles == nil {
		g.selectedFiles = make(map[string]bool)
	}
	for _, f := range members {
		if selectAll {
			g.selectedFiles[f.Path] = true
		} else {
			delete(g.selectedFiles, f.Path)
		}
	}
}

func (w *Workbench) changedFileMenu(f gitx.FileStatus) []menuEntry {
	g := &w.git
	moves := make([]menuEntry, 0, len(g.changelists.state.Lists))
	for _, list := range g.changelists.state.Lists {
		current := list.ID == g.changelists.state.ListOf(f.Path)
		moves = append(moves, menuEntry{Label: g.changelists.nameOf(list.ID), Checked: current, Disabled: current, Do: func() { w.moveGroupFiles([]string{f.Path}, list.ID) }})
	}
	return append(append([]menuEntry{

		{Icon: icons.FolderOpen, Label: locales.GitMoveToChangelist(), Disabled: g.changelists.busy || len(moves) < 2, Sub: moves},
	}, w.changeActions([]string{f.Path})...), w.fileGitActions(g.absPath(f.Path))...)
}

func (w *Workbench) moveGroupFiles(paths []string, id string) {
	w.editChangelists(func(s *gitx.ChangelistState) error { return s.Move(paths, id) }, nil)
}

func (w *Workbench) groupedChanges(c *ui.Context, p *theme.Palette) {
	g := &w.git
	d := &g.changelists
	if d.err != "" {
		ui.Text(c, d.err).FontSize(theme.FontCaption).TextColor(p.Deleted).SingleLine().Tooltip(d.err)
	}
	rows := d.groupRows
	selected := keyboardRows(&d.groups)
	d.groups.Key = func(i int) any {
		r := rows[i]
		if r.header {
			return "list:" + r.id
		}
		return "file:" + r.file.Path
	}
	d.groups.Label = func(i int) string {
		r := rows[i]
		if r.header {
			return d.nameOf(r.id)
		}
		return r.file.Path
	}
	d.groups.DragRows = func(indices []int) any {
		if d.busy {
			return nil
		}
		var paths changelistDrag
		for _, i := range indices {
			if i < 0 || i >= len(rows) || rows[i].header {
				continue
			}
			file := rows[i].file.Path
			if g.selectedFiles[file] {
				return changelistDrag(slices.Sorted(maps.Keys(g.selectedFiles)))
			}
			paths = append(paths, file)
		}
		if len(paths) == 0 {
			return nil
		}
		return paths
	}
	listTheme(c, p).Children(func() {
		list := ui.List(c.Key("git-grouped-files"), &d.groups, len(rows)).Grow(1).MinHeight(0).Padding(0, theme.ScrollbarGutter, theme.Space4, theme.Space6).
			Label(locales.GitChangelists())
		if g.revealChange != "" {
			for i, r := range rows {
				if !r.header && r.file.Path == g.revealChange {
					d.groups.Choose(i)
					d.groups.ScrollTo(i, ui.Start)
					d.groups.Focus(c)
					g.revealChange = ""
					break
				}
			}
		}
		if list.Focused() && list.Shortcut(0, ui.KeyEnter) && *selected >= 0 && *selected < len(rows) {
			r := rows[*selected]
			if r.header {
				d.toggleGroup(r.id)
			} else {
				w.openGitFileDiff(r.file)
			}
		}
		list.Rows(func(row ui.ListRow) {
			r := rows[row.Index]
			if r.header {
				w.changelistHeader(row, p, r.id)
			} else {
				w.gitFileRow(row, p, r.file)
			}
		})
	})
}

func (w *Workbench) changelistHeader(row ui.ListRow, p *theme.Palette, id string) {
	c := row.Context
	g := &w.git
	d := &g.changelists
	name := d.nameOf(id)
	members := d.members[id]
	e := ui.Row(c).Height(theme.GitGroupHeight).Gap(theme.Space6).Padding(0, theme.Space6).Radius(theme.RadiusS).
		Cursor(ui.CursorPointer).Label(name).Expanded(!d.collapsed[id])
	if row.Hovered() {
		e.Background(p.Hover)
	}
	if _, over := ui.DragOver[changelistDrag](e); over && !d.busy {
		e.Background(p.Select)
	}
	if moved, dropped := ui.Drop[changelistDrag](e); dropped && !d.busy {
		w.moveGroupFiles(moved, id)
	}
	e.Children(func() {
		chevron := icons.ChevronDown
		if d.collapsed[id] {
			chevron = icons.ChevronRight
		}
		ui.Icon(c, chevron).FontSize(theme.TreeChevron).TextColor(p.Text3)
		check := groupCheck(g.selectedFiles, members)
		disabled := g.busy || len(members) == 0
		box := ui.CheckboxStateBase(c.Key("group-selection"), &check).Size(theme.CheckSize, theme.CheckSize).Shrink(0).Center().
			Radius(theme.RadiusCheck).Border(theme.CheckBorder, p.Text3).Label(locales.GitSelectGroup(name)).Disabled(disabled)
		if disabled {
			box.Cursor(ui.CursorDefault)
		} else {
			box.Cursor(ui.CursorPointer)
		}
		if check != ui.CheckOff {
			icon := icons.Check
			if check == ui.CheckMixed {
				icon = icons.Minus
			}
			box.Background(p.Accent).BorderColor(p.Accent).Children(func() { ui.Icon(c, icon).FontSize(theme.CheckIcon).TextColor(p.OnAccent) })
		}
		if box.Changed() {
			g.selectGroup(members, check == ui.CheckOn)
		}
		color := p.Text2
		if row.Selected() {
			color = p.AccentText
		}
		ui.Text(c, name).Grow(1).MinWidth(0).SingleLine().TextColor(color).FontSize(theme.FontUI).FontWeight(theme.WeightSemibold)
		if id == d.state.Active {
			ui.Icon(c, icons.Check).FontSize(theme.IconSmall).TextColor(p.AccentText).Label(locales.GitActiveChangelist()).Tooltip(locales.GitActiveChangelist())
		}
		ui.Text(c, strconv.Itoa(len(members))).SingleLine().TextColor(p.Text3).FontSize(theme.FontCount)
	})
	if e.RowClicked() {
		d.toggleGroup(id)
	}
	w.contextMenu(e, func() []menuEntry {
		return []menuEntry{
			{Icon: icons.Check, Label: locales.GitMakeActive(), Disabled: d.busy || id == d.state.Active, Do: func() { w.editChangelists(func(s *gitx.ChangelistState) error { return s.SetActive(id) }, nil) }},
			{Icon: icons.Edit, Label: locales.ActionRename(), Disabled: d.busy || id == gitx.DefaultChangelist, Do: func() {
				d.view, d.name, d.deleting = id, name, ""
				d.open, d.renameFocus = true, true
			}},
			{Icon: icons.Delete, Label: locales.ActionDelete(), Danger: true, Disabled: d.busy || id == gitx.DefaultChangelist, Do: func() {
				repo := g.repo
				w.ask = &askRequest{open: true, title: locales.ActionDelete(), body: locales.GitRemoveChangelist(name), confirm: locales.ActionDelete(), danger: true, do: func() {
					if g.repo == repo {
						w.editChangelists(func(s *gitx.ChangelistState) error { return s.Remove(id) }, nil)
					}
				}}
			}},
			{Icon: icons.FolderOpen, Label: locales.GitChangelists(), Do: func() { d.open = true; d.view = id }},
		}
	})
}
