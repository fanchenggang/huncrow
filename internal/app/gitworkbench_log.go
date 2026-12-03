package app

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/locales"
	"github.com/egoist/mygo/ui"
)

type deskLog struct {
	filter                   gitx.LogFilter
	commits                  []gitx.LogCommit
	graph                    []gitx.GraphRow
	lanes                    gitx.GraphState
	next                     *gitx.LogCursor
	gen                      uint64
	cancel                   context.CancelFunc
	busy                     bool
	err                      string
	list                     ui.ListState
	selected                 ui.Selection[string]
	detailWidth, branchWidth float32
	hideRefs                 bool
	showNarrowRefs           bool
	jump                     string
}

func (w *Workbench) loadDeskLog(t *docTab, reset bool) {
	d, repo := t.desk, t.review.repo
	l := &d.log
	if repo != w.git.repo || w.git.ctx == nil || !reset && (l.next == nil || l.busy) {
		return
	}
	if l.cancel != nil {
		l.cancel()
	}
	ctx, cancel := context.WithCancel(w.git.ctx)
	l.cancel = cancel
	l.gen++
	gen := l.gen
	l.busy, l.err = true, ""
	opts := gitx.LogOptions{Scope: gitx.LogAll, Limit: w.set.GitLogPageSize, Filter: l.filter}
	if !reset {
		opts.Cursor = l.next
	}
	go func() {
		defer cancel()
		res, err := repo.Log(ctx, opts)
		w.updateLive(func() {
			if !w.hasTab(t) || t.desk != d || repo != w.git.repo || gen != l.gen {
				return
			}
			l.busy, l.cancel = false, nil
			if err != nil {
				l.err = gitMessage(err)
				l.jump = ""
				return
			}
			if reset {
				l.commits, l.graph, l.lanes = nil, nil, gitx.GraphState{}
			}
			l.commits = append(l.commits, res.Commits...)
			l.next = res.Next
			if !historyRowsFiltered(opts.Filter) {
				rows, state := l.lanes.Append(res.Commits)
				l.graph, l.lanes = append(l.graph, rows...), state
			}
			if reset {
				index := 0
				if t.commit != nil {
					index = slices.IndexFunc(l.commits, func(cm gitx.LogCommit) bool { return cm.Hash == t.commit.commit.Hash })
					index = max(0, index)
				}
				selected := keyboardRows(&l.list)
				if len(l.commits) == 0 {
					t.commit = nil
					*selected = -1
					l.selected.Clear()
					w.continueDeskJump(t)
					return
				}
				*selected = index
				l.selected.Clear()
				l.selected.Add(l.commits[index].Hash)
				w.inspectDeskCommit(t, l.commits[index])
			}
			w.continueDeskJump(t)
		})
	}()
}

func (w *Workbench) jumpDeskLog(t *docTab, target string) {
	if !w.hasTab(t) || t.review.repo != w.git.repo {
		return
	}
	w.selectDeskPage(t, "log")
	t.desk.log.jump = strings.TrimSpace(target)
	w.continueDeskJump(t)
}

func (w *Workbench) continueDeskJump(t *docTab) {
	l := &t.desk.log
	if l.jump == "" || l.busy {
		return
	}
	for i, cm := range l.commits {
		if matchesLogTarget(cm, l.jump) {
			l.jump = ""
			*keyboardRows(&l.list) = i
			l.selected.Clear()
			l.selected.Add(cm.Hash)
			l.list.ScrollTo(i, ui.Center)
			w.inspectDeskCommit(t, cm)
			return
		}
	}
	const jumpLimit = 2000
	if l.next != nil && len(l.commits) < jumpLimit {
		w.loadDeskLog(t, false)
		return
	}
	w.toast(locales.GitJumpNotFound() + " · " + l.jump)
	l.jump = ""
}

func (w *Workbench) filterDeskLog(t *docTab, f gitx.LogFilter) {
	l := &t.desk.log
	if !slices.Equal(f.Branches, l.filter.Branches) {
		*keyboardRows(&t.desk.refs.list) = -1
	}
	l.jump = ""
	l.filter = f
	l.commits, l.graph, l.next = nil, nil, nil
	l.selected.Clear()
	*keyboardRows(&l.list) = -1
	l.list.ScrollTo(0, ui.Start)
	t.commit = nil
	w.loadDeskLog(t, true)
}

func (w *Workbench) deskLogArea(c *ui.Context, p *theme.Palette, t *docTab, width float32) {
	l := &t.desk.log
	w.deskFilterBar(c, p, t, width)
	wide := width >= theme.GitDeskWide
	ui.Row(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
		if width >= theme.GitDeskShowRefs && !l.hideRefs || width < theme.GitDeskShowRefs && l.showNarrowRefs {
			if l.branchWidth == 0 {
				l.branchWidth = theme.GitDeskRefWidth
			}
			s := Splitter{Value: &l.branchWidth, Min: theme.GitDeskRefMin, Max: min(theme.LeftPanelMax, width*theme.GitDeskRefShare), Reset: theme.GitDeskRefWidth, Label: locales.ResizeLeftPanel()}
			ui.Column(c).Width(s.Size()).Shrink(0).Clip().AlignItems(ui.Stretch).Children(func() { w.deskBranchTree(c, p, t) })
			s.Build(c.Key("desk-ref-split"))
		}
		ui.Column(c).Grow(1).MinHeight(0).MinWidth(0).Clip().AlignItems(ui.Stretch).Children(func() {
			w.deskCommitList(c, p, t)
			if !wide && t.commit != nil {
				ui.Column(c).Height(theme.GitDeskDetailHeight).Clip().AlignItems(ui.Stretch).BorderWidth(theme.Hairline, 0, 0, 0).BorderColor(p.Line).Children(func() { w.commitArea(c, p, t) })
			}
		})
		if wide {
			if l.detailWidth == 0 {
				l.detailWidth = theme.GitDeskDetailWidth
			}
			s := Splitter{Value: &l.detailWidth, Min: theme.LeftPanelMin, Max: width * theme.GitDeskDetailShare, Reset: theme.GitDeskDetailWidth, Reverse: true, Label: locales.GitDeskResizeDetails()}
			s.Build(c.Key("desk-detail-split"))
			ui.Column(c).Width(s.Size()).Shrink(0).MinHeight(0).Clip().AlignItems(ui.Stretch).Children(func() {
				if t.commit != nil {
					w.commitArea(c, p, t)
				} else {
					ui.Text(c, locales.GitDeskSelectCommit()).Padding(theme.Space12).TextColor(p.Text3).FontSize(theme.FontUI)
				}
			})
		}
	})
}

func (w *Workbench) deskFilterBar(c *ui.Context, p *theme.Palette, t *docTab, width float32) {
	l := &t.desk.log
	ui.Row(c).Padding(theme.Space4, theme.Space8).Gap(theme.Space4).Shrink(0).BorderWidth(0, 0, theme.Hairline, 0).BorderColor(p.Line).Children(func() {
		wide := width >= theme.GitDeskShowRefs
		IconButton{Icon: icons.Branch, Label: locales.GitDeskBranches(), On: wide && !l.hideRefs || !wide && l.showNarrowRefs}.Build(c.Key("toggle-refs")).OnClick(func() {
			if wide {
				l.hideRefs = !l.hideRefs
			} else {
				l.showNarrowRefs = !l.showNarrowRefs
			}
		})
		in := ui.TextInputBase(c.Key("desk-search"), &l.filter.Query).Grow(1).MinWidth(0).Height(theme.GitGroupHeight)
		styleHistoryField(in, p, locales.GitHistoryQuery())
		in.OnChange(func() { w.filterDeskLog(t, l.filter) })
		for _, toggle := range []struct {
			symbol, label string
			value         *bool
		}{{".*", locales.SearchRegex(), &l.filter.Regex}, {"Aa", locales.SearchMatchCase(), &l.filter.CaseSensitive}} {
			deskChoice(c.Key(toggle.symbol), p, toggle.symbol, *toggle.value).Label(toggle.label).Tooltip(toggle.label).OnClick(func() { *toggle.value = !*toggle.value; w.filterDeskLog(t, l.filter) })
		}
		authors := deskChoice(c.Key("authors"), p, locales.GitDeskAuthor(), len(l.filter.Authors) > 0)
		w.popupMenu(c, p, authors, popupMenuOptions{ID: "desk-authors-" + strconv.Itoa(t.id), At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd}, func() []menuEntry {
			names := slices.Clone(l.filter.Authors)
			for _, cm := range l.commits {
				names = append(names, cm.Author)
			}
			slices.Sort(names)
			items := []menuEntry{{Label: locales.GitGraphScopeAll(), Checked: len(l.filter.Authors) == 0, Do: func() { f := l.filter; f.Authors = nil; w.filterDeskLog(t, f) }}}
			for _, name := range slices.Compact(names) {
				items = append(items, menuEntry{Label: name, Checked: slices.Contains(l.filter.Authors, name), Do: func() { f := l.filter; f.Authors = []string{name}; w.filterDeskLog(t, f) }})
			}
			return items
		})
		graph := deskChoice(c.Key("options"), p, locales.GitGroupGraph(), l.filter.DateOrder || l.filter.FirstParent || l.filter.NoMerges)
		w.popupMenu(c, p, graph, popupMenuOptions{ID: "desk-options-" + strconv.Itoa(t.id), At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd}, func() []menuEntry {
			var items []menuEntry
			for _, opt := range []struct {
				label string
				value *bool
			}{{locales.GitHistoryDateOrder(), &l.filter.DateOrder}, {locales.GitHistoryFirstParent(), &l.filter.FirstParent}, {locales.GitHistoryNoMerges(), &l.filter.NoMerges}} {
				items = append(items, menuEntry{Label: opt.label, Checked: *opt.value, Do: func() { *opt.value = !*opt.value; w.filterDeskLog(t, l.filter) }})
			}
			return items
		})
		IconButton{Icon: icons.Focus, Label: locales.GitJumpTarget()}.Build(c.Key("desk-jump")).OnClick(func() {
			w.oneGitField(locales.GitJumpTarget(), locales.GitRefRevision(), "", func(target string) { w.jumpDeskLog(t, target) })
		})
		IconButton{Icon: icons.Clear, Label: locales.GitHistoryClear(), Disabled: !historyFilterActive(l.filter)}.Build(c.Key("clear")).OnClick(func() { w.filterDeskLog(t, gitx.LogFilter{}) })
		IconButton{Icon: icons.Refresh, Label: locales.GitGraphRefresh()}.Build(c.Key("refresh")).OnClick(w.refreshGit)
	})
}

func (w *Workbench) deskCommitList(c *ui.Context, p *theme.Palette, t *docTab) {
	l := &t.desk.log
	if l.err != "" {
		ui.Text(c, l.err).Padding(theme.Space6).FontSize(theme.FontUI).TextColor(p.Deleted)
	}
	if len(l.commits) == 0 && l.next == nil {
		label := locales.GitNoCommits()
		if l.busy {
			label = locales.GitGraphLoading()
		} else if historyFilterActive(l.filter) {
			label = locales.GitHistoryNoMatches()
		}
		ui.Column(c).Grow(1).Center().Children(func() { ui.Text(c, label).FontSize(theme.FontUI).TextColor(p.Text3) })
		return
	}
	l.list.Key = func(i int) any { return l.commits[i].Hash }
	l.list.Label = func(i int) string { return l.commits[i].Subject }
	l.list.Selection = &l.selected
	selected := keyboardRows(&l.list)
	listTheme(c, p).Children(func() {
		list := ui.List(c.Key("desk-log"), &l.list, len(l.commits)).Grow(1).MinHeight(0).Label(locales.GitDeskLog())
		if *selected >= 0 && *selected < len(l.commits) {
			cm := l.commits[*selected]
			if list.Focused() {
				w.inspectDeskCommit(t, cm)
				if list.Shortcut(0, ui.KeyEnter) {
					w.openFirstCommitDiff(cm)
				}
				if w.gitShortcut("git.logCopy", list.Shortcut) {
					w.services.WriteClipboard(strings.Join(slices.Collect(l.selected.All()), "\n"))
				}
			}
		}
		list.Rows(func(row ui.ListRow) {
			cm := l.commits[row.Index]
			rc := row.Context
			height := theme.GitGraphRowHeight
			if w.set.GitCompact {
				height = theme.GitRowHeight
			}
			e := ui.Row(rc).Height(height).Gap(theme.Space4).Padding(0, theme.Space6, 0, 0).Cursor(ui.CursorPointer).Label(cm.Subject).Tooltip(commitTooltip(cm, time.Now()))
			color, bg := p.Text, p.Base
			if row.Selected() {
				color, bg = p.AccentText, p.Select.Over(p.Base)
				e.Background(p.Select)
			} else if row.Hovered() {
				bg = p.Hover.Over(p.Base)
				e.Background(p.Hover)
			}
			e.Children(func() {
				if row.Index < len(l.graph) {
					gr := l.graph[row.Index]
					ui.Box(rc).Width(theme.GitGraphPadLeft + float32(gr.MaxLane+1)*theme.GitGraphLaneWidth).Height(height).Shrink(0).Draw(func(pt *ui.Painter, r ui.Rect) { drawCommitGraph(pt, r, gr, p, bg) })
				}
				ui.Text(rc, cm.Subject).Shrink(1).MinWidth(0).SingleLine().FontSize(theme.FontUI).TextColor(color)
				for _, ref := range cm.Refs[:min(3, len(cm.Refs))] {
					fg, bg := p.Text2, p.Elev
					if ref.Kind == gitx.RefHead {
						fg, bg = p.AccentText, p.Select
					} else if ref.Kind == gitx.RefTag {
						fg, bg = p.Warning, p.WarnSoft
					}
					ui.Text(rc, ref.Name).MaxWidth(theme.GitRefMaxWidth).SingleLine().Radius(theme.RadiusM).Padding(0, theme.Space4).Border(theme.Hairline, p.Line).Background(bg).TextColor(fg).FontSize(theme.FontCaption).Tooltip(ref.Name)
				}
				ui.Spacer(rc)
				if !w.set.GitCompact {
					ui.Text(rc, cm.Short).SingleLine().Font(theme.CodeFont).FontSize(theme.FontCaption).TextColor(p.Text3).Shrink(0)
				}
			})
			if e.RowDoubleClicked() {
				w.openFirstCommitDiff(cm)
			} else if e.RowClicked() {
				w.inspectDeskCommit(t, cm)
			}
			w.contextMenu(e, func() []menuEntry {
				ids := []string{cm.Hash}
				if l.selected.Has(cm.Hash) {
					ids = nil
					for _, c := range l.commits {
						if l.selected.Has(c.Hash) {
							ids = append(ids, c.Hash)
						}
					}
				}
				return w.logCommitMenu(cm, l.commits, ids, false)
			})
		})
	})
	if l.next != nil {
		linkButton(c.Key("more"), p, locales.GitGraphLoadMore(), l.busy).OnClick(func() { w.loadDeskLog(t, false) })
	}
}
