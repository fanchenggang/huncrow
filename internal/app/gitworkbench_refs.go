package app

import (
	"slices"
	"strings"

	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/locales"
	"github.com/egoist/mygo/ui"
)

type deskRefRow struct {
	key, name, note string
	depth           int
	folder          bool
	ref             browserRef
}
type deskRefs struct {
	all        []browserRef
	rows       []deskRefRow
	folded     map[string]bool
	query, err string
	gen        uint64
	list       ui.ListState
}

func (w *Workbench) loadDeskRefs(t *docTab) {
	d, r := t.desk, t.review.repo
	ctx := w.git.ctx
	if r != w.git.repo || ctx == nil {
		return
	}
	d.refs.gen++
	gen := d.refs.gen
	go func() {
		branches, err := r.Branches(ctx)
		var refs []browserRef
		for _, b := range branches {
			k, prefix := gitx.RefLocal, "refs/heads/"
			if b.Remote {
				k, prefix = gitx.RefRemote, "refs/remotes/"
			}
			refs = append(refs, browserRef{gitx.CommitRef{Name: b.Name, Kind: k}, prefix + b.Name, b.Commit, b.Subject, b.Upstream})
		}
		if err == nil {
			var tags []gitx.Tag
			tags, err = r.Tags(ctx)
			for _, tag := range tags {
				refs = append(refs, browserRef{gitx.CommitRef{Name: tag.Name, Kind: gitx.RefTag}, "refs/tags/" + tag.Name, tag.Commit, tag.Subject, ""})
			}
		}
		slices.SortFunc(refs, func(a, b browserRef) int { return strings.Compare(a.full, b.full) })
		w.updateLive(func() {
			if !w.hasTab(t) || t.desk != d || w.git.repo != r || d.refs.gen != gen {
				return
			}
			if err != nil {
				d.refs.err = gitMessage(err)
				return
			}
			d.refs.err = ""
			d.refs.all = refs
			d.refs.rebuild()
		})
	}()
}

func (d *deskRefs) rebuild() {
	rows := d.rows[:0]
	query := strings.ToLower(strings.TrimSpace(d.query))
	groups := map[string]bool{}
	for _, ref := range d.all {
		if query != "" && !strings.Contains(strings.ToLower(ref.Name), query) {
			continue
		}
		label := locales.GitRefLocal()
		if ref.Kind == gitx.RefRemote {
			label = locales.GitRefRemote()
		} else if ref.Kind == gitx.RefTag {
			label = locales.GitRefTagGroup()
		}
		key := strings.TrimSuffix(ref.full, ref.Name)
		parts := strings.Split(ref.Name, "/")
		hidden := false
		for i := range parts {
			if !groups[key] {
				groups[key] = true
				rows = append(rows, deskRefRow{key: key, name: label, depth: i, folder: true})
			}
			if d.folded[key] && query == "" {
				hidden = true
				break
			}
			key += parts[i] + "/"
			label = parts[i]
		}
		if !hidden {
			rows = append(rows, deskRefRow{key: ref.full, name: parts[len(parts)-1], note: ref.upstream, depth: len(parts), ref: ref})
		}
	}
	d.rows = rows
}

func (w *Workbench) deskBranchTree(c *ui.Context, p *theme.Palette, t *docTab) {
	d := &t.desk.refs
	l := &t.desk.log
	ui.Column(c).Padding(theme.Space6).AlignItems(ui.Stretch).Children(func() {
		in := ui.TextInputBase(c.Key("branch-search"), &d.query).Height(theme.GitGroupHeight)
		styleHistoryField(in, p, locales.GitDeskSearchRefs())
		in.OnChange(func() { d.rebuild(); d.list.ScrollTo(0, ui.Start) })
	})
	if d.err != "" {
		ui.Text(c, d.err).TextColor(p.Deleted).FontSize(theme.FontCaption)
	}
	ui.Row(c).Padding(0, theme.Space4).Gap(theme.Space4).Children(func() {
		deskChoice(c.Key("all"), p, locales.GitGraphScopeAll(), len(l.filter.Branches) == 0).OnClick(func() { f := l.filter; f.Branches = nil; w.filterDeskLog(t, f) })
		deskChoice(c.Key("head"), p, "HEAD", slices.Contains(l.filter.Branches, "HEAD")).OnClick(func() { f := l.filter; f.Branches = []string{"HEAD"}; w.filterDeskLog(t, f) })
	})
	rows := d.rows
	d.list.Key = func(i int) any { return rows[i].key }
	d.list.Label = func(i int) string { return rows[i].name }
	activate := func(r deskRefRow) {
		if r.folder {
			if d.folded == nil {
				d.folded = map[string]bool{}
			}
			d.folded[r.key] = !d.folded[r.key]
			d.rebuild()
		} else {
			f := l.filter
			f.Branches = []string{r.ref.full}
			w.filterDeskLog(t, f)
		}
	}
	selected := keyboardRows(&d.list)
	listTheme(c, p).Children(func() {
		list := ui.List(c.Key("ref-tree"), &d.list, len(rows)).Grow(1).MinHeight(0).Label(locales.GitDeskBranches())
		if list.Focused() && list.Shortcut(0, ui.KeyEnter) && *selected >= 0 && *selected < len(rows) {
			activate(rows[*selected])
		}
		list.Rows(func(item ui.ListRow) {
			r := rows[item.Index]
			rc := item.Context
			e := ui.Row(rc).Height(theme.GitRowHeight).Padding(0, theme.Space4, 0, theme.Space6+float32(r.depth)*theme.Space10).Gap(theme.Space4).Cursor(ui.CursorPointer).Tooltip(r.key)
			color := p.Text
			if slices.Contains(l.filter.Branches, r.key) {
				e.Background(p.Select)
				color = p.AccentText
			} else if item.Hovered() {
				e.Background(p.Hover)
			}
			e.Children(func() {
				icon := icons.Branch
				if r.folder {
					icon = icons.ChevronDown
					if d.folded[r.key] && d.query == "" {
						icon = icons.ChevronRight
					}
				} else if r.ref.Kind == gitx.RefTag {
					icon = icons.KindField
				}
				ui.Icon(rc, icon).FontSize(theme.IconSmall).TextColor(p.Text3).Shrink(0)
				label := ui.Text(rc, r.name).SingleLine().MinWidth(0).FontSize(theme.FontUI).TextColor(color)
				if r.ref.Kind == gitx.RefLocal && r.ref.Name == w.git.status.Branch {
					label.FontWeight(theme.WeightSemibold)
				}
				if r.note != "" {
					ui.Text(rc, r.note).SingleLine().MinWidth(0).FontSize(theme.FontCaption).TextColor(p.Text3)
				}
			})
			if e.RowClicked() {
				activate(r)
			}
			if !r.folder {
				w.contextMenu(e, func() []menuEntry {
					op := w.git.operation
					opts := gitx.RefActionOptions{Operation: op, Writable: !w.git.busy, Remotes: true, Worktrees: true, CurrentBranch: w.git.status.Branch, Upstream: r.ref.upstream}
					return w.refMenu(gitx.RefActions(r.ref.CommitRef, opts), r.ref, op)
				})
			}
		})
	})
}
