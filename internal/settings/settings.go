// Package settings reads and writes the workbench settings file.
package settings

import (
	"errors"
	"io/fs"
	"os"
	"slices"
	"time"
)

// Theme selects the workbench color scheme.
type Theme string

const (
	// ThemeSystem follows the system color scheme.
	ThemeSystem Theme = "system"
	// ThemeLight selects the light color scheme.
	ThemeLight Theme = "light"
	// ThemeDark selects the dark color scheme.
	ThemeDark Theme = "dark"
)

// Settings is a mutable snapshot for use by one goroutine unless callers synchronize shared access.
type Settings struct {
	Locale                          string
	Theme                           Theme
	ColorTheme                      string
	ColorCustomizations             map[string]string
	WorkbenchTabsWrap               bool
	WorkbenchKeymap                 string
	EditorFontSize                  float32
	EditorFontFamily                string
	EditorTabSize                   int
	EditorInsertSpaces              bool
	EditorDetectIndent              bool
	EditorWordWrap                  bool
	EditorLineNumbers               bool
	EditorSelectionMode             string
	EditorWordWrapColumn            int // Zero follows the viewport width.
	EditorRenderWhitespace          string
	EditorCursorShape               string
	EditorIndentGuides              bool
	EditorScrollPastEnd             bool
	FilesEncoding                   string
	FilesEOL                        string
	FilesTrimTrailing               bool
	FilesFinalNewline               bool
	FilesAutoSave                   string
	FilesAutoSaveDelay              int
	FilesExclude                    []string
	SearchExclude                   []string
	SearchUseIgnore                 bool
	GitPath                         string
	GitAutoFetch                    bool
	GitAutoRefresh                  bool
	GitRefreshIntervalSec           int
	GitDiffMode                     string
	GitLogPageSize                  int
	GitAfterCommit                  string
	GitDateFormat                   string
	GitCompact                      bool
	GitAutoOpenConflicts            bool
	GitMergeAutoApplyNonConflicting bool
	GitBlameRenderer                bool
	GitChangelistGrouping           bool
	TerminalShell                   string
	TerminalFontSize                float32
	TerminalEnv                     map[string]string
	LSPServers                      map[string][]string
	LSPEnabled                      bool
	UpdateAutoCheck                 bool
	UpdateCheckInterval             string
}

// Defaults returns a fresh snapshot with the application's default settings.
func Defaults() Settings {
	return Settings{
		Theme:                  ThemeSystem,
		ColorTheme:             "huncrow",
		ColorCustomizations:    map[string]string{},
		WorkbenchKeymap:        "vscode",
		EditorFontSize:         13,
		EditorTabSize:          4,
		EditorInsertSpaces:     true,
		EditorDetectIndent:     true,
		EditorLineNumbers:      true,
		EditorSelectionMode:    "line",
		EditorWordWrapColumn:   0,
		EditorRenderWhitespace: "selection",
		EditorCursorShape:      "bar",
		EditorIndentGuides:     true,
		EditorScrollPastEnd:    true,
		FilesEncoding:          "utf-8",
		FilesEOL:               "auto",
		FilesAutoSave:          "off",
		FilesAutoSaveDelay:     1000,
		FilesExclude:           []string{".git", ".DS_Store", "Thumbs.db"},
		SearchExclude:          []string{"**/node_modules", "**/dist", "**/build"},
		SearchUseIgnore:        true,
		GitAutoRefresh:         true,
		GitRefreshIntervalSec:  3,
		GitDiffMode:            "unified",
		GitLogPageSize:         100,
		GitAfterCommit:         "stay",
		GitDateFormat:          "absolute",
		GitAutoOpenConflicts:   true,
		TerminalFontSize:       13,
		TerminalEnv:            map[string]string{},
		LSPServers:             map[string][]string{},
		LSPEnabled:             true,
		UpdateAutoCheck:        true,
		UpdateCheckInterval:    defaultUpdateCheckInterval,
	}
}

// UpdateInterval returns the configured update check interval, or six hours if unsupported.
func (s Settings) UpdateInterval() time.Duration {
	interval := s.UpdateCheckInterval
	if !slices.Contains(updateCheckIntervals, interval) {
		interval = defaultUpdateCheckInterval
	}
	duration, err := time.ParseDuration(interval)
	if err != nil {
		panic(err) // Only package-defined intervals reach the parser.
	}
	return duration
}

// Warning describes an ignored setting or a syntax error. Line is one-based,
// or zero if the source location is unavailable.
type Warning struct {
	Key  string
	Line int
	Msg  string
}

// Load reads settings from path, applying defaults for missing or invalid values.
func Load(path string) (Settings, []Warning, error) {
	defaults := Defaults()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return defaults, nil, nil
	}
	if err != nil {
		return defaults, nil, err
	}
	file, warning := parseDocument(data)
	if warning != nil {
		return defaults, []Warning{*warning}, nil
	}

	settings := defaults
	var warnings []Warning
	for _, property := range file.properties {
		field, ok := fieldsByKey[property.key]
		message := "unknown setting"
		if ok {
			if err := field.decode(&settings, property.value); err == nil {
				continue
			} else {
				field.reset(&settings, &defaults)
				message = err.Error()
			}
		}
		warnings = append(warnings, Warning{property.key, sourceLine(data, property.start), message})
	}
	return settings, warnings, nil
}

// KeyInfo describes a setting's dotted key, JSON default and supported enum values.
// Callers must synchronize shared access to Enum.
type KeyInfo struct {
	Key     string
	Default string
	Enum    []string
}

// Keys returns settings metadata in a stable order.
func Keys() []KeyInfo {
	defaults := Defaults()
	keys := make([]KeyInfo, 0, len(fields))
	for _, field := range fields {
		keys = append(keys, KeyInfo{field.key, string(defaultJSON(field, &defaults)), slices.Clone(field.enum)})
	}
	return keys
}

func defaultJSON(field settingField, defaults *Settings) []byte {
	data, err := field.encode(defaults)
	if err != nil {
		panic(err)
	}
	return data
}
