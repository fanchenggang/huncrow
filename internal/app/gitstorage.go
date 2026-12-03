package app

import (
	"context"
	"crypto/sha256"
	"fmt"
	"github.com/Licoy/huncrow/internal/fsutil"
	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui/editor"
	"maps"
	"slices"
	"strings"
	"time"
)

// gitReadUI publishes results only to the repository that started the action.
func gitReadUI[T any](w *Workbench, read func(context.Context, *gitx.Repo) (T, error), done func(T)) {
	r, ctx, gen := w.git.repo, w.git.ctx, w.git.gen
	if r == nil {
		return
	}
	go func() {
		value, err := read(ctx, r)
		w.updateLive(func() {
			if w.git.gen != gen || w.git.repo != r {
				return
			}
			if err != nil {
				w.gitFailed(err, "")
				return
			}
			done(value)
		})
	}()
}
func (w *Workbench) gitMutation(op string, run func(context.Context, *gitx.Repo) error) {
	w.mutateGitThen(run, func(err error) {
		if err != nil {
			w.gitFailed(err, op)
		}
	})
}
func (w *Workbench) mutateGitThen(run func(context.Context, *gitx.Repo) error, done func(error)) {
	if w.git.repo == nil || w.git.busy {
		return
	}
	w.git.busy = true
	w.gitWrite(run, func(err error) {
		w.git.busy = false
		done(err)
		for _, t := range w.tabs {
			if t.review != nil && t.review.repo == w.git.repo && t.review.mutable {
				w.loadGitReview(t, t.review.source, true)
			}
		}
	})
}
func (w *Workbench) confirmGit(label, body string, danger bool, run func()) {
	repo, gen := w.git.repo, w.git.gen
	w.ask = &askRequest{open: true, title: label, body: body, confirm: label, danger: danger, do: func() {
		if w.git.repo == repo && w.git.gen == gen {
			run()
		}
	}}
}
func (w *Workbench) showMutableReview(key, title string, source reviewSource) {
	w.showGitReview(key, title, source)
	if t := w.activeTab(); t != nil && t.review != nil {
		t.review.mutable = true
	}
}

func (w *Workbench) shelveForm(paths []string) {
	if len(paths) == 0 {
		return
	}
	checked := slices.Sorted(maps.Keys(w.git.selectedFiles))
	row := ""
	if len(paths) == 1 {
		row = paths[0]
	} else {
		checked = paths
	}
	gitReadUI(w, func(ctx context.Context, r *gitx.Repo) (gitx.ShelfSelection, error) {
		return r.ShelfSelection(ctx, row, checked)
	}, func(sel gitx.ShelfSelection) {
		if len(sel.Submodules) > 0 {
			w.ask = &askRequest{open: true, title: locales.GitUnsupportedShelf(), body: strings.Join(sel.Submodules, "\n")}
			return
		}
		w.shelvePathsForm(sel.Paths)
	})
}
func (w *Workbench) shelvePathsForm(paths []string) {
	label := locales.GitShelveSelected()
	w.askGitForm(gitForm{title: label, hint: strings.Join(paths, " · "), accept: label, fields: []gitField{{label: locales.GitShelfName()}}, submit: func(a []string) {
		w.gitMutation("shelve", func(ctx context.Context, r *gitx.Repo) error { _, err := r.ShelfCreate(ctx, a[0], paths); return err })
	}})
}
func (w *Workbench) openShelves() {
	r := w.git.repo
	w.showMutableReview("shelves", locales.GitShelves(), func(ctx context.Context) (res reviewResult, err error) {
		entries, err := r.Shelves(ctx)
		if err != nil {
			return res, err
		}
		res.actions = []menuEntry{{Icon: icons.Add, Label: locales.GitShelveSelected(), Do: func() {
			paths := slices.Sorted(maps.Keys(w.git.selectedFiles))
			if len(paths) == 0 {
				w.toast(locales.GitSelectChangesFirst())
				return
			}
			w.shelveForm(paths)
		}}}
		for _, s := range entries {
			inspect := func() { w.openShelfDetails(s) }
			menu := []menuEntry{{Icon: icons.Files, Label: locales.GitShowSavedChanges(), Do: inspect}, {Icon: icons.Restore, Label: locales.GitUnshelve(), Do: func() { w.unshelveForm(s) }}, {Icon: icons.Save, Label: locales.GitExportPatch(), Do: func() {
				w.exportPatch(func(ctx context.Context, r *gitx.Repo) ([]byte, error) { return r.ShelfPatch(ctx, s.ID) })
			}}, {Icon: icons.Delete, Label: locales.ActionDelete(), Danger: true, Do: func() {
				w.confirmGit(locales.ActionDelete(), s.Name, true, func() {
					w.gitMutation("shelf", func(ctx context.Context, r *gitx.Repo) error { return r.ShelfDrop(ctx, s.ID) })
				})
			}}}
			res.rows = append(res.rows, reviewRow{title: s.Name, note: s.Branch + " · " + s.Created.Local().Format(time.DateTime) + " · " + locales.GitCommitFilesCount(len(s.Files)), open: inspect, menu: menu})
		}
		return res, nil
	})
}
func (w *Workbench) openShelfDetails(s gitx.ShelfEntry) {
	r := w.git.repo
	w.showGitReview("shelf:"+s.ID, s.Name, func(ctx context.Context) (res reviewResult, err error) {
		for _, f := range s.Files {
			res.rows = append(res.rows, reviewRow{title: f.Path, note: string(f.Status)})
		}
		patch, truncated, err := r.ShelfPatchPreview(ctx, s.ID)
		if truncated {
			res.hint = locales.GitPatchTruncated()
		}
		if err != nil {
			return res, err
		}
		for line := range strings.SplitSeq(strings.TrimSuffix(string(patch), "\n"), "\n") {
			res.rows = append(res.rows, reviewRow{title: line})
		}
		res.actions = []menuEntry{{Icon: icons.Restore, Label: locales.GitUnshelve(), Do: func() { w.unshelveForm(s) }}, {Icon: icons.Save, Label: locales.GitExportPatch(), Do: func() {
			w.exportPatch(func(ctx context.Context, r *gitx.Repo) ([]byte, error) { return r.ShelfPatch(ctx, s.ID) })
		}}}
		return res, nil
	})
}
func (w *Workbench) unshelveForm(s gitx.ShelfEntry) {
	label := locales.GitUnshelve()
	w.askGitForm(gitForm{title: label, hint: s.Name, accept: label, fields: []gitField{{label: locales.GitKeepShelf(), check: true, value: "true"}, {label: locales.GitThreeWay(), check: true}}, submit: func(a []string) {
		w.gitMutation("unshelve", func(ctx context.Context, r *gitx.Repo) error {
			_, err := r.ShelfApply(ctx, s.ID, a[0] == "true", a[1] == "true")
			return err
		})
	}})
}
func (w *Workbench) exportPatch(source func(context.Context, *gitx.Repo) ([]byte, error)) {
	gitReadUI(w, source, w.savePatch)
}
func (w *Workbench) savePatch(patch []byte) { w.saveNamedPatch("changes.patch", patch) }
func (w *Workbench) saveNamedPatch(name string, patch []byte) {
	if w.win == nil {
		return
	}
	opts := mygo.SaveDialogOptions{Parent: w.win, Title: locales.GitExportPatch(), DefaultPath: name, ButtonLabel: locales.ActionSave()}
	gen := w.git.gen
	go func() {
		name, err := mygo.Dialog.Save(opts)
		if err == nil && name != "" {
			err = fsutil.WriteFileAtomic(name, patch, 0600)
		}
		w.updateLive(func() {
			if w.git.gen == gen && err != nil {
				w.gitFailed(err, "")
			}
		})
	}()
}
func reviewText(text, label string) *editor.State {
	return &editor.State{Buffer: editor.NewBuffer(strings.ToValidUTF8(text, "�")), Label: label, ReadOnly: true, LineNumbers: editor.LineNumbersOn}
}
func (w *Workbench) openPatchPreview(name string, data []byte) {
	key := fmt.Sprintf("patch:%x", sha256.Sum256(data))
	w.showGitReview(key, name, func(context.Context) (reviewResult, error) {
		return reviewResult{plain: reviewText(string(data), name), actions: []menuEntry{
			{Icon: icons.Copy, Label: locales.GitCopyPatch(), Do: func() { w.services.WriteClipboard(string(data)) }},
			{Icon: icons.Save, Label: locales.GitExportPatch(), Do: func() { w.saveNamedPatch(name, data) }},
		}}, nil
	})
}
func (w *Workbench) patchForm() {
	label := locales.GitImportPatch()
	w.askGitForm(gitForm{title: label, accept: locales.GitPreviewPatch(), fields: []gitField{{label: locales.GitPatchText(), multiline: true, optional: true}}, hint: locales.GitChoosePatchHint(), submit: func(a []string) {
		if strings.TrimSpace(a[0]) != "" {
			w.previewPatch([]byte(a[0]))
			return
		}
		opts := mygo.OpenDialogOptions{Parent: w.win, Title: label}
		gitReadUI(w, func(ctx context.Context, r *gitx.Repo) ([]byte, error) {
			paths, err := mygo.Dialog.Open(opts)
			if err != nil || len(paths) == 0 {
				return nil, err
			}
			return gitx.ReadPatchFile(ctx, paths[0])
		}, func(data []byte) {
			if len(data) > 0 {
				w.previewPatch(data)
			}
		})
	}})
}
func (w *Workbench) previewPatch(data []byte) {
	title := locales.GitImportPatch()
	gitReadUI(w, func(ctx context.Context, r *gitx.Repo) (gitx.PatchPreview, error) {
		return r.ApplyPatch(ctx, data, true)
	}, func(p gitx.PatchPreview) {
		hint := locales.GitPatchDiffEffect()
		if p.Format == "mbox" {
			hint = fmt.Sprintf("%s · %d", locales.GitPatchMboxEffect(), p.Commits)
		}
		w.confirmGit(title, hint+"\n\n"+strings.Join(p.Files, "\n"), false, func() {
			w.gitMutation("apply", func(ctx context.Context, r *gitx.Repo) error { _, err := r.ApplyPatch(ctx, data, false); return err })
		})
	})
}

func (w *Workbench) stashForm(paths []string) {
	label := locales.GitStashAll()
	if len(paths) > 0 {
		label = locales.GitStashSelected()
	}
	w.askGitForm(gitForm{title: label, accept: label, hint: strings.Join(paths, " · "), fields: []gitField{{label: locales.GitShelfName(), optional: true}, {label: locales.GitKeepIndex(), check: true}, {label: locales.GitIncludeUntracked(), check: true}}, submit: func(a []string) {
		w.gitMutation("stash", func(ctx context.Context, r *gitx.Repo) error {
			return r.StashPush(ctx, gitx.StashOptions{Paths: paths, Message: a[0], KeepIndex: a[1] == "true", IncludeUntracked: a[2] == "true"})
		})
	}})
}
func (w *Workbench) openStashes() {
	r := w.git.repo
	w.showMutableReview("stashes", locales.GitStashes(), w.stashesSource(r))
}

func (w *Workbench) stashesSource(r *gitx.Repo) reviewSource {
	return func(ctx context.Context) (res reviewResult, err error) {
		entries, err := r.Stashes(ctx)
		if err != nil {
			return res, err
		}
		res.actions = []menuEntry{{Icon: icons.Add, Label: locales.GitStashAll(), Do: func() { w.stashForm(nil) }}}
		for _, s := range entries {
			show := func() { w.openStashDetails(s) }
			change := func(pop bool) {
				var result gitx.StashApplyResult
				w.mutateGitThen(func(ctx context.Context, r *gitx.Repo) error {
					var err error
					result, err = r.ApplyStashID(ctx, s.Hash, pop)
					return err
				}, func(err error) {
					if err != nil {
						w.gitFailed(err, "stash")
						return
					}
					note := locales.GitStashRestored()
					if !result.IndexRestored {
						note = locales.GitStashIndexNotRestored()
					}
					if pop && !result.Dropped {
						note += " · " + locales.GitStashRetained()
					}
					w.toast(note)
				})
			}
			menu := []menuEntry{{Icon: icons.Files, Label: locales.GitShowSavedChanges(), Do: show}, {Icon: icons.Restore, Label: locales.GitApplyStash(), Do: func() { change(false) }}, {Icon: icons.Restore, Label: locales.GitPopStash(), Do: func() { w.confirmGit(locales.GitPopStash(), s.Message, false, func() { change(true) }) }}, {Icon: icons.Branch, Label: locales.GitBranchFromStash(), Do: func() {
				label := locales.GitBranchFromStash()
				w.askGitForm(gitForm{title: label, hint: s.Message, accept: label, fields: []gitField{{label: locales.GitBranchName()}}, submit: func(a []string) {
					w.gitMutation("stash", func(ctx context.Context, r *gitx.Repo) error { return r.BranchFromStashID(ctx, s.Hash, a[0]) })
				}})
			}}, {Icon: icons.Delete, Label: locales.ActionDelete(), Danger: true, Do: func() {
				w.confirmGit(locales.ActionDelete(), s.Message, true, func() {
					w.gitMutation("stash", func(ctx context.Context, r *gitx.Repo) error { return r.DropStashID(ctx, s.Hash) })
				})
			}}}
			note := fmt.Sprintf("stash@{%d} · %s", s.Index, s.When.Local().Format(time.DateTime))
			if s.FileCount >= 0 {
				note += " · " + locales.GitCommitFilesCount(s.FileCount)
			}
			res.rows = append(res.rows, reviewRow{title: s.Message, note: note, open: show, menu: menu})
		}
		return res, nil
	}
}
func (w *Workbench) openStashDetails(s gitx.Stash) {
	r := w.git.repo
	w.showGitReview("stash:"+s.Hash, s.Message, func(ctx context.Context) (res reviewResult, err error) {
		d, err := r.StashDetails(ctx, s.Hash)
		if err != nil {
			return res, err
		}
		for i, files := range [][]gitx.FileChange{d.Files, d.Untracked} {
			group := revisionFileGroup(files)
			for _, f := range files {
				q, err := d.DiffQuery(f, i == 1)
				if err != nil {
					return res, err
				}
				note := changeCount(f)
				if i == 1 {
					note = locales.GitIncludeUntracked() + " · " + note
				}
				res.rows = append(res.rows, reviewRow{title: f.Path, note: note, open: func() { w.openRevisionDiff(diffCommit, q.From, q.To, shortRevision(s.Hash), f.CommitFile, group...) }})
			}
		}
		if d.Truncated {
			res.hint = locales.GitResultsTruncated()
		}
		return res, nil
	})
}
