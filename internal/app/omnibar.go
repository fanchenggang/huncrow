package app

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/Licoy/huncrow/internal/fileicons"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/internal/keymap"
	"github.com/Licoy/huncrow/internal/search"
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/locales"
)

// The prefixes of the omnibar's modes; without one it finds files.
const (
	prefixCommands = ">"
	prefixSymbols  = "@"
	prefixLine     = ":"
	prefixSearch   = "#"
	prefixHelp     = "?"
)

// Limits of the omnibar's lists.
const (
	omniFileLimit   = 60
	omniRecentLimit = 8
)

// omniPicker is a list of choices a command opened in the omnibar.
type omniPicker int

const (
	pickNone omniPicker = iota
	pickTheme
	pickLocale
)

// omniState is the omnibar: open over its entry, the text typed, and the
// rows it shows for it.
type omniState struct {
	open  bool
	text  string
	input ui.Handle
	// placed tells that the caret went to the end of the text given as
	// the omnibar opened; focusInput requests focus on the text input even
	// when the omnibar was already open; filesMode lists workspace files on
	// an empty query after choosing the "Go to File" help item.
	placed     bool
	focusInput bool
	filesMode  bool
	picker     omniPicker
	sel        int
	list       ui.ListState
	items      []omniItem
	// built is the text and picker the items were made for; gen orders
	// the lookups of files in the background.
	built string
	stale bool
	gen   uint64
}

// omniItem is a row of the omnibar.
type omniItem struct {
	title string
	// hl and dhl are the byte offsets in title and detail of the
	// characters the text typed matched.
	hl     []int
	detail string
	dhl    []int
	// file is the name of the file the row opens, for its icon; icon the
	// icon of other rows; prefix the prefix a row of the help shows.
	file   string
	icon   *ui.SVG
	prefix string
	help   bool
	keys   string
	// on marks the choice in effect, as the theme; disabled a row that
	// only tells something.
	on, disabled bool
	// run does what the row does; split asks for the side of the editor.
	run func(split bool)
}

// openOmni opens the omnibar with text, the prefix of a mode.
func (w *Workbench) openOmni(text string) {
	w.closePopupMenu()
	w.branches.open = false
	w.projects.open = false
	w.lsp.defPicker.open = false
	o := &w.omni
	o.open, o.text, o.placed, o.picker, o.sel = true, text, false, pickNone, 0
	o.filesMode = false
	o.focusInput = true
	o.stale = true
}

// openOmniFiles opens the omnibar in file-browsing mode, listing workspace
// files immediately before any query is typed.
func (w *Workbench) openOmniFiles() {
	w.openOmni("")
	w.omni.filesMode = true
}

// openPicker opens the omnibar on a list of choices.
func (w *Workbench) openPicker(p omniPicker) {
	w.openOmni("")
	w.omni.picker = p
}

func (w *Workbench) closeOmni() {
	w.omni.open = false
	w.omni.filesMode = false
	w.omni.focusInput = false
}

// omniIndexed follows the file index as it changes: the files the omnibar
// shows are found again.
func (w *Workbench) omniIndexed() {
	if w.omni.open {
		w.omni.stale = true
	}
}

// omniKey is what the omnibar's rows depend on.
func (o *omniState) key() string {
	files := "0"
	if o.filesMode {
		files = "1"
	}
	return strconv.Itoa(int(o.picker)) + "\x00" + files + "\x00" + o.text
}

// refreshOmni makes the rows of the text typed, as it changes.
func (w *Workbench) refreshOmni() {
	o := &w.omni
	if !o.stale && o.built == o.key() {
		return
	}
	o.stale, o.built = false, o.key()
	o.gen++
	text := o.text
	var items []omniItem
	switch {
	case o.picker != pickNone:
		o.filesMode = false
		items = w.pickerItems(text)
	case strings.HasPrefix(text, prefixCommands):
		o.filesMode = false
		items = w.commandItems(strings.TrimSpace(text[len(prefixCommands):]))
	case strings.HasPrefix(text, prefixSymbols):
		o.filesMode = false
		title := locales.OmniSymbolsNeedLSP()
		if w.activeHasLSP() {
			title = locales.OmniSymbolsComingSoon()
		}
		items = []omniItem{{title: title, icon: icons.Info, disabled: true}}
	case strings.HasPrefix(text, prefixLine):
		o.filesMode = false
		items = w.lineItems(strings.TrimSpace(text[len(prefixLine):]))
	case strings.HasPrefix(text, prefixSearch):
		o.filesMode = false
		items = w.searchItems(strings.TrimSpace(text[len(prefixSearch):]))
	case strings.HasPrefix(text, prefixHelp):
		o.filesMode = false
		items = w.helpItems()
	case strings.TrimSpace(text) == "":
		if o.filesMode {
			w.findFiles("")
			return
		}
		items = append(w.recentItems(), w.helpItems()...)
	default:
		w.findFiles(strings.TrimSpace(text))
		return
	}
	w.setOmniItems(items)
}

func (w *Workbench) setOmniItems(items []omniItem) {
	o := &w.omni
	o.items = items
	o.sel = 0
	for o.sel < len(items) && items[o.sel].disabled {
		o.sel++
	}
	if o.sel == len(items) {
		o.sel = 0
	}
	o.list.ScrollIntoView(0)
}

// findFiles finds the files matching pattern in the index, in the
// background.
func (w *Workbench) findFiles(pattern string) {
	o := &w.omni
	switch {
	case w.ws == nil:
		w.setOmniItems([]omniItem{{title: locales.OmniNoFolder(), icon: icons.FolderOpen, disabled: true}})
		return
	case w.index == nil || !w.index.ready:
		w.setOmniItems([]omniItem{{title: locales.OmniIndexing(), icon: icons.Recent, disabled: true}})
		return
	}
	ix, gen := w.index.ix, o.gen
	apply := func(matches []search.FileMatch) {
		if gen != w.omni.gen || !w.omni.open {
			return
		}
		items := make([]omniItem, 0, len(matches))
		for _, m := range matches {
			items = append(items, w.fileItem(m.Path, m.Positions))
		}
		if len(items) == 0 {
			items = append(items, omniItem{title: locales.OmniNoFiles(), icon: icons.Info, disabled: true})
		}
		w.setOmniItems(items)
	}
	if w.win == nil {
		apply(ix.Find(pattern, omniFileLimit))
		return
	}
	go func() {
		matches := ix.Find(pattern, omniFileLimit)
		w.update(func() { apply(matches) })
	}()
}

// fileItem is the row of the file at rel, relative to the folder, with
// the characters at positions in rel matched.
func (w *Workbench) fileItem(rel string, positions []int) omniItem {
	cut := strings.LastIndexByte(rel, '/') + 1
	it := omniItem{title: rel[cut:], file: rel[cut:]}
	if cut > 0 {
		it.detail = rel[:cut-1]
	}
	for _, p := range positions {
		if p >= cut {
			it.hl = append(it.hl, p-cut)
		} else {
			it.dhl = append(it.dhl, p)
		}
	}
	root := w.ws.Root()
	abs := filepath.Join(root, filepath.FromSlash(rel))
	it.run = func(split bool) {
		if split {
			w.openDocumentToSide(abs, true, workspaceDocument)
			return
		}
		w.openFile(abs, true)
	}
	return it
}

// recentItems are the files opened lately, first the latest.
func (w *Workbench) recentItems() []omniItem {
	if w.ws == nil {
		return nil
	}
	var items []omniItem
	for _, rel := range w.recent {
		if len(items) == omniRecentLimit {
			break
		}
		items = append(items, w.fileItem(rel, nil))
	}
	return items
}

// omniCommand is a command of the omnibar: an action of the keymap, or
// one of its own.
type omniCommand struct {
	name, action string
	run          func()
	disabled     bool
}

// omniCommands are the commands of the omnibar: every action of the
// keymap, and the choosers of the appearance and the language.
func (w *Workbench) omniCommands() []omniCommand {
	var cmds []omniCommand
	for _, a := range keymap.Actions() {
		if !w.supportsAction(a) {
			continue
		}
		cmds = append(cmds, omniCommand{name: actionName(a), action: a, disabled: w.gitCommandUnavailable(a), run: func() { w.run(a) }})
	}
	if w.ws != nil {
		cmds = append(cmds, omniCommand{name: locales.ActionCloseFolder(), run: w.closeFolder})
	}
	if t := w.activeTab(); isMarkdownTab(t) {
		tab := t
		cmds = append(cmds,
			omniCommand{name: locales.CommandMarkdownPreview(), run: func() { w.setMarkdownMode(tab, mdModePreview) }},
			omniCommand{name: locales.CommandMarkdownSplit(), run: func() { w.setMarkdownMode(tab, mdModeSplit) }},
			omniCommand{name: locales.CommandMarkdownEdit(), run: func() { w.setMarkdownMode(tab, mdModeEdit) }},
		)
	}
	return append(cmds,
		omniCommand{name: actionName(actionCheckUpdates), action: actionCheckUpdates, run: func() { w.run(actionCheckUpdates) }, disabled: w.opts.Updates == nil},
		omniCommand{name: locales.CommandPickTheme(), run: func() { w.openPicker(pickTheme) }},
		omniCommand{name: locales.CommandPickLocale(), run: func() { w.openPicker(pickLocale) }},
		omniCommand{name: locales.ActionOpenSettingsJSON(), run: w.openSettings},
		omniCommand{name: locales.ActionOpenKeybindingsJSON(), run: w.openKeybindings},
	)
}

// commandItems are the commands matching query, the best first.
func (w *Workbench) commandItems(query string) []omniItem {
	type scored struct {
		it    omniItem
		score int
	}
	var found []scored
	for i, cmd := range w.omniCommands() {
		pos, score, ok := fuzzy(query, cmd.name)
		if !ok {
			continue
		}
		it := omniItem{title: cmd.name, hl: pos, disabled: cmd.disabled, run: func(bool) { cmd.run() }}
		if cmd.action != "" {
			it.keys = w.shortcut(cmd.action).Text
		}
		if query == "" {
			score = -i
		}
		found = append(found, scored{it, score})
	}
	slices.SortStableFunc(found, func(a, b scored) int { return b.score - a.score })
	items := make([]omniItem, 0, len(found))
	for _, f := range found {
		items = append(items, f.it)
	}
	if len(items) == 0 {
		items = append(items, omniItem{title: locales.OmniNoCommands(), icon: icons.Info, disabled: true})
	}
	return items
}

// pickerItems are the choices of the picker open matching query.
func (w *Workbench) pickerItems(query string) []omniItem {
	var items []omniItem
	switch w.omni.picker {
	case pickTheme:
		return w.themePickerOmniItems(query)
	case pickLocale:
		for _, choice := range w.localeChoices() {
			title := choice.label()
			if pos, _, ok := fuzzy(query, title); ok {
				items = append(items, omniItem{
					title: title, hl: pos, on: choice.selected, disabled: choice.unavailable,
					run: func(bool) { w.setLocaleSetting(choice.tag) },
				})
			}
		}
	}
	return items
}

// lineItems is the row going to the line, and column, of arg, as "120" or
// "120:5", in the active editor.
func (w *Workbench) lineItems(arg string) []omniItem {
	t := w.activeTab()
	if t == nil || t.kind != kindText || t.st == nil {
		return []omniItem{{title: locales.OmniNoEditor(), icon: icons.Info, disabled: true}}
	}
	lines := t.st.Buffer.LineCount()
	line, col, ok := parseLineCol(arg)
	if !ok {
		return []omniItem{{title: locales.OmniLineHint(lines), icon: icons.Info, disabled: true}}
	}
	line = min(max(line, 1), lines)
	title := locales.OmniGoToLine(line)
	if col > 0 {
		title = locales.OmniGoToLineCol(line, col)
	}
	return []omniItem{{title: title, detail: t.name(), run: func(bool) { w.goToLine(t, line, col) }}}
}

// parseLineCol reads "120" or "120:5", a line and a column from 1; the
// column is 0 when not given.
func parseLineCol(arg string) (line, col int, ok bool) {
	l, c, hasCol := strings.Cut(arg, ":")
	line, err := strconv.Atoi(strings.TrimSpace(l))
	if err != nil || line < 1 {
		return 0, 0, false
	}
	if hasCol {
		if col, err = strconv.Atoi(strings.TrimSpace(c)); err != nil || col < 1 {
			return 0, 0, false
		}
	}
	return line, col, true
}

// goToLine puts t's caret at line and col, from 1, the line's first
// character when col is 0.
func (w *Workbench) goToLine(t *docTab, line, col int) {
	if !w.hasTab(t) || t.st == nil {
		return
	}
	w.activate(t.id, true)
	if t.mdMode == mdModePreview {
		t.mdMode = mdModeEdit
	}
	t.st.GoTo(caretAtLine(t.st, line, col))
}

func caretAtLine(st *editor.State, line, col int) editor.Pos {
	n := max(st.Buffer.LineCount(), 1)
	line = min(max(line, 1), n) - 1
	text := st.Buffer.Line(line)
	off := 0
	if col > 0 {
		off = len(text)
		for i := range text {
			if col--; col == 0 {
				off = i
				break
			}
		}
	} else {
		off = len(text) - len(strings.TrimLeft(text, " \t"))
	}
	return editor.Pos{Line: line, Col: off}
}

// searchItems is the row searching the folder's text for query.
func (w *Workbench) searchItems(query string) []omniItem {
	if query == "" {
		return []omniItem{{title: locales.OmniSearchHint(), icon: icons.Info, disabled: true}}
	}
	return []omniItem{{title: locales.OmniSearchFor(query), icon: icons.Search, run: func(bool) { w.searchFor(query) }}}
}

// helpItems tell what each prefix does; choosing one types it.
func (w *Workbench) helpItems() []omniItem {
	var items []omniItem
	for _, h := range []struct{ prefix, text string }{
		{"", locales.OmniHelpFiles()},
		{prefixCommands, locales.OmniHelpCommands()},
		{prefixSymbols, locales.OmniHelpSymbols()},
		{prefixLine, locales.OmniHelpLine()},
		{prefixSearch, locales.OmniHelpSearch()},
		{prefixHelp, locales.OmniHelpHelp()},
	} {
		prefix := h.prefix
		run := func(bool) { w.openOmni(prefix) }
		if prefix == "" {
			run = func(bool) { w.openOmniFiles() }
		}
		items = append(items, omniItem{title: h.text, prefix: prefix, help: true, run: run})
	}
	return items
}

// fuzzy matches the characters of query, in order and ignoring case, in
// text: the byte offsets of those it matched in text, and a score, higher
// for matches running together and at the starts of words.
func fuzzy(query, text string) ([]int, int, bool) {
	if query == "" {
		return nil, 0, true
	}
	q := []rune(strings.ToLower(query))
	var pos []int
	score, last, qi := 0, -2, 0
	prev := ' '
	for i, r := range text {
		if qi < len(q) && foldRune(r) == q[qi] {
			pos = append(pos, i)
			switch {
			case last == i-utf8.RuneLen(prev) && last >= 0:
				score += 3
			case prev == ' ' || prev == '.' || prev == '/' || prev == '_' || prev == '-':
				score += 2
			}
			last = i
			qi++
		}
		prev = r
	}
	if qi < len(q) {
		return nil, 0, false
	}
	return pos, score*8 - len(text), true
}

func foldRune(r rune) rune { return []rune(strings.ToLower(string(r)))[0] }

// omniPanel is the omnibar open over its entry: the input, the rows and
// the keys that choose them.
func (w *Workbench) omniPanel(c *ui.Context, p *theme.Palette, entry ui.Element) {
	o := &w.omni
	if !o.open {
		return
	}
	w.refreshOmni()
	ui.Overlay(c, func() {
		panel := ui.Column(c.Key("omni-panel")).AttachTo(entry, ui.AnchorTop, ui.AnchorTop).
			Width(theme.OmniPanelWidth).AlignItems(ui.Stretch).Background(p.Elev).Border(theme.Hairline, p.Line).
			Radius(theme.RadiusXL).Clip().Role(ui.RoleDialog).Label(locales.OmnibarPlaceholder())
		theme.ShadowPopover.On(panel, p)
		panel.Children(func() {
			w.omniInput(c, p)
			ui.Box(c).Height(theme.Hairline).Background(p.Line)
			w.omniList(c, p)
			w.omniFooter(c, p)
		})
		if panel.PressedOutside() || panel.OverlayShortcut(0, ui.KeyEscape) {
			w.closeOmni()
		}
	})
}

func (w *Workbench) omniInput(c *ui.Context, p *theme.Palette) {
	o := &w.omni
	placeholder := locales.OmnibarPlaceholder()
	switch o.picker {
	case pickTheme:
		placeholder = locales.CommandPickTheme()
	case pickLocale:
		placeholder = locales.CommandPickLocale()
	}
	ui.Row(c).Height(theme.OmniInputHeight).Padding(0, theme.Space12).Gap(theme.Space8).Children(func() {
		ui.Icon(c, icons.Search).FontSize(theme.IconSize).TextColor(p.Text3)
		in := ui.TextInputBase(c.Key("omni-input"), &o.text).Bind(&o.input).Grow(1).MinWidth(0).
			FontSize(theme.FontBody).TextColor(p.Text).Placeholder(placeholder).PlaceholderColor(p.Text3).
			Label(placeholder).AutoFocus()
		if o.focusInput {
			o.focusInput = false
			o.input.Focus(c)
		}
		if !o.placed {
			o.placed = true
			n := utf8.RuneCountInString(o.text)
			in.SetTextSelection(n, n)
		}
		mod := ui.Ctrl
		if w.goos == "darwin" {
			mod = ui.Super
		}
		switch {
		case in.Shortcut(0, ui.KeyDown):
			w.moveOmni(1)
		case in.Shortcut(0, ui.KeyUp):
			w.moveOmni(-1)
		case in.Shortcut(mod, ui.KeyEnter):
			w.chooseOmni(o.sel, true)
		case in.Submitted():
			w.chooseOmni(o.sel, false)
		case in.Shortcut(0, ui.KeyEscape):
			w.closeOmni()
		}
	})
}

// moveOmni moves the row chosen by step, past rows that only tell.
func (w *Workbench) moveOmni(step int) {
	o := &w.omni
	n := len(o.items)
	for i := 1; i <= n; i++ {
		next := ((o.sel+step*i)%n + n) % n
		if !o.items[next].disabled {
			o.sel = next
			o.list.ScrollIntoView(next)
			return
		}
	}
}

// chooseOmni does what row i does, closing the omnibar first.
func (w *Workbench) chooseOmni(i int, split bool) {
	o := &w.omni
	if i < 0 || i >= len(o.items) || o.items[i].disabled || o.items[i].run == nil {
		return
	}
	run := o.items[i].run
	w.closeOmni()
	run(split)
}

func (w *Workbench) omniList(c *ui.Context, p *theme.Palette) {
	o := &w.omni
	items := o.items
	ui.List(c.Key("omni-list"), &o.list, len(items)).MaxHeight(theme.OmniListMax).
		Padding(theme.Space4, theme.ScrollbarGutter, theme.Space4, theme.Space4).
		KeepFocus().Label(locales.OmnibarPlaceholder()).Rows(func(row ui.ListRow) {
		c := row.Context
		idx := row.Index
		it := items[idx]
		b := ui.ButtonBase(c.Key(idx)).FillWidth().Height(theme.OmniRowHeight).
			Justify(ui.Start).AlignItems(ui.Center).
			Padding(0, theme.Space10).Gap(theme.Space8).Radius(theme.RadiusM).
			FontSize(theme.FontUI).TextColor(p.Text).FocusRing(false).KeepFocus().
			Disabled(it.disabled).Label(it.title)
		if !it.disabled {
			b.Cursor(ui.CursorPointer)
		}
		if b.Hovered() && !it.disabled {
			b.Background(p.Hover)
		}
		color, iconColor := p.Text, p.Text3
		if it.disabled {
			color = p.Text3
		} else if idx == o.sel {
			b.Background(p.Select)
			color, iconColor = p.AccentText, p.AccentText
		}
		b.Children(func() {
			switch {
			case it.file != "":
				ui.Image(c, fileicons.Lookup(it.file, false, false)).Size(theme.FileIconSize, theme.FileIconSize).Shrink(0)
			case it.icon != nil:
				ui.Icon(c, it.icon).FontSize(theme.IconSize).TextColor(iconColor)
			}
			if it.help {
				ui.Row(c).Width(theme.OmniPrefixWidth).Shrink(0).Children(func() {
					prefix := it.prefix
					if prefix == "" {
						prefix = locales.OmniHelpNoPrefix()
					}
					kbd(c, p, prefix)
				})
			}
			ui.RichText(c, highlight(it.title, it.hl, p)...).TextColor(color).SingleLine().MinWidth(0).Shrink(0)
			if it.detail != "" {
				ui.RichText(c, highlight(it.detail, it.dhl, p)...).FontSize(theme.FontSmall).TextColor(p.Text3).
					SingleLine().MinWidth(0).Shrink(1)
			}
			ui.Spacer(c)
			if it.on {
				ui.Text(c, locales.OmniCurrent()).FontSize(theme.FontSmall).TextColor(p.AccentText).SingleLine()
			}
			if it.keys != "" {
				kbd(c, p, it.keys)
			}
		})
		if !it.disabled {
			b.OnClick(func() { w.chooseOmni(idx, false) })
		}
	})
}

// highlight splits text into spans, those of the characters at the byte
// offsets of hl in the accent.
func highlight(text string, hl []int, p *theme.Palette) []ui.Span {
	if len(hl) == 0 {
		return []ui.Span{{Text: text}}
	}
	var spans []ui.Span
	start, on := 0, false
	for i := range text {
		m := slices.Contains(hl, i)
		if i > start && m != on {
			spans = append(spans, span(text[start:i], on, p))
			start = i
		}
		on = m
	}
	return append(spans, span(text[start:], on, p))
}

func span(s string, on bool, p *theme.Palette) ui.Span {
	if on {
		return ui.Span{Text: s, Color: p.AccentText, Weight: theme.WeightSemibold}
	}
	return ui.Span{Text: s}
}

// omniFooter tells the keys of the omnibar.
func (w *Workbench) omniFooter(c *ui.Context, p *theme.Palette) {
	keys := func(s string) string {
		chord, err := keymap.Parse(s, w.goos)
		if err != nil {
			return s
		}
		return keymap.Format(chord, w.goos)
	}
	ui.Row(c).Height(theme.SearchFilterRowH).Padding(0, theme.Space12).Gap(theme.Space12).
		BorderWidth(theme.Hairline, 0, 0, 0).BorderColor(p.Line).FontSize(theme.FontCaption).TextColor(p.Text3).
		KeepFocus().Children(func() {
		ui.Text(c, locales.OmniFooterChoose(keys("up")+keys("down"))).SingleLine()
		ui.Text(c, locales.OmniFooterOpen(keys("enter"))).SingleLine()
		ui.Text(c, locales.OmniFooterSide(keys("mod+enter"))).SingleLine()
		ui.Spacer(c)
		ui.Text(c, locales.OmniFooterClose(keys("escape"))).SingleLine()
	})
}

// modeName names an appearance.
func modeName(m theme.Mode) string {
	switch m {
	case theme.ModeLight:
		return locales.ThemeLight()
	case theme.ModeDark:
		return locales.ThemeDark()
	}
	return locales.ThemeSystem()
}
