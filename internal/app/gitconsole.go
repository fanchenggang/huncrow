package app

import (
	"fmt"
	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/locales"
	"github.com/egoist/mygo/ui"
	"strconv"
	"strings"
	"time"
)

type gitConsolePanel struct {
	commands *gitx.CommandLog
	view     *gitx.ConsoleView
	snapshot gitx.ConsoleSnapshot
	stop     func()
	dirty    bool
	list     ui.ListState
}

func (w *Workbench) ensureGitConsole() *gitx.CommandLog {
	d := &w.gitConsole
	if d.commands != nil {
		return d.commands
	}
	d.commands = gitx.NewCommandLog(0)
	updates, stop := d.commands.Subscribe()
	d.view = d.commands.NewConsoleView()
	d.stop = stop
	d.dirty = true
	go func() {
		for range updates {
			w.updateLive(func() { d.dirty = true })
		}
	}()
	return d.commands
}
func (w *Workbench) gitConsoleSnapshot() gitx.ConsoleSnapshot {
	d := &w.gitConsole
	if d.dirty {
		d.snapshot = d.view.Snapshot()
		d.dirty = false
	}
	return d.snapshot
}

type gitConsoleLine struct {
	at         time.Time
	key, title string
	failed     bool
	record     *gitx.CommandRecord
}

func (w *Workbench) commandConsoleView(c *ui.Context, p *theme.Palette) {
	d := &w.gitConsole
	s := w.gitConsoleSnapshot()
	notes := w.output.lines(outputGit)
	rows := make([]gitConsoleLine, 0, len(notes)+len(s.Records))
	i, j := 0, 0
	for i < len(notes) || j < len(s.Records) {
		if j >= len(s.Records) || (i < len(notes) && notes[i].at.Before(s.Records[j].At)) {
			l := notes[i]
			rows = append(rows, gitConsoleLine{key: "app:" + l.at.String() + ":" + strconv.Itoa(i), at: l.at, title: l.text, failed: l.err})
			i++
			continue
		}
		r := &s.Records[j]
		rows = append(rows, gitConsoleLine{key: "git:" + strconv.FormatUint(r.ID, 10), at: r.At, title: r.CopyCommand(), failed: r.Failed(), record: r})
		j++
	}
	if s.Evicted > 0 || s.FailedCount > 0 {
		ui.Text(c, fmt.Sprintf("%s · %d   %s · %d", locales.GitConsoleErrors(), s.FailedCount, locales.GitConsoleEvicted(), s.Evicted)).FontSize(theme.FontCaption).TextColor(p.Text2)
	}
	if len(rows) == 0 {
		emptyState(c, p, icons.Terminal, locales.OutputEmptyTitle(), locales.OutputEmpty())
		return
	}
	d.list.FollowEnd = !s.Paused
	d.list.Key = func(i int) any { return rows[i].key }
	d.list.Label = func(i int) string { return rows[i].title }
	ui.List(c.Key("git-commands"), &d.list, len(rows)).Grow(1).MinHeight(0).Label(locales.GitOpenConsole()).Rows(func(row ui.ListRow) {
		l := rows[row.Index]
		rc := row.Context
		r := l.record
		color := p.Text
		if l.failed {
			color = p.Deleted
		}
		e := ui.Column(rc).Padding(theme.Space4, theme.Space8).Gap(theme.Space2)
		if r != nil {
			e.Cursor(ui.CursorPointer)
		}
		if row.Hovered() {
			e.Background(p.Hover)
		}
		e.Children(func() {
			ui.Row(rc).Gap(theme.Space6).Children(func() {
				ui.Text(rc, l.at.Local().Format(time.TimeOnly)).TextColor(p.Text3).FontSize(theme.FontCaption)
				ui.Text(rc, l.title).MinWidth(0).Grow(1).SingleLine().Font(theme.CodeFont).TextColor(color).Tooltip(l.title)
				if r != nil {
					ui.Text(rc, fmt.Sprintf("%d ms · %d", r.Duration.Milliseconds(), r.ExitCode)).FontSize(theme.FontCaption).TextColor(color)
					IconButton{Icon: icons.Copy, Label: locales.GitCopyCommand()}.Build(rc.Key("copy")).OnClick(func() { w.services.WriteClipboard(r.CopyCommand()) })
				}
			})
			if r == nil {
				return
			}
			if s.Expanded[r.ID] {
				ui.Text(rc, strings.Join([]string{r.Dir, r.Stdout, r.Stderr}, "\n")).Font(theme.CodeFont).FontSize(theme.FontCaption).TextColor(p.Text2)
			} else if text := r.OutputSummary(); text != "" {
				ui.Text(rc, text).SingleLine().FontSize(theme.FontCaption).TextColor(p.Text2)
			}
		})
		if r != nil && e.RowClicked() {
			d.view.ToggleExpanded(r.ID)
			d.dirty = true
		}
	})
}
