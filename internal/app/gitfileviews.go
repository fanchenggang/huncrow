package app

import (
	"context"
	"fmt"
	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/locales"
	"path"
	"strconv"
	"strings"
	"time"
)

func (w *Workbench) fileGitActions(file string) []menuEntry {
	name, ok := w.git.relPath(file)
	if !ok || w.git.repo == nil {
		return nil
	}
	return []menuEntry{{Icon: icons.Recent, Label: locales.GitFileHistory(), Do: func() { w.openFileHistory(name, "") }}, {Icon: icons.Blame, Label: locales.GitFileBlame(), Do: func() { w.openBlame(name, "") }}}
}
func (w *Workbench) openFileHistory(name, rev string) {
	r := w.git.repo
	if r == nil {
		return
	}
	limit := w.set.GitLogPageSize
	var load func(string, int) reviewSource
	load = func(pinned string, skip int) reviewSource {
		return func(ctx context.Context) (reviewResult, error) {
			page, err := r.FileHistory(ctx, name, pinned, skip, limit)
			res := reviewResult{}
			if err != nil {
				return res, err
			}
			for _, e := range page.Entries {
				cm := e.LogCommit
				parent := ""
				if len(cm.Parents) > 0 {
					parent = cm.Parents[0]
				}
				diff := func() { w.openRevisionDiff(diffCommit, parent, cm.Hash, cm.Short, e.CommitFile) }
				res.rows = append(res.rows, reviewRow{title: cm.Subject, note: cm.Short + " · " + cm.Author + " · " + e.Path + " " + changeCount(e.FileChange), open: diff, menu: []menuEntry{
					{Icon: icons.Commit, Label: locales.GitOpenCommitDetails(), Do: func() { w.openCommitTab(cm) }},
					{Icon: icons.Blame, Label: locales.GitFileBlame(), Disabled: e.Status == 'D', Do: func() { w.openBlame(e.Path, cm.Hash) }},
					{Icon: icons.Diff, Label: locales.GitCompareWorking(), Do: func() { w.openRevisionDiff(diffRange, cm.Hash, "", cm.Short, e.CommitFile) }},
				}})
			}
			if page.Next > 0 {
				res.more = load(page.Revision, page.Next)
			}
			return res, nil
		}
	}
	w.showGitReview("file-history:"+rev+":"+name, locales.GitFileHistory()+" · "+name, load(rev, 0))
}
func changeCount(f gitx.FileChange) string {
	if f.Binary {
		return locales.DiffNotText()
	}
	return fmt.Sprintf("+%d −%d", f.Additions, f.Deletions)
}

func (w *Workbench) openBlame(name, rev string) {
	r := w.git.repo
	if r == nil {
		return
	}
	goos := w.goos
	limit := w.set.GitLogPageSize
	var load func(*gitx.BlamePage) reviewSource
	load = func(previous *gitx.BlamePage) reviewSource {
		return func(ctx context.Context) (reviewResult, error) {
			var page gitx.BlamePage
			var err error
			if previous == nil {
				page, err = r.Blame(ctx, name, rev, 1, limit)
			} else {
				page, err = r.ContinueBlame(ctx, *previous, limit)
			}
			res := reviewResult{replace: page.Start == 1}
			if err != nil {
				return res, err
			}
			switch {
			case page.Binary:
				res.hint = locales.DiffNotText()
			case page.TooLarge:
				res.hint = locales.NoticeTooLargeTitle()
			case page.Unavailable != "":
				res.hint = locales.GitBlameUnavailable()
			}
			if len(page.TerminalArgs) > 0 {
				res.actions = append(res.actions, menuEntry{Icon: icons.Terminal, Label: locales.GitRunInTerminal(), Do: func() { w.runInTerminal(r.Root(), shellLine(page.TerminalArgs, goos)) }})
			}
			for _, l := range page.Lines {
				meta := page.Commits[l.Hash]
				hash := meta.Short
				if meta.Uncommitted {
					hash = locales.GitWorkingTreeName()
				}
				row := reviewRow{title: strconv.Itoa(l.Number) + "   " + l.Text, note: hash + " · " + meta.Author, menu: []menuEntry{{Icon: icons.Recent, Label: locales.GitFileHistory(), Do: func() { w.openFileHistory(name, rev) }}}}
				if !meta.Uncommitted {
					cm := gitx.LogCommit{Hash: meta.Hash, Short: meta.Short, Subject: meta.Subject, Author: meta.Author, Email: meta.Email, When: meta.When}
					row.open = func() { w.openCommitTab(cm) }
					row.menu = append(row.menu, menuEntry{Icon: icons.Commit, Label: locales.GitOpenCommitDetails(), Do: row.open})
					if meta.PreviousHash != "" {
						row.menu = append(row.menu, menuEntry{Icon: icons.Blame, Label: locales.GitBlameParent(), Do: func() { w.openBlame(meta.PreviousPath, meta.PreviousHash) }})
					}
				}
				res.rows = append(res.rows, row)
			}
			if page.Next > 0 {
				res.more = load(&page)
			}
			return res, nil
		}
	}
	w.showGitReview("blame:"+rev+":"+name, locales.GitFileBlame()+" · "+path.Base(name), load(nil))
}

func (w *Workbench) compareForm(left, right string) {
	w.askGitForm(gitForm{title: locales.GitCompareRefs(), accept: locales.ActionCompare(), fields: []gitField{{label: locales.GitLeftRevision(), value: left}, {label: locales.GitRightRevision(), value: right, optional: true}}, submit: func(a []string) { w.openComparison(strings.TrimSpace(a[0]), strings.TrimSpace(a[1])) }})
}
func (w *Workbench) openComparison(left, right string) {
	r := w.git.repo
	if r == nil {
		return
	}
	limit := w.set.GitLogPageSize
	var load func(string, string, int) reviewSource
	load = func(a, b string, skip int) reviewSource {
		return func(ctx context.Context) (reviewResult, error) {
			page, err := r.Compare(ctx, a, b, skip, limit)
			res := reviewResult{}
			if err != nil {
				return res, err
			}
			if page.FilesTruncated {
				res.hint = locales.GitResultsTruncated()
			}
			if skip == 0 {
				target := page.Left
				if page.Right == "" {
					target = ""
				}
				for _, f := range page.Files {
					res.rows = append(res.rows, reviewRow{title: f.Path, note: changeCount(f), open: func() {
						w.openRevisionDiff(diffRange, page.Base, target, shortRevision(page.Left)+" ↔ "+shortRevision(page.Right), f.CommitFile)
					}})
				}
			}
			for _, cm := range page.Commits {
				res.rows = append(res.rows, reviewRow{title: cm.Subject, note: cm.Short + " · " + cm.Author + " · " + cm.When.Local().Format(time.DateOnly), open: func() { w.openCommitTab(cm) }})
			}
			if page.Next > 0 {
				res.more = load(page.Left, page.Right, page.Next)
			}
			res.actions = []menuEntry{{Icon: icons.Edit, Label: locales.GitCompareRefs(), Do: func() { w.compareForm(left, right) }}}
			if right != "" {
				res.actions = append(res.actions, menuEntry{Icon: icons.Sync, Label: locales.GitSwapRevisions(), Do: func() { w.openComparison(right, left) }})
			}
			return res, nil
		}
	}
	w.showGitReview("compare:"+left+":"+right, locales.GitCompareRefs()+" · "+shortRevision(left)+" ↔ "+shortRevision(right), load(left, right, 0))
}

func shortRevision(ref string) string {
	if ref == "" {
		return locales.GitWorkingTreeName()
	}
	if len(ref) == 40 || len(ref) == 64 {
		return ref[:8]
	}
	return ref
}
