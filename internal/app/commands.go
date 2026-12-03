package app

import (
	"strings"

	"github.com/egoist/mygo/ui/editor"

	"github.com/Licoy/huncrow/internal/keymap"
)

const (
	actionOnboarding   = "onboarding.show"
	actionImportVSCode = "import.vscode"
	actionWindowNew    = "window.new"
)

// commands is the workbench's command table: what each action of the
// keymap does. Actions of features still to come say so.
func (w *Workbench) commands() map[string]func() {
	cmds := map[string]func(){
		actionCheckUpdates:         w.checkForUpdates,
		actionOnboarding:           w.openOnboarding,
		actionImportVSCode:         w.openVSCodeImport,
		"omnibar.files":            func() { w.openOmni("") },
		"omnibar.commands":         func() { w.openOmni(prefixCommands) },
		"omnibar.symbols":          func() { w.openOmni(prefixSymbols) },
		"omnibar.line":             func() { w.openOmni(prefixLine) },
		"file.save":                w.saveActive,
		actionSaveAs:               w.saveAsActive,
		"file.saveAll":             w.saveAll,
		"tab.close":                w.closeActive,
		"file.new":                 func() { w.startCreate(false) },
		actionWindowNew:            w.newWindow,
		"folder.open":              w.chooseFolder,
		"view.files":               func() { w.showView(viewFiles) },
		"view.search":              w.focusSearch,
		"git.openLogFromWorkspace": w.showGitLog,
		"git.diffBack":             w.leaveReadOnlyDiff,
		"git.openLog":              w.showGitLog,
		"git.workbench":            w.openGitWorkbench,
		"view.git":                 func() { w.showView(viewGit) },
		"panel.left":               func() { w.leftOpen = !w.leftOpen },
		"panel.bottom": func() {
			w.bottomOpen = !w.bottomOpen
			if !w.bottomOpen {
				w.bottomMax = false
			}
		},
		"terminal.toggle":         w.toggleTerminal,
		"terminal.new":            func() { w.newTerminal("") },
		"editor.find":             func() { w.runEditor(editor.Find) },
		"editor.replace":          func() { w.runEditor(editor.FindReplace) },
		"editor.split":            w.splitActiveEditor,
		"editor.moveToOtherGroup": w.moveActiveToOtherGroup,
		"editor.focusOtherGroup":  w.focusOtherGroup,
		"nav.back":                w.goBack,
		"nav.forward":             w.goForward,
		"editor.suggest":          func() { w.runEditor(editor.ShowCompletions) },
		"editor.definition":       func() { w.runEditor(editor.GoToDefinition) },
		"git.logReword":           func() { w.runLogItem("reword") },
		"git.logFind":             w.openHistoryFilters,
		"git.logRefresh":          func() { w.loadGitHistory(true) },
		"git.logCopy":             w.copyLogSelection,
		"git.logChild":            func() { w.runLogItem("goChild") },
		"git.logParent":           func() { w.runLogItem("goParent") },
		"git.logClearSearch": func() {
			f := w.git.historyFilter
			if f.Query != "" {
				f.Query = ""
				w.setHistoryFilter(f)
			}
		},
		"git.mergeBack": func() {
			if t := w.activeTab(); t != nil && t.mergeDoc() != nil {
				w.closeTabs([]int{t.id})
			}
		},
		"git.mergeNext":     func() { w.navigateActiveMerge(false) },
		"git.mergePrevious": func() { w.navigateActiveMerge(true) },
		"git.diffNext":      func() { w.runDiffCommand(editor.NextHunk) },
		"git.diffPrevious":  func() { w.runDiffCommand(editor.PreviousHunk) },
		"git.commit":        func() { w.commit(commitSelection, commitPlain) },
		"settings.open":     w.openSettingsPage,
		"tree.rename":       func() { w.startRename(w.selectedPath()) },
		"tree.open":         w.openSelected,
		"tree.delete":       func() { w.trash(w.selectedPath()) },
		"tree.newFile":      func() { w.startCreate(false) },
		"tree.newFolder":    func() { w.startCreate(true) },
		"tree.collapseAll":  w.collapseAll,
	}
	if w.supportsAction(actionInstallShellCommand) {
		cmds[actionInstallShellCommand] = func() { w.changeShellCommand(true) }
		cmds[actionUninstallShellCommand] = func() { w.changeShellCommand(false) }
	}
	for _, act := range rebaseActions {
		cmds["git.rebase."+act] = func() {
			if v := w.activeRebase(); v != nil {
				w.setRebaseAction(v, act)
			}
		}
	}
	cmds["git.rebaseEarlier"] = func() {
		if v := w.activeRebase(); v != nil {
			v.step(-1)
		}
	}
	cmds["git.rebaseLater"] = func() {
		if v := w.activeRebase(); v != nil {
			v.step(1)
		}
	}
	for _, action := range keymap.Actions() {
		name, isEditor := strings.CutPrefix(action, "editor.")
		if isEditor && cmds[action] == nil {
			if cmd, ok := editor.CommandNamed(name); ok {
				cmds[action] = func() { w.runEditor(cmd) }
			}
		}
	}
	return cmds
}

func (w *Workbench) newWindow() {
	if w.host != nil {
		w.host.newWindow()
	}
}

func (w *Workbench) supportsAction(action string) bool {
	switch action {
	case actionInstallShellCommand, actionUninstallShellCommand:
		return w.goos == "darwin"
	default:
		return true
	}
}

// run runs action, as its keys or a control ask.
func (w *Workbench) run(action string) {
	if fn := w.cmds[action]; fn != nil {
		fn()
	}
}

// runEditor runs cmd in the editor of the active tab, if it shows one.
func (w *Workbench) runEditor(cmd editor.Command) {
	if t := w.activeTab(); t != nil && t.st != nil {
		t.st.Run(cmd)
	}
}
