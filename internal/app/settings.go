package app

import (
	"maps"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"github.com/Licoy/huncrow/internal/settings"
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/locales"
)

const settingsFile = "settings.json"

// SettingsPath returns the path of the settings file in the user data directory.
func SettingsPath(userData string) string { return filepath.Join(userData, settingsFile) }

func (w *Workbench) settingsPath() string { return SettingsPath(w.opts.UserData) }

// modeOf returns the appearance a theme setting asks for.
func modeOf(t settings.Theme) theme.Mode {
	switch t {
	case settings.ThemeLight:
		return theme.ModeLight
	case settings.ThemeDark:
		return theme.ModeDark
	}
	return theme.ModeSystem
}

// themeSetting returns the theme setting of an appearance.
func themeSetting(m theme.Mode) settings.Theme {
	switch m {
	case theme.ModeLight:
		return settings.ThemeLight
	case theme.ModeDark:
		return settings.ThemeDark
	}
	return settings.ThemeSystem
}

// setLocale shows the app in the language of tag, which the user wrote in
// settings.json: a tag MyGo knows no language of changes nothing.
func setLocale(tag string) {
	if mygo.App.IsReady() && mygo.App.ChosenLocale() == i18n.Normalize(tag) {
		return
	}
	defer func() { _ = recover() }()
	mygo.App.SetLocale(tag)
}

// cloneSettings is a copy of s sharing none of its lists and maps.
func cloneSettings(s settings.Settings) settings.Settings {
	s.ColorCustomizations = maps.Clone(s.ColorCustomizations)
	s.FilesExclude = slices.Clone(s.FilesExclude)
	s.SearchExclude = slices.Clone(s.SearchExclude)
	s.TerminalEnv = maps.Clone(s.TerminalEnv)
	s.LSPServers = maps.Clone(s.LSPServers)
	for k, v := range s.LSPServers {
		s.LSPServers[k] = slices.Clone(v)
	}
	return s
}

// commitSettings applies the changes made to w.set since the settings
// were applied last, as the settings page or a command changes them, and
// writes them to settings.json.
func (w *Workbench) commitSettings() {
	if reflect.DeepEqual(w.set, w.applied) {
		return
	}
	old := w.applied
	w.applied = cloneSettings(w.set)
	w.settingsChanged(old, w.set)
	w.saveSettings()
}

// saveSettings writes the settings to settings.json in the background, one
// write at a time: a change made during a write is written after it.
func (w *Workbench) saveSettings() {
	if w.opts.UserData == "" {
		return
	}
	if w.settingsSaving {
		w.settingsResave = true
		return
	}
	w.settingsSaving = true
	s := cloneSettings(w.set)
	path := w.settingsPath()
	go func() {
		err := settings.Save(path, s)
		w.update(func() {
			w.settingsSaving = false
			if err != nil && !w.shutDown {
				w.toast(locales.SettingsSaveFailed())
			} else if !w.shutDown {
				// The first save may have made the directory to watch.
				w.watchSettings()
			}
			if w.settingsResave {
				w.settingsResave = false
				w.saveSettings()
			}
		})
	}()
}

// watchSettings follows settings.json, loading it again as it changes on
// disk, as the user edits it elsewhere. It does nothing while the
// directory is watched already, or is not there yet.
func (w *Workbench) watchSettings() {
	if w.opts.UserData == "" || w.watchingSettings || w.shutDown {
		return
	}
	w.watchingSettings = true
	dir, ctx := w.opts.UserData, w.ctx
	go func() {
		fw, err := mygo.WatchFiles(ctx, dir, mygo.FileWatchOptions{
			Ignore: func(path string, isDir bool) bool { return path != "." && path != settingsFile },
		})
		if err != nil {
			w.updateLive(func() { w.watchingSettings = false })
			return
		}
		defer fw.Close()
		for {
			events, err := fw.Next(ctx)
			if err != nil {
				w.updateLive(func() { w.watchingSettings = false })
				return
			}
			for _, ev := range events {
				if ev.Path == settingsFile {
					w.updateLive(w.reloadSettings)
					break
				}
			}
		}
	}()
}

// reloadSettings loads settings.json again in the background and applies
// it, unless a later load overtook it.
func (w *Workbench) reloadSettings() {
	if !w.vscode.running {
		w.reloadSettingsAfter(nil)
	}
}

func (w *Workbench) reloadSettingsAfter(after func()) {
	w.settingsGen++
	gen := w.settingsGen
	path := w.settingsPath()
	go func() {
		s, warnings, err := settings.Load(path)
		w.update(func() {
			// A write of the settings changes the file again as it ends,
			// which loads it again.
			if gen != w.settingsGen || w.settingsSaving || w.shutDown {
				return
			}
			if after != nil {
				defer after()
			}
			if err != nil {
				w.toast(locales.SettingsInvalid())
				return
			}
			if len(warnings) > 0 {
				w.toast(locales.SettingsInvalid())
			}
			w.applySettings(s)
		})
	}()
}

// applySettings makes s, which settings.json gives, the settings.
func (w *Workbench) applySettings(s settings.Settings) {
	old := w.applied
	w.set, w.applied = s, cloneSettings(s)
	w.settingsChanged(old, s)
}

// settingsChanged follows the settings changing from old to s: the
// appearance, the language, the editors' options, which the editors read
// as they build, Git, automatic updates, and the files the tree, the index and search hide,
// which open the folder again.
func (w *Workbench) settingsChanged(old, s settings.Settings) {
	themeDirty := false
	if m := modeOf(s.Theme); m != w.mode {
		w.mode = m
		themeDirty = true
	}
	if s.ColorTheme != old.ColorTheme || !maps.Equal(s.ColorCustomizations, old.ColorCustomizations) {
		themeDirty = true
	}
	if themeDirty {
		w.invalidateThemeCache()
		w.syncThemeSource()
		// The frame building now reads the system's appearance before the
		// app's switches to the new source: build again once it has.
		if w.win != nil {
			w.win.Invalidate()
		}
	}
	if s.Locale != old.Locale {
		setLocale(s.Locale)
	}
	if s.WorkbenchKeymap != old.WorkbenchKeymap {
		w.rebuildKeymap()
	}
	if s.EditorWordWrap != old.EditorWordWrap {
		w.wrap = s.EditorWordWrap
	}
	if s.EditorFontFamily != old.EditorFontFamily || s.EditorFontSize != old.EditorFontSize {
		f := w.codeFont()
		for _, t := range w.tabs {
			if t.st != nil {
				t.st.Font = f
			}
		}
		if w.win != nil {
			w.win.Invalidate()
		}
	}
	if s.TerminalFontSize != old.TerminalFontSize {
		w.setTerminalFont()
	}
	if s.GitAutoRefresh != old.GitAutoRefresh || s.GitRefreshIntervalSec != old.GitRefreshIntervalSec {
		w.startGitPolling()
	}
	if s.GitLogPageSize != old.GitLogPageSize && w.git.repo != nil {
		w.reloadHistorySelection()
	}
	if s.GitPath != old.GitPath {
		w.detectGit()
	}
	if s.UpdateAutoCheck != old.UpdateAutoCheck && w.opts.Updates != nil {
		w.opts.Updates.SetAutomaticChecks(s.UpdateAutoCheck)
	}
	if w.ws == nil {
		return
	}
	if !slices.Equal(s.FilesExclude, old.FilesExclude) {
		w.openFolder(w.ws.Root())
		return
	}
	if !slices.Equal(s.SearchExclude, old.SearchExclude) || s.SearchUseIgnore != old.SearchUseIgnore {
		w.startIndex()
		if w.search.query != "" {
			w.runSearch()
		}
	}
	if s.LSPEnabled != old.LSPEnabled || !reflect.DeepEqual(s.LSPServers, old.LSPServers) {
		if s.LSPEnabled {
			w.startLSP()
		} else {
			w.stopLSP()
		}
	}
}

// setLocaleSetting shows the app in the language of tag, "" for the
// system's, and keeps it in settings.json.
func (w *Workbench) setLocaleSetting(tag string) {
	w.set.Locale = tag
	w.commitSettings()
}

// setEditorFontFamily updates editor.fontFamily and persists it immediately.
func (w *Workbench) setEditorFontFamily(family string) {
	w.set.EditorFontFamily = family
	w.commitSettings()
}

// loadFonts loads installed system font families off the UI thread and caches
// them on the workbench.
func (w *Workbench) loadFonts() {
	if w.fontsLoaded || w.fontsLoading {
		return
	}
	w.fontsLoading = true
	go func() {
		fams := ui.FontFamilies()
		w.updateLive(func() {
			w.fonts = fams
			w.fontsLoaded = true
			w.fontsLoading = false
		})
	}()
}
