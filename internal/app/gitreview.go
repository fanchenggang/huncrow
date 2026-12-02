package app

import (
	"context"
	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/locales"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"strconv"
)

type reviewRow struct {
	title, note         string
	annotation, verbose string
	code                bool
	open                func()
	menu                []menuEntry
}
type reviewResult struct {
	conflictList bool
	plain        *editor.State
	blame        bool
	rebase       *rebaseWorkspace
	merge        *mergeWorkspace
	rows         []reviewRow
	hint         string
	actions      []menuEntry
	more         reviewSource
	replace      bool
}
type reviewSource func(context.Context) (reviewResult, error)
type gitReview struct {
	selected   ui.Selection[string]
	mergeQueue []string
	title      string
	repo       *gitx.Repo
	source     reviewSource
	result     reviewResult
	list       ui.ListState
	gen        uint64
	busy       bool
	err        string
	retry      reviewSource
	retryReset bool
	mutable    bool
	detailed   bool
}

func (w *Workbench) showGitReview(key, title string, source reviewSource) {
	repo := w.git.repo
	if repo == nil {
		return
	}
	path := "\x00git-view\x00" + repo.Root() + "\x00" + key
	if old := w.tabFor(path); old != nil {
		w.activate(old.id, true)
		return
	}
	w.nav.Visit(w.place())
	d := &gitReview{repo: repo, title: title, source: source}
	t := w.insertDocTab(docTab{group: w.activeGroup, path: path, kind: kindGitReview, preview: true, review: d})
	w.loadGitReview(t, source, true)
}
func (w *Workbench) loadGitReview(t *docTab, source reviewSource, reset bool) {
	d := t.review
	if source == nil || d.repo != w.git.repo || w.git.ctx == nil {
		return
	}
	d.gen++
	gen := d.gen
	d.busy, d.err, d.retry, d.retryReset = true, "", source, reset
	ctx := w.git.ctx
	go func() {
		res, err := source(ctx)
		w.updateLive(func() {
			if !w.hasTab(t) || t.review != d || w.git.repo != d.repo || gen != d.gen {
				return
			}
			d.busy = false
			if err != nil {
				d.err = shortMessage(err)
				return
			}
			if !reset && !res.replace {
				res.rows = append(d.result.rows, res.rows...)
			} else {
				d.list.ScrollTo(0, ui.Start)
			}
			d.result = res
		})
	}()
}
func (w *Workbench) gitReviewArea(c *ui.Context, p *theme.Palette, t *docTab) {
	d := t.review
	if d.repo != w.git.repo {
		notice(c, p, icons.Git, locales.GitCommitRepoClosed(), "", nil)
		return
	}
	if v := d.result.rebase; v != nil && d.err == "" {
		w.rebaseWorkspaceView(c, p, t, v)
		return
	}
	if m := d.result.merge; m != nil && d.err == "" {
		w.mergeWorkspaceView(c, p, t, m)
		return
	}
	ui.Row(c).Padding(theme.Space4, theme.Space8).Gap(theme.Space6).Children(func() {
		ui.Text(c, d.title).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(p.Text).SingleLine().Grow(1).MinWidth(0)
		if d.result.blame {
			IconButton{Icon: icons.Blame, Label: locales.GitBlameDetails(), On: d.detailed}.Build(c.Key("blame-details")).OnClick(func() { d.detailed = !d.detailed })
		}
		if d.result.conflictList {
			selected := func() []string {
				var files []string
				for _, row := range d.result.rows {
					if row.note == locales.GitUnresolvedPaths() && d.selected.Has(row.title) {
						files = append(files, row.title)
					}
				}
				return files
			}
			files := selected()
			IconButton{Icon: icons.Files, Label: locales.GitReviewSelectedConflicts(), Disabled: d.busy || len(files) == 0}.Build(c.Key("review-selected")).OnClick(func() { t.preview = false; w.openMergeQueue(files, 0) })
			IconButton{Icon: icons.Check, Label: locales.GitResolveSelectedSimple(), Disabled: d.busy || len(files) == 0}.Build(c.Key("resolve-selected")).OnClick(func() { w.resolveSimple(files) })
		}
		for i, a := range d.result.actions {
			if a.Sep || a.Do == nil {
				continue
			}
			IconButton{Icon: a.Icon, Label: a.Label, Disabled: a.Disabled || d.busy, Danger: a.Danger}.Build(c.Key("act-" + strconv.Itoa(i))).OnClick(a.Do)
		}
		IconButton{Icon: icons.Refresh, Label: locales.GitGraphRefresh(), Disabled: d.busy}.Build(c.Key("git-review-reload")).OnClick(func() { w.loadGitReview(t, d.source, true) })
	})
	if d.result.hint != "" {
		ui.Text(c, d.result.hint).Padding(theme.Space4, theme.Space8).FontSize(theme.FontCaption).TextColor(p.Text2)
	}
	if d.err != "" {
		notice(c, p, icons.Warning, locales.NoticeFailedTitle(), d.err, func() {
			textButton(c.Key("retry"), p, locales.ActionRetry(), buttonNormal).OnClick(func() { w.loadGitReview(t, d.retry, d.retryReset) })
		})
		return
	}
	if st := d.result.plain; st != nil {
		st.Theme, st.Font = w.editorTheme(p), w.codeFont()
		editor.View(c.Key("git-review-code-"+strconv.Itoa(t.id)), st).Grow(1).MinHeight(0)
		return
	}
	if len(d.result.rows) == 0 {
		title := locales.GitReviewEmpty()
		if d.busy {
			title = locales.GitGraphLoading()
		}
		notice(c, p, icons.Git, title, "", nil)
	} else {
		rows := d.result.rows
		selected := keyboardRows(&d.list)
		if d.result.conflictList {
			d.list.Key = func(i int) any { return rows[i].title }
			d.list.Selection = &d.selected
		}
		d.list.Label = func(i int) string { return rows[i].annotation + " " + rows[i].title }
		listTheme(c, p).Children(func() {
			list := ui.List(c.Key("review-list"), &d.list, len(rows)).Grow(1).MinHeight(0).Label(d.title)
			if list.Focused() && list.Shortcut(0, ui.KeyEnter) && *selected >= 0 && *selected < len(rows) && rows[*selected].open != nil {
				t.preview = false
				rows[*selected].open()
			}
			list.Rows(func(r ui.ListRow) {
				item := rows[r.Index]
				rc := r.Context
				e := ui.Row(rc).Height(theme.GitGraphRowHeight).Padding(0, theme.Space8).Gap(theme.Space8)
				if item.open != nil || len(item.menu) > 0 {
					e.Cursor(ui.CursorPointer)
				}
				if r.Hovered() {
					e.Background(p.Hover)
				}
				color := p.Text
				if r.Selected() {
					e.Background(p.Select)
					color = p.AccentText
				}
				e.Children(func() {
					if d.result.conflictList && item.note == locales.GitUnresolvedPaths() {
						checked := d.selected.Has(item.title)
						if ui.Checkbox(rc.Key("queue-select"), &checked, "").Label(locales.GitReviewSelectedConflicts() + " · " + item.title).Cursor(ui.CursorPointer).Changed() {
							if checked {
								d.selected.Add(item.title)
							} else {
								d.selected.Remove(item.title)
							}
						}
					}
					if item.code {
						label, width := item.annotation, theme.TabTitleMax
						if d.detailed {
							label, width = item.verbose, theme.MenuMaxWidth
						}
						ui.Text(rc, label).Width(width).Shrink(0).SingleLine().FontSize(theme.FontCaption).TextColor(p.Text2).Tooltip(item.verbose)
					}
					title := ui.Text(rc, item.title).Grow(1).MinWidth(0).SingleLine().TextColor(color).FontSize(theme.FontUI).Tooltip(item.title)
					if item.code {
						title.Font(theme.CodeFont)
					}
					if item.note != "" {
						ui.Text(rc, item.note).SingleLine().MaxWidth(theme.MenuMaxWidth).FontSize(theme.FontCaption).TextColor(p.Text2).Tooltip(item.note)
					}
					if len(item.menu) > 0 {
						b := IconButton{Icon: icons.More, Label: locales.ActionMore()}.Build(rc.Key("review-row-more"))
						w.popupMenu(rc, p, b, popupMenuOptions{ID: "review-row-" + strconv.Itoa(t.id) + "-" + strconv.Itoa(r.Index), At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd}, func() []menuEntry { return item.menu })
					}
				})
				if item.open != nil && (e.RowClicked() && (!d.result.conflictList || rc.Modifiers()&(ui.Super|ui.Ctrl|ui.Shift) == 0)) {
					t.preview = false
					item.open()
				}
				if len(item.menu) > 0 {
					w.contextMenu(e, func() []menuEntry { return item.menu })
				}
			})
		})
	}
	if d.result.more != nil {
		linkButton(c.Key("review-next"), p, locales.GitGraphLoadMore(), d.busy).OnClick(func() { w.loadGitReview(t, d.result.more, false) })
	}
}
