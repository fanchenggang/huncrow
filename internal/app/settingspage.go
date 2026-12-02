package app

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/shellenv"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Licoy/huncrow/internal/document"
	"github.com/Licoy/huncrow/internal/fonts"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/internal/keymap"
	"github.com/Licoy/huncrow/internal/settings"
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/locales"
)

// settingsPagePath is the path of the settings page's tab, which no file
// has.
const settingsPagePath = "\x00settings"

const keybindingsFile = "keybindings.json"

func (w *Workbench) keybindingsPath() string {
	if w.opts.UserData == "" {
		return ""
	}
	return filepath.Join(w.opts.UserData, keybindingsFile)
}

// settingsCategory is a category of the settings page.
type settingsCategory int

const (
	catAppearance settingsCategory = iota
	catEditor
	catFiles
	catSearch
	catGit
	catTerminal
	catLSP
	catKeys
	catUpdate
	catAbout
	catCount
)

// categoryOf is the category of a setting's key, by its first part.
func categoryOf(key string) settingsCategory {
	switch strings.SplitN(key, ".", 2)[0] {
	case "editor":
		return catEditor
	case "files":
		return catFiles
	case "search":
		return catSearch
	case "git":
		return catGit
	case "terminal":
		return catTerminal
	case "lsp":
		return catLSP
	case "update":
		return catUpdate
	}
	return catAppearance
}

func categoryName(cat settingsCategory) string {
	switch cat {
	case catEditor:
		return locales.SettingsCatEditor()
	case catFiles:
		return locales.SettingsCatFiles()
	case catSearch:
		return locales.SettingsCatSearch()
	case catGit:
		return locales.SettingsCatGit()
	case catTerminal:
		return locales.SettingsCatTerminal()
	case catLSP:
		return locales.SettingsCatLSP()
	case catKeys:
		return locales.SettingsCatKeys()
	case catUpdate:
		return locales.SettingsCatUpdate()
	case catAbout:
		return locales.SettingsCatAbout()
	}
	return locales.SettingsCatAppearance()
}

// settingTexts are the names and descriptions of the settings, by key.
var settingTexts = map[string][2]func() string{
	"git.changelistGrouping":           {locales.SettingGitChangelistGrouping, nil},
	"git.blameRenderer":                {locales.SettingGitBlameRenderer, nil},
	"git.mergeAutoApplyNonConflicting": {locales.SettingGitMergeAutoApplyNonConflicting, nil},
	"git.autoOpenConflicts":            {locales.SettingGitAutoOpenConflicts, nil},
	"git.compact":                      {locales.SettingGitCompact, nil},
	"git.dateFormat":                   {locales.SettingGitDateFormat, nil},
	"git.afterCommit":                  {locales.SettingGitAfterCommit, nil},
	"git.logPageSize":                  {locales.SettingGitLogPageSize, nil},
	"git.diffMode":                     {locales.SettingGitDiffMode, nil},
	"git.refreshIntervalSec":           {locales.SettingGitRefreshIntervalSec, nil},
	"git.autoRefresh":                  {locales.SettingGitAutoRefresh, nil},
	"workbench.keymap":                 {locales.SettingWorkbenchKeymap, locales.SettingWorkbenchKeymapHint},
	"workbench.locale":                 {locales.SettingWorkbenchLocale, locales.SettingWorkbenchLocaleHint},
	"workbench.theme":                  {locales.SettingWorkbenchTheme, locales.SettingWorkbenchThemeHint},
	"workbench.colorTheme":             {themeStrSettingColorTheme, themeStrSettingColorThemeHint},
	"workbench.colorCustomizations":    {themeStrSettingCustomizations, themeStrSettingCustomizationsHint},
	"workbench.tabsWrap":               {locales.SettingWorkbenchTabsWrap, locales.SettingWorkbenchTabsWrapHint},
	"editor.fontSize":                  {locales.SettingEditorFontSize, locales.SettingEditorFontSizeHint},
	"editor.fontFamily":                {locales.SettingEditorFontFamily, locales.SettingEditorFontFamilyHint},
	"editor.tabSize":                   {locales.SettingEditorTabSize, locales.SettingEditorTabSizeHint},
	"editor.insertSpaces":              {locales.SettingEditorInsertSpaces, locales.SettingEditorInsertSpacesHint},
	"editor.detectIndentation":         {locales.SettingEditorDetectIndentation, locales.SettingEditorDetectIndentationHint},
	"editor.wordWrap":                  {locales.SettingEditorWordWrap, locales.SettingEditorWordWrapHint},
	"editor.lineNumbers":               {locales.SettingEditorLineNumbers, locales.SettingEditorLineNumbersHint},
	"editor.selectionMode":             {locales.SettingEditorSelectionMode, locales.SettingEditorSelectionModeHint},
	"editor.wordWrapColumn":            {locales.SettingEditorWordWrapColumn, locales.SettingEditorWordWrapColumnHint},
	"editor.renderWhitespace":          {locales.SettingEditorRenderWhitespace, locales.SettingEditorRenderWhitespaceHint},
	"editor.cursorShape":               {locales.SettingEditorCursorShape, locales.SettingEditorCursorShapeHint},
	"editor.indentGuides":              {locales.SettingEditorIndentGuides, locales.SettingEditorIndentGuidesHint},
	"editor.scrollPastEnd":             {locales.SettingEditorScrollPastEnd, locales.SettingEditorScrollPastEndHint},
	"files.encoding":                   {locales.SettingFilesEncoding, locales.SettingFilesEncodingHint},
	"files.eol":                        {locales.SettingFilesEol, locales.SettingFilesEolHint},
	"files.trimTrailingWhitespace":     {locales.SettingFilesTrimTrailingWhitespace, locales.SettingFilesTrimTrailingWhitespaceHint},
	"files.insertFinalNewline":         {locales.SettingFilesInsertFinalNewline, locales.SettingFilesInsertFinalNewlineHint},
	"files.autoSave":                   {locales.SettingFilesAutoSave, locales.SettingFilesAutoSaveHint},
	"files.autoSaveDelay":              {locales.SettingFilesAutoSaveDelay, locales.SettingFilesAutoSaveDelayHint},
	"files.exclude":                    {locales.SettingFilesExclude, locales.SettingFilesExcludeHint},
	"search.exclude":                   {locales.SettingSearchExclude, locales.SettingSearchExcludeHint},
	"search.useIgnoreFiles":            {locales.SettingSearchUseIgnoreFiles, locales.SettingSearchUseIgnoreFilesHint},
	"git.path":                         {locales.SettingGitPath, locales.SettingGitPathHint},
	"git.autofetch":                    {locales.SettingGitAutofetch, locales.SettingGitAutofetchHint},
	"terminal.shell":                   {locales.SettingTerminalShell, locales.SettingTerminalShellHint},
	"terminal.fontSize":                {locales.SettingTerminalFontSize, locales.SettingTerminalFontSizeHint},
	"terminal.env":                     {locales.SettingTerminalEnv, locales.SettingTerminalEnvHint},
	"lsp.servers":                      {locales.SettingLspServers, locales.SettingLspServersHint},
	"lsp.enabled":                      {locales.SettingLspEnabled, locales.SettingLspEnabledHint},
	"update.autoCheck":                 {locales.SettingUpdateAutoCheck, locales.SettingUpdateAutoCheckHint},
	"update.checkInterval":             {locales.SettingUpdateCheckInterval, locales.SettingUpdateCheckIntervalHint},
}

func settingName(key string) string {
	if t, ok := settingTexts[key]; ok {
		return t[0]()
	}
	return key
}

func settingHint(key string) string {
	if t, ok := settingTexts[key]; ok && t[1] != nil {
		return t[1]()
	}
	return ""
}

// enumLabels name the values of the settings of a few choices.
func enumLabel(key, value string) string {
	switch key + "=" + value {
	case "git.diffMode=unified":
		return locales.DiffUnifiedView()
	case "git.diffMode=split":
		return locales.DiffSplitView()
	case "git.dateFormat=absolute":
		return locales.GitDateAbsolute()
	case "git.dateFormat=relative":
		return locales.GitDateRelative()
	case "git.afterCommit=stay":
		return locales.GitAfterStay()
	case "git.afterCommit=log":
		return locales.GitOpenLog()
	case "workbench.keymap=vscode":
		return locales.KeymapVSCode()
	case "workbench.keymap=jetbrains":
		return locales.KeymapJetBrains()
	case "files.eol=auto":
		return locales.SettingValueAuto()
	case "files.eol=lf":
		return locales.StatusEOLLF()
	case "files.eol=crlf":
		return locales.StatusEOLCRLF()
	case "files.autoSave=off":
		return locales.SettingValueOff()
	case "files.autoSave=afterDelay":
		return locales.SettingValueAfterDelay()
	case "files.autoSave=onFocusChange":
		return locales.SettingValueOnFocusChange()
	case "editor.selectionMode=line":
		return locales.SettingEditorSelectionLine()
	case "editor.selectionMode=column":
		return locales.SettingEditorSelectionColumn()
	case "editor.renderWhitespace=selection":
		return locales.SettingEditorWhitespaceSelection()
	case "editor.renderWhitespace=none":
		return locales.SettingEditorWhitespaceNone()
	case "editor.renderWhitespace=all":
		return locales.SettingEditorWhitespaceAll()
	case "editor.renderWhitespace=trailing":
		return locales.SettingEditorWhitespaceTrailing()
	case "editor.renderWhitespace=boundary":
		return locales.SettingEditorWhitespaceBoundary()
	case "editor.cursorShape=bar":
		return locales.SettingEditorCursorBar()
	case "editor.cursorShape=block":
		return locales.SettingEditorCursorBlock()
	case "editor.cursorShape=underline":
		return locales.SettingEditorCursorUnderline()
	case "update.checkInterval=1h":
		return locales.SettingUpdateEveryHour()
	case "update.checkInterval=6h":
		return locales.SettingUpdateEvery6Hours()
	case "update.checkInterval=12h":
		return locales.SettingUpdateEvery12Hours()
	case "update.checkInterval=24h":
		return locales.SettingUpdateEveryDay()
	case "update.checkInterval=168h":
		return locales.SettingUpdateEveryWeek()
	}
	if key == "files.encoding" {
		return encodingName(encodingOf(value))
	}
	return value
}

// encodingOf is the document's encoding of the settings' name of one.
func encodingOf(name string) document.Encoding {
	names := map[string]document.Encoding{
		"utf-8-bom": document.UTF8BOM, "utf-16le": document.UTF16LE, "utf-16be": document.UTF16BE,
		"gbk": document.GBK, "gb18030": document.GB18030, "big5": document.Big5,
		"shift_jis": document.ShiftJIS, "latin1": document.Latin1,
	}
	if e, ok := names[name]; ok {
		return e
	}
	return document.UTF8
}

// settingsPage is the state of the settings page.
type settingsPage struct {
	cat        settingsCategory
	filter     string
	fontSearch string
	// nums are the values of the inputs of numbers, seen the settings'
	// values as last synchronized.
	nums map[string]*float64
	seen map[string]float64
}

// openSettingsPage shows the settings page in its tab.
func (w *Workbench) openSettingsPage() {
	if t := w.tabFor(settingsPagePath); t != nil {
		w.activate(t.id, true)
		return
	}
	w.nav.Visit(w.place())
	t := &docTab{id: w.nextID, path: settingsPagePath, kind: kindSettings}
	w.nextID++
	at := len(w.tabs)
	if i := slices.Index(w.tabIDs(), w.active); i >= 0 {
		at = i + 1
	}
	w.tabs = slices.Insert(w.tabs, at, t)
	w.active = t.id
}

// openKeybindings opens keybindings.json in a tab, writing an empty list
// there first when it is not there yet.
func (w *Workbench) openKeybindings() {
	path := w.keybindingsPath()
	if path == "" {
		return
	}
	if t := w.tabFor(path); t != nil {
		w.activate(t.id, true)
		return
	}
	if w.ws == nil && !w.ensureStandaloneDrafts(w.openKeybindings, nil) {
		return
	}
	go func() {
		var err error
		if _, statErr := document.Stat(path); errors.Is(statErr, fs.ErrNotExist) {
			_, err = document.Save(path, "[]\n", document.UTF8, document.LF, document.Stamp{}, document.SaveOptions{})
		}
		w.update(func() {
			if err != nil {
				w.toast(locales.SaveFailed(keybindingsFile, err.Error()))
				return
			}
			w.watchSettings()
			w.openExternalFile(path, false)
		})
	}()
}

// settingsView is the settings page: its categories at the start, and the
// settings of the one chosen, or of all matching the filter.
func (w *Workbench) settingsView(c *ui.Context, p *theme.Palette) {
	w.loadFonts()
	pg := &w.page
	if pg.nums == nil {
		pg.nums, pg.seen = map[string]*float64{}, map[string]float64{}
	}
	ui.Row(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
		ui.Column(c).Width(theme.SettingsNavWidth).Shrink(0).Padding(theme.Space16, theme.Space8).Gap(theme.Space2).
			AlignItems(ui.Stretch).BorderWidth(0, theme.Hairline, 0, 0).BorderColor(p.Line).Role(ui.RoleNavigation).
			Label(locales.SettingsTitle()).Children(func() {
			ui.Text(c, locales.SettingsTitle()).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).
				TextColor(p.Text).Padding(0, theme.Space8, theme.Space10, theme.Space8)
			for cat := range catCount {
				on := pg.filter == "" && pg.cat == cat
				b := ui.ButtonBase(c.Key(cat)).Height(theme.SettingsNavItemH).Padding(0, theme.Space8).
					Radius(theme.RadiusS).Justify(ui.Start).Label(categoryName(cat)).Selected(on).
					Background(ui.Transparent).Cursor(ui.CursorPointer)
				color := p.Text2
				if b.Hovered() || b.Pressed() {
					b.Background(p.Hover)
					color = p.Text
				}
				if on {
					b.Background(p.Select)
					color = p.AccentText
				}
				b.Children(func() {
					t := ui.Text(c, categoryName(cat)).FontSize(theme.FontUI).TextColor(color).SingleLine()
					if on {
						t.FontWeight(theme.WeightSemibold)
					}
				})
				b.OnClick(func() { pg.cat, pg.filter = cat, "" })
			}
		})
		ui.Column(c).Grow(1).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
			ui.Row(c).Padding(theme.Space16, theme.Space24, theme.Space8, theme.Space24).Gap(theme.Space12).Children(func() {
				ui.Row(c).Grow(1).MaxWidth(theme.SettingsContentMax).Height(theme.SettingsSearchH).
					Padding(0, theme.Space10).Gap(theme.Space6).Radius(theme.RadiusM).Background(p.Elev).
					Border(theme.Hairline, p.Line).Children(func() {
					ui.Icon(c, icons.Search).FontSize(theme.SearchInputIcon).TextColor(p.Text3)
					ui.TextInputBase(c.Key("settings-filter"), &pg.filter).Grow(1).MinWidth(0).FontSize(theme.FontUI).
						TextColor(p.Text).Placeholder(locales.SettingsFilter()).PlaceholderColor(p.Text3).
						Label(locales.SettingsFilter())
				})
				ui.Spacer(c)
				setButtonDisabled(textButton(c.Key("settings-open-json"), p, locales.ActionOpenSettingsJSON(), buttonNormal),
					w.opts.UserData == "").OnClick(w.openSettings)
			})
			ui.Scroll(c.Key("settings-scroll")).Grow(1).MinHeight(0).
				Padding(0, theme.ScrollbarGutter, 0, 0).Children(func() {
				ui.Column(c).MaxWidth(theme.SettingsContentMax).Padding(0, theme.Space24, theme.Space24, theme.Space24).
					AlignItems(ui.Stretch).Children(func() { w.settingsContent(c, p) })
			})
		})
	})
	w.commitSettings()
}

// settingsContent is the settings of the category chosen, or those of
// every category matching the filter, under their categories' names.
func (w *Workbench) settingsContent(c *ui.Context, p *theme.Palette) {
	pg := &w.page
	filter := strings.ToLower(strings.TrimSpace(pg.filter))
	matches := func(texts ...string) bool {
		if filter == "" {
			return true
		}
		for _, t := range texts {
			if strings.Contains(strings.ToLower(t), filter) {
				return true
			}
		}
		return false
	}
	found := false
	for cat := range catCount {
		if filter == "" && cat != pg.cat {
			continue
		}
		var keys []settings.KeyInfo
		for _, k := range settings.Keys() {
			if categoryOf(k.Key) != cat {
				continue
			}
			if matches(k.Key, settingName(k.Key), settingHint(k.Key)) ||
				k.Key == "workbench.locale" && matches(locales.LangPacksTitle()) {
				keys = append(keys, k)
			}
		}
		var actions []string
		if cat == catKeys {
			for _, a := range keymap.Actions() {
				if w.supportsAction(a) && matches(a, actionName(a), categoryName(catKeys)) {
					actions = append(actions, a)
				}
			}
		}
		var guides []guideSetting
		if cat == catAppearance {
			guides = w.guideSettings(matches)
		}
		about := cat == catAbout && matches(categoryName(cat), locales.AppName(), locales.SettingsAboutVersion(w.opts.AppVersion),
			locales.SettingsAboutDescription(), menuActionGitHubRepo(), locales.SettingsReportIssue(), locales.SettingsLicense())
		if !about && len(keys) == 0 && len(actions) == 0 && len(guides) == 0 {
			continue
		}
		found = true
		ui.Text(c, categoryName(cat)).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(p.Text).
			Padding(theme.Space16, 0, theme.Space8, 0)
		if cat == catGit && filter == "" {
			w.gitExecutableStatus(c, p)
		}
		if cat == catUpdate && filter == "" {
			w.updateSettingsStatus(c.Key("update-status"), p)
		}
		if about {
			w.aboutSettings(c.Key("about"), p)
		}
		if len(guides) > 0 {
			guideSettingsSection(c.Key("guide-import"), p, guides)
		}
		for _, k := range keys {
			w.settingItem(c.Key(k.Key), p, k)
			if k.Key == "workbench.locale" {
				w.languagePacksSection(c.Key("language-packs"), p)
			}
		}
		if cat == catKeys {
			w.keybindingsSection(c, p, actions)
		}
	}
	if !found {
		ui.Text(c, locales.SettingsNoMatch()).FontSize(theme.FontUI).TextColor(p.Text3).Padding(theme.Space16, 0)
	}
}

// settingItem is a setting: its name, key and description, and the
// control changing it, which applies at once.
func (w *Workbench) settingItem(c *ui.Context, p *theme.Palette, k settings.KeyInfo) {
	wide := strings.HasPrefix(k.Default, "[") || k.Key == "workbench.colorTheme"
	ui.Column(c).Padding(theme.Space12, 0).Gap(theme.Space8).AlignItems(ui.Stretch).
		BorderWidth(0, 0, theme.Hairline, 0).BorderColor(p.Line).Children(func() {
		ui.Row(c).Gap(theme.Space16).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space3).Children(func() {
				ui.Text(c, settingName(k.Key)).FontSize(theme.FontBody).FontWeight(theme.WeightSemibold).TextColor(p.Text)
				ui.Text(c, k.Key).Font(theme.CodeFont).FontSize(theme.FontCaption).TextColor(p.Text3).SingleLine()
				if hint := settingHint(k.Key); hint != "" {
					ui.Text(c, hint).FontSize(theme.FontSmall).TextColor(p.Text2)
				}
			})
			if !wide {
				ui.Row(c).Shrink(0).Justify(ui.End).Children(func() { w.settingControl(c, p, k) })
			}
		})
		if wide {
			w.settingControl(c, p, k)
		}
	})
}

// settingControl is the control of a setting, by its kind: a switch, a
// choice, a number, a text or a list; settings it cannot edit open
// settings.json.
func (w *Workbench) settingControl(c *ui.Context, p *theme.Palette, k settings.KeyInfo) {
	s := &w.set
	switch k.Key {
	case "git.logPageSize":
		value := strconv.Itoa(s.GitLogPageSize)
		selectControl(c.Key("ctl"), p, settingName(k.Key), &value, []string{"50", "100", "200"}, func(v string) string { return v }, false)
		s.GitLogPageSize, _ = strconv.Atoi(value)
		return
	case "git.refreshIntervalSec":
		w.numberControl(c.Key("ctl"), k, 1, 10, 1)
		return
	case "git.path":
		w.gitPathControl(c, p)
		return

	case "workbench.keymap":
		enumSelect(c.Key("ctl"), p, k, &s.WorkbenchKeymap, false)
		return
	case "workbench.theme":
		modes := []theme.Mode{theme.ModeSystem, theme.ModeLight, theme.ModeDark}
		sel := slices.Index(modes, w.mode)
		var pills []Pill
		for _, m := range modes {
			pills = append(pills, Pill{Text: modeName(m)})
		}
		Pills(c.Key("ctl"), settingName(k.Key), &sel, pills)
		if sel >= 0 && modes[sel] != w.mode {
			w.setMode(modes[sel])
		}
		return
	case "workbench.colorTheme":
		w.themePickerSection(c.Key("ctl"), p)
		return
	case "workbench.locale":
		w.localeSelect(c.Key("ctl"), p)
		return
	case "editor.fontFamily":
		w.fontFamilySelect(c.Key("ctl"), p, k)
		return
	case "editor.wordWrap":
		sel := 0
		if s.EditorWordWrap {
			sel = 1
		}
		Pills(c.Key("ctl"), settingName(k.Key), &sel, []Pill{
			{Text: locales.SettingEditorWordWrapOff()},
			{Text: locales.SettingEditorWordWrapOn()},
		})
		s.EditorWordWrap = sel == 1
		return
	case "editor.wordWrapColumn":
		sel := 0
		if s.EditorWordWrapColumn > 0 {
			sel = 1
		}
		ui.Row(c.Key("ctl")).Wrap().Justify(ui.End).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			Pills(c.Key("mode"), settingName(k.Key), &sel, []Pill{
				{Text: locales.SettingEditorWordWrapViewport()},
				{Text: locales.SettingEditorWordWrapAtColumn()},
			})
			if sel == 0 {
				s.EditorWordWrapColumn = 0
			} else {
				if s.EditorWordWrapColumn < 40 || s.EditorWordWrapColumn > 240 {
					s.EditorWordWrapColumn = 80
				}
				w.numberControl(c.Key("col"), k, 40, 240, 4)
			}
		})
		return
	}
	if b := boolSetting(s, k.Key); b != nil {
		ui.Switch(c.Key("ctl"), b).Label(settingName(k.Key)).Cursor(ui.CursorPointer)
		return
	}
	if str := stringSetting(s, k.Key); str != nil {
		if len(k.Enum) > 0 && len(k.Enum) <= 3 {
			sel := max(slices.Index(k.Enum, *str), 0)
			var pills []Pill
			for _, v := range k.Enum {
				pills = append(pills, Pill{Text: enumLabel(k.Key, v)})
			}
			Pills(c.Key("ctl"), settingName(k.Key), &sel, pills)
			*str = k.Enum[sel]
			return
		}
		if len(k.Enum) > 0 {
			disabled := k.Key == "update.checkInterval" && !s.UpdateAutoCheck
			enumSelect(c.Key("ctl"), p, k, str, disabled)
			return
		}
		ui.TextInput(c.Key("ctl"), str).Width(theme.SettingControl).Placeholder(defaultText(k)).
			Label(settingName(k.Key))
		return
	}
	if lo, hi, step, ok := numberRange(k.Key); ok {
		w.numberControl(c.Key("ctl"), k, lo, hi, step)
		return
	}
	if list := listSetting(s, k.Key); list != nil {
		ui.TokenField(c.Key("ctl"), list, nil).Placeholder(locales.SettingsAddGlob()).Label(settingName(k.Key))
		return
	}
	setButtonDisabled(textButton(c.Key("ctl"), p, locales.ActionEditInSettingsJSON(), buttonNormal),
		w.opts.UserData == "").OnClick(w.openSettings)
}

// defaultText is a setting's default, as a placeholder: its JSON string's
// text.
func defaultText(k settings.KeyInfo) string {
	var s string
	if json.Unmarshal([]byte(k.Default), &s) == nil {
		return s
	}
	return ""
}

// fontFamilySelect renders the searchable system font picker for editor.fontFamily.
func (w *Workbench) fontFamilySelect(c *ui.Context, p *theme.Palette, k settings.KeyInfo) {
	cur := strings.TrimSpace(w.set.EditorFontFamily)
	display := cur
	if display == "" {
		display = locales.SettingFontDefault()
	}
	b := ui.ButtonBase(c).Width(theme.SettingControl).Height(theme.ButtonHeight).Padding(0, theme.Space10).
		Gap(theme.Space6).Radius(theme.RadiusM).Background(p.Elev).Border(theme.Hairline, p.Line).
		Label(settingName(k.Key)).Cursor(ui.CursorPointer)
	if b.Hovered() || b.Pressed() {
		b.Background(p.Hover.Over(p.Elev))
	}
	b.Children(func() {
		ui.Icon(c, icons.FontFamily).FontSize(theme.IconSmall).TextColor(p.Text3).Shrink(0)
		ui.Text(c, display).FontSize(theme.FontUI).TextColor(p.Text).Grow(1).MinWidth(0).SingleLine()
		ui.Icon(c, icons.ChevronDown).FontSize(theme.IconSmall).TextColor(p.Text3).Shrink(0)
	})
	w.popupMenu(c, p, b, popupMenuOptions{
		ID:        "settings-font-family",
		At:        ui.AnchorBottomEnd,
		Self:      ui.AnchorTopEnd,
		MarginTop: theme.Space4,
		MinWidth:  theme.FontPickerWidth,
		MaxWidth:  theme.MenuMaxWidth,
		MaxHeight: theme.FontPickerMax,
		OnClose:   func() { w.page.fontSearch = "" },
	}, func() []menuEntry {
		return buildFontMenuEntries(&w.page.fontSearch, cur, w.fonts, w.fontsLoaded, w.setEditorFontFamily)
	})
}

// groupFontFamilies partitions installed fonts into sorted, deduplicated
// monospaced and non-monospaced slices, omitting exclude (case-insensitively).
func groupFontFamilies(families []ui.FontFamily, exclude string) (mono, other []ui.FontFamily) {
	seen := make(map[string]bool, len(families))
	exLower := strings.ToLower(strings.TrimSpace(exclude))
	for _, f := range families {
		name := strings.TrimSpace(f.Name)
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if key == exLower || seen[key] {
			continue
		}
		seen[key] = true
		f.Name = name
		if f.Monospaced {
			mono = append(mono, f)
		} else {
			other = append(other, f)
		}
	}
	cmpName := func(a, b ui.FontFamily) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	}
	slices.SortFunc(mono, cmpName)
	slices.SortFunc(other, cmpName)
	return mono, other
}

// buildFontMenuEntries builds the searchable menu entries for the editor font picker.
func buildFontMenuEntries(search *string, current string, families []ui.FontFamily, loaded bool, onSelect func(string)) []menuEntry {
	entries := []menuEntry{
		{Search: search, Label: locales.SettingFontSearchPlaceholder()},
		{
			Icon:    icons.FontFamily,
			Label:   locales.SettingFontDefault(),
			Checked: current == "",
			Do:      func() { onSelect("") },
		},
	}
	if !loaded {
		entries = append(entries, menuEntry{Sep: true}, menuEntry{
			Label:    locales.SettingFontLoading(),
			Disabled: true,
		})
		return entries
	}
	mono, other := groupFontFamilies(families, fonts.Family)
	foundCurrent := current == "" || strings.EqualFold(current, fonts.Family)
	if len(mono) > 0 {
		entries = append(entries, menuEntry{Sep: true}, menuEntry{
			Header: true,
			Label:  locales.SettingFontMonospaced(),
		})
		for _, f := range mono {
			name := f.Name
			if name == current {
				foundCurrent = true
			}
			entries = append(entries, menuEntry{
				Icon:    icons.FontFamily,
				Label:   name,
				Checked: name == current,
				Do:      func() { onSelect(name) },
			})
		}
	}
	if len(other) > 0 {
		entries = append(entries, menuEntry{Sep: true}, menuEntry{
			Header: true,
			Label:  locales.SettingFontOther(),
		})
		for _, f := range other {
			name := f.Name
			if name == current {
				foundCurrent = true
			}
			entries = append(entries, menuEntry{
				Label:   name,
				Checked: name == current,
				Do:      func() { onSelect(name) },
			})
		}
	}
	if !foundCurrent && current != "" {
		name := current
		entries = append(entries, menuEntry{Sep: true}, menuEntry{
			Icon:    icons.FontFamily,
			Label:   name,
			Checked: true,
			Do:      func() { onSelect(name) },
		})
	}
	return entries
}

// enumSelect chooses a setting among many values.
func enumSelect(c *ui.Context, p *theme.Palette, k settings.KeyInfo, value *string, disabled bool) {
	selectControl(c, p, settingName(k.Key), value, k.Enum, func(choice string) string {
		return enumLabel(k.Key, choice)
	}, disabled)
}

func selectControl(c *ui.Context, p *theme.Palette, label string, value *string, choices []string, display func(string) string, disabled bool) ui.Element {
	sel := ui.SelectBase(c, value)
	sel.Trigger.Width(theme.SettingControl).Height(theme.ButtonHeight).Padding(0, theme.Space10).Gap(theme.Space6).
		Radius(theme.RadiusM).Background(p.Elev).Border(theme.Hairline, p.Line).Label(label)
	setButtonDisabled(sel.Trigger, disabled)
	if disabled {
		sel.SetOpen(false)
	} else if sel.Trigger.Hovered() {
		sel.Trigger.Background(p.Hover.Over(p.Elev))
	}
	sel.Trigger.Children(func() {
		ui.Text(c, display(*value)).FontSize(theme.FontUI).TextColor(p.Text).Grow(1).MinWidth(0).SingleLine()
		ui.Icon(c, icons.ChevronDown).FontSize(theme.IconSmall).TextColor(p.Text3)
	})
	sel.Popup(func(panel ui.Element) {
		theme.ShadowPopover.On(panel, p).Width(theme.SettingControl).Margin(theme.Space4, 0, 0, 0).
			Padding(theme.Space4).Radius(theme.RadiusL).Background(p.Elev).Border(theme.Hairline, p.Line)
		for _, v := range choices {
			item := sel.Item(v).Height(theme.OmniRowHeight).Padding(0, theme.Space10).Radius(theme.RadiusS).
				Cursor(ui.CursorPointer)
			color := p.Text
			if item.Highlighted() {
				item.Background(p.Hover)
			}
			if v == *value {
				item.Background(p.Select)
				color = p.AccentText
			}
			item.Children(func() { ui.Text(c, display(v)).FontSize(theme.FontUI).TextColor(color) })
		}
	})
	return sel.Trigger
}

// numberControl is the input of a number setting, between lo and hi.
func (w *Workbench) numberControl(c *ui.Context, k settings.KeyInfo, lo, hi, step float64) {
	pg := &w.page
	cur := numberSetting(&w.set, k.Key)
	v := pg.nums[k.Key]
	if v == nil {
		v = new(float64)
		pg.nums[k.Key] = v
	}
	if seen, ok := pg.seen[k.Key]; !ok || seen != cur {
		*v, pg.seen[k.Key] = cur, cur
	}
	ui.NumberInput(c, v, lo, hi, step).Width(theme.SettingControl).Label(settingName(k.Key))
	if *v != cur {
		setNumberSetting(&w.set, k.Key, *v)
		pg.seen[k.Key] = numberSetting(&w.set, k.Key)
	}
}

// boolSetting, stringSetting and listSetting are the fields of the
// settings of a key of their kind, nil for a key of another kind.
func boolSetting(s *settings.Settings, key string) *bool {
	switch key {
	case "git.changelistGrouping":
		return &s.GitChangelistGrouping
	case "git.blameRenderer":
		return &s.GitBlameRenderer
	case "git.mergeAutoApplyNonConflicting":
		return &s.GitMergeAutoApplyNonConflicting
	case "git.autoOpenConflicts":
		return &s.GitAutoOpenConflicts
	case "git.compact":
		return &s.GitCompact
	case "git.autoRefresh":
		return &s.GitAutoRefresh
	case "workbench.tabsWrap":
		return &s.WorkbenchTabsWrap
	case "editor.insertSpaces":
		return &s.EditorInsertSpaces
	case "editor.detectIndentation":
		return &s.EditorDetectIndent
	case "editor.wordWrap":
		return &s.EditorWordWrap
	case "editor.lineNumbers":
		return &s.EditorLineNumbers
	case "editor.indentGuides":
		return &s.EditorIndentGuides
	case "editor.scrollPastEnd":
		return &s.EditorScrollPastEnd
	case "files.trimTrailingWhitespace":
		return &s.FilesTrimTrailing
	case "files.insertFinalNewline":
		return &s.FilesFinalNewline
	case "search.useIgnoreFiles":
		return &s.SearchUseIgnore
	case "git.autofetch":
		return &s.GitAutoFetch
	case "lsp.enabled":
		return &s.LSPEnabled
	case "update.autoCheck":
		return &s.UpdateAutoCheck
	}
	return nil
}

func stringSetting(s *settings.Settings, key string) *string {
	switch key {
	case "git.dateFormat":
		return &s.GitDateFormat
	case "git.afterCommit":
		return &s.GitAfterCommit
	case "git.diffMode":
		return &s.GitDiffMode
	case "workbench.keymap":
		return &s.WorkbenchKeymap
	case "editor.fontFamily":
		return &s.EditorFontFamily
	case "editor.selectionMode":
		return &s.EditorSelectionMode
	case "editor.renderWhitespace":
		return &s.EditorRenderWhitespace
	case "editor.cursorShape":
		return &s.EditorCursorShape
	case "files.encoding":
		return &s.FilesEncoding
	case "files.eol":
		return &s.FilesEOL
	case "files.autoSave":
		return &s.FilesAutoSave
	case "git.path":
		return &s.GitPath
	case "terminal.shell":
		return &s.TerminalShell
	case "update.checkInterval":
		return &s.UpdateCheckInterval
	}
	return nil
}

func listSetting(s *settings.Settings, key string) *[]string {
	switch key {
	case "files.exclude":
		return &s.FilesExclude
	case "search.exclude":
		return &s.SearchExclude
	}
	return nil
}

// numberRange is the bounds and step of a number setting, as the
// settings check them.
func numberRange(key string) (lo, hi, step float64, ok bool) {
	switch key {
	case "editor.fontSize", "terminal.fontSize":
		return 8, 40, 1, true
	case "editor.tabSize":
		return 1, 16, 1, true
	case "files.autoSaveDelay":
		return 100, 60000, 100, true
	}
	return 0, 0, 0, false
}

func numberSetting(s *settings.Settings, key string) float64 {
	switch key {
	case "git.refreshIntervalSec":
		return float64(s.GitRefreshIntervalSec)
	case "editor.fontSize":
		return float64(s.EditorFontSize)
	case "terminal.fontSize":
		return float64(s.TerminalFontSize)
	case "editor.tabSize":
		return float64(s.EditorTabSize)
	case "editor.wordWrapColumn":
		return float64(s.EditorWordWrapColumn)
	case "files.autoSaveDelay":
		return float64(s.FilesAutoSaveDelay)
	}
	return 0
}

func setNumberSetting(s *settings.Settings, key string, v float64) {
	switch key {
	case "git.refreshIntervalSec":
		s.GitRefreshIntervalSec = int(v)
	case "editor.fontSize":
		s.EditorFontSize = float32(v)
	case "terminal.fontSize":
		s.TerminalFontSize = float32(v)
	case "editor.tabSize":
		s.EditorTabSize = int(v)
	case "editor.wordWrapColumn":
		s.EditorWordWrapColumn = int(v)
	case "files.autoSaveDelay":
		s.FilesAutoSaveDelay = int(v)
	}
}

// keybindingsSection lists the actions of the keymap: their keys, whether
// the user's keybindings.json gives them, and those sharing keys with
// another. It only shows them: keybindings.json changes them.
func (w *Workbench) keybindingsSection(c *ui.Context, p *theme.Palette, actions []string) {
	defaults := map[string][]string{}
	for _, b := range keymap.PresetDefaults(keymap.Preset(w.set.WorkbenchKeymap), w.goos) {
		if chord, err := keymap.Parse(b.Keys, w.goos); err == nil && len(chord) > 0 {
			defaults[b.Action] = append(defaults[b.Action], keymap.Format(chord, w.goos))
		}
	}
	conflicts := map[string][]string{}
	for _, group := range w.keys.Conflicts() {
		for _, b := range group {
			for _, o := range group {
				if o.Action != b.Action && !slices.Contains(conflicts[b.Action], o.Action) {
					conflicts[b.Action] = append(conflicts[b.Action], o.Action)
				}
			}
		}
	}
	ui.Row(c).Gap(theme.Space12).Padding(theme.Space4, 0, theme.Space12, 0).Children(func() {
		ui.Text(c, locales.SettingsKeysHint()).FontSize(theme.FontSmall).TextColor(p.Text2).Grow(1).MinWidth(0)
		setButtonDisabled(textButton(c.Key("open-keybindings"), p, locales.ActionOpenKeybindingsJSON(), buttonNormal),
			w.opts.UserData == "").OnClick(w.openKeybindings)
	})
	for _, a := range actions {
		var keys []string
		for _, chord := range w.keys.KeysFor(a) {
			keys = append(keys, keymap.Format(chord, w.goos))
		}
		source := locales.KeySourceDefault()
		if !slices.Equal(keys, defaults[a]) {
			source = locales.KeySourceUser()
		}
		ui.Row(c.Key("key-"+a)).Height(theme.OmniRowHeight).Gap(theme.Space12).BorderWidth(0, 0, theme.Hairline, 0).
			BorderColor(p.Line).Children(func() {
			ui.Text(c, actionName(a)).FontSize(theme.FontUI).TextColor(p.Text).Width(theme.KeyActionWidth).
				Shrink(1).MinWidth(0).SingleLine()
			ui.Row(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
				if len(keys) == 0 {
					ui.Text(c, locales.KeyNone()).FontSize(theme.FontSmall).TextColor(p.Text3)
				}
				for _, k := range keys {
					kbd(c, p, k)
				}
				if others := conflicts[a]; len(others) > 0 {
					names := make([]string, len(others))
					for i, o := range others {
						names[i] = actionName(o)
					}
					msg := locales.KeyConflict(strings.Join(names, locales.ListSeparator()))
					ui.Row(c).Gap(theme.Space3).Label(msg).Tooltip(msg).Children(func() {
						ui.Icon(c, icons.Warning).FontSize(theme.IconSmall).TextColor(p.Warning)
						ui.Text(c, locales.KeyConflictShort()).FontSize(theme.FontCaption).TextColor(p.Warning)
					})
				}
			})
			color := p.Text3
			if source == locales.KeySourceUser() {
				color = p.AccentText
			}
			ui.Text(c, source).FontSize(theme.FontCaption).TextColor(color).SingleLine()
		})
	}
}

func (w *Workbench) gitPathControl(c *ui.Context, p *theme.Palette) {
	if w.gitPathSeen != w.set.GitPath {
		w.gitPathSeen, w.gitPathDraft = w.set.GitPath, w.set.GitPath
	}
	ui.TextInput(c.Key("git-path"), &w.gitPathDraft).Width(theme.SettingControl).Label(locales.SettingGitPath())
	disabled := w.trust.ctx == nil
	IconButton{Icon: icons.Check, Label: locales.GitApplyPath(), Disabled: disabled}.Build(c.Key("apply-git-path")).OnClick(func() {
		path := strings.TrimSpace(w.gitPathDraft)
		id := w.trust.id
		ctx := w.trust.ctx
		w.gitProbeRequest++
		gen := w.gitProbeRequest
		dirs := []string{id.Workspace.Path, id.Worktree.Path, id.GitDir.Path, id.CommonDir.Path}
		log := w.ensureGitConsole()
		fallback := w.processEnv
		go func() {
			env, err := shellenv.Resolve(ctx, shellEnvTimeout)
			if err != nil || len(env) == 0 {
				env = fallback()
			}
			_, err = gitx.DetectWorkbenchGit(ctx, env, path, dirs, log)
			w.updateLive(func() {
				if gen != w.gitProbeRequest || ctx.Err() != nil || strings.TrimSpace(w.gitPathDraft) != path {
					return
				}
				w.gitProbeErr = err
				if err != nil {
					return
				}
				w.set.GitPath = path
				w.commitSettings()
			})
		}()
	})
}
func (w *Workbench) gitExecutableStatus(c *ui.Context, p *theme.Palette) {
	bin := w.gitEnv.bin
	if bin.Path != "" {
		source := locales.GitPathFromEnv()
		if bin.Source == "setting" {
			source = locales.SettingGitPath()
		}
		ui.Text(c, source+" · "+bin.RawVersion+" · "+bin.Path).FontSize(theme.FontCaption).TextColor(p.Text2)
	}
	if w.gitProbeErr != nil && !errors.Is(w.gitProbeErr, context.Canceled) {
		why := shortMessage(w.gitProbeErr)
		var e *gitx.ExecutableRejection
		if errors.As(w.gitProbeErr, &e) {
			why = gitExeRejection(e.Reason)
		}
		ui.Text(c, why).FontSize(theme.FontCaption).TextColor(p.Deleted)
	}
}
func gitExeRejection(id string) string {
	switch id {
	case "not-absolute", "not-local":
		return locales.GitPathLocal()
	case "inside-workspace":
		return locales.GitPathWorkspace()
	case "not-found":
		return locales.GitMissingTitle()
	default:
		return locales.GitPathExecutable()
	}
}
