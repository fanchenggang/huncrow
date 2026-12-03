package keymap

// Binding maps a shortcut to an action, optionally limited by a context expression.
type Binding struct {
	Action string
	Keys   string
	When   string
}

// Preset identifies a built-in shortcut layout.
type Preset string

const (
	PresetVSCode    Preset = "vscode"
	PresetJetBrains Preset = "jetbrains"
)

const (
	macKeys = iota
	otherKeys
	linuxKeys
)

// platformKeys stores macOS, Windows and other platforms, and optional Linux
// overrides, in that order.
type platformKeys [3][]string

const editorFocus = "editorFocus"

var actionDefaults = [...]struct {
	name              string
	vscode, jetbrains platformKeys
	when              string
	passToApp         bool
}{
	{"omnibar.files", platformKeys{{"mod+p"}, {"ctrl+p"}}, platformKeys{{"mod+shift+o"}, {"ctrl+shift+n"}}, "", true},
	{"omnibar.commands", platformKeys{{"mod+shift+p"}, {"ctrl+shift+p"}}, platformKeys{{"mod+shift+a"}, {"ctrl+shift+a"}}, "", true},
	{"omnibar.symbols", platformKeys{{"mod+shift+o"}, {"ctrl+shift+o"}}, platformKeys{{"mod+f12"}, {"ctrl+f12"}}, "", false},
	{"omnibar.line", platformKeys{{"ctrl+g"}, {"ctrl+g"}}, platformKeys{{"mod+l"}, {"ctrl+g"}}, "", false},
	{"file.save", platformKeys{{"mod+s"}, {"ctrl+s"}}, platformKeys{{"mod+s"}, {"ctrl+s"}}, "", false},
	{"file.saveAs", platformKeys{{"shift+mod+s"}, {"ctrl+shift+s"}}, platformKeys{}, "", false},
	{"file.saveAll", platformKeys{{"alt+mod+s"}, {"ctrl+k s"}}, platformKeys{{"mod+shift+s"}, {"ctrl+shift+s"}}, "", false},
	{"tab.close", platformKeys{{"mod+w"}, {"ctrl+w"}}, platformKeys{{"mod+w"}, {"ctrl+f4"}}, "", false},
	{"file.new", platformKeys{{"mod+n"}, {"ctrl+n"}}, platformKeys{{"mod+n"}, {"alt+insert"}}, "", false},
	{"window.new", platformKeys{{"mod+shift+n"}, {"ctrl+shift+n"}}, platformKeys{}, "", false},
	{"folder.open", platformKeys{{"mod+o"}, {"ctrl+k ctrl+o"}}, platformKeys{}, "", false},
	{"view.files", platformKeys{{"mod+shift+e"}, {"ctrl+shift+e"}}, platformKeys{{"mod+1"}, {"alt+1"}}, "", true},
	{"view.search", platformKeys{{"mod+shift+f"}, {"ctrl+shift+f"}}, platformKeys{{"mod+shift+f"}, {"ctrl+shift+f"}}, "", true},
	{"git.openLog", platformKeys{{"ctrl+shift+g"}, {"ctrl+shift+g"}}, platformKeys{{"ctrl+shift+g"}, {"ctrl+shift+g"}}, "", true},
	{"git.workbench", platformKeys{}, platformKeys{}, "", true},
	{"view.git", platformKeys{}, platformKeys{{"mod+0"}, {"alt+0"}}, "", true},
	{"panel.left", platformKeys{{"mod+b"}, {"ctrl+b"}}, platformKeys{}, "", true},
	{"panel.bottom", platformKeys{{"mod+j"}, {"ctrl+j"}}, platformKeys{}, "", true},
	{"terminal.toggle", platformKeys{{"ctrl+`"}, {"ctrl+`"}}, platformKeys{{"alt+f12"}, {"alt+f12"}}, "", true},
	{"terminal.new", platformKeys{{"ctrl+shift+`"}, {"ctrl+shift+`"}}, platformKeys{{"ctrl+shift+t"}, {"ctrl+shift+t"}}, "", true},
	{"editor.find", platformKeys{{"mod+f"}, {"ctrl+f"}}, platformKeys{{"mod+f"}, {"ctrl+f"}}, "!gitLogFocus", false},
	{"editor.replace", platformKeys{{"alt+mod+f"}, {"ctrl+h"}}, platformKeys{{"mod+r"}, {"ctrl+r"}}, "!gitLogFocus", false},
	{"editor.split", platformKeys{{`mod+\`}, {`ctrl+\`}}, platformKeys{}, "", false},
	{"editor.moveToOtherGroup", platformKeys{}, platformKeys{}, "", false},
	{"editor.focusOtherGroup", platformKeys{}, platformKeys{{"alt+tab"}}, "", false},
	{"nav.back", platformKeys{{"ctrl+-"}, {"alt+left"}}, platformKeys{{"mod+["}, {"ctrl+alt+left"}}, "", false},
	{"nav.forward", platformKeys{{"ctrl+shift+-"}, {"alt+right"}}, platformKeys{{"mod+]"}, {"ctrl+alt+right"}}, "", false},
	{"editor.suggest", platformKeys{{"ctrl+space"}, {"ctrl+space"}}, platformKeys{{"ctrl+space"}, {"ctrl+space"}}, "", false},
	{"editor.definition", platformKeys{{"f12"}, {"f12"}}, platformKeys{{"mod+b"}, {"ctrl+b"}}, "", false},
	{"git.commit", platformKeys{{"mod+enter"}, {"ctrl+enter"}}, platformKeys{{"ctrl+enter"}, {"ctrl+enter"}}, "gitCommitFocus", false},
	{"settings.open", platformKeys{{"mod+,"}, {"ctrl+,"}}, platformKeys{{"mod+,"}, {"ctrl+alt+s"}}, "", true},
	{"tree.rename", platformKeys{{"enter"}, {"f2"}}, platformKeys{{"shift+f6"}, {"shift+f6"}}, "treeFocus", false},
	{"tree.open", platformKeys{{"mod+down"}, {"enter"}}, platformKeys{{"mod+down"}, {"f4"}}, "treeFocus", false},
	{"tree.delete", platformKeys{{"mod+backspace"}, {"delete"}}, platformKeys{{"backspace"}, {"delete"}}, "treeFocus", false},
	{"tree.newFile", platformKeys{}, platformKeys{}, "treeFocus", false},
	{"tree.newFolder", platformKeys{}, platformKeys{}, "treeFocus", false},
	{"tree.collapseAll", platformKeys{}, platformKeys{nil, {"ctrl+-"}}, "treeFocus", false},
	{"shell.installCommand", platformKeys{}, platformKeys{}, "", false},
	{"shell.uninstallCommand", platformKeys{}, platformKeys{}, "", false},
	{"git.openLogFromWorkspace", platformKeys{{"mod+shift+g"}}, platformKeys{{"mod+shift+g"}}, "gitNavigationFocus", false},
	{"git.diffBack", platformKeys{{"escape"}, {"escape"}}, platformKeys{{"escape"}, {"escape"}}, "readOnlyDiffFocus", false},
	{"git.logFind", platformKeys{{"mod+f"}, {"mod+f"}}, platformKeys{{"mod+f"}, {"mod+f"}}, "gitLogFocus", false},
	{"git.logRefresh", platformKeys{{"mod+r"}, {"mod+r"}}, platformKeys{{"mod+r"}, {"mod+r"}}, "gitLogFocus", false},
	{"git.logCopy", platformKeys{{"mod+c"}, {"mod+c"}}, platformKeys{{"mod+c"}, {"mod+c"}}, "gitLogFocus", false},
	{"git.logChild", platformKeys{{"left"}, {"left"}}, platformKeys{{"left"}, {"left"}}, "gitLogFocus", false},
	{"git.logParent", platformKeys{{"right"}, {"right"}}, platformKeys{{"right"}, {"right"}}, "gitLogFocus", false},
	{"git.logClearSearch", platformKeys{{"escape"}, {"escape"}}, platformKeys{{"escape"}, {"escape"}}, "gitLogFocus", false},
	{"git.logReword", platformKeys{{"f2"}, {"f2"}}, platformKeys{{"f2"}, {"f2"}}, "gitLogFocus", false},
	{"git.mergeBack", platformKeys{{"escape"}, {"escape"}}, platformKeys{{"escape"}, {"escape"}}, "gitMergeFocus", false},
	{"git.mergeNext", platformKeys{{"f7"}, {"f7"}}, platformKeys{{"f7"}, {"f7"}}, "gitMergeFocus", false},
	{"git.mergePrevious", platformKeys{{"shift+f7"}, {"shift+f7"}}, platformKeys{{"shift+f7"}, {"shift+f7"}}, "gitMergeFocus", false},
	{"git.rebaseEarlier", platformKeys{{"alt+up"}, {"alt+up"}}, platformKeys{{"alt+up"}, {"alt+up"}}, "gitRebaseFocus", false},
	{"git.rebaseLater", platformKeys{{"alt+down"}, {"alt+down"}}, platformKeys{{"alt+down"}, {"alt+down"}}, "gitRebaseFocus", false},
	{"git.rebase.pick", platformKeys{{"p"}, {"p"}}, platformKeys{{"p"}, {"p"}}, "gitRebaseFocus", false},
	{"git.rebase.reword", platformKeys{{"r"}, {"r"}}, platformKeys{{"r"}, {"r"}}, "gitRebaseFocus", false},
	{"git.rebase.edit", platformKeys{{"e"}, {"e"}}, platformKeys{{"e"}, {"e"}}, "gitRebaseFocus", false},
	{"git.rebase.squash", platformKeys{{"s"}, {"s"}}, platformKeys{{"s"}, {"s"}}, "gitRebaseFocus", false},
	{"git.rebase.fixup", platformKeys{{"f"}, {"f"}}, platformKeys{{"f"}, {"f"}}, "gitRebaseFocus", false},
	{"git.rebase.drop", platformKeys{{"d"}, {"d"}}, platformKeys{{"d"}, {"d"}}, "gitRebaseFocus", false},
	{"git.diffNext", platformKeys{{"n"}, {"n"}}, platformKeys{{"n"}, {"n"}}, "readOnlyDiffFocus", false},
	{"git.diffPrevious", platformKeys{{"p"}, {"p"}}, platformKeys{{"p"}, {"p"}}, "readOnlyDiffFocus", false},
	{"onboarding.show", platformKeys{}, platformKeys{}, "", false},
	{"import.vscode", platformKeys{}, platformKeys{}, "", false},

	{"editor.toggleComment", platformKeys{{"mod+/"}, {"ctrl+/"}}, platformKeys{{"mod+/"}, {"ctrl+/"}}, editorFocus, false},
	{"editor.toggleBlockComment", platformKeys{{"alt+shift+a"}, {"alt+shift+a"}, {"ctrl+shift+a"}}, platformKeys{{"alt+mod+/"}, {"ctrl+shift+/"}}, editorFocus, false},
	// JetBrains uses Ctrl+Y for Delete Line on Windows. Keep it available for redo.
	{"editor.deleteLine", platformKeys{{"mod+shift+k"}, {"ctrl+shift+k"}}, platformKeys{{"mod+backspace"}, {"ctrl+shift+k"}}, editorFocus, false},
	{"editor.duplicateLinesDown", platformKeys{{"alt+shift+down"}, {"alt+shift+down"}, {"ctrl+alt+shift+down"}}, platformKeys{{"mod+d"}, {"ctrl+d"}}, editorFocus, false},
	{"editor.duplicateSelection", platformKeys{}, platformKeys{}, editorFocus, false},
	{"editor.moveLinesUp", platformKeys{{"alt+up"}, {"alt+up"}}, platformKeys{{"alt+shift+up"}, {"alt+shift+up"}}, editorFocus, false},
	{"editor.moveLinesDown", platformKeys{{"alt+down"}, {"alt+down"}}, platformKeys{{"alt+shift+down"}, {"alt+shift+down"}}, editorFocus, false},
	{"editor.selectNext", platformKeys{{"mod+d"}, {"ctrl+d"}}, platformKeys{{"ctrl+g"}, {"alt+j"}}, editorFocus, false},
	{"editor.selectAllMatches", platformKeys{{"mod+shift+l", "mod+f2"}, {"ctrl+shift+l", "ctrl+f2"}}, platformKeys{{"ctrl+mod+g"}, {"ctrl+alt+shift+j"}}, editorFocus, false},
	{"editor.addCursorAbove", platformKeys{{"alt+mod+up"}, {"ctrl+alt+up"}, {"alt+shift+up", "ctrl+shift+up"}}, platformKeys{}, editorFocus, false},
	{"editor.addCursorBelow", platformKeys{{"alt+mod+down"}, {"ctrl+alt+down"}, {"alt+shift+down", "ctrl+shift+down"}}, platformKeys{}, editorFocus, false},
	{"editor.selectLarger", platformKeys{{"ctrl+shift+mod+right", "ctrl+shift+right"}, {"alt+shift+right"}}, platformKeys{{"alt+up"}, {"ctrl+w"}}, editorFocus, false},
	{"editor.selectSmaller", platformKeys{{"ctrl+shift+mod+left", "ctrl+shift+left"}, {"alt+shift+left"}}, platformKeys{{"alt+down"}, {"ctrl+shift+w"}}, editorFocus, false},
	{"editor.selectLine", platformKeys{{"mod+l"}, {"ctrl+l"}}, platformKeys{}, editorFocus, false},
	{"editor.joinLines", platformKeys{{"ctrl+j"}}, platformKeys{{"ctrl+shift+j"}, {"ctrl+shift+j"}}, editorFocus, false},
	// The JetBrains preset leaves Tab and Shift+Tab to the editor for indentation,
	// completions, and snippet navigation.
	{"editor.indent", platformKeys{{"mod+]"}, {"ctrl+]"}}, platformKeys{}, editorFocus, false},
	{"editor.outdent", platformKeys{{"mod+["}, {"ctrl+["}}, platformKeys{}, editorFocus, false},
	{"editor.newlineBelow", platformKeys{{"mod+enter"}, {"ctrl+enter"}}, platformKeys{{"shift+enter"}, {"shift+enter"}}, editorFocus, false},
	{"editor.newlineAbove", platformKeys{{"mod+shift+enter"}, {"ctrl+shift+enter"}}, platformKeys{{"alt+mod+enter"}, {"ctrl+alt+enter"}}, editorFocus, false},
	{"editor.fold", platformKeys{{"alt+mod+["}, {"ctrl+shift+["}}, platformKeys{{"mod+-"}, {"ctrl+-"}}, editorFocus, false},
	{"editor.unfold", platformKeys{{"alt+mod+]"}, {"ctrl+shift+]"}}, platformKeys{{"mod+="}, {"ctrl+="}}, editorFocus, false},
	{"editor.foldAll", platformKeys{{"mod+k mod+0"}, {"ctrl+k ctrl+0"}}, platformKeys{{"mod+shift+-"}, {"ctrl+shift+-"}}, editorFocus, false},
	{"editor.unfoldAll", platformKeys{{"mod+k mod+j"}, {"ctrl+k ctrl+j"}}, platformKeys{{"mod+shift+="}, {"ctrl+shift+="}}, editorFocus, false},
	{"editor.findNext", platformKeys{{"mod+g", "f3"}, {"f3"}}, platformKeys{{"mod+g"}, {"f3"}}, editorFocus, false},
	{"editor.findPrevious", platformKeys{{"mod+shift+g", "shift+f3"}, {"shift+f3"}}, platformKeys{{"mod+shift+g"}, {"shift+f3"}}, editorFocus, false},
	{"editor.showHover", platformKeys{{"mod+k mod+i"}, {"ctrl+k ctrl+i"}}, platformKeys{{"f1"}, {"ctrl+q"}}, editorFocus, false},
	{"editor.moveToBracket", platformKeys{{`mod+shift+\`}, {`ctrl+shift+\`}}, platformKeys{{"ctrl+m"}, {"ctrl+shift+m"}}, editorFocus, false},
	{"editor.toggleSoftWrap", platformKeys{{"alt+z"}, {"alt+z"}}, platformKeys{}, editorFocus, false},
}

// Presets returns the built-in shortcut layouts in display order.
func Presets() []Preset {
	return []Preset{PresetVSCode, PresetJetBrains}
}

// Defaults returns the VS Code bindings for goos.
func Defaults(goos string) []Binding {
	return PresetDefaults(PresetVSCode, goos)
}

// PresetDefaults returns bindings in action table order, including one blank
// binding for each action without a shortcut. Unknown presets use VS Code.
func PresetDefaults(preset Preset, goos string) []Binding {
	platform := otherKeys
	if goos == "darwin" {
		platform = macKeys
	}
	bindings := make([]Binding, 0, len(actionDefaults))
	for _, action := range actionDefaults {
		keys := action.vscode[platform]
		if preset == PresetJetBrains {
			keys = action.jetbrains[platform]
		} else if goos == "linux" && action.vscode[linuxKeys] != nil {
			keys = action.vscode[linuxKeys]
		}
		if len(keys) == 0 {
			bindings = append(bindings, Binding{Action: action.name, When: action.when})
		}
		for _, key := range keys {
			bindings = append(bindings, Binding{Action: action.name, Keys: key, When: action.when})
		}
	}
	return bindings
}

// Actions returns the registered actions in default table order.
func Actions() []string {
	actions := make([]string, 0, len(actionDefaults))
	for _, action := range actionDefaults {
		actions = append(actions, action.name)
	}
	return actions
}

func actionProperties(name string) (known, passToApp bool) {
	for _, action := range actionDefaults {
		if action.name == name {
			return true, action.passToApp
		}
	}
	return false, false
}
