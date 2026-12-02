package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo/ui"

	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/locales"
)

type composerState struct {
	history  []string
	revision atomic.Uint64
}

type amendDialog struct {
	open    bool
	preview gitx.AmendPreview
	message string
}

// queueMessageIO preserves user edit order across a repository close/reopen.
// Only application state is written. Shutdown waits for the last write.
func (w *Workbench) queueMessageIO(op func()) {
	previous := w.git.messageIO
	done := make(chan struct{})
	w.git.messageIO = done
	go func() {
		defer close(done)
		if previous != nil {
			<-previous
		}
		op()
	}()
}

func (w *Workbench) loadComposer() {
	g := &w.git
	state := &composerState{}
	g.messages = state
	repo, dir, ctx := g.repo, w.stateDir(), g.ctx
	if dir == "" || repo == nil || ctx == nil {
		return
	}
	g.msg = ""
	w.queueMessageIO(func() {
		saved, err := repo.CommitMessages(ctx, dir)
		w.updateLive(func() {
			if w.git.messages != state {
				return
			}
			if err != nil {
				w.composerError(err)
				return
			}
			if state.revision.Load() == 0 {
				w.git.msg = saved.Draft
			}
			for _, msg := range saved.History {
				if !slices.Contains(state.history, msg) {
					state.history = append(state.history, msg)
				}
			}
		})
	})
}

func (w *Workbench) composerError(err error) {
	if err != nil && !errors.Is(err, context.Canceled) {
		msg := locales.GitMessageStoreFailed(shortMessage(err))
		w.logf(outputGit, true, msg)
		w.toastAction(msg, locales.GitOpenConsole(), w.openGitConsole)
	}
}

func (w *Workbench) setComposerDraft(msg string) {
	w.git.msg = msg
	w.saveComposerDraft()
}

func (w *Workbench) saveComposerDraft() {
	g := &w.git
	state, repo, dir, msg := g.messages, g.repo, w.stateDir(), g.msg
	if state == nil {
		return
	}
	revision := state.revision.Add(1)
	if dir == "" || repo == nil {
		return
	}
	ctx := context.WithoutCancel(g.ctx)
	w.queueMessageIO(func() {
		if state.revision.Load() != revision {
			return
		}
		if err := repo.SaveCommitDraft(ctx, dir, msg); err != nil {
			w.updateLive(func() { w.composerError(err) })
		}
	})
}

func (w *Workbench) recordComposerMessage(msg string, clearMatching bool) {
	g := &w.git
	clear := clearMatching && g.msg == msg
	if clear {
		g.msg = ""
	}
	state, repo, dir := g.messages, g.repo, w.stateDir()
	if state == nil {
		return
	}
	state.history = slices.DeleteFunc(state.history, func(old string) bool { return old == msg })
	state.history = append([]string{msg}, state.history[:min(19, len(state.history))]...)
	if dir != "" && repo != nil {
		ctx := context.WithoutCancel(g.ctx)
		w.queueMessageIO(func() {
			if err := repo.RecordCommitMessage(ctx, dir, msg); err != nil {
				w.updateLive(func() { w.composerError(err) })
			}
		})
	}
	if clear || g.msg == msg {
		w.saveComposerDraft()
	}
}

func (w *Workbench) messageHistoryEntries() []menuEntry {
	if w.git.messages == nil {
		return nil
	}
	var entries []menuEntry
	for _, message := range w.git.messages.history {
		subject, _, _ := strings.Cut(strings.TrimSpace(message), "\n")
		entries = append(entries, menuEntry{Icon: icons.Recent, Label: subject, Do: func() {
			w.setComposerDraft(message)
			w.git.focusMsg = true
		}})
	}
	return entries
}

func (w *Workbench) openGitConsole() {
	w.bottomOpen, w.section, w.output.channel, w.output.tail = true, sectionOutput, outputGit, true
}

func (w *Workbench) commitFailure(err error) {
	var hook *gitx.CommitHookError
	if !errors.As(err, &hook) {
		w.gitFailed(err, "commit")
		return
	}
	title := locales.GitHookRejected(hook.ExitCode)
	w.logf(outputGit, true, title)
	for line := range strings.SplitSeq(hook.Summary, "\n") {
		w.logf(outputGit, true, line)
	}
	w.toastAction(title, locales.GitOpenConsole(), w.openGitConsole)
}

func (w *Workbench) openAmendMessage() {
	g := &w.git
	if g.busy || g.repo == nil || !g.hasLast {
		return
	}
	g.busy = true
	repo, ctx, gen := g.repo, g.ctx, g.gen
	go func() {
		preview, err := repo.PreviewAmend(ctx)
		w.updateLive(func() {
			if w.git.gen != gen {
				return
			}
			w.git.busy = false
			if err != nil {
				w.gitFailed(err, "show")
				return
			}
			if preview.Staged {
				w.ask = &askRequest{open: true, title: locales.GitAmendMessageOnly(), body: locales.GitAmendIndexNotEmpty()}
				return
			}
			w.git.amend = &amendDialog{open: true, preview: preview, message: preview.Message}
		})
	}()
}

func (w *Workbench) amendMessageDialog(c *ui.Context, p *theme.Palette) {
	d := w.git.amend
	if d == nil || !d.open {
		return
	}
	ui.DialogBase(c.Key("git-amend-message"), &d.open, func(backdrop, panel ui.Element) {
		backdrop.Background(p.Shadow.Alpha(theme.ScrimAlpha))
		theme.ShadowDialog.On(panel, p).Width(theme.DialogWidth).Padding(theme.Space16).Gap(theme.Space8).
			Radius(theme.RadiusXL).Background(p.Elev).Border(theme.Hairline, p.Line).AlignItems(ui.Stretch).Label(locales.GitAmendMessageOnly())
		panel.Children(func() {
			ui.Text(c, locales.GitAmendMessageOnly()).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(p.Text)
			input := ui.TextAreaBase(c.Key("amend-message-input"), &d.message).Height(theme.CommitBoxMax).AutoFocus()
			styleHistoryField(input, p, locales.GitCommitMessage())
			if d.preview.Pushed {
				ui.Text(c, locales.GitAmendPublished()).FontSize(theme.FontUI).TextColor(p.Warning)
			}
			ui.Row(c).Gap(theme.Space6).Children(func() {
				ui.Spacer(c)
				textButton(c.Key("cancel"), p, locales.ActionCancel(), buttonNormal).OnClick(func() { d.open = false })
				setButtonDisabled(textButton(c.Key("amend"), p, locales.GitAmend(), buttonPrimary), strings.TrimSpace(d.message) == "" || d.message == d.preview.Message).
					OnClick(func() {
						d.open = false
						if d.preview.Pushed {
							w.ask = &askRequest{open: true, title: locales.GitAmendMessageOnly(), body: locales.GitAmendPublished(), confirm: locales.GitAmend(), danger: true, do: func() { w.submitAmendMessage(d) }}
							return
						}
						w.submitAmendMessage(d)
					})
			})
		})
	})
}

func (w *Workbench) submitAmendMessage(d *amendDialog) {
	if w.git.amend != d || w.git.busy || w.git.repo == nil {
		return
	}
	w.git.busy = true
	w.logf(outputGit, false, locales.OutputGitCommand("commit --amend --only"))
	w.gitWrite(func(ctx context.Context, r *gitx.Repo) error {
		return r.AmendMessage(ctx, d.preview.Head, d.message, d.preview.Pushed)
	}, func(err error) {
		w.git.busy = false
		if err != nil {
			d.open = true
			switch {
			case errors.Is(err, gitx.ErrStagedChanges):
				w.toast(locales.GitAmendIndexNotEmpty())
			case errors.Is(err, gitx.ErrPushed):
				d.preview.Pushed = true
				w.toast(locales.GitAmendPublished())
			default:
				w.commitFailure(err)
			}
			return
		}
		w.git.amend = nil
		w.recordComposerMessage(d.message, false)
		subject, _, _ := strings.Cut(strings.TrimSpace(d.message), "\n")
		w.toast(locales.GitCommitDone(subject))
	})
}
