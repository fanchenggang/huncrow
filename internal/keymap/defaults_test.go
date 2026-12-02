package keymap

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestDefaults(t *testing.T) {
	want := []struct {
		action, mac, other, when string
		passes                   bool
	}{
		{"omnibar.files", "mod+p", "ctrl+p", "", true},
		{"omnibar.commands", "mod+shift+p", "ctrl+shift+p", "", true},
		{"omnibar.symbols", "mod+shift+o", "ctrl+shift+o", "", false},
		{"omnibar.line", "ctrl+g", "ctrl+g", "", false},
		{"file.save", "mod+s", "ctrl+s", "", false},
		{"file.saveAs", "shift+mod+s", "ctrl+shift+s", "", false},
		{"file.saveAll", "alt+mod+s", "ctrl+k s", "", false},
		{"tab.close", "mod+w", "ctrl+w", "", false},
		{"file.new", "mod+n", "ctrl+n", "", false},
		{"window.new", "mod+shift+n", "ctrl+shift+n", "", false},
		{"folder.open", "mod+o", "ctrl+k ctrl+o", "", false},
		{"view.files", "mod+shift+e", "ctrl+shift+e", "", true},
		{"view.search", "mod+shift+f", "ctrl+shift+f", "", true},
		{"git.openLog", "ctrl+shift+g", "ctrl+shift+g", "", true},
		{"view.git", "", "", "", true},
		{"panel.left", "mod+b", "ctrl+b", "", true},
		{"panel.bottom", "mod+j", "ctrl+j", "", true},
		{"terminal.toggle", "ctrl+`", "ctrl+`", "", true},
		{"terminal.new", "ctrl+shift+`", "ctrl+shift+`", "", true},
		{"editor.find", "mod+f", "ctrl+f", "!gitLogFocus", false},
		{"editor.replace", "alt+mod+f", "ctrl+h", "!gitLogFocus", false},
		{"editor.split", `mod+\`, `ctrl+\`, "", false},
		{"editor.moveToOtherGroup", "", "", "", false},
		{"editor.focusOtherGroup", "", "", "", false},
		{"nav.back", "ctrl+-", "alt+left", "", false},
		{"nav.forward", "ctrl+shift+-", "alt+right", "", false},
		{"editor.suggest", "ctrl+space", "ctrl+space", "", false},
		{"editor.definition", "f12", "f12", "", false},
		{"git.commit", "mod+enter", "ctrl+enter", "gitCommitFocus", false},
		{"settings.open", "mod+,", "ctrl+,", "", true},
		{"tree.rename", "enter", "f2", "treeFocus", false},
		{"tree.open", "mod+down", "enter", "treeFocus", false},
		{"tree.delete", "mod+backspace", "delete", "treeFocus", false},
		{"tree.newFile", "", "", "treeFocus", false},
		{"tree.newFolder", "", "", "treeFocus", false},
		{"tree.collapseAll", "", "", "treeFocus", false},
		{"shell.installCommand", "", "", "", false},
		{"shell.uninstallCommand", "", "", "", false},
	}
	if actions := Actions(); len(actions) < len(want) {
		t.Fatalf("Actions length = %d, want at least %d", len(actions), len(want))
	} else {
		for i, expected := range want {
			if actions[i] != expected.action {
				t.Errorf("Actions[%d] = %q, want %q", i, actions[i], expected.action)
			}
		}
	}
	for _, goos := range []string{"darwin", "windows", "linux"} {
		t.Run(goos, func(t *testing.T) {
			bindings := Defaults(goos)
			if len(bindings) < len(want) {
				t.Fatalf("Defaults length = %d, want at least %d", len(bindings), len(want))
			}
			keymap := New(goos, bindings, nil)
			if len(keymap.Warnings()) != 0 || len(keymap.Conflicts()) != 0 {
				t.Errorf("invalid defaults: warnings=%v, conflicts=%v", keymap.Warnings(), keymap.Conflicts())
			}
			active := keymap.Bindings()
			wantActive := slices.DeleteFunc(slices.Clone(bindings), func(binding Binding) bool { return binding.Keys == "" })
			if !slices.Equal(active, wantActive) {
				t.Errorf("Bindings = %v, want %v", active, wantActive)
			}
			focused := Context{"gitCommitFocus": true, "treeFocus": true}
			if got, pending := keymap.Resolve(nil, focused); got != "" || pending {
				t.Errorf("Resolve(nil) = (%q, %v), want empty action and false", got, pending)
			}
			for i, tt := range want {
				keys := tt.other
				if goos == "darwin" {
					keys = tt.mac
				}
				if expected := (Binding{tt.action, keys, tt.when}); bindings[i] != expected {
					t.Errorf("Defaults[%d] = %v, want %v", i, bindings[i], expected)
				}
				if keys == "" {
					if got := keymap.KeysFor(tt.action); got != nil {
						t.Errorf("KeysFor(%q) = %v, want nil", tt.action, got)
					}
					continue
				}
				chord := mustParse(t, keys, goos)
				if got := keymap.PassToApp(chord); got != tt.passes {
					t.Errorf("PassToApp(%q) = %v, want %v", keys, got, tt.passes)
				}
				if got, pending := keymap.Resolve(chord, focused); got != tt.action || pending {
					t.Errorf("Resolve(%q) = (%q, %v), want (%q, false)", keys, got, pending, tt.action)
				}
				if tt.when == "treeFocus" {
					if got, pending := keymap.Resolve(chord, Context{"treeFocus": false}); got != "" || pending {
						t.Errorf("Resolve(%q) outside the tree = (%q, %v), want empty action and false", keys, got, pending)
					}
				}
			}
			checkStandardKeys(t, goos, active)
		})
	}
}

func TestLoadUserEditorGroupBindings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keybindings.json")
	data := `[
		{"key":"mod+alt+1","command":"editor.moveToOtherGroup"},
		{"key":"mod+alt+2","command":"editor.focusOtherGroup"}
	]`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	bindings, err := LoadUser(path)
	if err != nil {
		t.Fatal(err)
	}
	keymap := New("linux", Defaults("linux"), bindings)
	if warnings, conflicts := keymap.Warnings(), keymap.Conflicts(); len(warnings) != 0 || len(conflicts) != 0 {
		t.Fatalf("unexpected warnings=%v, conflicts=%v", warnings, conflicts)
	}
	for _, want := range []Binding{
		{Action: "editor.moveToOtherGroup", Keys: "mod+alt+1"},
		{Action: "editor.focusOtherGroup", Keys: "mod+alt+2"},
	} {
		chord := mustParse(t, want.Keys, "linux")
		if got := keymap.KeysFor(want.Action); len(got) != 1 || !slices.Equal(got[0], chord) {
			t.Errorf("KeysFor(%q) = %v, want [%v]", want.Action, got, chord)
		}
		if action, pending := keymap.Resolve(chord, nil); action != want.Action || pending {
			t.Errorf("Resolve(%q) = (%q, %v), want (%q, false)", want.Keys, action, pending, want.Action)
		}
		if keymap.PassToApp(chord) {
			t.Errorf("PassToApp(%q) = true, want false", want.Keys)
		}
	}
}

func checkStandardKeys(t *testing.T, goos string, bindings []Binding) {
	t.Helper()
	reservedKeys := []string{"mod+a", "mod+c", "mod+v", "mod+x", "mod+z", "mod+shift+z"}
	if goos != "darwin" {
		reservedKeys = append(reservedKeys, "ctrl+y")
	}
	for _, reserved := range reservedKeys {
		chord := mustParse(t, reserved, goos)
		for _, binding := range bindings {
			if binding.Action == "git.logCopy" && binding.When == "gitLogFocus" && reserved == "mod+c" {
				continue
			} // Copy remains native text copy outside the commit list.
			keys := mustParse(t, binding.Keys, goos)
			if slices.Equal(keys[:1], chord) {
				t.Errorf("standard key %q begins default binding %+v", reserved, binding)
			}
		}
	}
}
