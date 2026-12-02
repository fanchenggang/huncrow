package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/Licoy/huncrow/internal/gitx"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/locales"
)

// diffToolbar returns the slot for navigation once DiffView has prepared its model.
func (w *Workbench) diffToolbar(c *ui.Context, p *theme.Palette, t *docTab, st *editor.DiffState) ui.Element {
	d := t.diff
	var nav ui.Element
	ui.Row(c.Key("diff-tools-"+strconv.Itoa(t.id))).Height(theme.TabHeight).Shrink(0).
		Padding(0, theme.Space6).Gap(theme.Space2).Role(ui.RoleToolbar).Label(locales.DiffOptions()).Children(func() {
		if d.st == nil || !d.st.Editable {
			IconButton{Icon: icons.ArrowLeft, Label: locales.ActionGoBack(), Keys: w.shortcut("git.diffBack")}.Build(c.Key("diff-source")).OnClick(w.leaveReadOnlyDiff)
		}
		if len(d.files) > 1 {
			idx := slices.IndexFunc(d.files, func(f gitx.CommitFile) bool { return f.Path == d.relPath })
			open := func(f gitx.CommitFile) {
				w.openRevisionDiff(d.mode, d.parentHash, d.commitHash, d.commitShort, f, d.files...)
			}
			b := IconButton{Icon: icons.Files, Label: locales.GitDiffFiles()}.Build(c.Key("diff-select-file"))
			w.popupMenu(c, p, b, popupMenuOptions{ID: "diff-select-file-" + strconv.Itoa(t.id), At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd}, func() []menuEntry {
				entries := make([]menuEntry, 0, len(d.files))
				for i, f := range d.files {
					entries = append(entries, menuEntry{Label: f.Path, Checked: i == idx, Do: func() { open(f) }})
				}
				return entries
			})
			IconButton{Icon: icons.ArrowLeft, Label: locales.GitPreviousFile(), Disabled: idx <= 0}.Build(c.Key("diff-previous-file")).OnClick(func() { open(d.files[idx-1]) })
			IconButton{Icon: icons.ChevronRight, Label: locales.GitNextFile(), Disabled: idx < 0 || idx+1 >= len(d.files)}.Build(c.Key("diff-next-file")).OnClick(func() { open(d.files[idx+1]) })
		}
		if name, ok := w.git.relPath(d.file); ok {
			IconButton{Icon: icons.Copy, Label: locales.ActionCopyRelativePath()}.Build(c.Key("diff-copy-path")).OnClick(func() { w.services.WriteClipboard(name) })
		}
		split, words, full := true, true, false
		if st != nil {
			split, words, full = st.Layout == editor.DiffSplit, st.Inline != editor.DiffInlineNone, st.ExpandUnchanged
		}
		width := d.viewport.Bounds(c).W
		narrow := width > 0 && width < theme.LeftPanelWidth*2
		if d.patch != nil {
			full = d.fullPatch
		}
		IconButton{Icon: icons.SplitEditor, Label: locales.DiffSplitView(), On: split, Disabled: st == nil || narrow}.
			Build(c.Key("diff-split")).OnClick(func() { w.set.GitDiffMode = "split"; w.commitSettings() })
		IconButton{Icon: icons.Diff, Label: locales.DiffUnifiedView(), On: !split, Disabled: st == nil}.
			Build(c.Key("diff-unified")).OnClick(func() { w.set.GitDiffMode = "unified"; w.commitSettings() })
		IconButton{Icon: icons.FontFamily, Label: locales.DiffWordChanges(), On: words, Disabled: st == nil}.
			Build(c.Key("diff-words")).OnClick(func() {
			if words {
				st.Inline = editor.DiffInlineNone
			} else {
				st.Inline = editor.DiffInlineWord
			}
		})
		IconButton{Icon: icons.Maximize, Label: locales.DiffFullFile(), On: full, Disabled: st == nil}.
			Build(c.Key("diff-full")).OnClick(func() {
			d.fullPatch = !full
			if d.patch != nil {
				w.loadDiff(t)
				return
			}
			if full {
				st.CollapseAll()
			} else {
				st.ExpandAll()
			}
		})
		IconButton{Icon: icons.Indent, Label: locales.DiffIgnoreWhitespace(), On: d.ignoreWhitespace, Disabled: w.git.repo == nil}.
			Build(c.Key("diff-whitespace")).OnClick(func() {
			d.ignoreWhitespace = !d.ignoreWhitespace
			d.err = ""
			w.loadDiff(t)
		})
		label := ""
		if narrow {
			label = locales.DiffNarrow()
		} else if d.ignoreWhitespace {
			label = locales.DiffWhitespaceProjection()
		}
		ui.Text(c, label).SingleLine().Tooltip(label).Grow(1).MinWidth(0).FontSize(theme.FontCaption).TextColor(p.Text2)
		nav = ui.Row(c.Key("diff-navigation")).Gap(theme.Space2).Shrink(0)
	})
	return nav
}

func (w *Workbench) diffNavigation(c *ui.Context, p *theme.Palette, st *editor.DiffState) {
	count := len(st.Hunks())
	current, inside := st.CurrentHunk()
	start := current
	if inside {
		start--
	}
	var previous, next Shortcut
	if !st.Editable {
		previous, next = w.shortcut("git.diffPrevious"), w.shortcut("git.diffNext")
	}
	ui.Text(c, locales.DiffChangePosition(current+1, count)).FontSize(theme.FontCaption).TextColor(p.Text2).
		SingleLine().Role(ui.RoleStatus)
	IconButton{Icon: icons.ArrowLeft, Label: locales.DiffPreviousChange(), Keys: previous, Disabled: start < 0}.
		Build(c.Key("diff-prev")).OnClick(func() {
		st.GoToHunk(start)
		st.Focus()
	})
	IconButton{Icon: icons.ArrowRight, Label: locales.DiffNextChange(), Keys: next, Disabled: current+1 >= count}.
		Build(c.Key("diff-next")).OnClick(func() {
		st.GoToHunk(current + 1)
		st.Focus()
	})
}

func nativeFilePatch(f gitx.DiffFile) editor.FilePatch {
	p := editor.FilePatch{OldName: f.OldPath, NewName: f.NewPath, Binary: f.Binary}
	for _, h := range f.Hunks {
		if len(h.Lines) == 0 {
			continue
		}
		_, section, _ := strings.Cut(strings.TrimPrefix(h.Header, "@@"), "@@")
		n := editor.PatchHunk{OldStart: h.OldStart, NewStart: h.NewStart, Section: strings.TrimSpace(section)}
		for _, l := range h.Lines {
			n.Lines = append(n.Lines, string(l.Kind)+l.Text)
			if l.NoNewline {
				n.Lines = append(n.Lines, "\\ No newline at end of file")
			}
			if l.Kind != '+' {
				n.OldLines++
			}
			if l.Kind != '-' {
				n.NewLines++
			}
		}
		p.Hunks = append(p.Hunks, n)
	}
	return p
}

func diffPatchSummary(f *gitx.DiffFile) string {
	if f == nil {
		return ""
	}
	sizes := locales.DiffSideBytes(strconv.FormatInt(f.OldSize, 10), strconv.FormatInt(f.NewSize, 10))
	switch {
	case f.Gitlink:
		return locales.DiffGitlink()
	case f.TruncatedReason == "bytes":
		return locales.DiffByteLimit(gitx.DiffFileMaxBytes) + " · " + sizes
	case f.TruncatedReason == "lines":
		return locales.DiffLineLimit(gitx.DiffFileMaxLines) + " · " + sizes
	case f.Binary:
		return sizes
	default:
		return locales.DiffReadOnlyPatch() + " · " + sizes
	}
}

func (w *Workbench) diffBindings() []editor.Binding {
	var bindings []editor.Binding
	for _, action := range []struct {
		id  string
		cmd editor.Command
	}{{"git.diffNext", editor.NextHunk}, {"git.diffPrevious", editor.PreviousHunk}} {
		for _, chord := range w.keys.KeysFor(action.id) {
			if len(chord) == 0 || len(chord) > 2 {
				continue
			}
			m, k, ok := uiKey(chord[0])
			if !ok {
				continue
			}
			b := editor.Binding{Mods: m, Key: k, Command: action.cmd}
			if len(chord) == 2 {
				b.ThenMods, b.ThenKey, ok = uiKey(chord[1])
				if !ok {
					continue
				}
			}
			bindings = append(bindings, b)
		}
	}
	return bindings
}

func (w *Workbench) runDiffCommand(cmd editor.Command) {
	if t := w.activeTab(); t != nil && t.diff != nil && t.diff.st != nil {
		t.diff.st.Run(cmd)
		t.diff.st.Focus()
	}
}
