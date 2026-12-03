package app

import (
	"maps"
	"path"
	"slices"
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

// markColor is the color of a change of kind.
func markColor(p *theme.Palette, kind markKind) ui.Color {
	switch kind {
	case markAdded:
		return p.Added
	case markDeleted, markConflict:
		return p.Deleted
	}
	return p.Modified
}

// markName names a file's letter for assistive technology, and in its
// tooltip.
func markName(m gitMark) string {
	switch m.letter {
	case "A":
		return locales.GitStatusAdded()
	case "D":
		return locales.GitStatusDeleted()
	case "R":
		return locales.GitStatusRenamed()
	case "U":
		return locales.GitStatusUntracked()
	case "!":
		return locales.GitStatusConflict()
	}
	return locales.GitStatusModified()
}

// relTime is how long ago t was, as the last commit's row tells it.
func relTime(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return locales.TimeJustNow()
	case d < time.Hour:
		return locales.TimeMinutesAgo(int(d / time.Minute))
	case d < 24*time.Hour:
		return locales.TimeHoursAgo(int(d / time.Hour))
	case d < 30*24*time.Hour:
		return locales.TimeDaysAgo(int(d / (24 * time.Hour)))
	}
	return t.Format(time.DateOnly)
}

// gitChangeCount is the count of changes the rail's badge shows.
func (w *Workbench) gitChangeCount() int {
	if w.git.repo == nil || !w.git.loaded {
		return 0
	}
	return len(w.git.status.Files)
}

// gitView is the Git view: the branch, the changes and the commit box, or
// why there are none.
func (w *Workbench) gitView(c *ui.Context, p *theme.Palette) {
	g := &w.git
	switch {
	case w.ws == nil:
		emptyState(c, p, icons.Git, locales.GitEmptyTitle(), locales.GitEmptyHint())
		return
	case w.trust.ctx == nil:
		gitNotice(c, p, icons.Warning, locales.WorkspaceTrustRestricted(), locales.WorkspaceTrustGitHint(), func() {
			textButton(c.Key("trust-workspace"), p, locales.WorkspaceTrustTitle(), buttonPrimary).
				Cursor(ui.CursorPointer).OnClick(w.manageWorkspaceTrust)
		})
		return
	case g.failure == gitMissing:
		gitNotice(c, p, icons.Git, locales.GitMissingTitle(), locales.GitMissingHint(), func() {
			w.gitSetupButtons(c, p)
		})
		return
	case g.failure == gitTooOld:
		gitNotice(c, p, icons.Git, locales.GitTooOldTitle(), locales.GitTooOldHint(g.failMsg), func() {
			w.gitSetupButtons(c, p)
		})
		return
	case g.failure == gitNotRepo:
		gitNotice(c, p, icons.Repo, locales.GitNotRepoTitle(), locales.GitNotRepoHint(), func() {
			b := textButton(c.Key("git-init"), p, locales.GitInit(), buttonPrimary)
			if g.busy {
				b.Disabled(true).Cursor(ui.CursorDefault)
			} else {
				b.Cursor(ui.CursorPointer)
			}
			b.OnClick(w.initRepo)
		})
		return
	case g.failure == gitBroken:
		gitNotice(c, p, icons.Warning, locales.GitReadFailed(), g.failMsg, nil)
		return
	case g.repo == nil || !g.loaded:
		if g.readErr != "" {
			gitNotice(c, p, icons.Warning, locales.GitReadFailed(), g.readErr, nil)
			return
		}
		gitNotice(c, p, icons.Git, locales.GitLoading(), "", nil)
		return
	}
	ui.Column(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
		w.branchCard(c, p)
		w.operationBanner(c, p)
		w.gitSummary(c, p)
		w.gitSections(c, p)
		w.commitBox(c, p)
	})
	// The last commit's time tells how long ago it was.
	c.After(time.Minute)
}

// gitNotice fills the Git view with why it has no changes to show, and
// what to do.
func gitNotice(c *ui.Context, p *theme.Palette, icon *ui.SVG, title, hint string, actions func()) {
	ui.Column(c).Grow(1).MinHeight(0).Center().Gap(theme.Space6).Padding(theme.Space24).Children(func() {
		ui.Icon(c, icon).FontSize(theme.EmptyIconSize).TextColor(p.Text3).Margin(0, 0, theme.Space4, 0)
		ui.Text(c, title).FontSize(theme.FontBody).FontWeight(theme.WeightSemibold).TextColor(p.Text2).
			TextAlign(ui.Center)
		if hint != "" {
			ui.Text(c, hint).FontSize(theme.FontSmall).TextColor(p.Text3).TextAlign(ui.Center)
		}
		if actions != nil {
			ui.Column(c).Gap(theme.Space8).Margin(theme.Space10, 0, 0, 0).AlignItems(ui.Stretch).Children(actions)
		}
	})
}

// gitSetupButtons are the buttons of the Git view while Git is missing:
// its download page, and its path in the settings.
func (w *Workbench) gitSetupButtons(c *ui.Context, p *theme.Palette) {
	textButton(c.Key("git-download"), p, locales.GitDownload(), buttonPrimary).Cursor(ui.CursorPointer).OnClick(w.openGitDownload)
	textButton(c.Key("git-set-path"), p, locales.GitSetPath(), buttonNormal).Cursor(ui.CursorPointer).OnClick(w.openGitPathSetting)
}

// branchCard is the branch, how far it is from its upstream, and the
// button exchanging with the remote, or the progress of an exchange.
func (w *Workbench) branchCard(c *ui.Context, p *theme.Palette) {
	g := &w.git
	st := g.status
	card := ui.Row(c).Shrink(0).Margin(0, theme.Space10, theme.Space6, theme.Space10).
		Padding(theme.GitCardPad, theme.GitCardPad, theme.GitCardPad, theme.Space10).Gap(theme.Space6).
		Border(theme.Hairline, p.Line).Radius(theme.RadiusL).Background(p.Elev).FontSize(theme.FontUI).
		TextColor(p.Text).Role(ui.RoleGroup).Label(locales.TitleSwitchBranch())
	switch {
	case st.Detached:
	case st.Upstream == "":
		card.Tooltip(locales.GitNotPublished())
	default:
		card.Tooltip(locales.GitTracking(st.Upstream))
	}
	card.Children(func() {
		ui.Icon(c, icons.Branch).FontSize(theme.IconSize).TextColor(p.Text3).Shrink(0)
		ui.Text(c, branchLabel(st)).FontWeight(theme.WeightSemibold).SingleLine().MinWidth(0).Shrink(1)
		if st.Ahead > 0 || st.Behind > 0 {
			var parts []string
			if st.Ahead > 0 {
				parts = append(parts, "↑"+strconv.Itoa(st.Ahead))
			}
			if st.Behind > 0 {
				parts = append(parts, "↓"+strconv.Itoa(st.Behind))
			}
			ui.Text(c, strings.Join(parts, " ")).FontSize(theme.FontCaption).TextColor(p.Text3).SingleLine().
				Shrink(0).Label(locales.GitAheadBehind(st.Ahead, st.Behind))
		}
		ui.Spacer(c)
		if op := g.remote; op != nil {
			progress := op.progress
			if progress == "" {
				progress = remoteRunning(op.kind)
			}
			ui.Text(c, progress).FontSize(theme.FontCaption).TextColor(p.Text3).SingleLine().MinWidth(0).Shrink(1).
				Role(ui.RoleStatus)
			IconButton{Icon: icons.Close, Label: locales.GitCancelRemote()}.Build(c.Key("git-cancel")).
				Cursor(ui.CursorPointer).OnClick(w.cancelRemote)
			return
		}
		if st.Detached {
			return
		}
		kind, icon, label := remoteSync, icons.Sync, locales.GitSync()
		switch {
		case st.Upstream == "":
			kind, icon, label = remotePush, icons.Push, locales.GitPush()
		case st.Behind > 0:
			kind, icon, label = remotePull, icons.Pull, locales.GitPullCount(st.Behind)
		case st.Ahead > 0:
			kind, icon, label = remotePush, icons.Push, locales.GitPushCount(st.Ahead)
		}
		b := ui.ButtonBase(c.Key("git-sync")).Height(theme.SyncButtonH).Padding(0, theme.Space8).Gap(theme.Space4).
			Radius(theme.RadiusS).Border(theme.Hairline, p.Line).Background(p.Base).Shrink(0).Label(label)
		if g.busy {
			b.Disabled(true).Cursor(ui.CursorDefault)
		} else {
			b.Cursor(ui.CursorPointer)
			if b.Hovered() || b.Pressed() {
				b.Background(p.Hover.Over(p.Base))
			}
		}
		b.Children(func() {
			ui.Icon(c, icon).FontSize(theme.IconSmall).TextColor(p.Text2)
			ui.Text(c, label).FontSize(theme.FontSmall).TextColor(p.Text).SingleLine()
		})
		b.OnClick(func() { w.runRemote(kind) })
	})
}

// gitSummary is the count of changes, and the button staging them all,
// or unstaging them.
func (w *Workbench) gitSummary(c *ui.Context, p *theme.Palette) {
	g := &w.git
	n := len(g.status.Files)
	ui.Row(c).Shrink(0).Padding(theme.Space4, theme.Space16, theme.Space2, theme.Space16).Gap(theme.Space8).
		FontSize(theme.FontCaption).TextColor(p.Text3).Children(func() {
		text := locales.GitNoChanges()
		if n > 0 {
			text = locales.GitChanges(n)
		}
		ui.Text(c, text).SingleLine().MinWidth(0).Shrink(1)
		ui.Spacer(c)
		IconButton{Icon: icons.Files, Label: locales.GitGroupByChangelist(), On: w.set.GitChangelistGrouping}.
			Build(c.Key("git-group-by-list")).OnClick(func() {
			w.set.GitChangelistGrouping = !w.set.GitChangelistGrouping
			w.commitSettings()
			w.syncChangelists(false)
		})
		IconButton{Icon: icons.FolderOpen, Label: locales.GitChangelists()}.Build(c.Key("git-changelists")).OnClick(func() {
			g.changelists.open, g.changelists.renameFocus = true, false
			w.syncChangelists(true)
		})
		if n == 0 {
			linkButton(c.Key("git-edit-files"), p, locales.ActionGoToFile(), false).
				Tooltip(w.withKeys(locales.ActionGoToFile(), "omnibar.files")).
				OnClick(func() { w.run("omnibar.files") })
			return
		}
		if n == g.conflicts {
			return
		}
		label := locales.GitStageAll()
		if g.allStaged() {
			label = locales.GitUnstageAll()
		}
		linkButton(c.Key("git-stage-all"), p, label, g.busy).OnClick(w.stageAll)
	})
}

// linkButton is a button of text in the accent, without a frame, as the
// Git view's actions on its summary and its last commit.
func linkButton(c *ui.Context, p *theme.Palette, label string, disabled bool) ui.Element {
	b := ui.ButtonBase(c).Radius(theme.RadiusXS).Padding(0, theme.Space2).Label(label).Disabled(disabled)
	color := p.AccentText
	if disabled {
		color = p.Text3
	} else {
		b.Cursor(ui.CursorPointer)
		if b.Hovered() || b.Pressed() {
			b.Background(p.Hover)
		}
	}
	b.Children(func() {
		ui.Text(c, label).FontSize(theme.FontCaption).FontWeight(theme.WeightSemibold).TextColor(color).SingleLine()
	})
	return b
}

// gitSplitSpec describes the pixel metrics for the Tracked / Untracked split
// container given its available height and desired ratio.
type gitSplitSpec struct {
	trackedH     float32
	minH         float32
	maxH         float32
	resetH       float32
	showSplitter bool
}

// computeGitSplitLayout computes fixed viewport dimensions for the Tracked and
// Untracked sections. When both sections are expanded, each keeps a stable
// user-chosen share of availH with minSection protection and 50/50 reset.
func computeGitSplitLayout(availH, ratio float32, trackedOpen, untrackedOpen bool, minSection float32) gitSplitSpec {
	if !trackedOpen || !untrackedOpen {
		return gitSplitSpec{}
	}
	if availH <= 0 {
		availH = minSection * 2
	}
	if ratio <= 0 || ratio >= 1 {
		ratio = 0.5
	}
	minH := min(minSection, availH/2)
	maxH := max(minH, availH-minH)
	resetH := availH / 2
	trackedH := max(minH, min(availH*ratio, maxH))
	return gitSplitSpec{
		trackedH:     trackedH,
		minH:         minH,
		maxH:         maxH,
		resetH:       resetH,
		showSplitter: true,
	}
}

// gitSections renders the changes and history area as independent
// fixed-viewport sections: an optional collapsible Merge Conflicts pane above
// resizable splits for Tracked, Untracked, and the commit history Graph.
func (w *Workbench) gitSections(c *ui.Context, p *theme.Palette) {
	g := &w.git
	ui.Column(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).
		BorderWidth(theme.Hairline, 0, 0, 0).BorderColor(p.Line).Children(func() {
		if len(g.conflictFiles) > 0 {
			w.gitConflictSection(c, p)
			ui.Box(c).Height(theme.Hairline).Background(p.Line).Shrink(0)
		}
		trackedOpen := !g.trackedCollapsed
		untrackedOpen := !g.untrackedCollapsed
		changesOpen := trackedOpen || untrackedOpen || w.set.GitChangelistGrouping
		graphOpen := !g.graphCollapsed

		availH := g.graphArea.Bounds(c).H
		if g.graphRatio <= 0 || g.graphRatio >= 1 {
			g.graphRatio = 0.45
		}
		minChanges := theme.GitSectionMin + theme.GitGroupHeight
		if trackedOpen && untrackedOpen && !w.set.GitChangelistGrouping {
			minChanges = theme.GitSectionMin * 2
		}
		gSpec := computeGitGraphSplitLayout(availH, g.graphRatio, changesOpen, graphOpen, minChanges, theme.GitGraphMin)
		if gSpec.showSplitter {
			g.graphPx = gSpec.graphH
			if availH <= 0 && !g.graphSplitInit {
				g.graphSplitInit = true
				c.Services().Invalidate()
			}
		}

		ui.Column(c.Key("git-sections-area")).Bind(&g.graphArea).Grow(1).MinHeight(0).AlignItems(ui.Stretch).
			Children(func() {
				switch {
				case changesOpen && graphOpen:
					w.gitChangesArea(c, p, trackedOpen, untrackedOpen)
					split := Splitter{
						Value:   &g.graphPx,
						Min:     gSpec.minGraph,
						Max:     gSpec.maxGraph,
						Reset:   gSpec.resetGraph,
						Across:  true,
						Reverse: true,
						Label:   locales.GitGraphResize(),
					}
					split.Build(c.Key("split-git-graph"))
					if availH > 0 {
						g.graphRatio = max(0.15, min(0.85, g.graphPx/availH))
					}
					w.gitGraphPane(c, p, split.Size(), false)
				case changesOpen:
					w.gitChangesArea(c, p, trackedOpen, untrackedOpen)
					ui.Box(c).Height(theme.Hairline).Background(p.Line).Shrink(0)
					w.gitGraphHeader(c, p)
				case graphOpen:
					w.gitSectionHeader(c.Key("git-head-tracked"), p, locales.GitGroupTracked(), len(g.trackedFiles), &g.trackedCollapsed, false)
					ui.Box(c).Height(theme.Hairline).Background(p.Line).Shrink(0)
					w.gitSectionHeader(c.Key("git-head-untracked"), p, locales.GitGroupUntracked(), len(g.untrackedFiles), &g.untrackedCollapsed, false)
					ui.Box(c).Height(theme.Hairline).Background(p.Line).Shrink(0)
					w.gitGraphPane(c, p, 0, true)
				default:
					w.gitSectionHeader(c.Key("git-head-tracked"), p, locales.GitGroupTracked(), len(g.trackedFiles), &g.trackedCollapsed, false)
					ui.Box(c).Height(theme.Hairline).Background(p.Line).Shrink(0)
					w.gitSectionHeader(c.Key("git-head-untracked"), p, locales.GitGroupUntracked(), len(g.untrackedFiles), &g.untrackedCollapsed, false)
					ui.Box(c).Height(theme.Hairline).Background(p.Line).Shrink(0)
					w.gitGraphHeader(c, p)
					ui.Spacer(c)
				}
			})
	})
}

func (w *Workbench) gitChangesArea(c *ui.Context, p *theme.Palette, trackedOpen, untrackedOpen bool) {
	if w.set.GitChangelistGrouping {
		w.groupedChanges(c, p)
		return
	}
	g := &w.git
	availH := g.splitArea.Bounds(c).H
	if g.trackedRatio <= 0 || g.trackedRatio >= 1 {
		g.trackedRatio = 0.5
	}
	spec := computeGitSplitLayout(availH, g.trackedRatio, trackedOpen, untrackedOpen, theme.GitSectionMin)
	if spec.showSplitter {
		g.trackedPx = spec.trackedH
		if availH <= 0 && !g.splitInit {
			g.splitInit = true
			c.Services().Invalidate()
		}
	}

	ui.Column(c.Key("git-split-area")).Bind(&g.splitArea).Grow(1).MinHeight(0).AlignItems(ui.Stretch).
		Children(func() {
			switch {
			case trackedOpen && untrackedOpen:
				split := Splitter{
					Value:  &g.trackedPx,
					Min:    spec.minH,
					Max:    spec.maxH,
					Reset:  spec.resetH,
					Across: true,
					Label:  locales.GitResizeSections(),
				}
				w.gitChangePane(c.Key("git-pane-tracked"), p, locales.GitGroupTracked(), g.trackedFiles, &g.trackedList, &g.trackedCollapsed, false, split.Size(), false)
				split.Build(c.Key("split-git-sections"))
				if availH > 0 {
					g.trackedRatio = max(0.1, min(0.9, g.trackedPx/availH))
				}
				w.gitChangePane(c.Key("git-pane-untracked"), p, locales.GitGroupUntracked(), g.untrackedFiles, &g.untrackedList, &g.untrackedCollapsed, false, 0, true)
			case trackedOpen:
				w.gitChangePane(c.Key("git-pane-tracked"), p, locales.GitGroupTracked(), g.trackedFiles, &g.trackedList, &g.trackedCollapsed, false, 0, true)
				ui.Box(c).Height(theme.Hairline).Background(p.Line).Shrink(0)
				w.gitSectionHeader(c.Key("git-head-untracked"), p, locales.GitGroupUntracked(), len(g.untrackedFiles), &g.untrackedCollapsed, false)
			case untrackedOpen:
				w.gitSectionHeader(c.Key("git-head-tracked"), p, locales.GitGroupTracked(), len(g.trackedFiles), &g.trackedCollapsed, false)
				ui.Box(c).Height(theme.Hairline).Background(p.Line).Shrink(0)
				w.gitChangePane(c.Key("git-pane-untracked"), p, locales.GitGroupUntracked(), g.untrackedFiles, &g.untrackedList, &g.untrackedCollapsed, false, 0, true)
			}
		})
}

func (w *Workbench) gitConflictSection(c *ui.Context, p *theme.Palette) {
	g := &w.git
	col := ui.Column(c.Key("git-pane-conflicts")).Shrink(0).AlignItems(ui.Stretch)
	if !g.conflictCollapsed {
		bodyH := min(float32(len(g.conflictFiles))*theme.GitRowHeight+theme.Space8, theme.GitConflictMax)
		col.Height(theme.GitGroupHeight + bodyH)
	}
	col.Children(func() {
		w.gitSectionHeader(c.Key("git-head-conflicts"), p, locales.GitGroupConflicts(), len(g.conflictFiles), &g.conflictCollapsed, true)
		if g.conflictCollapsed {
			return
		}
		w.gitFileList(c.Key("git-list-conflicts"), p, g.conflictFiles, &g.conflictList, locales.GitGroupConflicts())
	})
}

func (w *Workbench) gitChangePane(c *ui.Context, p *theme.Palette, title string, files []gitx.FileStatus, list *ui.ListState, collapsed *bool, conflict bool, fixedH float32, grow bool) {
	pane := ui.Column(c).AlignItems(ui.Stretch).MinHeight(0)
	if grow {
		pane.Grow(1)
	} else {
		pane.Height(fixedH).Shrink(0)
	}
	pane.Children(func() {
		w.gitSectionHeader(c.Key("head"), p, title, len(files), collapsed, conflict)
		if len(files) == 0 {
			ui.Column(c).Grow(1).MinHeight(0).Center().Padding(theme.Space8).Children(func() {
				ui.Text(c, locales.GitSectionEmpty()).FontSize(theme.FontCaption).TextColor(p.Text3).SingleLine()
			})
			return
		}
		w.gitFileList(c.Key("list"), p, files, list, title)
	})
}

func (w *Workbench) gitSectionHeader(c *ui.Context, p *theme.Palette, title string, count int, collapsed *bool, conflict bool) {
	b := ui.ButtonBase(c).Height(theme.GitGroupHeight).Shrink(0).
		Padding(0, theme.Space10, 0, theme.Space8).Gap(theme.Space6).Justify(ui.Start).
		Cursor(ui.CursorPointer).Role(ui.RoleHeading).Label(title).Description(locales.GitChanges(count)).Expanded(!*collapsed)
	if b.Hovered() || b.Pressed() {
		b.Background(p.Hover)
	}
	titleColor, countColor, countBg := p.Text2, p.Text2, p.Hover
	if conflict {
		titleColor, countColor, countBg = p.Deleted, p.Deleted, p.ErrSoft
	}
	b.Children(func() {
		chev := icons.ChevronDown
		if *collapsed {
			chev = icons.ChevronRight
		}
		ui.Icon(c, chev).FontSize(theme.TreeChevron).TextColor(p.Text3).Shrink(0)
		ui.Text(c, title).FontSize(theme.FontCaption).FontWeight(theme.WeightSemibold).
			TextColor(titleColor).SingleLine().MinWidth(0).Shrink(1)
		ui.Spacer(c)
		ui.Row(c).MinWidth(theme.CountHeight).Height(theme.CountHeight).Padding(0, theme.Space5).
			Center().Radius(theme.RadiusFull).Background(countBg).Shrink(0).Children(func() {
			ui.Text(c, strconv.Itoa(count)).FontSize(theme.FontCount).FontWeight(theme.WeightSemibold).
				TextColor(countColor).SingleLine()
		})
	})
	b.OnClick(func() { *collapsed = !*collapsed })
}

func (w *Workbench) gitFileList(c *ui.Context, p *theme.Palette, files []gitx.FileStatus, list *ui.ListState, label string) {
	selected := keyboardRows(list)
	list.Key = func(i int) any { return files[i].Path }
	list.Label = func(i int) string { return files[i].Path }
	listTheme(c, p).Children(func() {
		el := ui.List(c, list, len(files)).Grow(1).MinHeight(0).
			Padding(0, theme.ScrollbarGutter, theme.Space4, theme.Space6).
			Label(label)
		if w.git.revealChange != "" {
			for i, f := range files {
				if f.Path == w.git.revealChange {
					list.Choose(i)
					list.ScrollTo(i, ui.Start)
					list.Focus(c)
					w.git.revealChange = ""
					break
				}
			}
		}
		if el.Focused() && el.Shortcut(0, ui.KeyEnter) && *selected >= 0 && *selected < len(files) {
			w.openGitFileDiff(files[*selected])
		}
		el.Rows(func(row ui.ListRow) {
			w.gitFileRow(row, p, files[row.Index])
		})
	})
}

// gitFileRow is a changed file's row: its commit selection box; its icon,
// name and folder, which open its diff; the actions under the pointer;
// and its letter.
func (w *Workbench) gitFileRow(row ui.ListRow, p *theme.Palette, f gitx.FileStatus) {
	c := row.Context
	g := &w.git
	mark := markOf(f)
	abs := g.absPath(f.Path)
	name, dir := path.Base(f.Path), path.Dir(f.Path)
	if dir == "." {
		dir = ""
	}
	e := ui.Row(c).Height(theme.GitRowHeight).Padding(0, theme.Space6, 0, theme.Space10).Gap(theme.Space6).
		Radius(theme.RadiusS).FontSize(theme.FontUI).TextColor(p.Text).Cursor(ui.CursorPointer).Label(name)
	hovered := row.Hovered()
	if hovered {
		e.Background(p.Hover)
	}
	e.Children(func() {
		w.selectionBox(c, p, f)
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
		stage := checkOf(f)
		if stage != ui.CheckOff {
			icon, stateLabel := icons.Check, locales.GitFullyStaged()
			if stage == ui.CheckMixed {
				icon, stateLabel = icons.Minus, locales.GitPartiallyStaged()
			}
			ui.Icon(c, icon).FontSize(theme.IconSmall).TextColor(p.Text2).Label(stateLabel).Tooltip(stateLabel)
		}
		if hovered || row.Selected() {
			if mark.kind != markDeleted {
				IconButton{Icon: icons.OpenFile, Label: locales.GitOpenFile()}.Build(c.Key("open")).
					Cursor(ui.CursorPointer).OnClick(func() { w.openFile(abs, false) })
			}
			if !f.Conflict {
				disabled := g.busy || g.pending[f.Path]
				if stage != ui.CheckOn {
					IconButton{Icon: icons.Add, Label: locales.GitStageFile(name), Disabled: disabled}.
						Build(c.Key("stage")).OnClick(func() { w.setFileStage(f, false) })
				}
				if stage != ui.CheckOff {
					IconButton{Icon: icons.Minus, Label: locales.GitUnstageFile(name), Disabled: disabled}.
						Build(c.Key("unstage")).OnClick(func() { w.setFileStage(f, true) })
				}
				db := IconButton{Icon: icons.Discard, Label: locales.GitDiscard(), Danger: true, Disabled: g.busy}.
					Build(c.Key("discard"))
				if g.busy {
					db.Cursor(ui.CursorDefault)
				} else {
					db.Cursor(ui.CursorPointer)
				}
				db.OnClick(func() { w.askDiscard([]string{f.Path}) })
			}
		}
		ui.Text(c, mark.letter).Font(theme.CodeFont).FontSize(theme.FontLetter).TextColor(markColor(p, mark.kind)).
			Width(theme.GitLetterWidth).TextAlign(ui.Center).Shrink(0).Label(markName(mark)).Tooltip(markName(mark))
	})
	if !f.Conflict {
		w.contextMenu(e, func() []menuEntry { return w.changedFileMenu(f) })
	}
	if e.RowClicked() {
		w.openGitFileDiff(f)
	}
}

func (w *Workbench) openGitFileDiff(f gitx.FileStatus) {
	if f.Conflict {
		w.openMergeFile(f.Path)
		return
	}
	mode := diffWorking
	if checkOf(f) == ui.CheckOn {
		mode = diffStaged
	}
	w.openDiff(mode, w.git.absPath(f.Path), 0)
}

// selectionBox selects the complete working copy of a file for a path-limited commit.
func (w *Workbench) selectionBox(c *ui.Context, p *theme.Palette, f gitx.FileStatus) {
	g := &w.git
	selected := g.selectedFiles[f.Path]
	label := locales.GitSelectForCommit(f.Path)
	disabled := g.busy || f.Conflict
	b := ui.CheckboxBase(c.Key("commit-selection"), &selected).Size(theme.CheckSize, theme.CheckSize).Shrink(0).Center().
		Radius(theme.RadiusCheck).Border(theme.CheckBorder, p.Text3).Label(label).
		Tooltip(label).Disabled(disabled)
	if disabled {
		b.Cursor(ui.CursorDefault)
	} else {
		b.Cursor(ui.CursorPointer)
	}
	if selected {
		b.Background(p.Accent).BorderColor(p.Accent).Children(func() {
			ui.Icon(c, icons.Check).FontSize(theme.CheckIcon).TextColor(p.OnAccent)
		})
	}
	if b.Changed() {
		if selected {
			if g.selectedFiles == nil {
				g.selectedFiles = make(map[string]bool)
			}
			g.selectedFiles[f.Path] = true
		} else {
			delete(g.selectedFiles, f.Path)
		}
	}
}

// commitBox is the commit message and the commit button with its options menu.
func (w *Workbench) commitBox(c *ui.Context, p *theme.Palette) {
	w.commitBoxWithInput(c, p, &w.git.msgInput)
}

func (w *Workbench) commitBoxWithInput(c *ui.Context, p *theme.Palette, input *ui.Handle) {
	g := &w.git
	ui.Column(c).Shrink(0).Padding(theme.Space10).Gap(theme.Space8).AlignItems(ui.Stretch).
		BorderWidth(theme.Hairline, 0, 0, 0).BorderColor(p.Line).Children(func() {
		box := ui.Column(c).MinHeight(theme.CommitBoxMin).MaxHeight(theme.CommitBoxMax).AlignItems(ui.Stretch).
			Padding(theme.Space8, theme.Space2, theme.Space8, theme.Space10).Radius(theme.RadiusL).Background(p.Elev).Border(theme.Hairline, p.Line)
		box.Children(func() {
			keys := ""
			if s := w.shortcut("git.commit"); !s.IsZero() {
				keys = s.Text
			}
			in := ui.TextAreaBase(c.Key("commit-msg"), &g.msg).Bind(input).Grow(1).
				Padding(0, theme.ScrollbarGutter, 0, 0).
				FontSize(theme.FontUI).TextColor(p.Text).Placeholder(locales.GitCommitPlaceholder(keys)).
				PlaceholderColor(p.Text3).Label(locales.GitCommitMessage())
			if in.Changed() {
				w.saveComposerDraft()
			}
			if in.Focused() {
				box.BorderColor(p.Accent)
			}
			for _, k := range w.keyIdx.commit {
				if in.Shortcut(k.mods, k.key) {
					w.pressCommit(k.km)
				}
			}
		})
		if g.focusMsg {
			g.focusMsg = false
			input.Focus(c)
		}
		w.commitRow(c, p, commitSelection)
		w.commitRow(c, p, commitIndex)
	})
}

func (g *gitState) commitBlocked() string {
	switch {
	case g.conflicts > 0:
		return locales.GitCommitResolveFirst()
	case g.busy || len(g.pending) > 0 || g.repo != nil && g.repo.PendingWrites() > 0:
		return locales.GitCommitWaitWrites()
	}
	return ""
}
func (w *Workbench) commitRow(c *ui.Context, p *theme.Palette, scope commitScope) {
	g := &w.git
	key := "commit-selected"
	label := locales.GitCommitSelected(len(g.selectedFiles))
	visible := locales.GitCompactSelected(len(g.selectedFiles))
	options := locales.GitSelectedOptions()
	count := len(g.selectedFiles)
	if scope == commitIndex {
		key = "commit-staged"
		label = locales.GitCommitStaged(g.staged)
		visible = locales.GitCompactStaged(g.staged)
		options = locales.GitStagedOptions()
		count = g.staged
	}
	reason := g.commitBlocked()
	blocked := reason != ""
	if reason == "" {
		switch {
		case count == 0 && scope == commitSelection:
			reason = locales.GitSelectFilesToCommit()
		case count == 0:
			reason = locales.GitNothingToCommit()
		case strings.TrimSpace(g.msg) == "":
			reason = locales.GitCommitNeedsMessage()
		}
	}
	ui.Row(c.Key(key)).Gap(theme.Space6).Children(func() {
		disabled := reason != ""
		b := ui.ButtonBase(c.Key("commit")).Height(theme.CommitButtonH).Grow(1).MinWidth(0).Justify(ui.Center).
			Gap(theme.Space6).Radius(theme.RadiusM).Label(label).Disabled(disabled)
		bg, color := p.Accent, p.OnAccent
		if scope == commitIndex {
			bg, color = p.Base, p.Text
			b.Border(theme.Hairline, p.Line)
		}
		if disabled {
			bg, color = p.Hover, p.Text3
			b.Cursor(ui.CursorDefault)
		} else {
			b.Cursor(ui.CursorPointer)
			if b.Hovered() || b.Pressed() {
				bg = p.Hover.Over(bg)
			}
		}
		b.Background(bg).Tooltip(label)
		if scope == commitSelection {
			b.Tooltip(w.withKeys(label, "git.commit"))
		}
		if disabled {
			b.Tooltip(reason).Description(reason)
		}
		b.Children(func() {
			ui.Icon(c, icons.Check).FontSize(theme.IconSize).TextColor(color)
			ui.Text(c, visible).FontSize(theme.FontUI).FontWeight(theme.WeightSemibold).TextColor(color).SingleLine().
				MinWidth(0).Shrink(1)
		})
		b.OnClick(func() { w.commit(scope, commitPlain) })
		more := IconButton{Icon: icons.ChevronDown, Label: options, Framed: true, Disabled: blocked}.
			Build(c.Key("more"))
		w.popupMenu(c, p, more, popupMenuOptions{
			ID: key + "-more", At: ui.AnchorTopEnd, Self: ui.AnchorBottomEnd, MarginBottom: theme.Space4,
		}, func() []menuEntry { return w.commitMenuEntries(scope) })
	})
}

// commitMenuEntries builds the menu beside the commit button: committing and
// pushing, amending or undoing the last commit, and signing off.
func (w *Workbench) commitMenuEntries(scope commitScope) []menuEntry {
	g := &w.git
	none := len(g.selectedFiles) == 0
	if scope == commitIndex {
		none = g.staged == 0
	}
	entries := []menuEntry{}
	if scope == commitSelection {
		paths := slices.Sorted(maps.Keys(g.selectedFiles))
		entries = append(entries, w.changeActions(paths)...)
		entries = append(entries, menuEntry{Sep: true})
	}
	return append(entries, []menuEntry{
		{
			Icon:     icons.Push,
			Label:    locales.GitCommitAndPush(),
			Disabled: none,
			Do:       func() { w.commit(scope, commitAndPush) },
		},
		{
			Icon:     icons.Commit,
			Label:    locales.GitAmend(),
			Disabled: !g.hasLast || scope == commitSelection && none,
			Do:       func() { w.commit(scope, commitAmend) },
		},
		{
			Icon: icons.Edit, Label: locales.GitAmendMessageOnly(), Disabled: !g.hasLast, Do: w.openAmendMessage,
		},
		{
			Icon: icons.Recent, Label: locales.GitRecentMessages(), Disabled: g.messages == nil || len(g.messages.history) == 0, Sub: w.messageHistoryEntries(),
		},
		{
			Icon:     icons.Signoff,
			Label:    locales.GitCommitSignoff(),
			Disabled: none,
			Do:       func() { w.commit(scope, commitSignoff) },
		},
		{Sep: true},
		{
			Icon:     icons.Discard,
			Label:    locales.GitUndoCommitLabel(),
			Disabled: !g.hasLast,
			Do:       w.undoCommit,
		},
	}...)
}

// gitMenuEntries builds the menu of the Git view's More button: exchanging
// with the remote, and discarding every change.
func (w *Workbench) gitMenuEntries() []menuEntry {
	g := &w.git
	ok := g.repo != nil && g.loaded
	remote := ok && g.remote == nil && !g.status.Detached
	var files []string
	for _, f := range g.status.Files {
		if !f.Conflict {
			files = append(files, f.Path)
		}
	}
	return []menuEntry{
		{Icon: icons.Repo, Label: locales.GitWorktreePage(), Disabled: !ok, Do: w.openWorktrees},
		{Icon: icons.Remote, Label: locales.GitRemotePage(), Disabled: !ok, Do: w.openRemotes},
		{Icon: icons.Branch, Label: locales.GitRefsTitle(), Disabled: !ok, Do: w.openRefBrowser},
		{Icon: icons.Files, Label: locales.GitShelves(), Disabled: !ok, Do: w.openShelves},
		{Icon: icons.Recent, Label: w.stashLabel(), Disabled: !ok, Do: w.openStashes},
		{Icon: icons.Diff, Label: locales.GitImportPatch(), Disabled: !ok, Do: w.patchForm},
		{Icon: icons.Diff, Label: locales.GitCompareRefs(), Disabled: !ok, Do: func() { w.compareForm("HEAD", "") }},
		{Icon: icons.Terminal, Label: locales.GitOpenConsole(), Do: w.openGitConsole},
		{
			Icon:     icons.Sync,
			Label:    locales.GitFetch(),
			Disabled: !remote,
			Do:       func() { w.runRemote(remoteFetch) },
		},
		{
			Icon:     icons.Pull,
			Label:    locales.GitPull(),
			Disabled: !remote,
			Do:       func() { w.runRemote(remotePull) },
		},
		{
			Icon:     icons.Push,
			Label:    locales.GitPush(),
			Disabled: !remote,
			Do:       func() { w.runRemote(remotePush) },
		},
		{Sep: true},
		{
			Icon:     icons.Recent,
			Label:    locales.GitRecoveryTitle(),
			Disabled: !w.canShowGitRecovery(),
			Do:       w.openGitRecovery,
		},
		{
			Icon:     icons.Discard,
			Label:    locales.GitDiscardAll(),
			Danger:   true,
			Disabled: !ok || g.busy || len(files) == 0,
			Do:       func() { w.askDiscard(files) },
		},
	}
}
