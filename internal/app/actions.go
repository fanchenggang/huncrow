package app

import "github.com/Licoy/huncrow/locales"

// actionNames are the names of the keymap's actions, as the omnibar's
// commands and the shortcuts' settings show them.
var actionNames = map[string]func() string{
	actionCheckUpdates:          locales.MenuActionCheckUpdates,
	actionOnboarding:            locales.ActionOnboardingShow,
	actionImportVSCode:          locales.ActionImportVSCode,
	"omnibar.files":             locales.ActionOmnibarFiles,
	"omnibar.commands":          locales.ActionOmnibarCommands,
	"omnibar.symbols":           locales.ActionOmnibarSymbols,
	"omnibar.line":              locales.ActionOmnibarLine,
	"file.save":                 locales.ActionFileSave,
	actionSaveAs:                locales.ActionFileSaveAs,
	"file.saveAll":              locales.ActionFileSaveAll,
	"tab.close":                 locales.ActionTabClose,
	"file.new":                  locales.ActionFileNew,
	actionWindowNew:             locales.ActionWindowNew,
	actionInstallShellCommand:   locales.ActionInstallShellCommand,
	actionUninstallShellCommand: locales.ActionUninstallShellCommand,
	"folder.open":               locales.ActionFolderOpen,
	"view.files":                locales.ActionViewFiles,
	"view.search":               locales.ActionViewSearch,
	"git.logReword":             locales.GitHistoryReword,
	"git.mergeNext":             locales.GitMergeNext,
	"git.mergePrevious":         locales.GitMergePrev,
	"git.rebaseEarlier":         locales.GitRebaseEarlier,
	"git.rebaseLater":           locales.GitRebaseLater,
	"git.rebase.pick":           locales.GitPlanPick,
	"git.rebase.reword":         locales.GitPlanReword,
	"git.rebase.edit":           locales.GitPlanEdit,
	"git.rebase.squash":         locales.GitPlanSquash,
	"git.rebase.fixup":          locales.GitPlanFixup,
	"git.rebase.drop":           locales.GitPlanDrop,
	"git.openLog":               locales.GitOpenLog,
	"view.git":                  locales.ActionViewGit,
	"panel.left":                locales.ActionPanelLeft,
	"panel.bottom":              locales.ActionPanelBottom,
	"terminal.toggle":           locales.ActionTerminalToggle,
	"terminal.new":              locales.ActionTerminalNew,
	"editor.find":               locales.ActionEditorFind,
	"editor.replace":            locales.ActionEditorReplace,
	"editor.split":              locales.ActionEditorSplit,
	"editor.moveToOtherGroup":   locales.ActionMoveToOtherGroup,
	"editor.focusOtherGroup":    locales.ActionFocusOtherGroup,
	"nav.back":                  locales.ActionNavBack,
	"nav.forward":               locales.ActionNavForward,
	"editor.suggest":            locales.ActionEditorSuggest,
	"editor.definition":         locales.ActionEditorDefinition,
	"editor.toggleComment":      locales.EditorMenuToggleComment,
	"editor.toggleBlockComment": locales.ActionEditorToggleBlockComment,
	"editor.deleteLine":         locales.ActionEditorDeleteLine,
	"editor.duplicateLinesDown": locales.MenuActionDuplicateLineDown,
	"editor.duplicateSelection": locales.ActionEditorDuplicateSelection,
	"editor.moveLinesUp":        locales.MenuActionMoveLineUp,
	"editor.moveLinesDown":      locales.MenuActionMoveLineDown,
	"editor.selectNext":         locales.EditorMenuSelectNextOccurrence,
	"editor.selectAllMatches":   locales.EditorMenuSelectAllOccurrences,
	"editor.addCursorAbove":     locales.ActionEditorAddCursorAbove,
	"editor.addCursorBelow":     locales.ActionEditorAddCursorBelow,
	"editor.selectLarger":       locales.EditorMenuExpandSelection,
	"editor.selectSmaller":      locales.ActionEditorSelectSmaller,
	"editor.selectLine":         locales.ActionEditorSelectLine,
	"editor.joinLines":          locales.EditorMenuJoinLines,
	"editor.indent":             locales.ActionEditorIndent,
	"editor.outdent":            locales.ActionEditorOutdent,
	"editor.newlineBelow":       locales.ActionEditorNewlineBelow,
	"editor.newlineAbove":       locales.ActionEditorNewlineAbove,
	"editor.fold":               locales.EditorMenuFold,
	"editor.unfold":             locales.EditorMenuUnfold,
	"editor.foldAll":            locales.EditorMenuFoldAll,
	"editor.unfoldAll":          locales.EditorMenuUnfoldAll,
	"editor.findNext":           locales.ActionEditorFindNext,
	"editor.findPrevious":       locales.ActionEditorFindPrevious,
	"editor.showHover":          locales.ActionEditorShowHover,
	"editor.moveToBracket":      locales.ActionEditorMoveToBracket,
	"editor.toggleSoftWrap":     locales.ActionEditorToggleSoftWrap,
	"git.diffNext":              locales.DiffNextChange,
	"git.diffPrevious":          locales.DiffPreviousChange,
	"git.commit":                locales.ActionGitCommit,
	"settings.open":             locales.ActionSettingsOpen,
	"tree.rename":               locales.ActionTreeRename,
	"tree.open":                 locales.ActionTreeOpen,
	"tree.delete":               locales.ActionTreeDelete,
	"tree.newFile":              locales.ActionTreeNewFile,
	"tree.newFolder":            locales.ActionTreeNewFolder,
	"tree.collapseAll":          locales.ActionTreeCollapseAll,
}

// actionName is the name of action, its ID for one without a name yet.
func actionName(action string) string {
	if name := actionNames[action]; name != nil {
		return name()
	}
	return action
}

// comingSoon tells that an action's feature is still to come, rather than
// doing nothing.
func (w *Workbench) comingSoon() { w.toast(locales.ToastComingSoon()) }
