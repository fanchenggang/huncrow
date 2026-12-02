// Package app is Huncrow's native UI: the workbench and its components.
package app

import (
	"context"
	"github.com/Licoy/huncrow/internal/gitx"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	mygomd "github.com/egoist/mygo/ui/markdown"

	"github.com/Licoy/huncrow/internal/cli"
	"github.com/Licoy/huncrow/internal/completion"
	"github.com/Licoy/huncrow/internal/keymap"
	"github.com/Licoy/huncrow/internal/langpack"
	"github.com/Licoy/huncrow/internal/recovery"
	"github.com/Licoy/huncrow/internal/session"
	"github.com/Licoy/huncrow/internal/settings"
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/internal/workspace"
	"github.com/Licoy/huncrow/locales"
)

// leftView is the view the left panel shows.
type leftView int

const (
	viewFiles leftView = iota
	viewSearch
	viewGit
)

// Sections of the bottom panel, the indexes of its pills.
const (
	sectionTerminal = iota
	sectionProblems
	sectionOutput
)

// Options are what the workbench needs from the platform, which main
// injects.
type Options struct {
	// UserData is the directory of settings.json and keybindings.json.
	UserData string
	// StateDir is the directory of workspace state and recent folders.
	// When empty and UserData is set, defaults to UserData/state.
	StateDir string
	// HomeDir is the user's home directory, used as default terminal directory
	// and for ~ display in paths.
	HomeDir string
	// Environ returns the process environment; defaults to os.Environ.
	Environ func() []string
	// Trasher and Watcher are the workspace's adapters.
	Trasher    workspace.Trasher
	Quarantine recovery.QuarantineFunc
	Watcher    workspace.WatchFunc
	// Open is a folder to open as the window opens, "" for none.
	Open string
	// SkipOnboarding suppresses the automatic first-run walkthrough.
	SkipOnboarding bool
	DevTools       mygo.DevTools
	// AppVersion is the running application's version.
	AppVersion string
	// Updates provides the native update window and its availability state.
	Updates Updates
	// LangPacks contains the registered external catalogs and validation problems.
	LangPacks   langpack.Result
	LangPackDir string
	LangPackErr error
}

// Workbench is the state of one window. Its methods run on the main
// thread; goroutines change it through Window.Update.
type Workbench struct {
	gitConsole                gitConsolePanel
	gitProbeErr               error
	gitBoundIdentity          gitx.WorkspaceIdentity
	gitPathDraft, gitPathSeen string
	gitProbeRequest           uint64
	win                       *mygo.Window
	goos                      string
	opts                      Options
	host                      windowHost
	ctx                       context.Context
	stop                      context.CancelFunc
	stopUpdates               func()
	stopLocale                func()
	menuSnapshot              nativeMenuSnapshot
	menuSynced                bool
	// title is the native window title set last.
	title string

	// set is the user's settings; keys the keymap, keyIdx its key
	// presses, cmds the actions they run, pending the first key of a chord
	// waiting for its second.
	set         settings.Settings
	keys        *keymap.Keymap
	keyIdx      keyIndex
	keymapGen   uint64
	cmds        map[string]func()
	pending     keymap.Chord
	pendingAt   time.Time
	rootHandle  ui.Handle
	doubleShift doubleShiftState
	onboarding  onboardingState
	vscode      vsCodeImportState
	// settingsGen orders reloads of settings.json; watchingSettings tells
	// that its directory is watched.
	settingsGen      uint64
	watchingSettings bool
	// applied is the settings as they were applied last; settingsSaving
	// tells that a write of them runs, settingsResave that they changed
	// since it began.
	applied        settings.Settings
	settingsSaving bool
	settingsResave bool
	// page is the state of the settings page.
	page settingsPage

	autoSaveJobs    map[*editor.Buffer]*autoSaveJob
	autoSaveFocused *editor.Buffer
	autoSaveBlurred bool

	mode   theme.Mode
	themes themeState

	view     leftView
	leftOpen bool
	// leftWidth and bottomHeight are the panels' sizes, kept while they
	// are hidden.
	leftWidth float32

	bottomOpen   bool
	bottomMax    bool
	bottomHeight float32
	section      int

	// term holds the bottom panel's terminal sessions; termHasFocus reports
	// whether the active terminal view had focus at the start of the frame.
	term         termState
	termHasFocus bool
	output       outputState
	problems     problemsState
	lsp          lspState

	// saver debounces workspace state writes; sessionReady guards against
	// saving before a workspace's initial session has been restored.
	saver             *session.Saver
	drafts            *draftState
	standaloneDrafts  *draftState
	draftClosing      *draftClose
	standaloneLoad    chan loadedDrafts
	standaloneBusy    bool
	standalonePending []standaloneOpen
	restoreRecent     bool
	sessionReady      bool
	lastSession       session.State
	recentFolders     []session.RecentEntry
	recentGen         uint64
	recentJobs        sync.WaitGroup
	projects          projectPicker
	shutDown          bool

	openingWorkspace        bool
	folderLoad              uint64
	folderResult            chan folderResult
	openingRoot             string
	folderFiles             []cli.Target
	closeStandaloneOnSwitch bool
	folderQueue             []cliFolder

	// ws is the folder open, nil for none; wsGen orders the folders
	// opened, and stops the results of one closed since; wsStop stops its
	// watch.
	ws           *workspace.Workspace
	wsGen        uint64
	wsStop       context.CancelFunc
	wsCtx        context.Context
	wsCancel     context.CancelFunc
	trust        workspaceTrust
	revokedTrust map[string]bool
	// trustBannerClosed holds the workspace roots whose restricted mode
	// banner the user closed in this run.
	trustBannerClosed map[string]bool
	opening           bool
	// degraded tells that the watch fell back to the folders open in the
	// tree, which the user has heard.
	degraded bool
	tree     fileTree
	// watchSeq and watchMu keep the folders given to WatchDirs in order.
	watchSeq atomic.Uint64
	watchMu  sync.Mutex

	tabs   []*docTab
	active int // the id of the active tab, 0 for none
	nextID int
	gen    uint64 // orders loads and saves
	nav    navHistory
	wrap   bool
	// openWait is how long opening a file into view waits for its read
	// on the UI thread, 0 to show the loading state at once.
	openWait time.Duration

	// Tab bar horizontal scroll and overflow dropdown state.
	tabScroll         ui.ScrollState
	tabRevealID       int
	tabLastActive     int
	tabOverflowSearch string

	// Split editor state (2 groups: 0 = left/primary, 1 = right/secondary).
	activeGroup       int
	groupActive       [2]int
	splitOpen         bool
	splitRatio        float32
	tabGroup          [2]tabGroupUI
	splitCenterWidth  float32
	splitLeftPx       float32
	splitArea         ui.Handle
	splitInit         bool
	paneHandles       [2]ui.Handle
	editorHandles     [2]ui.Handle
	paneFocused       [2]bool
	focusGroupPending int

	// Markdown split preview ratio and cached theme.
	mdSplitPct    float32
	mdThemeDark   bool
	mdThemeFont   string
	mdThemeSize   float32
	mdThemeCached *mygomd.Theme

	// Status bar language picker search query.
	statusLangSearch string

	// confirm asks about unsaved changes before tabs close; closing
	// follows the saves it asked for. allowClose lets the window close.
	confirm    *closeRequest
	closing    *closeRequest
	allowClose bool

	// search is the search panel's state, omni the omnibar's.
	search searchState
	omni   omniState
	// index is the index of the folder's files, nil before Git is found;
	// indexGen orders the indexes made. recent is the folder's files
	// opened lately, relative to it, the latest first.
	index    *fileIndex
	indexGen uint64
	recent   []string
	// gitEnv is Git as search runs it, once gitReady; gitGen orders its
	// detections.
	gitEnv   gitEnv
	gitReady bool
	gitGen   uint64
	// git is the Git view's state: the folder's repository and its
	// status.
	git            gitState
	recoveryDialog *gitRecoveryState
	gitForm        *gitForm
	// branches is the branch picker's state.
	branches branchPicker

	// ask is a dialog asking to confirm an action, or telling of a
	// failure.
	ask *askRequest

	// menu is the active custom-drawn popup or context menu.
	menu popupMenuState

	// fonts caches installed system font families loaded asynchronously.
	fonts        []ui.FontFamily
	fontsLoaded  bool
	fontsLoading bool

	// toasts wait for the next frame, which has a context to show them;
	// services are the window's, for the actions of toasts.
	toasts   []ui.Toast
	services ui.Services
}

// New returns the workbench as a new window opens it, with the user's
// settings and keymap.
func New(o Options) *Workbench {
	w := &Workbench{
		goos:         runtime.GOOS,
		opts:         o,
		leftOpen:     true,
		leftWidth:    theme.LeftPanelWidth,
		bottomOpen:   false,
		bottomHeight: theme.BottomPanelHeight,
		nextID:       1,
		mdSplitPct:   theme.MarkdownSplitDefault,
		splitRatio:   splitRatioDefault,
		openWait:     openLoadWait,
	}
	w.ctx, w.stop = context.WithCancel(context.Background())
	w.lsp.words = completion.NewWords()
	w.lsp.wordIdx = newWordIndexer(w.lsp.words)
	if dir := w.stateDir(); dir != "" {
		w.saver = session.NewSaver(dir, 0)
	}
	w.cmds = w.commands()
	w.set = settings.Defaults()
	if o.UserData != "" {
		s, warnings, err := settings.Load(w.settingsPath())
		w.set = s
		if err != nil || len(warnings) > 0 {
			w.toast(locales.SettingsInvalid())
		}
	}
	w.applied = cloneSettings(w.set)
	w.mode = modeOf(w.set.Theme)
	w.initThemes()
	w.wrap = w.set.EditorWordWrap
	w.rebuildKeymap()
	return w
}

// Attach binds the workbench to its native window, including its close
// confirmation and per-window subscriptions.
func (w *Workbench) Attach(win *mygo.Window) {
	w.win = win
	w.watchUpdates(win.Invalidate)
	w.stopLocale = mygo.App.OnLocaleChanged(func(string) {
		w.updateLive(func() {
			w.title = ""
			w.syncWindowTitle()
			w.rebuildAppMenu()
		})
	})
	win.OnFocus(func() {
		w.updateLive(func() {
			w.autoSaveBlurred = false
			w.gitFocused()
		})
	})
	win.OnBlur(func() {
		w.updateLive(func() {
			w.autoSaveBlurred = true
			w.autoSaveFocusChanged(nil)
		})
	})
	win.OnClose(func(e *mygo.CloseEvent) {
		if w.shutDown || w.allowClose || w.canCloseImmediately() {
			w.shutdown()
			return
		}
		e.PreventDefault()
		w.updateLive(func() { w.askCloseWithSave(w.tabIDs(), true, w.quitWindow) })
	})
	w.watchSettings()
	w.loadUserThemes()
	w.watchThemes()
	w.loadFonts()
	w.watchFileDrops(win)
}

func (w *Workbench) startWindow(startup windowStartup) {
	w.restoreRecent = startup.restoreRecent
	if startup.first {
		setLocale(w.set.Locale)
		w.checkOnboarding()
		if !startup.skipStandaloneRecovery {
			w.loadStandaloneDrafts(true)
			return
		}
	}
	w.startWorkspace()
}

func (w *Workbench) isActiveWindow() bool {
	return !w.shutDown && (w.host == nil || w.host.isActive(w))
}

func (w *Workbench) becameActive() {
	w.themes.sourceSynced = false
	w.syncThemeSource()
	w.rebuildAppMenu()
}

func (w *Workbench) stopWindowCallbacks() {
	if w.stop != nil {
		w.stop()
	}
	if w.stopLocale != nil {
		w.stopLocale()
		w.stopLocale = nil
	}
	if w.stopUpdates != nil {
		w.stopUpdates()
		w.stopUpdates = nil
	}
}

// View builds the window's content.
func (w *Workbench) View(c *ui.Context) {
	p := w.applyTheme(c)
	w.services = c.Services()
	w.syncWindowTitle()
	w.maybeOpenOnboarding()
	for _, t := range w.toasts {
		c.AddToast(t)
	}
	w.toasts = w.toasts[:0]
	w.termHasFocus = w.termFocused(c)
	w.syncDoubleShiftMods(c)
	w.declareKeys(c)
	root := ui.Column(c).Fill().AlignItems(ui.Stretch).
		Bind(&w.rootHandle).Focusable().FocusRing(false).ObserveInput(w.observeWindowInput)
	if !w.hasModalOrOverlay() && !w.rootHandle.FocusWithin(c) {
		root.Focus(ui.FocusOptions{PreventScroll: true})
	}
	root.Children(func() {
		w.titleBar(c, p)
		w.trustBanner(c, p)
		ui.Row(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			w.rail(c, p)
			if w.leftOpen {
				split := Splitter{
					Value: &w.leftWidth, Min: theme.LeftPanelMin, Max: theme.LeftPanelMax,
					Reset: theme.LeftPanelWidth, Label: locales.ResizeLeftPanel(),
				}
				w.leftPanel(c, p, split.Size())
				split.Build(c.Key("split-left"))
			}
			w.center(c, p)
		})
		w.statusBar(c, p)
	})
	w.historyFiltersDialog(c, p)
	w.changelistsDialog(c, p)
	w.amendMessageDialog(c, p)
	w.rollbackDialog(c, p)
	w.gitFormView(c, p)
	w.confirmDialog(c, p)
	w.askDialog(c, p)
	w.gitRecoveryView(c, p)
	w.lspInstallDialogView(c, p)
	hadContextMenu := w.menu.ctx
	w.contextMenuView(c, p)
	w.finishProjectPanel(c, hadContextMenu)
	w.onboardingView(c, p)
	w.vsCodeImportDialog(c, p)
	w.syncOpenDocuments()
	w.syncDrafts()
	w.syncAutoSave(c)
	w.syncSession()
}

// toastActionTime is how long a toast with an action shows, as MyGo's
// own: long enough to take it.
const toastActionTime = 8 * time.Second

// toast shows msg in the next frame.
func (w *Workbench) toast(msg string) { w.toasts = append(w.toasts, ui.Toast{ID: msg, Title: msg}) }

// toastAction shows msg in the next frame with a button of label, which
// runs action, for longer than toast.
func (w *Workbench) toastAction(msg, label string, action func()) {
	w.toasts = append(w.toasts, ui.Toast{ID: msg, Title: msg, Timeout: toastActionTime, Action: label, OnAction: action})
}

// update runs fn on the main thread and builds the window again, as
// results of background work come back.
func (w *Workbench) update(fn func()) {
	if w.win == nil {
		return
	}
	w.win.Update(fn)
}

// updateLive drops results for closed windows. Jobs owning native or file
// resources use update and release those resources in their own completion.
func (w *Workbench) updateLive(fn func()) {
	w.update(func() {
		if !w.shutDown {
			fn()
		}
	})
}

// pickView is a click on a view's rail button: it shows the view in the
// left panel, or hides the panel when it shows it already.
func (w *Workbench) pickView(v leftView) {
	if w.leftOpen && w.view == v {
		w.leftOpen = false
		return
	}
	w.showView(v)
}

func (w *Workbench) showView(v leftView) { w.view, w.leftOpen = v, true }

// setMode switches the appearance, and the app's with it, so that the
// window's controls and menus follow too, and keeps it in settings.json.
func (w *Workbench) setMode(m theme.Mode) {
	w.set.Theme = themeSetting(m)
	w.commitSettings()
}

func themeSource(m theme.Mode) mygo.ThemeSource {
	switch m {
	case theme.ModeLight:
		return mygo.ThemeLight
	case theme.ModeDark:
		return mygo.ThemeDark
	}
	return mygo.ThemeSystem
}
