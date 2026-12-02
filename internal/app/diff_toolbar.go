package app

import (
	"strconv"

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
		split, words, full := true, true, false
		if st != nil {
			split, words, full = st.Layout == editor.DiffSplit, st.Inline != editor.DiffInlineNone, st.ExpandUnchanged
		}
		IconButton{Icon: icons.SplitEditor, Label: locales.DiffSplitView(), On: split, Disabled: st == nil}.
			Build(c.Key("diff-split")).OnClick(func() { st.Layout = editor.DiffSplit })
		IconButton{Icon: icons.Diff, Label: locales.DiffUnifiedView(), On: !split, Disabled: st == nil}.
			Build(c.Key("diff-unified")).OnClick(func() { st.Layout = editor.DiffUnified })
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
		if d.ignoreWhitespace {
			label = locales.DiffWhitespaceProjection()
		}
		ui.Text(c, label).SingleLine().Tooltip(label).Grow(1).MinWidth(0).FontSize(theme.FontCaption).TextColor(p.Text2)
		nav = ui.Row(c.Key("diff-navigation")).Gap(theme.Space2).Shrink(0)
	})
	return nav
}

func diffNavigation(c *ui.Context, p *theme.Palette, st *editor.DiffState) {
	count := len(st.Hunks())
	current, inside := st.CurrentHunk()
	start := current
	if inside {
		start--
	}
	ui.Text(c, locales.DiffChangePosition(current+1, count)).FontSize(theme.FontCaption).TextColor(p.Text2).
		SingleLine().Role(ui.RoleStatus)
	IconButton{Icon: icons.ArrowLeft, Label: locales.DiffPreviousChange(), Disabled: start < 0}.
		Build(c.Key("diff-prev")).OnClick(func() {
		st.GoToHunk(start)
		st.Focus()
	})
	IconButton{Icon: icons.ArrowRight, Label: locales.DiffNextChange(), Disabled: current+1 >= count}.
		Build(c.Key("diff-next")).OnClick(func() {
		st.GoToHunk(current + 1)
		st.Focus()
	})
}
