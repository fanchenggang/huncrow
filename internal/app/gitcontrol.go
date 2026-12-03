package app

import (
	"context"
	"fmt"
	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/locales"
	"github.com/egoist/mygo/ui"
	"strings"
)

func operationCaption(op gitx.OperationState) string {
	s := op.Kind
	if op.Step > 0 {
		s += fmt.Sprintf(" %d/%d", op.Step, op.Total)
	}
	if op.Branch != "" {
		s += " · " + op.Branch
	}
	if op.RebaseStop != "" {
		s += " · " + op.RebaseStop
	}
	return s
}
func (w *Workbench) operationBanner(c *ui.Context, p *theme.Palette) {
	op := w.git.operation
	if op.Kind == "" && !op.PendingStash && len(op.Conflicts) == 0 {
		return
	}
	label := operationCaption(op)
	if label == "" {
		label = locales.GitConflictTitle()
	}
	ui.Row(c).Padding(theme.Space4, theme.Space8).Gap(theme.Space4).Children(func() {
		ui.Text(c, label).Role(ui.RoleStatus).MinWidth(0).Grow(1).SingleLine().Tooltip(label).TextColor(p.Text).FontSize(theme.FontCaption)
		IconButton{Icon: icons.Files, Label: locales.GitConflictTitle()}.Build(c.Key("view-conflicts")).OnClick(w.openConflictList)
		b := IconButton{Icon: icons.More, Label: locales.GitOperationActions()}.Build(c.Key("operation-menu"))
		w.popupMenu(c, p, b, popupMenuOptions{ID: "operation-menu", At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd}, func() []menuEntry { return w.operationActions(op) })
	})
}
func (w *Workbench) operationActions(op gitx.OperationState) []menuEntry {
	var out []menuEntry
	add := func(id, label string, danger, disabled bool) {
		out = append(out, menuEntry{Icon: icons.Commit, Label: label, Danger: danger, Disabled: disabled, Do: func() {
			run := func() {
				w.gitMutation(op.Kind, func(ctx context.Context, r *gitx.Repo) error { return r.ControlOperation(ctx, op, id) })
			}
			if danger {
				w.confirmGit(label, operationCaption(op), true, run)
			} else {
				run()
			}
		}})
	}
	if op.Kind != "" || op.PendingStash {
		add("continue", locales.GitRefContinue(), false, len(op.Conflicts) > 0)
	}
	if op.Kind == "merge" {
		out = append(out, menuEntry{Icon: icons.Commit, Label: locales.GitConcludeMerge(), Disabled: len(op.Conflicts) > 0, Do: func() {
			label := locales.GitConcludeMerge()
			w.askGitForm(gitForm{title: label, accept: label, fields: []gitField{{label: locales.GitCommitMessage(), multiline: true, value: op.Message}}, submit: func(a []string) {
				w.gitMutation("merge", func(ctx context.Context, r *gitx.Repo) error { return r.CommitMerge(ctx, op, a[0]) })
			}})
		}})
	}
	if op.Kind == "rebase" || op.Kind == "cherry-pick" {
		add("skip", locales.GitSkipStep(), true, false)
	}
	if op.Kind != "" {
		add("abort", locales.GitRefAbort(), true, false)
	}
	if len(op.Conflicts) > 0 {
		out = append(out, menuEntry{Icon: icons.Check, Label: locales.GitResolveSimple(), Do: func() { w.resolveSimple(op.Conflicts) }})
	}
	return out
}
func (w *Workbench) resolveSimple(paths []string) {
	w.confirmGit(locales.GitResolveSimple(), strings.Join(paths, "\n"), false, func() {
		var outcome gitx.SimpleMergeOutcome
		w.mutateGitThen(func(ctx context.Context, r *gitx.Repo) error {
			var err error
			outcome, err = r.ResolveAllSimple(ctx, paths)
			return err
		}, func(err error) {
			if err != nil {
				w.gitFailed(err, "merge")
				return
			}
			w.ask = &askRequest{open: true, title: locales.GitResolveSimple(), body: locales.GitResolvedPaths() + " · " + strings.Join(outcome.Resolved, ", ") + "\n" + locales.GitUnresolvedPaths() + " · " + strings.Join(outcome.Manual, ", ")}
		})
	})
}
func (w *Workbench) openConflictList() {
	r := w.git.repo
	if r == nil {
		return
	}
	w.showMutableReview("conflicts", locales.GitConflictTitle(), w.conflictsSource(r))
}

func (w *Workbench) conflictsSource(r *gitx.Repo) reviewSource {
	return func(ctx context.Context) (res reviewResult, err error) {
		op, err := r.OperationState(ctx)
		if err != nil {
			return res, err
		}
		res.conflictList = true
		res.hint = operationCaption(op)
		res.actions = w.operationActions(op)
		for _, paths := range []struct {
			label string
			files []string
		}{{locales.GitUnresolvedPaths(), op.Conflicts}, {locales.GitResolvedPaths(), op.Resolved}} {
			for _, path := range paths.files {
				res.rows = append(res.rows, reviewRow{title: path, note: paths.label, open: func() { w.openMergeFile(path) }})
			}
		}
		return res, nil
	}
}

// Some Git commands exit nonzero after successfully handing conflicts to the user.
func (w *Workbench) integrateGit(op string, run func(context.Context, *gitx.Repo) (gitx.IntegrationResult, error)) {
	w.mutateGitThen(func(ctx context.Context, r *gitx.Repo) error {
		result, err := run(ctx, r)
		if err != nil && result.Open {
			if state, check := r.OperationState(ctx); check == nil && len(state.Conflicts) > 0 {
				return nil
			}
		}
		return err
	}, func(err error) { w.gitFailed(err, op) })
}
