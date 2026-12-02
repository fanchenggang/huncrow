package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

const (
	colorThemeKey              = "workbench.colorTheme"
	colorCustomizationsKey     = "workbench.colorCustomizations"
	defaultUpdateCheckInterval = "6h"
)

var updateCheckIntervals = []string{"1h", defaultUpdateCheckInterval, "12h", "24h", "168h"}

type settingField struct {
	key    string
	enum   []string
	decode func(*Settings, []byte) error
	encode func(*Settings) ([]byte, error)
	reset  func(*Settings, *Settings)
}

var fields = [...]settingField{
	field("workbench.locale", func(s *Settings) *string { return &s.Locale }, validateLocale),
	enumField("workbench.theme", func(s *Settings) *Theme { return &s.Theme }, string(ThemeSystem), string(ThemeLight), string(ThemeDark)),
	field(colorThemeKey, func(s *Settings) *string { return &s.ColorTheme }, validateColorTheme),
	field(colorCustomizationsKey, func(s *Settings) *map[string]string { return &s.ColorCustomizations }, nil),
	field("workbench.tabsWrap", func(s *Settings) *bool { return &s.WorkbenchTabsWrap }, nil),
	enumField("workbench.keymap", func(s *Settings) *string { return &s.WorkbenchKeymap }, "vscode", "jetbrains"),
	field("editor.fontSize", func(s *Settings) *float32 { return &s.EditorFontSize }, validateFontSize),
	field("editor.fontFamily", func(s *Settings) *string { return &s.EditorFontFamily }, nil),
	field("editor.tabSize", func(s *Settings) *int { return &s.EditorTabSize }, intRange(1, 16)),
	field("editor.insertSpaces", func(s *Settings) *bool { return &s.EditorInsertSpaces }, nil),
	field("editor.detectIndentation", func(s *Settings) *bool { return &s.EditorDetectIndent }, nil),
	field("editor.wordWrap", func(s *Settings) *bool { return &s.EditorWordWrap }, nil),
	field("editor.lineNumbers", func(s *Settings) *bool { return &s.EditorLineNumbers }, nil),
	enumField("editor.selectionMode", func(s *Settings) *string { return &s.EditorSelectionMode }, "line", "column"),
	field("editor.wordWrapColumn", func(s *Settings) *int { return &s.EditorWordWrapColumn }, validateWordWrapColumn),
	enumField("editor.renderWhitespace", func(s *Settings) *string { return &s.EditorRenderWhitespace }, "selection", "none", "all", "trailing", "boundary"),
	enumField("editor.cursorShape", func(s *Settings) *string { return &s.EditorCursorShape }, "bar", "block", "underline"),
	field("editor.indentGuides", func(s *Settings) *bool { return &s.EditorIndentGuides }, nil),
	field("editor.scrollPastEnd", func(s *Settings) *bool { return &s.EditorScrollPastEnd }, nil),
	enumField("files.encoding", func(s *Settings) *string { return &s.FilesEncoding }, "utf-8", "utf-8-bom", "utf-16le", "utf-16be", "gbk", "gb18030", "big5", "shift_jis", "latin1"),
	enumField("files.eol", func(s *Settings) *string { return &s.FilesEOL }, "auto", "lf", "crlf"),
	field("files.trimTrailingWhitespace", func(s *Settings) *bool { return &s.FilesTrimTrailing }, nil),
	field("files.insertFinalNewline", func(s *Settings) *bool { return &s.FilesFinalNewline }, nil),
	enumField("files.autoSave", func(s *Settings) *string { return &s.FilesAutoSave }, "off", "afterDelay", "onFocusChange"),
	field("files.autoSaveDelay", func(s *Settings) *int { return &s.FilesAutoSaveDelay }, intRange(100, 60000)),
	field("files.exclude", func(s *Settings) *[]string { return &s.FilesExclude }, nil),
	field("search.exclude", func(s *Settings) *[]string { return &s.SearchExclude }, nil),
	field("search.useIgnoreFiles", func(s *Settings) *bool { return &s.SearchUseIgnore }, nil),
	field("git.path", func(s *Settings) *string { return &s.GitPath }, nil),
	field("git.autofetch", func(s *Settings) *bool { return &s.GitAutoFetch }, nil),
	field("git.autoRefresh", func(s *Settings) *bool { return &s.GitAutoRefresh }, nil),
	field("git.refreshIntervalSec", func(s *Settings) *int { return &s.GitRefreshIntervalSec }, intRange(1, 10)),
	enumField("git.diffMode", func(s *Settings) *string { return &s.GitDiffMode }, "unified", "split"),
	field("git.logPageSize", func(s *Settings) *int { return &s.GitLogPageSize }, validateLogPageSize),
	enumField("git.afterCommit", func(s *Settings) *string { return &s.GitAfterCommit }, "stay", "log"),
	enumField("git.dateFormat", func(s *Settings) *string { return &s.GitDateFormat }, "absolute", "relative"),
	field("git.compact", func(s *Settings) *bool { return &s.GitCompact }, nil),
	field("git.autoOpenConflicts", func(s *Settings) *bool { return &s.GitAutoOpenConflicts }, nil),
	field("git.mergeAutoApplyNonConflicting", func(s *Settings) *bool { return &s.GitMergeAutoApplyNonConflicting }, nil),
	field("git.blameRenderer", func(s *Settings) *bool { return &s.GitBlameRenderer }, nil),
	field("git.changelistGrouping", func(s *Settings) *bool { return &s.GitChangelistGrouping }, nil),
	field("terminal.shell", func(s *Settings) *string { return &s.TerminalShell }, nil),
	field("terminal.fontSize", func(s *Settings) *float32 { return &s.TerminalFontSize }, validateFontSize),
	field("terminal.env", func(s *Settings) *map[string]string { return &s.TerminalEnv }, validateTerminalEnv),
	field("lsp.servers", func(s *Settings) *map[string][]string { return &s.LSPServers }, nil),
	field("lsp.enabled", func(s *Settings) *bool { return &s.LSPEnabled }, nil),
	field("update.autoCheck", func(s *Settings) *bool { return &s.UpdateAutoCheck }, nil),
	enumField("update.checkInterval", func(s *Settings) *string { return &s.UpdateCheckInterval }, updateCheckIntervals...),
}

var fieldsByKey = func() map[string]settingField {
	byKey := make(map[string]settingField, len(fields))
	for _, field := range fields {
		byKey[field.key] = field
	}
	return byKey
}()

func field[T any](key string, access func(*Settings) *T, validate func(T, []byte) error) settingField {
	return settingField{
		key: key,
		decode: func(settings *Settings, raw []byte) error {
			if containsNull(raw) {
				return errors.New("null is not supported")
			}
			var value T
			if err := json.Unmarshal(raw, &value); err != nil {
				return err
			}
			if validate != nil {
				if err := validate(value, raw); err != nil {
					return err
				}
			}
			*access(settings) = value
			return nil
		},
		encode: func(settings *Settings) ([]byte, error) {
			return json.Marshal(normalizeCollections(*access(settings)))
		},
		reset: func(settings, defaults *Settings) {
			*access(settings) = *access(defaults)
		},
	}
}

func enumField[T ~string](key string, access func(*Settings) *T, values ...string) settingField {
	entry := field(key, access, func(value T, _ []byte) error {
		if !slices.Contains(values, string(value)) {
			return fmt.Errorf("expected one of %v", values)
		}
		return nil
	})
	entry.enum = values
	return entry
}

func validateLogPageSize(size int, _ []byte) error {
	if size != 50 && size != 100 && size != 200 {
		return errors.New("expected a page size of 50, 100 or 200")
	}
	return nil
}

func containsNull(raw []byte) bool {
	for at := 0; at < len(raw); at++ {
		switch raw[at] {
		case '"':
			at = quotedEnd(raw, at) - 1
		case 'n': // The only valid JSON token outside a string that starts with n.
			return true
		}
	}
	return false
}

func normalizeCollections(value any) any {
	switch value := value.(type) {
	case []string:
		if value == nil {
			return []string{}
		}
	case map[string]string:
		if value == nil {
			return map[string]string{}
		}
	case map[string][]string:
		if value == nil {
			return map[string][]string{}
		}
		var normalized map[string][]string
		for language, command := range value {
			if command == nil {
				if normalized == nil {
					normalized = maps.Clone(value)
				}
				normalized[language] = []string{}
			}
		}
		if normalized != nil {
			return normalized
		}
	}
	return value
}

func validateColorTheme(value string, _ []byte) error {
	if strings.TrimSpace(value) == "" {
		return errors.New("expected a non-blank color theme")
	}
	return nil
}

func validateTerminalEnv(value map[string]string, _ []byte) error {
	for key, entry := range value {
		if key == "" || strings.ContainsAny(key, "=\x00") {
			return errors.New("expected non-empty environment variable names without '=' or NUL")
		}
		if strings.ContainsRune(entry, '\x00') {
			return errors.New("expected environment variable values without NUL")
		}
	}
	return nil
}

func intRange(minimum, maximum int) func(int, []byte) error {
	return func(value int, _ []byte) error {
		if value < minimum || value > maximum {
			return fmt.Errorf("expected a value between %d and %d", minimum, maximum)
		}
		return nil
	}
}

func validateWordWrapColumn(value int, _ []byte) error {
	if value != 0 && (value < 40 || value > 240) {
		return errors.New("expected 0 or a value between 40 and 240")
	}
	return nil
}

func validateFontSize(_ float32, raw []byte) error {
	value, err := strconv.ParseFloat(string(raw), 64)
	if err != nil {
		return err
	}
	if value < 8 || value > 40 {
		return errors.New("expected a value between 8 and 40")
	}
	return nil
}
