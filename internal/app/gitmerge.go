package app

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/locales"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func (t *docTab) mergeDoc() *mergeWorkspace {
	if t == nil || t.review == nil {
		return nil
	}
	return t.review.result.merge
}
func (m *mergeWorkspace) dirty() bool {
	return !m.file.Resolved && (m.savedGeneration != m.generation || m.result != nil && m.result.Buffer.Version() != m.version)
}

type mergeWorkspace struct {
	savedGeneration            uint64
	top                        map[*editor.State]int
	file                       gitx.MergeFile
	model                      gitx.MergeEditor
	base, ours, theirs, result *editor.State
	version, generation        uint64
	index                      int
	showBase                   bool
	undo, redo                 []gitx.MergeEditor
	timer                      *time.Timer
	saving, queued             bool
}

func (w *Workbench) openMergeQueue(files []string, index int) {
	if index < 0 || index >= len(files) {
		return
	}
	w.openMergeFile(files[index])
	if t := w.activeTab(); t != nil && t.review != nil {
		t.review.mergeQueue = files
	}
}
func (w *Workbench) nextMergeFile(t *docTab, m *mergeWorkspace, back, ask bool) bool {
	if t.mergeDoc() != m {
		return false
	}
	queue := t.review.mergeQueue
	i := slices.Index(queue, m.file.Path)
	if i < 0 {
		return false
	}
	if back {
		i--
	} else {
		i++
	}
	if i < 0 || i >= len(queue) {
		return false
	}
	run := func() { w.openMergeQueue(queue, i) }
	if ask {
		w.confirmGit(locales.GitReviewNextConflict(), queue[i], false, run)
	} else {
		run()
	}
	return true
}
func (w *Workbench) navigateMerge(t *docTab, m *mergeWorkspace, back bool) {
	next := m.model.NextPending(m.index, back)
	if (next < 0 || back && next >= m.index || !back && next <= m.index) && w.nextMergeFile(t, m, back, true) {
		return
	}
	m.navigate(next)
}
func (w *Workbench) openMergeFile(name string) {
	r := w.git.repo
	if r == nil {
		return
	}
	auto := w.set.GitMergeAutoApplyNonConflicting
	w.showGitReview("merge:"+name, locales.GitConflictTitle()+" · "+path.Base(name), func(ctx context.Context) (res reviewResult, err error) {
		f, err := r.MergeFile(ctx, name)
		if err != nil {
			return res, err
		}
		m := &mergeWorkspace{file: f, index: -1}
		res.merge = m
		if f.Editable() {
			m.model, err = r.OpenMergeEditor(ctx, f)
			if err != nil {
				return res, err
			}
			if auto && f.Draft == nil && !f.Resolved {
				m.model = m.model.ApplyNonConflicting("all")
			}
			m.index = m.model.NextPending(-1, false)
			if m.index < 0 && len(m.model.Chunks) > 0 {
				m.index = 0
			}
		}
		return res, nil
	})
}
func (m *mergeWorkspace) editorState(text, label string, readonly bool) *editor.State {
	return &editor.State{Buffer: editor.NewBuffer(text), Label: label, ReadOnly: readonly, LineNumbers: editor.LineNumbersOn}
}
func (m *mergeWorkspace) initialize() {
	if m.result != nil {
		return
	}
	m.ours = m.editorState(m.file.Ours.Text, locales.GitMergeOurs(), true)
	m.theirs = m.editorState(m.file.Theirs.Text, locales.GitMergeTheirs(), true)
	m.base = m.editorState(m.file.Base.Text, locales.GitMergeBase(), true)
	m.result = m.editorState(m.model.Draft.Result, locales.GitMergeResult(), m.file.Resolved)
	m.top = map[*editor.State]int{}
	m.version = m.result.Buffer.Version()
	m.navigate(m.index)
}
func (m *mergeWorkspace) navigate(index int) {
	if index < 0 || index >= len(m.model.Chunks) {
		return
	}
	m.index = index
	chunk := m.model.Chunks[index]
	m.base.ScrollTo(chunk.BaseRange.Start)
	m.ours.ScrollTo(chunk.OursRange.Start)
	m.theirs.ScrollTo(chunk.TheirsRange.Start)
	decision := m.model.Draft.Decisions[index]
	if !decision.NoRange {
		m.result.ScrollTo(strings.Count(m.model.Draft.Result[:decision.Start], "\n"))
	}
}
func (m *mergeWorkspace) remember(prior gitx.MergeEditor) {
	m.undo = append(m.undo, prior)
	bytes := 0
	for i := len(m.undo) - 1; i >= 0; i-- {
		bytes += len(m.undo[i].Draft.Result)
		if i < len(m.undo)-1 && (bytes > 16<<20 || len(m.undo)-i > 100) {
			m.undo = m.undo[i+1:]
			break
		}
	}
	m.redo = nil
}
func (w *Workbench) changeMerge(t *docTab, m *mergeWorkspace, next gitx.MergeEditor, fromInput bool) {
	m.remember(m.model)
	w.setMergeModel(t, m, next, fromInput)
}
func (w *Workbench) setMergeModel(t *docTab, m *mergeWorkspace, next gitx.MergeEditor, fromInput bool) {
	m.model = next
	m.generation++
	t.metaVer++
	t.preview = false
	if !fromInput {
		m.result.Buffer = editor.NewBuffer(next.Draft.Result)
		m.version = m.result.Buffer.Version()
		m.navigate(m.index)
	}
	if m.timer != nil {
		m.timer.Stop()
	}
	gen := m.generation
	doc, docGen := t.review, t.review.gen
	repo := doc.repo
	m.timer = time.AfterFunc(300*time.Millisecond, func() {
		w.updateLive(func() {
			if req := w.pendingClose(); req != nil && slices.Contains(req.ids, t.id) {
				return
			}
			if repo == w.git.repo && gen == m.generation && w.hasTab(t) && t.review == doc && doc.gen == docGen && doc.result.merge == m && !doc.busy {
				w.saveMergeDraft(t, m)
			}
		})
	})
}
func (w *Workbench) saveMergeDraft(t *docTab, m *mergeWorkspace) {
	if !w.hasTab(t) || t.review == nil || t.review.result.merge != m || t.review.busy || m.file.Resolved || t.review.repo != w.git.repo {
		return
	}
	if m.saving {
		m.queued = true
		return
	}
	if m.timer != nil {
		m.timer.Stop()
	}
	m.saving = true
	repo, ctx, draft, file, gen := w.git.repo, w.git.ctx, m.model.Draft, m.file, m.generation
	go func() {
		err := repo.SaveMergeDraft(ctx, file, draft)
		w.updateLive(func() {
			m.saving = false
			if repo != w.git.repo || t.mergeDoc() != m {
				w.continueClose()
				return
			}
			if err == nil {
				m.savedGeneration = gen
			}
			if m.queued {
				m.queued = false
				w.saveMergeDraft(t, m)
				return
			}
			if err != nil && m.generation == gen && w.hasTab(t) && t.review != nil && t.review.result.merge == m {
				w.gitFailed(err, "merge")
				w.abortClose(t)
			}
			w.continueClose()
		})
	}()
}
func (w *Workbench) captureMergeInput(t *docTab, m *mergeWorkspace) {
	if m.result == nil {
		return
	}
	if v := m.result.Buffer.Version(); v != m.version {
		m.version = v
		w.changeMerge(t, m, m.model.EditResult(m.result.Buffer.String()), true)
	}
}
func (w *Workbench) mergeWorkspaceView(c *ui.Context, p *theme.Palette, t *docTab, m *mergeWorkspace) {
	f := m.file
	editable := f.Editable()
	disabled := w.git.busy || t.review.busy
	refresh := func() { w.loadGitReview(t, t.review.source, true) }
	if editable {
		m.initialize()
		if m.result.OnInput == nil {
			bindings := editor.DefaultBindings()
			m.result.OnInput = func(ev ui.InputEvent) bool {
				if ev.Kind != ui.InputKeyDown || m.file.Resolved {
					return false
				}
				for _, b := range bindings {
					if b.ThenKey == 0 && b.Mods == ev.Mods && b.Key == ev.Key && (b.Command == editor.Undo || b.Command == editor.Redo) {
						w.captureMergeInput(t, m)
						w.mergeUndoRedo(t, m, b.Command == editor.Redo)
						return true
					}
				}
				return false
			}
		}
		w.captureMergeInput(t, m)
	}
	ui.Row(c).Padding(theme.Space4, theme.Space8).Gap(theme.Space6).Children(func() {
		ui.Text(c, f.Path).Grow(1).MinWidth(0).SingleLine().Tooltip(f.Path).TextColor(p.Text).FontSize(theme.FontTitle)
		if editable {
			resolved, total, pending := m.model.Progress()
			ui.Text(c, fmt.Sprintf("%d/%d", resolved, total)).FontSize(theme.FontCaption).TextColor(p.Text2)
			for _, back := range []bool{true, false} {
				label, icon := locales.GitMergeNext(), icons.ArrowRight
				if back {
					label, icon = locales.GitMergePrev(), icons.ArrowLeft
				}
				action := "git.mergeNext"
				if back {
					action = "git.mergePrevious"
				}
				IconButton{Icon: icon, Label: label, Keys: w.shortcut(action), Disabled: pending == 0 && len(t.review.mergeQueue) < 2}.Build(c.Key(label)).OnClick(func() { w.navigateMerge(t, m, back) })
			}
		}
		b := IconButton{Icon: icons.More, Label: locales.GitOperationActions(), Disabled: disabled}.Build(c.Key("merge-menu"))
		w.popupMenu(c, p, b, popupMenuOptions{ID: "merge-actions", At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd}, func() []menuEntry { return w.mergeActions(t, m) })
		IconButton{Icon: icons.Refresh, Label: locales.GitGraphRefresh(), Disabled: disabled}.Build(c.Key("reload")).OnClick(func() {
			if m.generation > 0 {
				w.confirmGit(locales.GitGraphRefresh(), locales.GitMergeDiscardDraft(), true, refresh)
			} else {
				refresh()
			}
		})
	})
	if m.model.DraftDiffers || m.model.DraftUnaligned {
		ui.Text(c, locales.GitMergeDraftDifferent()).FontSize(theme.FontCaption).TextColor(p.Text2)
	}
	if f.DraftStale {
		ui.Text(c, locales.GitMergeStale()).FontSize(theme.FontCaption).TextColor(p.Text2)
	}
	if !editable {
		detail := f.Special
		if f.Binary {
			detail = locales.DiffNotText()
		} else if f.TooLarge {
			detail = locales.NoticeTooLargeTitle()
		}
		notice(c, p, icons.Warning, locales.GitMergeUnavailable(), detail, nil)
		return
	}
	if m.index >= 0 {
		ui.Row(c).Padding(theme.Space4, theme.Space8).Gap(theme.Space6).Children(func() {
			IconButton{Icon: icons.ChevronRight, Label: locales.GitMergeCycle()}.Build(c.Key("cycle")).OnClick(func() { m.navigate((m.index + 1) % len(m.model.Chunks)) })
			ui.Text(c, fmt.Sprintf("%d/%d", m.index+1, len(m.model.Chunks))).TextColor(p.Text2).FontSize(theme.FontCaption)
			if !f.Resolved {
				for _, a := range []struct{ id, label string }{{"ours", locales.GitMergeOurs()}, {"theirs", locales.GitMergeTheirs()}, {"both-ours-first", locales.GitMergeBothOurs()}, {"both-theirs-first", locales.GitMergeBothTheirs()}} {
					linkButton(c.Key(a.id), p, a.label, disabled).OnClick(func() { w.changeMerge(t, m, m.model.Choose(m.index, a.id), false) })
				}
			}
		})
	}
	ui.Row(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Gap(theme.Hairline).Children(func() {
		states := []*editor.State{m.ours, m.result, m.theirs}
		if m.showBase {
			states = []*editor.State{m.base, m.ours, m.result, m.theirs}
		}
		for i, st := range states {
			ui.Column(c.Key("col-" + strconv.Itoa(i))).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
				ui.Text(c, st.Label).Padding(theme.Space4, theme.Space8).TextColor(p.Text2).FontSize(theme.FontCaption)
				st.Theme = w.editorTheme(p)
				st.Font = w.codeFont()
				view := editor.View(c.Key(st.Label), st).Grow(1).MinHeight(0).MinWidth(0)
				if view.FocusWithin() && !disabled {
					if w.gitShortcut("git.mergeBack", c.Shortcut) {
						w.closeTabs([]int{t.id})
						return
					}
					if w.gitShortcut("git.mergeNext", c.Shortcut) {
						w.navigateMerge(t, m, false)
					}
					if w.gitShortcut("git.mergePrevious", c.Shortcut) {
						w.navigateMerge(t, m, true)
					}
				}
				top, _ := st.VisibleLines()
				prev, known := m.top[st]
				m.top[st] = top
				if known && prev != top && view.Hovered() {
					names := map[*editor.State]string{m.ours: "ours", m.theirs: "theirs", m.result: "result", m.base: "base"}
					from := m.model.LineRanges(names[st])
					for _, other := range states {
						if other != st {
							other.ScrollTo(int(gitx.MapMergeLine(from, m.model.LineRanges(names[other]), float64(top))))
						}
					}
				}
			})
		}
	})
}
func (w *Workbench) mergeActions(t *docTab, m *mergeWorkspace) []menuEntry {
	f := m.file
	var items []menuEntry
	reload := func() {
		if w.hasTab(t) && t.mergeDoc() == m && !m.file.Resolved {
			if w.nextMergeFile(t, m, false, false) {
				if t.mergeDoc() == m {
					w.loadGitReview(t, t.review.source, true)
				}
				return
			}
		}
		if w.hasTab(t) && t.mergeDoc() == m {
			w.loadGitReview(t, t.review.source, true)
		}
	}
	write := func(action string) {
		label := mergeActionName(action)
		submit := func(choice string) {
			w.mutateGitThen(func(ctx context.Context, r *gitx.Repo) error {
				if choice == "unresolve" {
					return r.UnresolveConflict(ctx, f)
				}
				return r.ResolveConflict(ctx, f, choice)
			}, func(err error) {
				if errors.Is(err, gitx.ErrConflictMarkers) {
					w.confirmGit(locales.GitMergeMarkers(), f.Path, true, func() {
						w.mutateGitThen(func(ctx context.Context, r *gitx.Repo) error { return r.ResolveConflict(ctx, f, "mark-with-markers") }, func(err error) {
							if err != nil {
								w.gitFailed(err, "merge")
							} else {
								reload()
							}
						})
					})
					return
				}
				if err != nil {
					w.gitFailed(err, "merge")
				} else {
					reload()
				}
			})
		}
		w.confirmGit(label, f.Path, true, func() { submit(action) })
	}
	if f.Resolved {
		return []menuEntry{{Icon: icons.Discard, Label: locales.GitMergeReopen(), Danger: true, Do: func() { write("unresolve") }}}
	}
	if f.Editable() {
		add := func(label string, run func()) {
			items = append(items, menuEntry{Icon: icons.Edit, Label: label, Do: run})
		}
		add(locales.GitMergeApply(), func() {
			_, _, pending := m.model.Progress()
			draft := m.model.Draft
			apply := func() {
				w.mutateGitThen(func(ctx context.Context, r *gitx.Repo) error { return r.ApplyMerge(ctx, f, draft.Result) }, func(err error) {
					if err != nil {
						w.gitFailed(err, "merge")
					} else {
						reload()
					}
				})
			}
			if !f.HasMarkers && f.WorktreeTextAvailable && f.WorktreeText != draft.Result {
				run := apply
				apply = func() { w.confirmGit(locales.GitMergeApply(), locales.GitMergeOverwriteWorking(), true, run) }
			}
			if pending > 0 {
				w.confirmGit(locales.GitMergeApply(), locales.GitMergePending(), true, apply)
			} else {
				apply()
			}
		})
		add(locales.GitMergeDraft(), func() { w.saveMergeDraft(t, m) })
		add(locales.GitMergeBase(), func() { m.showBase = !m.showBase })
		add(locales.GitMergeClean(), func() { w.changeMerge(t, m, m.model.ApplyNonConflicting("all"), false) })
		add(locales.GitResolveSimple(), func() {
			snapshot, gen := m.model, m.generation
			gitReadUI(w, func(ctx context.Context, r *gitx.Repo) (gitx.MergeEditor, error) {
				model, _, err := r.ResolveSimpleChunks(ctx, snapshot)
				return model, err
			}, func(next gitx.MergeEditor) {
				if m.generation == gen && w.hasTab(t) && t.review != nil && t.review.result.merge == m {
					w.changeMerge(t, m, next, false)
				}
			})
		})
		if m.index >= 0 {
			for _, id := range []string{"ignore-ours", "ignore-theirs", "whole-ours", "whole-theirs"} {
				add(mergeActionName(id), func() { w.changeMerge(t, m, m.model.Choose(m.index, id), false) })
			}
		}
		for _, side := range []string{"ours", "theirs"} {
			add(mergeActionName(side), func() { w.changeMerge(t, m, m.model.AcceptFile(side), false) })
		}
		add(locales.GitMergeRevert(), func() {
			w.confirmGit(locales.GitMergeRevert(), f.Path, true, func() { w.changeMerge(t, m, m.model.Revert(), false) })
		})
		items = append(items, menuEntry{Icon: icons.ArrowLeft, Label: locales.ActionUndo(), Disabled: len(m.undo) == 0, Do: func() { w.mergeUndoRedo(t, m, false) }}, menuEntry{Icon: icons.ArrowRight, Label: locales.GitMergeRedo(), Disabled: len(m.redo) == 0, Do: func() { w.mergeUndoRedo(t, m, true) }})
	} else if f.Special != "submodule" {
		for _, id := range []string{"ours", "theirs"} {
			items = append(items, menuEntry{Icon: icons.Check, Label: mergeActionName(id), Do: func() { write(id) }})
		}
	}
	for _, id := range []string{"mark-resolved", "delete"} {
		items = append(items, menuEntry{Icon: icons.Check, Label: mergeActionName(id), Danger: id == "delete", Do: func() { write(id) }})
	}
	items = append(items, menuEntry{Icon: icons.Terminal, Label: locales.GitRunInTerminal(), Do: func() { r := w.git.repo; w.runInTerminal(r.Root(), r.ConflictCommand(w.goos == "windows")) }})
	return items
}
func mergeActionName(id string) string {
	switch id {
	case "unresolve":
		return locales.GitMergeReopen()
	case "ours":
		return locales.GitMergeWholeOurs()
	case "theirs":
		return locales.GitMergeWholeTheirs()
	case "whole-ours":
		return locales.GitMergeChunkOurs()
	case "whole-theirs":
		return locales.GitMergeChunkTheirs()
	case "ignore-ours":
		return locales.GitMergeIgnoreOurs()
	case "ignore-theirs":
		return locales.GitMergeIgnoreTheirs()
	case "delete":
		return locales.GitMergeDelete()
	default:
		return locales.GitMergeMark()
	}
}

func (w *Workbench) navigateActiveMerge(back bool) {
	t := w.activeTab()
	if t == nil || t.review == nil || t.review.repo != w.git.repo || t.review.busy {
		return
	}
	if m := t.review.result.merge; m != nil && m.result != nil {
		w.navigateMerge(t, m, back)
	}
}

func (w *Workbench) mergeUndoRedo(t *docTab, m *mergeWorkspace, redo bool) {
	src, dst := &m.undo, &m.redo
	if redo {
		src, dst = dst, src
	}
	n := len(*src)
	if n == 0 {
		return
	}
	next := (*src)[n-1]
	*src = (*src)[:n-1]
	*dst = append(*dst, m.model)
	w.setMergeModel(t, m, next, false)
}
