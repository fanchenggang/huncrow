package app

import (
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/locales"
)

type commitDoc struct {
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
		detail, err := d.repo.CommitDetails(ctx, d.commit.Hash)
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
	selected := keyboardRows(&d.list)
	d.list.Key = func(i int) any {
		if i == 0 {
			return "commit-meta"
		}
		return detail.Files[i-1].Path
	}
	d.list.Label = func(i int) string {
		if i == 0 {
			return detail.Subject
		}
		return detail.Files[i-1].Path
	}
	open := func(f gitx.CommitFile) {
		t.preview = false
		w.setActiveGroup(t.group)
		w.openCommitDiff(*detail, f)
	}
	listTheme(c, p).Children(func() {
		list := ui.List(c.Key("commit-details-files"), &d.list, len(detail.Files)+1).Grow(1).MinHeight(0).
			Padding(theme.Space8, theme.ScrollbarGutter, theme.Space8, theme.Space8).Label(locales.GitOpenCommitDetails())
		if list.Focused() && list.Shortcut(0, ui.KeyEnter) && *selected > 0 && *selected <= len(detail.Files) {
			open(detail.Files[*selected-1])
		}
		list.Rows(func(row ui.ListRow) {
			if row.Index == 0 {
				w.commitMetadata(row.Context, p, detail)
				return
			}
			f := detail.Files[row.Index-1]
			commitFileRow(row, p, f, func() { open(f) })
		})
	})
}

func (w *Workbench) commitMetadata(c *ui.Context, p *theme.Palette, d *gitx.CommitDetail) {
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
		ui.Text(c, d.When.Local().Format(time.DateTime)).FontSize(theme.FontCaption).TextColor(p.Text3)
		if d.Body != "" {
			ui.Text(c, d.Body).FontSize(theme.FontBody).TextColor(p.Text)
		}
		summary := locales.GitCommitNoFiles()
		if len(d.Files) > 0 {
			summary = locales.GitCommitFilesCount(len(d.Files))
		}
		ui.Text(c, summary).Margin(theme.Space8, 0, 0, 0).FontSize(theme.FontCaption).FontWeight(theme.WeightSemibold).TextColor(p.Text2)
	})
}
