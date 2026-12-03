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

const commitDetailFileLimit = 2000

type commitDetailRow struct {
	key, title, note string
	parent           gitx.CommitParent
	file             *gitx.FileChange
	depth            int
}
type commitDoc struct {
	tree   bool
	folded map[string]bool
	rows   []commitDetailRow
	repo   *gitx.Repo
	commit gitx.LogCommit
	detail *gitx.CommitDetail
	err    string
	gen    uint64
	list   ui.ListState
}

func (w *Workbench) openCommitTab(cm gitx.LogCommit) {
	repo := w.git.repo
	if repo == nil || cm.Hash == "" {
		return
	}
	path := "\x00commit\x00" + repo.Root() + "\x00" + cm.Hash
	if existing := w.tabFor(path); existing != nil {
		w.activate(existing.id, true)
		return
	}
	w.nav.Visit(w.place())
	d := &commitDoc{repo: repo, commit: cm}
	t := w.insertDocTab(docTab{group: w.activeGroup, path: path, kind: kindCommit, preview: true, commit: d})
	w.loadCommitTab(t)
}

func (w *Workbench) loadCommitTab(t *docTab) {
	d := t.commit
	if d.repo != w.git.repo || w.git.ctx == nil {
		return
	}
	if detail, ok := w.git.details[d.commit.Hash]; ok {
		d.detail = &detail
		return
	}
	d.gen++
	gen := d.gen
	d.err = ""
	ctx := w.git.ctx
	go func() {
		detail, err := d.repo.CommitDetailsLimit(ctx, d.commit.Hash, commitDetailFileLimit)
		w.update(func() {
			if !w.hasTab(t) || t.commit != d || d.gen != gen || w.git.repo != d.repo {
				return
			}
			if err != nil {
				d.err = shortMessage(err)
				return
			}
			d.detail = &detail
			if w.git.details == nil {
				w.git.details = make(map[string]gitx.CommitDetail)
			}
			w.git.details[detail.Hash] = detail
		})
	}()
}

func (w *Workbench) commitArea(c *ui.Context, p *theme.Palette, t *docTab) {
	d := t.commit
	switch {
	case d.repo != w.git.repo:
		notice(c, p, icons.Git, locales.GitCommitRepoClosed(), "", nil)
		return
	case d.err != "":
		notice(c, p, icons.Warning, locales.NoticeFailedTitle(), d.err, func() {
			textButton(c.Key("commit-details-retry"), p, locales.ActionRetry(), buttonNormal).OnClick(func() { w.loadCommitTab(t) })
		})
		return
	case d.detail == nil:
		notice(c, p, icons.Commit, locales.GitCommitLoading(), "", nil)
		return
	}

	detail := d.detail
	if d.rows == nil {
		d.rows = d.visibleRows()
	}
	rows := d.rows
	selected := keyboardRows(&d.list)
	d.list.Key = func(i int) any {
		if i == 0 {
			return "meta"
		}
		return rows[i-1].key
	}
	d.list.Label = func(i int) string {
		if i == 0 {
			return detail.Subject
		}
		return rows[i-1].title
	}
	toggle := func(key string) {
		if d.folded == nil {
			d.folded = map[string]bool{}
		}
		d.folded[key] = !d.folded[key]
		d.rows = nil
	}
	activate := func(row commitDetailRow) {
		if row.file == nil {
			toggle(row.key)
			return
		}
		t.preview = false
		w.setActiveGroup(t.group)
		w.openRevisionDiff(diffCommit, row.parent.Hash, detail.Hash, detail.Short, row.file.CommitFile)
	}
	openParent := func(parent gitx.CommitParent) {
		t.preview = false
		w.openCommitTab(gitx.LogCommit{Hash: parent.Hash, Short: parent.Short, Subject: parent.Subject})
	}
	listTheme(c, p).Children(func() {
		list := ui.List(c.Key("commit-details-files"), &d.list, len(rows)+1).Grow(1).MinHeight(0).Padding(theme.Space8, theme.ScrollbarGutter, theme.Space8, theme.Space8).Label(locales.GitOpenCommitDetails())
		if list.Focused() && list.Shortcut(0, ui.KeyEnter) && *selected > 0 && *selected <= len(rows) {
			activate(rows[*selected-1])
		}
		list.Rows(func(item ui.ListRow) {
			rc := item.Context
			if item.Index == 0 {
				w.commitMetadata(rc, p, detail, openParent)
				label, icon := locales.GitDirectoryView(), icons.FolderOpen
				if d.tree {
					label, icon = locales.GitFlatView(), icons.Files
				}
				IconButton{Icon: icon, Label: label}.Build(rc.Key("file-layout")).OnClick(func() { d.tree = !d.tree; d.rows = nil })
				if detail.Truncated {
					ui.Text(rc, locales.GitResultsTruncated()).FontSize(theme.FontCaption).TextColor(p.Text2)
				}
				return
			}
			row := rows[item.Index-1]
			e := ui.Row(rc).Padding(0, theme.Space8, 0, theme.Space8+float32(row.depth)*theme.Space8).Gap(theme.Space6).Height(theme.GitGraphRowHeight).Cursor(ui.CursorPointer).Label(row.title)
			if item.Hovered() {
				e.Background(p.Hover)
			}
			color := p.Text
			if item.Selected() {
				e.Background(p.Select)
				color = p.AccentText
			}
			e.Children(func() {
				if row.file == nil {
					icon := icons.ChevronDown
					if d.folded[row.key] {
						icon = icons.ChevronRight
					}
					ui.Image(rc, icon).Size(theme.IconSmall, theme.IconSmall)
				}
				if row.file != nil {
					ui.Image(rc, fileicons.Lookup(path.Base(row.file.Path), false, false)).Size(theme.FileIconSize, theme.FileIconSize).Shrink(0)
				} else if row.parent.Hash == "" {
					ui.Image(rc, fileicons.Lookup(row.title, true, !d.folded[row.key])).Size(theme.FileIconSize, theme.FileIconSize).Shrink(0)
				}
				ui.Text(rc, row.title).Grow(1).MinWidth(0).SingleLine().Tooltip(row.title).TextColor(color).FontSize(theme.FontUI)
				ui.Text(rc, row.note).SingleLine().FontSize(theme.FontCaption).TextColor(p.Text2)
				if row.file == nil && row.depth == 0 && row.parent.Hash != "" {
					IconButton{Icon: icons.Commit, Label: locales.GitOpenParent()}.Build(rc.Key("parent")).OnClick(func() {
						openParent(row.parent)
					})
				}
			})
			if row.file != nil {
				f := *row.file
				w.contextMenu(e, func() []menuEntry {
					return []menuEntry{
						{Icon: icons.Diff, Label: locales.GitOpenChanges(), Do: func() { activate(row) }},
						{Icon: icons.Recent, Label: locales.GitFileHistory(), Do: func() { t.preview = false; w.openFileHistory(f.Path, detail.Hash) }},
						{Icon: icons.Blame, Label: locales.GitFileBlame(), Disabled: f.Status == 'D', Do: func() { t.preview = false; w.openBlame(f.Path, detail.Hash) }},
						{Icon: icons.Diff, Label: locales.GitCompareWorking(), Do: func() {
							t.preview = false
							w.openRevisionDiff(diffRange, detail.Hash, "", detail.Short, gitx.CommitFile{Path: f.Path})
						}},
						{Icon: icons.Copy, Label: locales.ActionCopyPath(), Do: func() { w.services.WriteClipboard(f.Path) }},
					}
				})
			}
			if e.RowClicked() {
				activate(row)
			}
		})
	})
}

func (d *commitDoc) visibleRows() []commitDetailRow {
	rows := make([]commitDetailRow, 0)
	for _, group := range d.detail.ParentGroups {
		parent := group.Parent
		base := "parent:" + parent.Hash
		fileDepth := 0
		if len(d.detail.ParentGroups) > 1 {
			title := parent.Short + " · " + parent.Subject
			rows = append(rows, commitDetailRow{key: base, title: title, note: strconv.Itoa(len(group.Files)), parent: parent})
			if d.folded[base] {
				continue
			}
			fileDepth = 1
		}
		seen := map[string]bool{}
		for i := range group.Files {
			f := &group.Files[i]
			depth := fileDepth
			name := f.Path
			hidden := false
			if d.tree {
				prefix := ""
				for _, part := range strings.Split(path.Dir(f.Path), "/") {
					if part == "." {
						break
					}
					prefix = path.Join(prefix, part)
					key := base + "/dir/" + prefix
					if !seen[key] {
						rows = append(rows, commitDetailRow{key: key, title: part, depth: depth})
						seen[key] = true
					}
					if d.folded[key] {
						hidden = true
						break
					}
					depth++
				}
				name = path.Base(f.Path)
			}
			if hidden {
				continue
			}
			if f.OrigPath != "" {
				name = f.OrigPath + " → " + name
			}
			rows = append(rows, commitDetailRow{key: base + "/file/" + f.Path, title: name, note: string(f.Status) + "  " + changeCount(*f), depth: depth, parent: parent, file: f})
		}
	}
	return rows
}

func (w *Workbench) commitMetadata(c *ui.Context, p *theme.Palette, d *gitx.CommitDetail, openParent func(gitx.CommitParent)) {
	ui.Column(c).Padding(theme.Space8).Gap(theme.Space6).AlignItems(ui.Stretch).Children(func() {
		ui.Text(c, d.Subject).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(p.Text).Role(ui.RoleHeading)
		ui.Row(c).Gap(theme.Space6).Children(func() {
			ui.Text(c, d.Hash).Font(theme.CodeFont).FontSize(theme.FontCaption).TextColor(p.Text2).SingleLine().MinWidth(0).Tooltip(d.Hash)
			IconButton{Icon: icons.Copy, Label: locales.GitCopyHash()}.Build(c.Key("commit-details-hash")).OnClick(func() {
				w.services.WriteClipboard(d.Hash)
				w.toast(locales.GitHashCopied(d.Short))
			})
		})
		author := d.Author
		if d.Email != "" {
			author += " <" + d.Email + ">"
		}
		ui.Text(c, author).FontSize(theme.FontUI).TextColor(p.Text2)
		ui.Text(c, w.gitDisplayDate(d.When)).FontSize(theme.FontCaption).TextColor(p.Text3)
		ui.Text(c, locales.GitCommitterLabel()+" · "+d.Committer+" <"+d.CommitterEmail+"> · "+w.gitDisplayDate(d.CommittedAt)).FontSize(theme.FontCaption).TextColor(p.Text2)
		if len(d.Refs) > 0 {
			names := make([]string, 0, len(d.Refs))
			for _, ref := range d.Refs {
				names = append(names, ref.Name)
			}
			ui.Text(c, strings.Join(names, " · ")).FontSize(theme.FontCaption).TextColor(p.AccentText)
		}
		if d.Body != "" {
			ui.Text(c, d.Body).FontSize(theme.FontBody).TextColor(p.Text)
		}
		if len(d.ParentGroups) == 1 && d.ParentGroups[0].Parent.Hash != "" {
			parent := d.ParentGroups[0].Parent
			label := locales.GitOpenParent() + " · " + parent.Short
			link := ui.ButtonBase(c.Key("commit-parent")).AlignSelf(ui.Start).Role(ui.RoleLink).Label(label).Tooltip(parent.Subject).Cursor(ui.CursorPointer)
			if link.Hovered() {
				link.Background(p.Hover)
			}
			link.Children(func() { ui.Text(c, label).FontSize(theme.FontCaption).TextColor(p.AccentText) })
			link.OnClick(func() { openParent(parent) })
		}
		summary := locales.GitCommitNoFiles()
		if len(d.Files) > 0 {
			summary = locales.GitCommitFilesCount(len(d.Files))
		}
		ui.Text(c, summary).Margin(theme.Space8, 0, 0, 0).FontSize(theme.FontCaption).FontWeight(theme.WeightSemibold).TextColor(p.Text2)
	})
}

func (w *Workbench) gitDisplayDate(when time.Time) string {
	if w.set.GitDateFormat == "relative" {
		return relTime(when, time.Now())
	}
	return when.Local().Format(time.DateTime)
}
