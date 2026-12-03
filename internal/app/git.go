package app

import (
	"context"
	"errors"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/workspace"
	"github.com/Licoy/huncrow/locales"
)

// gitDownloadURL is Git's download page, which the Git view offers when
// Git is not installed.
const gitDownloadURL = "https://git-scm.com/downloads"

// progressInterval is how often the progress of a push, pull or fetch
// shows anew.
const progressInterval = 80 * time.Millisecond

// gitHistoryPageSize is how many commits each page of the Git graph loads.
const gitHistoryPageSize = 100

// gitGraphRowKind identifies the kind of flattened row in the Git graph list.
type gitGraphRowKind uint8

const (
	graphRowCommit gitGraphRowKind = iota
	graphRowDetailLoading
	graphRowDetailError
	graphRowDetailMeta
	graphRowDetailFile
	graphRowLoadMore
)

// gitGraphRow is one row in the virtualized Git history graph list.
type gitGraphRow struct {
	kind      gitGraphRowKind
	commitIdx int
	hash      string
	file      gitx.CommitFile
}

// gitFailure is why the Git view shows no repository.
type gitFailure int

const (
	gitOK gitFailure = iota
	// gitMissing: Git is not installed, or not at the path the settings
	// give.
	gitMissing
	// gitTooOld: Git is older than 2.25.
	gitTooOld
	// gitNotRepo: the folder is no Git repository.
	gitNotRepo
	// gitBroken: Git failed to open the repository otherwise.
	gitBroken
)

// remoteKind is an exchange with the remote.
type remoteKind int

const (
	remotePush remoteKind = iota
	remotePull
	remoteFetch
	// remoteSync fetches, then pulls (fast-forward only).
	remoteSync
)

// remoteOp is an exchange with the remote under way: its last line of
// progress, and how to stop it.
type remoteOp struct {
	kind     remoteKind
	progress string
	cancel   context.CancelFunc
}

// markKind is how a file changed, as the tree and the Git view color it.
type markKind int

const (
	markNone markKind = iota
	// markAdded is a file added, or new and untracked.
	markAdded
	// markModified is a file modified or renamed, and a folder of
	// several kinds of changes.
	markModified
	markDeleted
	markConflict
)

// gitMark is how a file changed: its kind and its letter.
type gitMark struct {
	kind   markKind
	letter string
}

// gitRow is a row of the Git view's list: a group's title, or a file.
type gitRow struct {
	// group is the title of a group, "" for a file's row.
	group    string
	conflict bool
	file     gitx.FileStatus
}

// statusResult is the status read in the background: seq orders the
// reads, which apply only when newer than the last applied.
type statusResult struct {
	operation  gitx.OperationState
	stashCount int
	seq        uint64
	st         gitx.Status
	err        error
	last       gitx.Commit
	lastErr    error
}

// gitState is the Git view's state: the repository of the folder open,
// the status last read, and what runs on it. Its methods run on the main
// thread, but for seq, which the reads take in the background.
type gitState struct {
	autoWatch    atomic.Bool
	pollCancel   context.CancelFunc
	focusHistory bool
	logSelection ui.Selection[string]
	operation    gitx.OperationState
	stashCount   int
	repo         *gitx.Repo
	// failure tells why there is no repository, failMsg in Git's words.
	failure gitFailure
	failMsg string
	opening bool
	// gen orders the repositories opened, and stops the results of one
	// closed since; ctx is canceled as it closes.
	gen    uint64
	ctx    context.Context
	cancel context.CancelFunc
	sched  *gitx.Scheduler
	seq    atomic.Uint64
	// applied is the seq of the status shown.
	applied uint64

	// wsRoot is the folder open, as the workbench names its files; real
	// the repository's root, as Git names it; sub where the folder is in
	// the repository ("." for its root).
	wsRoot, real, sub string

	status  gitx.Status
	loaded  bool
	last    gitx.Commit
	hasLast bool
	// readErr is why the status last failed to read.
	readErr string
	// marks are the changed files by their paths; dirs the folders with
	// changes in them; byRel the files by their paths in the repository.
	marks          map[string]gitMark
	dirs           map[string]markKind
	byRel          map[string]gitx.FileStatus
	rows           []gitRow
	conflictFiles  []gitx.FileStatus
	trackedFiles   []gitx.FileStatus
	untrackedFiles []gitx.FileStatus
	// staged counts the files staged, tracked those of the changes that
	// Git tracks (which committing all takes), conflicts those
	// conflicting.
	staged, tracked, conflicts int
	revealChange               string
	selectedFiles              map[string]bool
	changelists                changelistPanel
	// headRead tells that the gutters' bases are of the HEAD of the
	// status, head.
	headRead bool
	head     string

	// pending are the files whose staging runs; busy tells that a
	// commit, a discard, an undo or a checkout runs; remote is an
	// exchange with the remote under way.
	pending map[string]bool
	busy    bool
	remote  *remoteOp

	// msg is the commit message; focusMsg asks for its box's focus.
	msg       string
	rollback  *rollbackDialog
	msgInput  ui.Handle
	focusMsg  bool
	messages  *composerState
	messageIO chan struct{}
	amend     *amendDialog

	// Section viewports and resizable split state.
	conflictList       ui.ListState
	trackedList        ui.ListState
	untrackedList      ui.ListState
	conflictCollapsed  bool
	trackedCollapsed   bool
	untrackedCollapsed bool
	trackedRatio       float32
	trackedPx          float32
	splitArea          ui.Handle
	splitInit          bool

	// Commit history graph state.
	historyScope                  gitx.LogScope
	historyFilter                 gitx.LogFilter
	historyJump, historyJumpError string
	historyCursor                 *gitx.LogCursor
	historyCancel                 context.CancelFunc
	filterDialog                  historyFilterDialog
	history                       []gitx.LogCommit
	historyGraph                  []gitx.GraphRow
	graphState                    gitx.GraphState
	historyMore                   bool
	historyLoaded                 bool
	historyLoading                bool
	historyMoreBusy               bool
	historyErr                    string
	historyKey                    string
	historyDirty                  atomic.Bool
	historyGen                    uint64
	historyList                   ui.ListState

	// Expanded commit inspection state.
	expandedHash  string
	detailLoading bool
	detailErr     string
	detailGen     uint64
	details       map[string]gitx.CommitDetail
	graphRows     []gitGraphRow

	// Graph section collapse and split state.
	graphCollapsed bool
	graphRatio     float32
	graphPx        float32
	graphArea      ui.Handle
	graphSplitInit bool
}

// read reads the status and the last commit of repo. It runs in the
// background.
func (g *gitState) read(ctx context.Context, repo *gitx.Repo) statusResult {
	r := statusResult{seq: g.seq.Add(1)}
	snapshot, err := repo.WorkbenchStatus(ctx, math.MaxInt)
	r.st, r.err, r.operation, r.stashCount = snapshot.Status, err, snapshot.Operation, snapshot.StashCount
	if r.err == nil {
		r.last, r.lastErr = repo.LastCommit(ctx)
	}
	return r
}

// absPath is the path of rel, a path in the repository, as the workbench
// names it: in the folder open when it is in it, else in the repository.
func (g *gitState) absPath(rel string) string {
	if g.sub == "." {
		return filepath.Join(g.wsRoot, filepath.FromSlash(rel))
	}
	if r, ok := strings.CutPrefix(rel, g.sub+"/"); ok {
		return filepath.Join(g.wsRoot, filepath.FromSlash(r))
	}
	if abs, err := g.repo.Abs(rel); err == nil {
		return abs
	}
	return filepath.Join(g.real, filepath.FromSlash(rel))
}

// relPath is the path in the repository of path, which the workbench
// names; false for one outside it. A path in the folder open maps by its
// place in the folder; any other is the repository's to resolve.
func (g *gitState) relPath(path string) (string, bool) {
	if g.repo == nil {
		return "", false
	}
	if rel, err := filepath.Rel(g.wsRoot, path); err == nil && filepath.IsLocal(rel) {
		return filepath.ToSlash(filepath.Join(g.sub, rel)), true
	}
	if rel, err := g.repo.Rel(path); err == nil && rel != "." {
		return rel, true
	}
	return "", false
}

// failureOf is the failure of err, as Detect or Open give it.
func failureOf(err error) gitFailure {
	switch {
	case errors.Is(err, gitx.ErrGitMissing):
		return gitMissing
	case errors.Is(err, gitx.ErrGitTooOld):
		return gitTooOld
	case errors.Is(err, gitx.ErrNotRepo):
		return gitNotRepo
	}
	return gitBroken
}

// gitMessage is err in Git's words: what it said, without the wrappers
// of gitx and the exit status.
func gitMessage(err error) string {
	s := strings.TrimPrefix(err.Error(), "gitx: ")
	if i := strings.Index(s, ": gitx: "); i > 0 {
		s = s[:i]
	}
	if i := strings.LastIndex(s, ": exit status"); i > 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// shortMessage is a toast's line of err in Git's words, without its
// hints.
func shortMessage(err error) string {
	var lines []string
	for line := range strings.SplitSeq(gitMessage(err), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "hint:") {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, " ")
}

// openRepo opens the repository of the folder open in the background,
// in place of the one open, once Git is found.
func (w *Workbench) openRepo() {
	w.closeRepo()
	g := &w.git
	g.failure, g.failMsg = gitOK, ""
	if w.ws == nil || w.trust.ctx == nil || !w.gitReady {
		return
	}
	if err := w.gitEnv.err; err != nil {
		g.failure, g.failMsg = failureOf(err), gitMessage(err)
		if g.failure == gitTooOld {
			g.failMsg = w.gitEnv.bin.Version
		}
		return
	}
	g.opening = true
	gen, bin, root := g.gen, w.gitEnv.bin, w.ws.Root()
	ctx, id := w.trust.ctx, w.trust.id
	trasher, quarantine, stateDir := w.opts.Trasher, w.opts.Quarantine, w.stateDir()
	go func() {
		repo, err := bin.OpenTrusted(ctx, id)
		real, sub := "", "."
		if err == nil {
			if trasher != nil {
				repo.SetTrasher(trasher)
			}
			if quarantine != nil {
				repo.SetQuarantine(quarantine)
			}
			if stateDir != "" {
				repo.SetBackupDir(filepath.Join(stateDir, "discard"))
			}
			real = repo.Root()
			if rel, err := repo.Rel(root); err == nil {
				sub = rel
			}
		}
		w.update(func() {
			g := &w.git
			if gen != g.gen {
				return
			}
			g.opening = false
			if err != nil {
				g.failure, g.failMsg = failureOf(err), gitMessage(err)
				if g.failure != gitNotRepo {
					w.logf(outputGit, true, locales.OutputGitCommandFailed("open", g.failMsg))
				}
				return
			}
			g.wsRoot, g.real, g.sub = root, real, sub
			w.logf(outputGit, false, locales.OutputGitRepoOpened(real))
			w.setRepo(repo)
		})
	}()
}

// setRepo makes repo the folder's repository: its status refreshes as the
// folder or its Git directory change, and as the window gets the focus.
func (w *Workbench) setRepo(repo *gitx.Repo) {
	g := &w.git
	g.repo = repo
	g.ctx, g.cancel = context.WithCancel(w.trust.ctx)
	gen := g.gen
	g.sched = gitx.NewScheduler(func(ctx context.Context) {
		res := w.git.read(ctx, repo)
		if ctx.Err() != nil {
			return
		}
		w.update(func() {
			if gen == w.git.gen {
				w.applyStatus(res)
			}
		})
	})
	w.startGitPolling()
	w.watchGitDir(g.ctx, repo, g.sched)
	g.sched.Focused()
	w.loadComposer()
}

// closeRepo forgets the repository open, stopping what runs on it.
func (w *Workbench) closeRepo() {
	g := &w.git
	g.gen++
	w.gitForm = nil
	g.messages, g.amend, g.rollback = nil, nil, nil
	if g.sched != nil {
		g.sched.Close()
		g.sched = nil
	}
	if g.cancel != nil {
		g.cancel()
		g.cancel = nil
	}
	g.repo, g.opening, g.loaded, g.hasLast = nil, false, false, false
	g.operation, g.stashCount = gitx.OperationState{}, -1
	g.status, g.last, g.readErr = gitx.Status{}, gitx.Commit{}, ""
	g.revealChange, g.historyJump, g.historyJumpError = "", "", ""
	g.marks, g.dirs, g.byRel, g.rows = nil, nil, nil, nil
	g.conflictFiles, g.trackedFiles, g.untrackedFiles = nil, nil, nil
	g.staged, g.tracked, g.conflicts = 0, 0, 0
	g.headRead, g.head = false, ""
	g.pending = map[string]bool{}
	g.selectedFiles = nil
	g.changelists = changelistPanel{}
	g.busy, g.remote = false, nil
	g.conflictList.ScrollTo(0, ui.Start)
	g.trackedList.ScrollTo(0, ui.Start)
	g.untrackedList.ScrollTo(0, ui.Start)
	g.splitInit = false
	g.historyFilter, g.filterDialog, g.historyCursor, g.historyCancel = gitx.LogFilter{}, historyFilterDialog{}, nil, nil
	g.historyGen++
	g.history, g.historyGraph, g.graphRows = nil, nil, nil
	g.historyMore, g.historyLoaded, g.historyLoading, g.historyMoreBusy = false, false, false, false
	g.historyErr, g.historyKey = "", ""
	g.historyDirty.Store(false)
	g.logSelection.Clear()
	g.historyList.ScrollTo(0, ui.Start)
	g.detailGen++
	g.expandedHash, g.detailLoading, g.detailErr = "", false, ""
	g.details = nil
	g.graphSplitInit = false
	w.branches.open = false
	for _, t := range w.tabs {
		if t.st != nil {
			t.st.DiffBase = nil
		}
	}
}

// watchGitDir refreshes the status as the Git directory changes: HEAD,
// the index and the other files at the top of the worktree's own (GitDir),
// and the refs and packed-refs of the shared one (CommonDir), which differ
// in a linked worktree.
func (w *Workbench) watchGitDir(ctx context.Context, repo *gitx.Repo, s *gitx.Scheduler) {
	watch := w.opts.Watcher
	if watch == nil {
		return
	}
	type dirWatch struct {
		dir       string
		recursive bool
	}
	dirs := []dirWatch{{repo.GitDir(), false}, {filepath.Join(repo.CommonDir(), "refs"), true}}
	if repo.CommonDir() != repo.GitDir() {
		dirs = append(dirs, dirWatch{repo.CommonDir(), false})
	}
	for _, o := range dirs {
		go func() {
			wt, err := watch(ctx, o.dir, workspace.WatchOptions{Recursive: o.recursive})
			if err != nil {
				return
			}
			defer wt.Close()
			for {
				events, err := wt.Next(ctx)
				if err != nil {
					return
				}
				if w.git.autoWatch.Load() && slices.ContainsFunc(events, func(e workspace.WatchEvent) bool {
					return !strings.HasSuffix(e.Path, ".lock")
				}) {
					if slices.ContainsFunc(events, func(e workspace.WatchEvent) bool {
						if strings.HasSuffix(e.Path, ".lock") {
							return false
						}
						return filepath.Base(e.Path) != "index"
					}) {
						w.git.historyDirty.Store(true)
					}
					s.GitDirChanged()
				}
			}
		}()
	}
}

// gitWorkspaceChanged refreshes the status, after a while, as files of
// the folder change outside its Git directory, which watchGitDir follows.
func (w *Workbench) gitWorkspaceChanged(changes []workspace.Change) {
	g := &w.git
	if g.sched == nil || !w.set.GitAutoRefresh {
		return
	}
	gitDir := g.absPath(".git")
	if rel, err := filepath.Rel(g.real, g.repo.GitDir()); err == nil && filepath.IsLocal(rel) {
		gitDir = g.absPath(filepath.ToSlash(rel))
	}
	for _, ch := range changes {
		if ch.Op != workspace.Degraded && !inside(ch.Path, gitDir) {
			g.sched.WorkspaceChanged()
			return
		}
	}
}

// gitFocused refreshes the status as the window gets the focus.
func (w *Workbench) gitFocused() {
	if s := w.git.sched; s != nil && w.set.GitAutoRefresh {
		s.Focused()
	}
}

// refreshGit reads the status and commit history again now.
func (w *Workbench) refreshGit() {
	if s := w.git.sched; s != nil {
		w.git.historyDirty.Store(true)
		s.GitDirChanged()
		return
	}
	w.loadGitHistory(true)
}

// historyStatusKey identifies branch/head/upstream changes that invalidate
// the displayed commit graph.
func historyStatusKey(st gitx.Status) string {
	return st.Head + "\x00" + st.Branch + "\x00" + strconv.Itoa(st.Ahead) + "\x00" + strconv.Itoa(st.Behind)
}

// applyStatus shows a status read, unless a newer one shows already.
func (w *Workbench) applyStatus(res statusResult) {
	g := &w.git
	if res.seq < g.applied {
		return
	}
	g.applied = res.seq
	if res.err != nil {
		switch {
		case errors.Is(res.err, context.Canceled):
		case errors.Is(res.err, gitx.ErrNotRepo):
			w.closeRepo()
			g.failure = gitNotRepo
		default:
			g.readErr = gitMessage(res.err)
			w.logf(outputGit, true, locales.OutputGitCommandFailed("status", g.readErr))
		}
		return
	}
	g.readErr = ""
	g.status, g.loaded = res.st, true
	firstConflict := len(g.operation.Conflicts) == 0 && len(res.operation.Conflicts) > 0
	g.operation, g.stashCount = res.operation, res.stashCount
	if firstConflict && w.set.GitAutoOpenConflicts {
		w.openConflictList()
	}
	g.last, g.hasLast = res.last, res.lastErr == nil
	w.indexStatus()
	w.git.changelists.rebuildGroups(w.git.status.Files)
	w.syncChangelists(false)
	if !g.headRead || g.head != res.st.Head {
		g.headRead, g.head = true, res.st.Head
		for _, t := range w.tabs {
			w.loadBase(t)
		}
	}
	key := historyStatusKey(res.st)
	dirty := g.historyDirty.Swap(false)
	if (!g.historyLoaded && !g.historyLoading) || g.historyKey != key || dirty {
		g.historyKey = key
		w.loadGitHistory(true)
		w.refreshGitWorkbenches()
	}
	w.refreshDiffs()
}

// loadGitHistory reads a page of commits in the background. When reset is
// true, it reloads from the top; otherwise it appends the next page.
func (w *Workbench) loadGitHistory(reset bool) {
	g := &w.git
	repo, gen, ctx := g.repo, g.gen, g.ctx
	if repo == nil || ctx == nil {
		return
	}
	if !reset && (g.historyLoading || g.historyMoreBusy || !g.historyMore) {
		return
	}
	g.historyGen++
	hGen := g.historyGen
	scope := g.historyScope
	if g.historyCancel != nil {
		g.historyCancel()
	}
	queryCtx, cancel := context.WithCancel(ctx)
	g.historyCancel = cancel
	opts := gitx.LogOptions{Scope: scope, Limit: w.set.GitLogPageSize, Filter: g.historyFilter}
	if reset {
		g.historyJump, g.historyJumpError = "", ""
		g.historyLoading = true
		g.historyMoreBusy = false
		g.historyErr = ""
		g.historyCursor = nil
	} else {
		g.historyMoreBusy = true
		opts.Cursor = g.historyCursor
	}
	go func() {
		defer cancel()
		res, err := repo.Log(queryCtx, opts)
		w.update(func() {
			g := &w.git
			if gen != g.gen || hGen != g.historyGen {
				return
			}
			g.historyLoading = false
			g.historyMoreBusy = false
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				g.historyJump = ""
				g.historyErr = shortMessage(err)
				w.logf(outputGit, true, locales.OutputGitCommandFailed("log", gitMessage(err)))
				return
			}
			g.historyCancel = nil
			g.historyErr = ""
			g.historyLoaded = true
			if reset {
				g.history = nil
				g.historyGraph = nil
				g.graphState = gitx.GraphState{}
			}
			g.history = append(g.history, res.Commits...)
			g.historyMore, g.historyCursor = res.HasMore, res.Next
			if !historyRowsFiltered(opts.Filter) {
				added, next := g.graphState.Append(res.Commits)
				g.historyGraph = append(g.historyGraph, added...)
				g.graphState = next
			}
			if g.expandedHash != "" && !slices.ContainsFunc(g.history, func(c gitx.LogCommit) bool {
				return c.Hash == g.expandedHash
			}) {
				g.expandedHash = ""
				g.detailLoading = false
				g.detailErr = ""
			}
			w.rebuildGraphRows()
			w.continueLogJump()
		})
	}()
}

// toggleHistoryScope switches between showing all branches and only HEAD.
func (w *Workbench) toggleHistoryScope() {
	g := &w.git
	if g.historyScope == gitx.LogAll {
		g.historyScope = gitx.LogHead
	} else {
		g.historyScope = gitx.LogAll
	}
	g.historyFilter.Branches = nil
	w.reloadHistorySelection()
}

// locateHeadCommit scrolls the history graph to the current HEAD commit.
func (w *Workbench) locateHeadCommit() {
	g := &w.git
	for i, r := range g.graphRows {
		if r.kind == graphRowCommit && r.commitIdx < len(g.history) && g.history[r.commitIdx].IsHead {
			g.historyList.ScrollTo(i, ui.Start)
			return
		}
	}
	if len(g.graphRows) > 0 {
		g.historyList.ScrollTo(0, ui.Start)
	}
}

// toggleCommitExpand expands or collapses the commit's inline detail drawer,
// fetching changed files in the background on first expansion.
func (w *Workbench) toggleCommitExpand(hash string) {
	g := &w.git
	if hash == "" {
		return
	}
	if g.expandedHash == hash {
		g.expandedHash = ""
		g.detailLoading = false
		g.detailErr = ""
		w.rebuildGraphRows()
		return
	}
	g.expandedHash = hash
	g.detailErr = ""
	if g.details != nil {
		if _, ok := g.details[hash]; ok {
			g.detailLoading = false
			w.rebuildGraphRows()
			return
		}
	}
	repo, gen, ctx := g.repo, g.gen, g.ctx
	if repo == nil || ctx == nil {
		w.rebuildGraphRows()
		return
	}
	g.detailLoading = true
	g.detailGen++
	dGen := g.detailGen
	w.rebuildGraphRows()
	go func() {
		detail, err := repo.CommitDetailsLimit(ctx, hash, commitDetailFileLimit)
		w.update(func() {
			g := &w.git
			if gen != g.gen || dGen != g.detailGen || g.expandedHash != hash {
				return
			}
			g.detailLoading = false
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				g.detailErr = shortMessage(err)
				w.rebuildGraphRows()
				return
			}
			if g.details == nil {
				g.details = make(map[string]gitx.CommitDetail)
			}
			g.details[hash] = detail
			g.detailErr = ""
			w.rebuildGraphRows()
		})
	}()
}

// rebuildGraphRows builds the flattened row slice for the Git history list,
// interleaving expanded commit metadata and changed files right beneath the
// expanded commit row.
func (w *Workbench) rebuildGraphRows() {
	g := &w.git
	rows := g.graphRows[:0]
	for i, c := range g.history {
		rows = append(rows, gitGraphRow{
			kind:      graphRowCommit,
			commitIdx: i,
			hash:      c.Hash,
		})
		if g.expandedHash == c.Hash {
			switch {
			case g.detailLoading:
				rows = append(rows, gitGraphRow{kind: graphRowDetailLoading, commitIdx: i, hash: c.Hash})
			case g.detailErr != "":
				rows = append(rows, gitGraphRow{kind: graphRowDetailError, commitIdx: i, hash: c.Hash})
			case g.details != nil:
				if d, ok := g.details[c.Hash]; ok {
					rows = append(rows, gitGraphRow{kind: graphRowDetailMeta, commitIdx: i, hash: c.Hash})
					for _, f := range d.Files {
						rows = append(rows, gitGraphRow{
							kind:      graphRowDetailFile,
							commitIdx: i,
							hash:      c.Hash,
							file:      f,
						})
					}
				}
			}
		}
	}
	if g.historyMore {
		rows = append(rows, gitGraphRow{kind: graphRowLoadMore})
	}
	g.graphRows = rows
}

// markOf is how f changed, by its letter: M, A, D, R, U (untracked) or !
// (conflicting).
func markOf(f gitx.FileStatus) gitMark {
	switch {
	case f.Conflict:
		return gitMark{markConflict, "!"}
	case f.Index == '?':
		return gitMark{markAdded, "U"}
	}
	code := f.Worktree
	if code == '.' || f.Index == 'A' || f.Index == 'R' || f.Index == 'C' {
		code = f.Index
	}
	switch code {
	case 'A':
		return gitMark{markAdded, "A"}
	case 'D':
		return gitMark{markDeleted, "D"}
	case 'R', 'C':
		return gitMark{markModified, "R"}
	}
	return gitMark{markModified, "M"}
}

// checkOf is the check box of f: checked once staged, mixed while some of
// its changes are, unchecked for an untracked or conflicting file.
func checkOf(f gitx.FileStatus) ui.CheckState {
	if f.Conflict || f.Index == '?' {
		return ui.CheckOff
	}
	staged, unstaged := f.Index != '.', f.Worktree != '.'
	switch {
	case staged && unstaged:
		return ui.CheckMixed
	case staged:
		return ui.CheckOn
	}
	return ui.CheckOff
}

// indexStatus makes what the views show of the status: the marks of the
// files and folders, and the rows of the Git view.
func (w *Workbench) indexStatus() {
	g := &w.git
	files := slices.Clone(g.status.Files)
	slices.SortFunc(files, func(a, b gitx.FileStatus) int { return strings.Compare(a.Path, b.Path) })
	g.marks = make(map[string]gitMark, len(files))
	g.dirs = map[string]markKind{}
	g.byRel = make(map[string]gitx.FileStatus, len(files))
	g.staged, g.tracked, g.conflicts = 0, 0, 0
	g.conflictFiles = g.conflictFiles[:0]
	g.trackedFiles = g.trackedFiles[:0]
	g.untrackedFiles = g.untrackedFiles[:0]
	var conflicts, tracked, untracked []gitRow
	for _, f := range files {
		m := markOf(f)
		abs := g.absPath(f.Path)
		g.marks[abs] = m
		g.byRel[f.Path] = f
		for d := filepath.Dir(abs); inside(d, g.wsRoot) && d != g.wsRoot; d = filepath.Dir(d) {
			switch old, ok := g.dirs[d]; {
			case !ok, old == m.kind:
				g.dirs[d] = m.kind
			case old == markConflict:
			case m.kind == markConflict:
				g.dirs[d] = markConflict
			default:
				g.dirs[d] = markModified
			}
		}
		switch {
		case f.Conflict:
			g.conflicts++
			g.conflictFiles = append(g.conflictFiles, f)
			conflicts = append(conflicts, gitRow{file: f})
		case f.Index == '?':
			g.untrackedFiles = append(g.untrackedFiles, f)
			untracked = append(untracked, gitRow{file: f})
		default:
			g.tracked++
			if f.Index != '.' {
				g.staged++
			}
			g.trackedFiles = append(g.trackedFiles, f)
			tracked = append(tracked, gitRow{file: f})
		}
	}
	maps.DeleteFunc(g.selectedFiles, func(path string, _ bool) bool {
		f, ok := g.byRel[path]
		return !ok || f.Conflict
	})
	g.rows = g.rows[:0]
	for _, grp := range []struct {
		title    string
		conflict bool
		rows     []gitRow
	}{
		{locales.GitGroupConflicts(), true, conflicts},
		{locales.GitGroupTracked(), false, tracked},
		{locales.GitGroupUntracked(), false, untracked},
	} {
		if len(grp.rows) > 0 {
			g.rows = append(g.rows, gitRow{group: grp.title, conflict: grp.conflict})
			g.rows = append(g.rows, grp.rows...)
		}
	}
}

// gitWrite runs op on the repository in the background, then reads the
// status again and shows it, done having seen op's error first.
func (w *Workbench) gitWrite(op func(ctx context.Context, r *gitx.Repo) error, done func(err error)) {
	g := &w.git
	repo, gen, ctx := g.repo, g.gen, g.ctx
	if repo == nil {
		return
	}
	go func() {
		err := op(ctx, repo)
		res := w.git.read(ctx, repo)
		w.update(func() {
			if gen != w.git.gen {
				return
			}
			if done != nil {
				done(err)
			}
			w.applyStatus(res)
		})
	}()
}

// gitFailed tells of a Git command's failure: op, "push", "pull" or
// "fetch", names a command that may need credentials, which the user can
// run in a terminal.
func (w *Workbench) gitFailed(err error, op string) {
	if err != nil && !errors.Is(err, context.Canceled) {
		cmd := op
		if cmd == "" {
			cmd = "command"
		}
		w.logf(outputGit, true, locales.OutputGitCommandFailed(cmd, gitMessage(err)))
	}
	switch {
	case err == nil, errors.Is(err, context.Canceled):
	case errors.Is(err, gitx.ErrLocked):
		w.toast(locales.GitLocked())
	case errors.Is(err, gitx.ErrAuthRequired) && (op == "push" || op == "pull" || op == "fetch"):
		w.authNeeded(err)
	case errors.Is(err, gitx.ErrPushed):
		w.toast(locales.GitUndoPushed())
	default:
		w.toast(locales.GitFailed(shortMessage(err)))
	}
}

// authNeeded offers to run a remote command needing credentials in an
// integrated terminal: writes the command without pressing Enter so the
// user can inspect and confirm it.
func (w *Workbench) authNeeded(err error) {
	if w.git.repo == nil {
		return
	}
	dir := w.git.repo.Root()
	win, unix := gitx.AuthRetryCommand(err, true), gitx.AuthRetryCommand(err, false)
	if win == "" && unix == "" {
		w.toast(locales.GitAuthRequired())
		return
	}
	w.toastAction(locales.GitAuthRequired(), locales.GitRunInTerminal(), func() {
		// Format for the interpreter actually started by the terminal service.
		s := w.newTerminal(dir)
		s.gitRetry = func(shell string) {
			name := strings.TrimSuffix(strings.ToLower(filepath.Base(shell)), ".exe")
			switch name {
			case "pwsh", "powershell":
				s.term.Send([]byte(win))
			case "sh", "bash", "zsh", "dash", "ash", "ksh":
				s.term.Send([]byte(unix))
			default:
				w.confirmGit(locales.GitCopyCommand(), unix, false, func() { w.services.WriteClipboard(unix) })
			}
		}
		w.bottomOpen, w.section, w.term.focus, w.term.active = true, sectionTerminal, true, s.id
	})
}

// shellLine is argv as a line of a shell of goos, quoted where needed.
func shellLine(argv []string, goos string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		switch {
		case a != "" && !strings.ContainsAny(a, " \t\n\"'\\$`&|;<>()*?[]{}!#~"):
			parts[i] = a
		case goos == "windows":
			parts[i] = `"` + strings.ReplaceAll(a, `"`, `\"`) + `"`
		default:
			parts[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
	}
	return strings.Join(parts, " ")
}

// setFileStage changes the Git index independently of commit selection.
func (w *Workbench) setFileStage(f gitx.FileStatus, unstage bool) {
	g := &w.git
	if g.repo == nil || g.busy || g.pending[f.Path] {
		return
	}
	paths := []string{f.Path}
	if unstage && f.OrigPath != "" {
		paths = append(paths, f.OrigPath)
	}
	g.pending[f.Path] = true
	if unstage {
		w.logf(outputGit, false, locales.OutputGitCommand("reset HEAD -- "+f.Path))
	} else {
		w.logf(outputGit, false, locales.OutputGitCommand("add -- "+f.Path))
	}
	w.gitWrite(func(ctx context.Context, r *gitx.Repo) error {
		if unstage {
			return r.Unstage(ctx, paths...)
		}
		return r.Stage(ctx, paths...)
	}, func(err error) {
		delete(w.git.pending, f.Path)
		op := "stage"
		if unstage {
			op = "unstage"
		}
		w.gitFailed(err, op)
	})
}

// allStaged tells whether every change but the conflicts is staged, which
// makes the summary's button unstage them all.
func (g *gitState) allStaged() bool {
	for _, f := range g.status.Files {
		if !f.Conflict && checkOf(f) != ui.CheckOn {
			return false
		}
	}
	return len(g.status.Files) > g.conflicts
}

// stageAll stages every change but the conflicts, or unstages them all
// once they are.
func (w *Workbench) stageAll() {
	g := &w.git
	if g.repo == nil || g.busy {
		return
	}
	unstage := g.allStaged()
	var paths []string
	for _, f := range g.status.Files {
		if f.Conflict {
			continue
		}
		paths = append(paths, f.Path)
		if unstage && f.OrigPath != "" {
			paths = append(paths, f.OrigPath)
		}
	}
	if len(paths) == 0 {
		return
	}
	g.busy = true
	if unstage {
		w.logf(outputGit, false, locales.OutputGitCommand("reset HEAD -- ."))
	} else {
		w.logf(outputGit, false, locales.OutputGitCommand("add --all"))
	}
	w.gitWrite(func(ctx context.Context, r *gitx.Repo) error {
		if unstage {
			return r.Unstage(ctx, paths...)
		}
		return r.Stage(ctx, paths...)
	}, func(err error) {
		w.git.busy = false
		op := "stage"
		if unstage {
			op = "unstage"
		}
		w.gitFailed(err, op)
	})
}

// askDiscard asks whether to discard the changes of files, by their paths
// in the repository.
func (w *Workbench) askDiscard(files []string) {
	if len(files) == 0 || w.git.repo == nil {
		return
	}
	title := locales.GitDiscardMany(len(files))
	if len(files) == 1 {
		title = locales.GitDiscardOne(filepath.Base(files[0]))
	}
	w.ask = &askRequest{
		title: title, body: locales.GitDiscardHint(), confirm: locales.GitDiscardConfirm(), danger: true,
		do: func() { w.discard(files) }, open: true,
	}
}

// discard discards the changes of files, backed up first, and offers to
// undo it for a while.
func (w *Workbench) discard(files []string) {
	g := &w.git
	if g.repo == nil || g.busy {
		return
	}
	g.busy = true
	w.logf(outputGit, false, locales.OutputGitDiscard(strings.Join(files, ", ")))
	var undo gitx.Undo
	w.gitWrite(func(ctx context.Context, r *gitx.Repo) error {
		u, err := r.Discard(ctx, files...)
		undo = u
		return err
	}, func(err error) {
		w.git.busy = false
		for _, f := range files {
			if t := w.tabFor(w.git.absPath(f)); t != nil {
				w.check(t)
			}
		}
		if err != nil {
			if !undo.Empty() {
				w.logf(outputGit, true, locales.OutputGitCommandFailed("discard", gitMessage(err)))
				w.toastAction(locales.GitDiscardPartial(shortMessage(err)), locales.GitRecoveryTitle(), w.gitRecoveryAction())
			} else {
				w.gitFailed(err, "discard")
			}
			return
		}
		if undo.Empty() {
			// Only untracked files, which went to the trash.
			w.toast(locales.GitDiscarded(len(files)))
			return
		}
		gen := w.git.gen
		w.toastAction(locales.GitDiscarded(len(files)), locales.ActionUndo(), func() {
			if gen == w.git.gen {
				w.restore(undo)
			}
		})
	})
}

// restore undoes a discard in the background.
func (w *Workbench) restore(undo gitx.Undo) {
	gen, ctx := w.git.gen, w.git.ctx
	go func() {
		err := undo.RestoreContext(ctx)
		w.update(func() {
			if gen != w.git.gen {
				return
			}
			if err != nil {
				w.logf(outputGit, true, locales.OutputGitCommandFailed("restore", gitMessage(err)))
				w.toastAction(locales.GitRestoreFailed(shortMessage(err)), locales.GitRecoveryTitle(), w.gitRecoveryAction())
			} else {
				w.logf(outputGit, false, locales.OutputGitCommand("restore"))
				w.toast(locales.GitRestored())
			}
			w.refreshGit()
		})
	}()
}

// commitMode is how the commit box commits.
type commitMode int

const (
	commitPlain commitMode = iota
	commitAndPush
	commitAmend
	commitSignoff
)

// commitScope identifies the source of a commit independently of its options.
type commitScope int

const (
	commitSelection commitScope = iota
	commitIndex
)

func (w *Workbench) commit(scope commitScope, mode commitMode) {
	g := &w.git
	if g.repo == nil || g.commitBlocked() != "" {
		w.showView(viewGit)
		return
	}
	msg := g.msg
	if strings.TrimSpace(msg) == "" {
		w.showView(viewGit)
		g.focusMsg = true
		w.toast(locales.GitCommitNeedsMessage())
		return
	}
	o := gitx.CommitOptions{Amend: mode == commitAmend, Signoff: mode == commitSignoff}
	var paths []string
	if scope == commitSelection {
		paths = slices.Sorted(maps.Keys(g.selectedFiles))
		if len(paths) == 0 {
			w.showView(viewGit)
			w.toast(locales.GitSelectFilesToCommit())
			return
		}
	} else if g.staged == 0 && !o.Amend {
		w.toast(locales.GitNothingToCommit())
		return
	}
	repo := g.repo
	submit := func(o gitx.CommitOptions) {
		if w.git.repo == repo && !w.git.busy {
			w.submitCommit(scope, mode, msg, paths, o)
		}
	}
	if o.Amend {
		gitReadUI(w, func(ctx context.Context, r *gitx.Repo) (gitx.AmendPreview, error) { return r.PreviewAmend(ctx) }, func(p gitx.AmendPreview) {
			o.AmendHead, o.AllowPushed = p.Head, p.Pushed
			if p.Pushed {
				w.confirmGit(locales.GitAmend(), p.Head+"\n"+locales.GitAmendPublished(), true, func() { submit(o) })
				return
			}
			submit(o)
		})
		return
	}
	submit(o)
}
func (w *Workbench) submitCommit(scope commitScope, mode commitMode, msg string, paths []string, o gitx.CommitOptions) {
	g := &w.git
	g.busy = true
	w.logf(outputGit, false, locales.OutputGitCommand("commit"))
	w.gitWrite(func(ctx context.Context, r *gitx.Repo) error {
		if scope == commitSelection {
			return r.CommitFiles(ctx, paths, msg, o)
		}
		return r.Commit(ctx, msg, o)
	}, func(err error) {
		w.git.busy = false
		if err != nil {
			w.commitFailure(err)
			return
		}
		for _, path := range paths {
			delete(w.git.selectedFiles, path)
		}
		w.recordComposerMessage(msg, true)
		if w.set.GitAfterCommit == "log" {
			w.showGitLog()
		}
		subject, _, _ := strings.Cut(strings.TrimSpace(msg), "\n")
		w.toast(locales.GitCommitDone(subject))
		if mode == commitAndPush {
			w.pushAfterCommit()
		}
	})
}

// undoCommit undoes the last commit, keeping its changes staged, unless
// it is pushed.
func (w *Workbench) undoCommit() {
	g := &w.git
	if g.repo == nil || g.busy || !g.hasLast {
		return
	}
	last := g.last
	gitReadUI(w, func(ctx context.Context, r *gitx.Repo) (gitx.CommitDetail, error) {
		return r.CommitDetailsLimit(ctx, last.Hash, 1)
	}, func(d gitx.CommitDetail) {
		w.askUndoCommit(d.Hash, d.Subject, d.Parents)
	})
}
func (w *Workbench) askUndoCommit(hash, subject string, parents []string) {
	if len(parents) == 0 {
		return
	}
	repo := w.git.repo
	w.confirmGit(locales.GitUndoCommitLabel(), subject+"\n"+hash+" → "+parents[0], true, func() {
		if w.git.repo == repo && !w.git.busy {
			w.undoCommitAt(hash, subject)
		}
	})
}
func (w *Workbench) undoCommitAt(hash, subject string) {
	g := &w.git
	g.busy = true
	w.logf(outputGit, false, locales.OutputGitCommand("reset --soft HEAD~1"))
	w.gitWrite(func(ctx context.Context, r *gitx.Repo) error {
		return r.UndoLastCommitAt(ctx, hash)
	}, func(err error) {
		w.git.busy = false
		if err != nil {
			w.gitFailed(err, "reset")
			return
		}
		if strings.TrimSpace(w.git.msg) == "" {
			w.setComposerDraft(subject)
		}
		w.toast(locales.GitUndoDone())
	})
}

// runRemote pushes, pulls, fetches or syncs in the background, showing
// its progress in the branch card until it is done or canceled.
func (w *Workbench) runRemote(kind remoteKind) {
	if kind == remoteFetch {
		w.fetchForm("")
		return
	}
	if kind == remotePush {
		w.openPushForm("")
		return
	}
	if kind == remotePull {
		w.pullForm("", false)
		return
	}
	g := &w.git
	if g.repo == nil || g.remote != nil {
		return
	}
	ctx, cancel := context.WithCancel(g.ctx)
	op := &remoteOp{kind: kind, cancel: cancel}
	g.remote = op
	remoteCmd := "push"
	switch kind {
	case remotePull:
		remoteCmd = "pull"
	case remoteFetch:
		remoteCmd = "fetch"
	case remoteSync:
		remoteCmd = "fetch && pull"
	}
	w.logf(outputGit, false, locales.OutputGitCommand(remoteCmd))
	var last time.Time
	progress := func(line string) {
		if time.Since(last) < progressInterval {
			return
		}
		last = time.Now()
		w.update(func() {
			if w.git.remote == op {
				op.progress = line
			}
		})
	}
	failed := ""
	w.gitWrite(func(_ context.Context, r *gitx.Repo) error {
		o := gitx.RemoteOptions{}
		switch kind {
		case remotePush:
			failed = "push"
			return r.Push(ctx, o, progress)
		case remotePull:
			failed = "pull"
			return r.Pull(ctx, o, progress)
		case remoteFetch:
			failed = "fetch"
			return r.Fetch(ctx, o, progress)
		}
		failed = "fetch"
		if err := r.Fetch(ctx, o, progress); err != nil {
			return err
		}
		failed = "pull"
		return r.Pull(ctx, o, progress)
	}, func(err error) {
		if w.git.remote == op {
			w.git.remote = nil
		}
		cancel()
		if err != nil {
			w.gitFailed(err, failed)
			return
		}
		w.git.historyDirty.Store(true)
		w.toast(remoteDone(kind))
	})
}

// remoteDone is the toast of an exchange with the remote done.
func remoteDone(kind remoteKind) string {
	switch kind {
	case remotePull:
		return locales.GitPullDone()
	case remoteFetch:
		return locales.GitFetchDone()
	case remoteSync:
		return locales.GitSyncDone()
	}
	return locales.GitPushDone()
}

// remoteRunning is the branch card's text while an exchange starts.
func remoteRunning(kind remoteKind) string {
	switch kind {
	case remotePull:
		return locales.GitPulling()
	case remoteFetch:
		return locales.GitFetching()
	case remoteSync:
		return locales.GitSyncing()
	}
	return locales.GitPushing()
}

// cancelRemote stops the exchange with the remote under way.
func (w *Workbench) cancelRemote() {
	if op := w.git.remote; op != nil {
		op.cancel()
	}
}

// initRepo makes the folder open a Git repository.
func (w *Workbench) initRepo() {
	g := &w.git
	if w.ws == nil || w.trust.ctx == nil || !w.gitReady || g.busy || w.gitEnv.err != nil {
		return
	}
	g.busy = true
	w.logf(outputGit, false, locales.OutputGitCommand("init"))
	bin, gen := w.gitEnv.bin, g.gen
	ctx, id := w.trust.ctx, w.trust.id
	go func() {
		next, err := bin.InitTrusted(ctx, id)
		w.update(func() {
			if gen != w.git.gen {
				return
			}
			w.git.busy = false
			if err != nil {
				w.gitFailed(err, "init")
				return
			}
			w.saveWorkspaceTrust(next)
		})
	}()
}

// openGitDownload opens Git's download page in the browser.
func (w *Workbench) openGitDownload() {
	go func() { _ = mygo.Shell.OpenExternal(gitDownloadURL) }()
}

// openGitPathSetting opens the settings page at Git's path.
func (w *Workbench) openGitPathSetting() {
	w.openSettingsPage()
	w.page.cat, w.page.filter = catGit, ""
}

func (w *Workbench) startGitPolling() {
	g := &w.git
	g.autoWatch.Store(w.set.GitAutoRefresh)
	if g.pollCancel != nil {
		g.pollCancel()
		g.pollCancel = nil
	}
	if g.ctx == nil || g.repo == nil || !w.set.GitAutoRefresh {
		return
	}
	ctx, cancel := context.WithCancel(g.ctx)
	g.pollCancel = cancel
	gen := g.gen
	interval := time.Duration(max(1, w.set.GitRefreshIntervalSec)) * time.Second
	go func() {
		timer := time.NewTicker(interval)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				w.updateLive(func() {
					if ctx.Err() == nil && g.gen == gen && w.leftOpen && w.view == viewGit && g.sched != nil {
						g.sched.Focused()
					}
				})
			}
		}
	}()
}
