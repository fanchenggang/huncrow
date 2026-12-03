package app

import (
	"path/filepath"
	"strconv"

	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/locales"
	"github.com/egoist/mygo/ui"
)

// gitDesk owns the navigation and list state of one Git Workbench document.
// Git writes, repository trust and the commit draft belong to the workspace.
type gitDesk struct {
	page     string
	log      deskLog
	refs     deskRefs
	fileList ui.ListState
	msgInput ui.Handle
	area     ui.Handle
}

func (w *Workbench) openGitWorkbench() {
	r := w.git.repo
	if r == nil {
		return
	}
	path := "\x00git-workbench\x00" + r.Root()
	w.leftOpen = false
	if t := w.tabFor(path); t != nil {
		if t.review.repo != r {
			t.review = &gitReview{repo: r, title: locales.GitWorkbench()}
			t.commit = nil
			w.initGitWorkbench(t)
		}
		w.activate(t.id, true)
		return
	}
	w.nav.Visit(w.place())
	t := w.insertDocTab(docTab{kind: kindGitReview, group: w.activeGroup, path: path, review: &gitReview{repo: r, title: locales.GitWorkbench()}})
	w.initGitWorkbench(t)
}

func (w *Workbench) initGitWorkbench(t *docTab) {
	t.desk = &gitDesk{page: "log"}
	if t.review.repo == w.git.repo {
		w.loadDeskRefs(t)
		w.loadDeskLog(t, true)
	}
}

func (w *Workbench) refreshGitWorkbenches() {
	for _, t := range w.tabs {
		if t.desk == nil || t.review.repo != w.git.repo {
			continue
		}
		w.loadDeskRefs(t)
		w.loadDeskLog(t, true)
		if t.review.source != nil {
			w.loadGitReview(t, t.review.source, true)
		}
	}
}

func (w *Workbench) selectDeskPage(t *docTab, page string) {
	w.setActiveGroup(t.group)
	if t.desk.page == page {
		return
	}
	t.desk.page = page
	r := t.review.repo
	d := &gitReview{repo: r, title: locales.GitWorkbench()}
	t.review = d
	switch page {
	case "refs":
		d.title, d.source = locales.GitRefsTitle(), w.refsSource(r)
	case "stashes":
		d.title, d.source = locales.GitStashes(), w.stashesSource(r)
	case "conflicts":
		d.title, d.source = locales.GitConflictTitle(), w.conflictsSource(r)
	case "worktrees":
		d.title, d.source = locales.GitWorktreePage(), w.worktreesSource(r)
	}
	if d.source != nil {
		d.mutable = true
		w.loadGitReview(t, d.source, true)
	}
}

func (w *Workbench) gitWorkbenchArea(c *ui.Context, p *theme.Palette, t *docTab) {
	if t.review.repo != w.git.repo {
		notice(c, p, icons.Repo, locales.GitCommitRepoClosed(), "", nil)
		return
	}
	d := t.desk
	width := d.area.Bounds(c).W
	ui.Column(c.Key("git-workbench")).Bind(&d.area).Grow(1).MinHeight(0).MinWidth(0).Clip().AlignItems(ui.Stretch).Children(func() {
		w.deskRepositoryBar(c, p, t)
		ui.Row(c).Shrink(0).Padding(theme.Space4, theme.Space8).Gap(theme.Space4).Background(p.Chrome).BorderWidth(0, 0, theme.Hairline, 0).BorderColor(p.Line).Children(func() {
			for _, page := range []struct{ id, label string }{
				{"log", locales.GitDeskLog()}, {"commit", locales.GitDeskCommit()}, {"refs", locales.GitDeskBranches()},
				{"stashes", w.stashLabel()}, {"conflicts", locales.GitConflictTitle()}, {"worktrees", locales.GitWorktreePage()},
			} {
				deskChoice(c.Key(page.id), p, page.label, page.id == d.page).OnClick(func() { w.selectDeskPage(t, page.id) })
			}
		})
		switch d.page {
		case "log":
			w.deskLogArea(c, p, t, width)
		case "commit":
			w.operationBanner(c, p)
			ui.Row(c).Padding(theme.Space6, theme.Space10).Children(func() {
				ui.Text(c, locales.GitChanges(len(w.git.status.Files))).FontSize(theme.FontUI).TextColor(p.Text2)
				ui.Spacer(c)
				IconButton{Icon: icons.FolderOpen, Label: locales.GitChangelists()}.Build(c.Key("changelists")).OnClick(func() { w.git.changelists.open = true; w.syncChangelists(true) })
			})
			w.gitFileList(c.Key("desk-changes"), p, w.git.status.Files, &d.fileList, locales.GitDeskCommit())
			w.commitBoxWithInput(c, p, &d.msgInput)
		default:
			w.gitReviewArea(c, p, t)
		}
	})
}

func deskChoice(c *ui.Context, p *theme.Palette, label string, selected bool) ui.Element {
	b := ui.ButtonBase(c).Height(theme.GitGroupHeight).Padding(0, theme.Space8).Radius(theme.RadiusS).Label(label).AccessSelected(selected).Cursor(ui.CursorPointer)
	color := p.Text2
	if selected {
		b.Background(p.Select)
		color = p.AccentText
	} else if b.Hovered() {
		b.Background(p.Hover)
	}
	b.Children(func() { ui.Text(c, label).SingleLine().FontSize(theme.FontUI).TextColor(color) })
	return b
}

func (w *Workbench) deskRepositoryBar(c *ui.Context, p *theme.Palette, t *docTab) {
	g := &w.git
	root := t.review.repo.Root()
	ui.Row(c).Height(theme.DockHeadHeight).Shrink(0).Padding(0, theme.Space8).Gap(theme.Space6).BorderWidth(0, 0, theme.Hairline, 0).BorderColor(p.Line).Children(func() {
		ui.Icon(c, icons.Repo).FontSize(theme.IconSize).TextColor(p.Text2)
		ui.Text(c, filepath.Base(root)).SingleLine().FontWeight(theme.WeightSemibold).TextColor(p.Text)
		ui.Text(c, root).SingleLine().MinWidth(0).Grow(1).Tooltip(root).FontSize(theme.FontCaption).TextColor(p.Text3)
		ui.Icon(c, icons.Branch).FontSize(theme.IconSmall).TextColor(p.Text2)
		ui.Text(c, branchLabel(g.status)).MaxWidth(theme.TabTitleMax).SingleLine().FontSize(theme.FontCaption).TextColor(p.Text2)
		for _, op := range []struct {
			kind  remoteKind
			icon  *ui.SVG
			label string
		}{
			{remoteFetch, icons.Sync, locales.GitFetch()}, {remotePull, icons.Pull, locales.GitPull()}, {remotePush, icons.Push, locales.GitPush()},
		} {
			disabled := g.busy || g.remote != nil || !g.loaded || op.kind != remoteFetch && g.status.Detached
			IconButton{Icon: op.icon, Label: op.label, Disabled: disabled}.Build(c.Key("remote-" + strconv.Itoa(int(op.kind)))).OnClick(func() { w.runRemote(op.kind) })
		}
		more := IconButton{Icon: icons.More, Label: locales.ActionMore()}.Build(c.Key("desk-more"))
		w.popupMenu(c, p, more, popupMenuOptions{ID: "desk-more-" + strconv.Itoa(t.id), At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd}, w.gitMenuEntries)
	})
}

func (w *Workbench) inspectDeskCommit(t *docTab, cm gitx.LogCommit) {
	if t.commit != nil && t.commit.commit.Hash == cm.Hash {
		return
	}
	t.commit = &commitDoc{repo: t.review.repo, commit: cm, tree: true}
	w.loadCommitTab(t)
}
