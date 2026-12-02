package app

import (
	"context"
	"fmt"
	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/locales"
	"github.com/egoist/mygo/ui"
	"path"
	"strconv"
	"strings"
	"time"
)

func (w *Workbench) locateGitFile(f gitx.FileStatus) {
	w.showView(viewGit)
	g := &w.git
	g.revealChange = f.Path
	switch {
	case f.Conflict:
		g.conflictCollapsed = false
	case w.set.GitChangelistGrouping:
		d := &g.changelists
		id := d.state.ListOf(f.Path)
		if d.collapsed[id] {
			d.toggleGroup(id)
		}
	case f.Index == '?':
		g.untrackedCollapsed = false
	default:
		g.trackedCollapsed = false
	}
}
func (w *Workbench) fileGitActions(file string) []menuEntry {
	name, ok := w.git.relPath(file)
	if !ok || w.git.repo == nil {
		return nil
	}
	entries := []menuEntry{{Icon: icons.Recent, Label: locales.GitFileHistory(), Do: func() { w.openFileHistory(name, "") }}, {Icon: icons.Blame, Label: locales.GitFileBlame(), Do: func() { w.openBlame(name, "") }}}
	if f, ok := w.git.byRel[name]; ok {
		disabled := w.git.busy || w.git.pending[f.Path] || f.Conflict
		entries = append(entries, menuEntry{Icon: icons.Diff, Label: locales.GitOpenChanges(), Do: func() { w.openGitFileDiff(f) }})
		if checkOf(f) != ui.CheckOn {
			entries = append(entries, menuEntry{Icon: icons.Add, Label: locales.GitStageFile(path.Base(name)), Disabled: disabled, Do: func() { w.setFileStage(f, false) }})
		}
		if checkOf(f) != ui.CheckOff {
			entries = append(entries, menuEntry{Icon: icons.Minus, Label: locales.GitUnstageFile(path.Base(name)), Disabled: disabled, Do: func() { w.setFileStage(f, true) }})
		}
	}
	return entries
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
					{Icon: icons.Recent, Label: locales.GitOpenLog(), Do: func() { w.locateLogSHA(cm.Hash) }},
					{Icon: icons.Copy, Label: locales.ActionCopyPath(), Do: func() { w.services.WriteClipboard(e.Path) }},
					{Icon: icons.Commit, Label: locales.GitOpenCommitDetails(), Do: func() { w.openCommitTab(cm) }},
					{Icon: icons.Blame, Label: locales.GitFileBlame(), Disabled: e.Status == 'D', Do: func() { w.openBlame(e.Path, cm.Hash) }},
					{Icon: icons.Diff, Label: locales.GitCompareWorking(), Do: func() {
						w.openRevisionDiff(diffRange, cm.Hash, "", cm.Short, gitx.CommitFile{Path: name, OrigPath: e.Path})
					}},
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
			res := reviewResult{replace: page.Start == 1, blame: true}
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
			if page.PlainTextAvailable {
				res.plain = reviewText(page.PlainText, name)
				return res, nil
			}
			for _, l := range page.Lines {
				meta := page.Commits[l.Hash]
				n := page.Navigation(l)
				row := reviewRow{code: true, title: strconv.Itoa(l.Number) + "    " + l.Text}
				if l.SegmentStart {
					row.annotation = meta.Short
					if meta.Uncommitted {
						row.annotation = locales.GitWorkingTreeName()
					}
					row.verbose = row.annotation + " · " + meta.Author
					if !meta.When.IsZero() {
						row.verbose += " · " + meta.When.Local().Format(time.DateOnly)
					}
				}
				row.open = func() { w.blameLineDiff(n, l.Number) }
				row.menu = []menuEntry{{Icon: icons.Diff, Label: locales.GitOpenChanges(), Do: row.open}, {Icon: icons.Recent, Label: locales.GitFileHistory(), Do: func() { w.openFileHistory(n.HistoryPath, n.HistoryRevision) }}}
				if n.CommitSHA != "" {
					cm := gitx.LogCommit{Hash: meta.Hash, Short: meta.Short, Subject: meta.Subject, Author: meta.Author, Email: meta.Email, When: meta.When}
					row.menu = append(row.menu, menuEntry{Icon: icons.Commit, Label: locales.GitOpenCommitDetails(), Do: func() { w.openCommitTab(cm) }}, menuEntry{Icon: icons.Recent, Label: locales.GitOpenLog(), Do: func() { w.locateLogSHA(n.CommitSHA) }}, menuEntry{Icon: icons.Copy, Label: locales.GitCopyHash(), Do: func() { w.services.WriteClipboard(n.CommitSHA) }})
				}
				if n.PreviousHash != "" {
					row.menu = append(row.menu, menuEntry{Icon: icons.Blame, Label: locales.GitBlameParent(), Do: func() { w.openBlame(n.PreviousPath, n.PreviousHash) }})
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

func (w *Workbench) blameLineDiff(n gitx.BlameNavigation, displayed int) {
	q := n.Diff
	if q.Scope == "working" {
		w.openDiff(diffWorking, w.git.absPath(q.Path), max(0, displayed-1))
		return
	}
	if q.Scope != "commit" {
		return
	}
	gitReadUI(w, func(ctx context.Context, r *gitx.Repo) (gitx.CommitDetail, error) {
		return r.CommitDetailsLimit(ctx, q.To, 1)
	}, func(d gitx.CommitDetail) {
		from := ""
		if len(d.Parents) > 0 {
			from = d.Parents[0]
		}
		w.openRevisionDiffAt(diffCommit, from, q.To, d.Short, gitx.CommitFile{Path: q.Path, OrigPath: q.OrigPath}, max(0, n.OriginalLine-1), nil)
	})
}
func (w *Workbench) previewGitFile(path string) {
	t := w.openFile(path, true)
	if t == nil || !t.preview || !w.set.GitBlameRenderer {
		return
	}
	t.previewBlame = true
	if t.kind != kindLoading {
		w.finishBlamePreview(t)
	}
}
func (w *Workbench) finishBlamePreview(t *docTab) {
	if !t.previewBlame {
		return
	}
	t.previewBlame = false
	if !w.set.GitBlameRenderer || !t.preview || t != w.activeTab() || t.kind != kindText || t.dirty() {
		return
	}
	if name, ok := w.git.relPath(t.path); ok {
		w.openBlame(name, "")
	}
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
				group := revisionFileGroup(page.Files)
				for _, f := range page.Files {
					res.rows = append(res.rows, reviewRow{title: f.Path, note: changeCount(f), open: func() {
						w.openRevisionDiff(diffRange, page.Base, target, shortRevision(page.Left)+" ↔ "+shortRevision(page.Right), f.CommitFile, group...)
					}})
				}
			}
			for _, cm := range page.Commits {
				res.rows = append(res.rows, reviewRow{title: cm.Subject, note: cm.Short + " · " + cm.Author + " · " + cm.When.Local().Format(time.DateOnly), open: func() { w.locateLogSHA(cm.Hash) }, menu: []menuEntry{{Icon: icons.Commit, Label: locales.GitOpenCommitDetails(), Do: func() { w.openCommitTab(cm) }}}})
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
