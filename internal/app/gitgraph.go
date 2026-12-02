package app

import (
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Licoy/huncrow/internal/fileicons"
	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/locales"
)

// gitGraphSplitSpec describes the pixel metrics for splitting the Git changes
// area above the collapsible commit history graph pane.
type gitGraphSplitSpec struct {
	graphH       float32
	minGraph     float32
	maxGraph     float32
	resetGraph   float32
	showSplitter bool
}

// computeGitGraphSplitLayout computes the height and splitter bounds for the
// commit graph section when both changes and graph sections are expanded.
func computeGitGraphSplitLayout(availH, graphRatio float32, changesOpen, graphOpen bool, minChanges, minGraph float32) gitGraphSplitSpec {
	if !changesOpen || !graphOpen {
		return gitGraphSplitSpec{}
	}
	if availH <= 0 {
		availH = minChanges + minGraph
	}
	if graphRatio <= 0 || graphRatio >= 1 {
		graphRatio = 0.45
	}
	totalMin := minChanges + minGraph
	if totalMin > availH && totalMin > 0 {
		scale := availH / totalMin
		minChanges *= scale
		minGraph *= scale
	}
	maxGraph := max(minGraph, availH-minChanges)
	resetGraph := max(minGraph, min(availH*0.45, maxGraph))
	graphH := max(minGraph, min(availH*graphRatio, maxGraph))
	return gitGraphSplitSpec{
		graphH:       graphH,
		minGraph:     minGraph,
		maxGraph:     maxGraph,
		resetGraph:   resetGraph,
		showSplitter: true,
	}
}

// gitGraphHeader renders the collapsible Graph section header with scope
// switcher, locate-HEAD, and refresh actions.
func (w *Workbench) gitGraphHeader(c *ui.Context, p *theme.Palette) {
	g := &w.git
	ui.Row(c.Key("git-head-graph-row")).Height(theme.GitGroupHeight).Shrink(0).
		Padding(0, theme.Space6, 0, theme.Space8).Gap(theme.Space2).Children(func() {
		toggle := ui.ButtonBase(c.Key("git-head-graph")).Grow(1).MinWidth(0).Height(theme.GitGroupHeight).
			Gap(theme.Space6).Justify(ui.Start).Cursor(ui.CursorPointer).
			Role(ui.RoleHeading).Label(locales.GitGroupGraph()).Expanded(!g.graphCollapsed)
		if toggle.Hovered() || toggle.Pressed() {
			toggle.Background(p.Hover).Radius(theme.RadiusS)
		}
		toggle.Children(func() {
			chev := icons.ChevronDown
			if g.graphCollapsed {
				chev = icons.ChevronRight
			}
			ui.Icon(c, chev).FontSize(theme.TreeChevron).TextColor(p.Text3).Shrink(0)
			ui.Text(c, locales.GitGroupGraph()).FontSize(theme.FontCaption).FontWeight(theme.WeightSemibold).
				TextColor(p.Text2).SingleLine().MinWidth(0).Shrink(1)
		})
		toggle.OnClick(func() { g.graphCollapsed = !g.graphCollapsed })

		IconButton{Icon: icons.OpenFile, Label: locales.GitJumpTarget()}.Build(c.Key("jump-to-revision")).OnClick(func() { w.oneGitField(locales.GitJumpTarget(), locales.GitRefRevision(), "", w.locateLogSHA) })
		IconButton{Icon: icons.Search, Label: locales.GitHistoryFilters(), On: historyFilterActive(g.historyFilter)}.
			Build(c.Key("git-graph-filter")).OnClick(w.openHistoryFilters)
		scopeLabel := locales.GitGraphScopeAll()
		if len(g.historyFilter.Branches) != 0 {
			scopeLabel = locales.GitHistoryBranches()
		} else if g.historyScope == gitx.LogHead {
			scopeLabel = locales.GitGraphScopeCurrent()
		}
		scopeBtn := ui.ButtonBase(c.Key("git-graph-scope")).Height(theme.IconButtonSmall).
			Padding(0, theme.Space5).Gap(theme.Space4).Radius(theme.RadiusS).Shrink(0).
			Cursor(ui.CursorPointer).Label(locales.GitGraphScopeToggle()).Tooltip(locales.GitGraphScopeToggle())
		if scopeBtn.Hovered() || scopeBtn.Pressed() {
			scopeBtn.Background(p.Hover)
		}
		scopeBtn.Children(func() {
			ui.Icon(c, icons.Branch).FontSize(theme.IconSmall).TextColor(p.Text2).Shrink(0)
			ui.Text(c, scopeLabel).FontSize(theme.FontCaption).TextColor(p.Text2).SingleLine()
		})
		scopeBtn.OnClick(w.toggleHistoryScope)

		IconButton{
			Icon:     icons.Focus,
			Label:    locales.GitGraphLocateHead(),
			Disabled: len(g.history) == 0,
		}.Build(c.Key("git-graph-locate")).OnClick(w.locateHeadCommit)

		IconButton{
			Icon:     icons.Refresh,
			Label:    locales.GitGraphRefresh(),
			Disabled: g.historyLoading,
		}.Build(c.Key("git-graph-refresh")).OnClick(func() { w.loadGitHistory(true) })
	})
}

// gitGraphPane renders the expanded Git commit history graph section.
func (w *Workbench) gitGraphPane(c *ui.Context, p *theme.Palette, fixedH float32, grow bool) {
	g := &w.git
	pane := ui.Column(c.Key("git-pane-graph")).AlignItems(ui.Stretch).MinHeight(0)
	if grow {
		pane.Grow(1)
	} else {
		pane.Height(fixedH).Shrink(0)
	}
	pane.Children(func() {
		if g.historyJumpError != "" {
			ui.Text(c, g.historyJumpError).Padding(theme.Space4, theme.Space8).TextColor(p.Warning).FontSize(theme.FontCaption).Role(ui.RoleStatus)
		}
		w.gitGraphHeader(c, p)
		switch {
		case !g.historyLoaded && g.historyLoading:
			ui.Column(c).Grow(1).MinHeight(0).Center().Padding(theme.Space8).Children(func() {
				ui.Text(c, locales.GitGraphLoading()).FontSize(theme.FontCaption).TextColor(p.Text3).SingleLine()
			})
		case g.historyErr != "" && len(g.history) == 0 && !g.historyMore:
			ui.Column(c).Grow(1).MinHeight(0).Center().Padding(theme.Space8).Children(func() {
				ui.Text(c, g.historyErr).FontSize(theme.FontCaption).TextColor(p.Deleted).TextAlign(ui.Center)
			})
		case len(g.history) == 0 && !g.historyMore:
			ui.Column(c).Grow(1).MinHeight(0).Center().Padding(theme.Space8).Children(func() {
				label := locales.GitNoCommits()
				if historyFilterActive(g.historyFilter) {
					label = locales.GitHistoryNoMatches()
				}
				ui.Text(c, label).FontSize(theme.FontCaption).TextColor(p.Text3).SingleLine()
			})
		default:
			if g.historyErr != "" {
				ui.Text(c, g.historyErr).FontSize(theme.FontCaption).TextColor(p.Deleted)
			}
			w.gitGraphList(c, p)
		}
	})
}

func (w *Workbench) gitGraphList(c *ui.Context, p *theme.Palette) {
	g := &w.git
	rows := g.graphRows
	g.historyList.Selection = &g.logSelection
	selected := keyboardRows(&g.historyList)
	g.historyList.Key = func(i int) any {
		r := rows[i]
		switch r.kind {
		case graphRowCommit:
			return "c:" + r.hash
		case graphRowDetailLoading:
			return "l:" + r.hash
		case graphRowDetailError:
			return "e:" + r.hash
		case graphRowDetailMeta:
			return "m:" + r.hash
		case graphRowDetailFile:
			return "f:" + r.hash + ":" + r.file.Path
		default:
			return "more"
		}
	}
	g.historyList.Label = func(i int) string {
		r := rows[i]
		switch r.kind {
		case graphRowCommit:
			if r.commitIdx < len(g.history) {
				return g.history[r.commitIdx].Subject
			}
		case graphRowDetailFile:
			return r.file.Path
		case graphRowLoadMore:
			return locales.GitGraphLoadMore()
		}
		return ""
	}
	listTheme(c, p).Children(func() {
		list := ui.List(c.Key("git-list-graph"), &g.historyList, len(rows)).Grow(1).MinHeight(0).
			Padding(0, theme.ScrollbarGutter, theme.Space4, 0).
			Label(locales.GitGroupGraph())
		if g.focusHistory {
			g.focusHistory = false
			g.historyList.Focus(c)
		}
		if list.Focused() && !w.hasModalOrOverlay() {
			for _, action := range logListActions {
				if w.gitShortcut(action, list.Shortcut) {
					w.run(action)
					break
				}
			}
		}
		if list.Focused() && list.Shortcut(0, ui.KeyEnter) && *selected >= 0 && *selected < len(rows) {
			w.activateGitGraphRow(rows[*selected])
		}
		list.Rows(func(row ui.ListRow) { w.gitGraphRow(row, p, rows[row.Index]) })
	})
}

func (w *Workbench) gitGraphRow(row ui.ListRow, p *theme.Palette, r gitGraphRow) {
	switch r.kind {
	case graphRowCommit:
		w.gitCommitRow(row, p, r.commitIdx)
	case graphRowDetailLoading:
		w.gitCommitLoadingRow(row, p)
	case graphRowDetailError:
		w.gitCommitErrorRow(row, p)
	case graphRowDetailMeta:
		w.gitCommitMetaRow(row, p, r.hash)
	case graphRowDetailFile:
		w.gitCommitFileRow(row, p, r.hash, r.file)
	case graphRowLoadMore:
		w.gitLoadMoreRow(row, p)
	}
}

func (w *Workbench) activateGitGraphRow(row gitGraphRow) {
	switch row.kind {
	case graphRowCommit:
		if row.commitIdx >= 0 && row.commitIdx < len(w.git.history) {
			w.openFirstCommitDiff(w.git.history[row.commitIdx])
		}
	case graphRowDetailFile:
		if detail, ok := w.git.details[row.hash]; ok {
			w.openCommitDiff(detail, row.file)
		}
	case graphRowLoadMore:
		if !w.git.historyMoreBusy {
			w.loadGitHistory(false)
		}
	}
}

func (w *Workbench) gitCommitRow(row ui.ListRow, p *theme.Palette, idx int) {
	c := row.Context
	g := &w.git
	if idx < 0 || idx >= len(g.history) {
		return
	}
	cm := g.history[idx]
	expanded := g.expandedHash == cm.Hash
	hovered := row.Hovered()

	rowBg := p.Base
	if hovered {
		rowBg = p.Hover.Over(rowBg)
	}

	tip := commitTooltip(cm, time.Now())
	height := theme.GitGraphRowHeight + theme.FontCaption + theme.Space2
	if w.set.GitCompact {
		height = theme.GitGraphRowHeight
	}

	e := ui.Row(c).Height(height).Padding(0, theme.Space6, 0, 0).Gap(theme.Space4).
		Radius(theme.RadiusS).FontSize(theme.FontUI).TextColor(p.Text).
		Cursor(ui.CursorPointer).Label(cm.Subject).Tooltip(tip).Expanded(expanded)
	if hovered {
		e.Background(p.Hover)
	}

	e.Children(func() {
		if idx < len(g.historyGraph) {
			gr := g.historyGraph[idx]
			graphW := theme.GitGraphPadLeft + float32(gr.MaxLane+1)*theme.GitGraphLaneWidth
			ui.Box(c).Width(graphW).Height(theme.GitGraphRowHeight).Shrink(0).Draw(func(pt *ui.Painter, rect ui.Rect) {
				drawCommitGraph(pt, rect, gr, p, rowBg)
			})
		}
		ui.Column(c).Grow(1).MinWidth(0).Justify(ui.Center).Children(func() {
			ui.Row(c).MinWidth(0).Gap(theme.Space4).Children(func() {
				subj := ui.Text(c, cm.Subject).SingleLine().Grow(1).MinWidth(0).TextColor(p.Text)
				if row.Selected() || expanded {
					subj.TextColor(p.AccentText)
				}
				if cm.IsHead {
					subj.FontWeight(theme.WeightSemibold)
				}
				for _, ref := range cm.Refs[:min(3, len(cm.Refs))] {
					color, bg := p.Text2, p.Hover
					if ref.Kind == gitx.RefHead {
						color, bg = p.AccentText, p.Select
					} else if ref.Kind == gitx.RefTag {
						color, bg = p.Warning, p.WarnSoft
					}
					ui.Text(c, ref.Name).Padding(0, theme.Space2).FontSize(theme.FontCount).TextColor(color).Background(bg).MaxWidth(theme.GitRefMaxWidth).SingleLine().Tooltip(ref.Name)
				}
				if len(cm.Refs) > 3 {
					names := make([]string, 0, len(cm.Refs)-3)
					for _, ref := range cm.Refs[3:] {
						names = append(names, ref.Name)
					}
					ui.Text(c, "+"+strconv.Itoa(len(names))).FontSize(theme.FontCount).TextColor(p.Text2).Tooltip(strings.Join(names, ", "))
				}
			})
			if !w.set.GitCompact {
				ui.Row(c).Gap(theme.Space4).Children(func() {
					ui.Text(c, cm.Short).Font(theme.CodeFont).FontSize(theme.FontCaption).TextColor(p.Text3).Shrink(0)
					ui.Text(c, cm.Author).FontSize(theme.FontCaption).TextColor(p.Text2).Grow(1).MinWidth(0).SingleLine()
					ui.Text(c, w.gitDisplayDate(cm.When)).FontSize(theme.FontCaption).TextColor(p.Text3).SingleLine().Shrink(0)
				})
			}
		})

	})
	if e.RowDoubleClicked() {
		w.openFirstCommitDiff(cm)
	} else if e.RowClicked() && c.Modifiers()&(ui.Super|ui.Shift|ui.Ctrl) == 0 {
		w.openCommitTab(cm)
	}
	w.contextMenu(e, func() []menuEntry { return w.commitContextMenuEntries(cm) })
}

func (w *Workbench) gitCommitLoadingRow(row ui.ListRow, p *theme.Palette) {
	c := row.Context
	ui.Row(c).Padding(theme.Space4, theme.Space8, theme.Space4, theme.Space16).Children(func() {
		ui.Text(c, locales.GitCommitLoading()).FontSize(theme.FontCaption).TextColor(p.Text3).SingleLine()
	})
}

func (w *Workbench) gitCommitErrorRow(row ui.ListRow, p *theme.Palette) {
	c := row.Context
	ui.Row(c).Padding(theme.Space4, theme.Space8, theme.Space4, theme.Space16).Children(func() {
		ui.Text(c, w.git.detailErr).FontSize(theme.FontCaption).TextColor(p.Deleted).SingleLine().MinWidth(0).Shrink(1)
	})
}

func (w *Workbench) gitCommitMetaRow(row ui.ListRow, p *theme.Palette, hash string) {
	c := row.Context
	detail, ok := w.git.details[hash]
	if !ok {
		return
	}
	ui.Column(c).Margin(theme.Space2, theme.Space4, theme.Space4, theme.Space10).
		Padding(theme.Space6, theme.Space8).Gap(theme.Space3).AlignItems(ui.Stretch).
		Radius(theme.RadiusS).Background(p.Elev).Border(theme.Hairline, p.Line).Children(func() {
		ui.Row(c).Gap(theme.Space6).Children(func() {
			ui.Text(c, detail.Short).Font(theme.CodeFont).FontSize(theme.FontCaption).
				FontWeight(theme.WeightSemibold).TextColor(p.AccentText).SingleLine().Shrink(0).
				Tooltip(detail.Hash)
			IconButton{Icon: icons.Copy, Label: locales.GitCopyHash()}.Build(c.Key("copy-hash")).
				OnClick(func() {
					w.services.WriteClipboard(detail.Hash)
					w.toast(locales.GitHashCopied(detail.Short))
				})
			ui.Spacer(c)
			ui.Text(c, relTime(detail.When, time.Now())).FontSize(theme.FontCaption).
				TextColor(p.Text3).SingleLine().Shrink(0).
				Tooltip(detail.When.Local().Format(time.DateTime))
		})
		authorTip := detail.Author
		if detail.Email != "" {
			authorTip = detail.Author + " <" + detail.Email + ">"
		}
		ui.Text(c, detail.Author).FontSize(theme.FontCaption).TextColor(p.Text2).
			SingleLine().MinWidth(0).Shrink(1).Tooltip(authorTip)
		if detail.Body != "" {
			ui.Text(c, detail.Body).FontSize(theme.FontCaption).TextColor(p.Text2).MinWidth(0)
		}
		filesSummary := locales.GitCommitNoFiles()
		if len(detail.Files) > 0 {
			filesSummary = locales.GitCommitFilesCount(len(detail.Files))
		}
		ui.Text(c, filesSummary).FontSize(theme.FontCount).TextColor(p.Text3).SingleLine()
	})
}

func (w *Workbench) gitCommitFileRow(row ui.ListRow, p *theme.Palette, hash string, f gitx.CommitFile) {
	detail, ok := w.git.details[hash]
	if ok {
		commitFileRow(row, p, f, func() { w.openCommitDiff(detail, f) })
	}
}

func commitFileRow(row ui.ListRow, p *theme.Palette, f gitx.CommitFile, open func()) {
	c := row.Context
	mark := commitFileMark(f.Status)
	name, dir := path.Base(f.Path), path.Dir(f.Path)
	if dir == "." {
		dir = ""
	}
	ui.Row(c).Height(theme.GitRowHeight).Margin(0, theme.Space4, 0, theme.Space10).Gap(theme.Space6).Children(func() {
		ui.Box(c).Width(theme.Hairline).Height(theme.GitRowHeight).Background(p.Guide).Shrink(0)
		e := ui.Row(c).Grow(1).MinWidth(0).Height(theme.GitRowHeight).
			Padding(0, theme.Space6, 0, theme.Space6).Gap(theme.Space6).
			Radius(theme.RadiusS).FontSize(theme.FontUI).TextColor(p.Text).
			Cursor(ui.CursorPointer).Label(name).Tooltip(f.Path)
		if row.Hovered() {
			e.Background(p.Hover)
		}
		e.Children(func() {
			ui.Image(c, fileicons.Lookup(name, false, false)).Size(theme.FileIconSize, theme.FileIconSize).Shrink(0)
			title := ui.Text(c, name).TextColor(markColor(p, mark.kind)).SingleLine().MinWidth(0).Shrink(0).
				MaxWidth(theme.TabTitleMax)
			if row.Selected() {
				title.TextColor(p.AccentText)
			}
			if mark.kind == markDeleted {
				title.Strikethrough()
			}
			ui.Text(c, dir).FontSize(theme.FontCaption).TextColor(p.Text3).SingleLine().MinWidth(0).Shrink(1)
			ui.Spacer(c)
			ui.Text(c, mark.letter).Font(theme.CodeFont).FontSize(theme.FontLetter).TextColor(markColor(p, mark.kind)).
				Width(theme.GitLetterWidth).TextAlign(ui.Center).Shrink(0).Label(markName(mark)).Tooltip(markName(mark))
		})
		if e.RowClicked() {
			open()
		}
	})
}

func (w *Workbench) gitLoadMoreRow(row ui.ListRow, p *theme.Palette) {
	c := row.Context
	g := &w.git
	label := locales.GitGraphLoadMore()
	if g.historyMoreBusy {
		label = locales.GitGraphLoadingMore()
	}
	ui.Row(c).Height(theme.GitGraphRowHeight).Center().Padding(theme.Space2, theme.Space8).Children(func() {
		linkButton(c.Key("git-load-more"), p, label, g.historyMoreBusy).
			OnClick(func() { w.loadGitHistory(false) })
	})
}

// commitFileMark maps a git diff-tree status byte to a gitMark.
func commitFileMark(status byte) gitMark {
	switch status {
	case 'A':
		return gitMark{markAdded, "A"}
	case 'D':
		return gitMark{markDeleted, "D"}
	case 'R', 'C':
		return gitMark{markModified, "R"}
	default:
		return gitMark{markModified, "M"}
	}
}

// primaryCommitRef selects the most informative ref badge to show inline on a
// compact commit row (preferring HEAD, then local branch, tag, remote).
func primaryCommitRef(refs []gitx.CommitRef) (gitx.CommitRef, bool) {
	if len(refs) == 0 {
		return gitx.CommitRef{}, false
	}
	best := refs[0]
	rank := func(k gitx.CommitRefKind) int {
		switch k {
		case gitx.RefHead:
			return 0
		case gitx.RefLocal:
			return 1
		case gitx.RefTag:
			return 2
		default:
			return 3
		}
	}
	for _, r := range refs[1:] {
		if rank(r.Kind) < rank(best.Kind) {
			best = r
		}
	}
	return best, true
}

func commitTooltip(cm gitx.LogCommit, now time.Time) string {
	var b strings.Builder
	b.WriteString(cm.Short)
	if len(cm.Refs) > 0 {
		b.WriteString(" (")
		for i, r := range cm.Refs {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(r.Name)
		}
		b.WriteByte(')')
	}
	b.WriteString("\n")
	b.WriteString(cm.Subject)
	b.WriteString("\n")
	b.WriteString(cm.Author)
	b.WriteString(" · ")
	b.WriteString(relTime(cm.When, now))
	return b.String()
}

// drawCommitGraph paints the commit graph lanes, curves, and commit node for
// one row into rect.
func drawCommitGraph(pt *ui.Painter, rect ui.Rect, gr gitx.GraphRow, p *theme.Palette, rowBg ui.Color) {
	laneX := func(col int) float32 {
		return rect.X + theme.GitGraphPadLeft + float32(col)*theme.GitGraphLaneWidth
	}
	topY := rect.Y
	midY := rect.Y + rect.H/2
	botY := rect.Y + rect.H
	strokeW := theme.GitGraphStroke
	cornerR := min(theme.GitGraphLaneWidth*theme.GitGraphCornerRatio, (rect.H/2)*theme.GitGraphCornerRatio)

	var path ui.Path
	for _, e := range gr.Edges {
		col := p.GraphColor(e.Color)
		x0 := laneX(e.FromCol)
		x1 := laneX(e.ToCol)
		switch e.Kind {
		case gitx.GraphPass:
			if e.FromCol == e.ToCol {
				pt.Line(x0, topY, x0, botY, strokeW, col)
			} else {
				path.Reset().Cap(ui.ButtCap).
					MoveTo(x0, topY).
					CubeTo(x0, midY, x1, midY, x1, botY)
				pt.StrokePath(&path, strokeW, col)
			}
		case gitx.GraphTop:
			if e.FromCol == e.ToCol {
				pt.Line(x0, topY, x0, midY, strokeW, col)
			} else {
				dx := x1 - x0
				dir := float32(1)
				if dx < 0 {
					dir = -1
					dx = -dx
				}
				cr := min(cornerR, dx)
				path.Reset().Cap(ui.ButtCap).
					MoveTo(x0, topY).
					LineTo(x0, midY-cr).
					QuadTo(x0, midY, x0+dir*cr, midY).
					LineTo(x1, midY)
				pt.StrokePath(&path, strokeW, col)
			}
		case gitx.GraphBottom:
			if e.FromCol == e.ToCol {
				pt.Line(x0, midY, x0, botY, strokeW, col)
			} else {
				dx := x1 - x0
				dir := float32(1)
				if dx < 0 {
					dir = -1
					dx = -dx
				}
				cr := min(cornerR, dx)
				path.Reset().Cap(ui.ButtCap).
					MoveTo(x0, midY).
					LineTo(x1-dir*cr, midY).
					QuadTo(x1, midY, x1, midY+cr).
					LineTo(x1, botY)
				pt.StrokePath(&path, strokeW, col)
			}
		}
	}

	cx := laneX(gr.Lane)
	cy := midY
	nodeCol := p.GraphColor(gr.Color)
	if gr.IsMerge || gr.IsHead {
		haloR := theme.GitGraphRingRadius + theme.GitGraphHaloExtra
		fillCircle(pt, cx, cy, haloR, rowBg)
		strokeCircle(pt, cx, cy, theme.GitGraphRingRadius, strokeW, nodeCol)
		fillCircle(pt, cx, cy, theme.GitGraphInnerRadius, nodeCol)
	} else {
		haloR := theme.GitGraphDotRadius + theme.GitGraphHaloExtra
		fillCircle(pt, cx, cy, haloR, rowBg)
		fillCircle(pt, cx, cy, theme.GitGraphDotRadius, nodeCol)
	}
}

func fillCircle(pt *ui.Painter, cx, cy, r float32, c ui.Color) {
	pt.Fill(ui.Rect{X: cx - r, Y: cy - r, W: r * 2, H: r * 2}, c, r)
}

func strokeCircle(pt *ui.Painter, cx, cy, r, w float32, c ui.Color) {
	pt.Stroke(ui.Rect{X: cx - r, Y: cy - r, W: r * 2, H: r * 2}, c, r, w)
}
