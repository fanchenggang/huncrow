package keymap

import (
	"slices"
	"testing"
)

func TestPresetDefaults(t *testing.T) {
	presets := Presets()
	if want := []Preset{Preset("vscode"), Preset("jetbrains")}; !slices.Equal(presets, want) {
		t.Fatalf("Presets() = %v, want %v", presets, want)
	}
	newActions := []string{
		"onboarding.show", "import.vscode",
		"editor.toggleComment", "editor.toggleBlockComment", "editor.deleteLine",
		"editor.duplicateLinesDown", "editor.duplicateSelection", "editor.moveLinesUp",
		"editor.moveLinesDown", "editor.selectNext", "editor.selectAllMatches", "editor.addCursorAbove",
		"editor.addCursorBelow", "editor.selectLarger", "editor.selectSmaller", "editor.selectLine",
		"editor.joinLines", "editor.indent", "editor.outdent", "editor.newlineBelow",
		"editor.newlineAbove", "editor.fold", "editor.unfold", "editor.foldAll",
		"editor.unfoldAll", "editor.findNext", "editor.findPrevious", "editor.showHover",
		"editor.moveToBracket", "editor.toggleSoftWrap",
	}
	actions := Actions()
	seen := make(map[string]bool)
	for _, action := range actions {
		if seen[action] {
			t.Errorf("Actions repeats %q", action)
		}
		seen[action] = true
	}
	if len(actions) < len(newActions) || !slices.Equal(actions[len(actions)-len(newActions):], newActions) {
		t.Fatalf("Actions = %v, want suffix %v", actions, newActions)
	}
	newScopes := map[string]string{"onboarding.show": "", "import.vscode": ""}
	for _, action := range newActions[2:] {
		newScopes[action] = "editorFocus"
	}
	for _, goos := range []string{"darwin", "windows", "linux"} {
		vscode := PresetDefaults(PresetVSCode, goos)
		if got := Defaults(goos); !slices.Equal(got, vscode) {
			t.Errorf("Defaults(%q) = %v, want VS Code defaults", goos, got)
		}
		if got := PresetDefaults("unknown", goos); !slices.Equal(got, vscode) {
			t.Errorf("PresetDefaults(unknown, %q) = %v, want VS Code defaults", goos, got)
		}
		for _, preset := range presets {
			t.Run(string(preset)+"/"+goos, func(t *testing.T) {
				bindings := PresetDefaults(preset, goos)
				var boundActions []string
				for i, binding := range bindings {
					if i == 0 || binding.Action != bindings[i-1].Action {
						boundActions = append(boundActions, binding.Action)
					}
					if scope, ok := newScopes[binding.Action]; ok {
						if binding.When != scope || (scope == "" && binding.Keys != "") {
							t.Errorf("binding %+v has incorrect keys or scope, want when %q", binding, scope)
						}
					}
				}
				if !slices.Equal(boundActions, actions) {
					t.Errorf("binding action order = %v, want %v", boundActions, actions)
				}
				checkPresetBindings(t, goos, bindings)
			})
		}
	}
}

func checkPresetBindings(t *testing.T, goos string, defaults []Binding) {
	t.Helper()
	km := New(goos, defaults, nil)
	if warnings, conflicts := km.Warnings(), km.Conflicts(); len(warnings) != 0 || len(conflicts) != 0 {
		t.Fatalf("preset warnings=%v, conflicts=%v", warnings, conflicts)
	}
	passToApp := []string{
		"omnibar.files", "omnibar.commands", "view.files", "view.search", "view.git", "git.openLog",
		"panel.left", "panel.bottom", "terminal.toggle", "terminal.new", "settings.open",
	}
	for _, binding := range defaults {
		wantPass := slices.Contains(passToApp, binding.Action)
		if known, got := actionProperties(binding.Action); !known || got != wantPass {
			t.Errorf("actionProperties(%q) = (%v, %v), want (true, %v)", binding.Action, known, got, wantPass)
		}
		if binding.Keys == "" {
			if got := km.KeysFor(binding.Action); len(got) != 0 {
				t.Errorf("KeysFor(%q) = %v, want no shortcuts", binding.Action, got)
			}
			continue
		}
		chord := mustParse(t, binding.Keys, goos)
		context := Context{binding.When: true}
		if binding.When == "!gitLogFocus" {
			context = Context{"gitLogFocus": false}
		}
		if action, pending := km.Resolve(chord, context); action != binding.Action || pending {
			t.Errorf("Resolve(%q, %v) = (%q, %v), want (%q, false)", binding.Keys, context, action, pending, binding.Action)
		}
		if binding.When != "" && binding.When != "!gitLogFocus" {
			want := ""
			switch binding.Action {
			case "git.logFind":
				want = "editor.find"
			case "git.logRefresh":
				for _, key := range km.KeysFor("editor.replace") {
					if slices.Equal(chord, key) {
						want = "editor.replace"
						break
					}
				}
			}
			if action, pending := km.Resolve(chord, nil); action != want || pending {
				t.Errorf("Resolve(%q,nil)=(%q,%v), want (%q,false)", binding.Keys, action, pending, want)
			}
		}

		if got := km.PassToApp(chord); got != wantPass {
			t.Errorf("PassToApp(%q) = %v, want %v", binding.Keys, got, wantPass)
		}
	}
	checkStandardKeys(t, goos, km.Bindings())
}

func TestPresetPlatformShortcuts(t *testing.T) {
	for _, tc := range []struct {
		preset       Preset
		goos, action string
		keys         []string
	}{
		{PresetVSCode, "darwin", "editor.selectAllMatches", []string{"mod+shift+l", "mod+f2"}},
		{PresetVSCode, "darwin", "editor.selectLarger", []string{"ctrl+shift+mod+right", "ctrl+shift+right"}},
		{PresetVSCode, "darwin", "editor.findNext", []string{"mod+g", "f3"}},
		{PresetVSCode, "darwin", "editor.joinLines", []string{"ctrl+j"}},
		{PresetVSCode, "windows", "editor.joinLines", nil},
		{PresetVSCode, "windows", "editor.toggleBlockComment", []string{"alt+shift+a"}},
		{PresetVSCode, "linux", "editor.toggleBlockComment", []string{"ctrl+shift+a"}},
		{PresetVSCode, "windows", "editor.duplicateLinesDown", []string{"alt+shift+down"}},
		{PresetVSCode, "linux", "editor.duplicateLinesDown", []string{"ctrl+alt+shift+down"}},
		{PresetVSCode, "windows", "editor.addCursorAbove", []string{"ctrl+alt+up"}},
		{PresetVSCode, "linux", "editor.addCursorAbove", []string{"alt+shift+up", "ctrl+shift+up"}},
		{PresetVSCode, "linux", "editor.addCursorBelow", []string{"alt+shift+down", "ctrl+shift+down"}},
		{PresetJetBrains, "darwin", "window.new", nil},
		{PresetJetBrains, "windows", "window.new", nil},
		{PresetJetBrains, "linux", "window.new", nil},
		{PresetJetBrains, "darwin", "shell.installCommand", nil},
		{PresetJetBrains, "windows", "shell.installCommand", nil},
		{PresetJetBrains, "linux", "shell.installCommand", nil},
		{PresetJetBrains, "darwin", "shell.uninstallCommand", nil},
		{PresetJetBrains, "windows", "shell.uninstallCommand", nil},
		{PresetJetBrains, "linux", "shell.uninstallCommand", nil},
		{PresetJetBrains, "darwin", "file.saveAll", []string{"mod+shift+s"}},
		{PresetJetBrains, "windows", "file.saveAll", []string{"ctrl+shift+s"}},
		{PresetJetBrains, "linux", "settings.open", []string{"ctrl+alt+s"}},
		{PresetJetBrains, "windows", "editor.deleteLine", []string{"ctrl+shift+k"}},
		{PresetJetBrains, "darwin", "editor.indent", nil},
		{PresetJetBrains, "linux", "editor.outdent", nil},
	} {
		km := New(tc.goos, PresetDefaults(tc.preset, tc.goos), nil)
		var want []Chord
		for _, key := range tc.keys {
			want = append(want, mustParse(t, key, tc.goos))
		}
		if got := km.KeysFor(tc.action); !slices.EqualFunc(got, want, slices.Equal) {
			t.Errorf("%s/%s KeysFor(%q) = %v, want %v", tc.preset, tc.goos, tc.action, got, want)
		}
	}
}

func TestPresetEditorBindingsWithUserOverrides(t *testing.T) {
	const goos = "windows"
	user := []Binding{
		{Action: "-editor.selectAllMatches"},
		{Action: "editor.toggleBlockComment", Keys: "ctrl+/", When: "editorFocus"},
		{Action: "onboarding.show", Keys: "f5"},
	}
	for _, preset := range Presets() {
		t.Run(string(preset), func(t *testing.T) {
			km := New(goos, PresetDefaults(preset, goos), user)
			if warnings, conflicts := km.Warnings(), km.Conflicts(); len(warnings) != 0 || len(conflicts) != 0 {
				t.Fatalf("merged preset warnings=%v, conflicts=%v", warnings, conflicts)
			}
			for _, action := range []string{"editor.selectAllMatches", "editor.toggleComment"} {
				if keys := km.KeysFor(action); len(keys) != 0 {
					t.Errorf("KeysFor(%q) = %v, want no shortcuts", action, keys)
				}
			}
			comment := mustParse(t, "ctrl+/", goos)
			if action, pending := km.Resolve(comment, Context{"editorFocus": true}); action != "editor.toggleBlockComment" || pending {
				t.Errorf("Resolve(ctrl+/, editorFocus) = (%q, %v), want (editor.toggleBlockComment, false)", action, pending)
			}
			if action, pending := km.Resolve(comment, nil); action != "" || pending {
				t.Errorf("Resolve(ctrl+/, nil) = (%q, %v), want no action", action, pending)
			}
			if action, pending := km.Resolve(mustParse(t, "f5", goos), nil); action != "onboarding.show" || pending {
				t.Errorf("Resolve(f5, nil) = (%q, %v), want (onboarding.show, false)", action, pending)
			}
		})
	}
}
