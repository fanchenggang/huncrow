package app

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/Licoy/huncrow/internal/document"
	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/locales"
)

// diffMode is what a diff tab compares.
type diffMode int

const (
	// diffWorking compares HEAD with the working tree, or the editor's
	// text while the file is open.
	diffWorking diffMode = iota
	// diffStaged compares HEAD with the index.
	diffStaged
	// diffDisk compares the file on disk with the editor's text, as the
	// file changed on disk while edited.
	diffDisk
	// diffCommit compares a historical commit against its first parent.
	diffCommit
	diffRange
)

// diffPrefix starts the paths of diff tabs, which no file has.
const diffPrefix = "\x00diff"

var errDiffPatchEncoding = errors.New("diff patch contains bytes that are not UTF-8")

// diffDoc is what a diff tab compares, and its viewer's state.
type diffDoc struct {
	origin string
	files  []gitx.CommitFile
	mode   diffMode
	// file is the file compared, as the workbench names it.
	file string
	// Commit metadata for diffCommit tabs.
	commitHash  string
	commitShort string
	parentHash  string
	relPath     string
	origPath    string
	fileStatus  byte
	st          *editor.DiffState
	err         string
	// notText tells that a side is not text, which the viewer cannot
	// show.
	notText bool
	gen     uint64
	// goLine is the line of the new side whose change to go to once the
	// diff is made, -1 for none.
	goLine int
	// linked is the source editor, including when the viewer shows its snapshot.
	linked *editor.Buffer

	// The whitespace projection is a read-only snapshot. Keep its source
	// buffer and version separate from the viewer's detached buffers.
	ignoreWhitespace bool
	sourceVersion    uint64
	projecting       bool
	cancel           context.CancelFunc
	patch            *gitx.DiffFile
	fullPatch        bool
	viewport         ui.Handle
}

// diffPath is the path of the diff tab comparing file by mode.
func diffPath(mode diffMode, file string) string {
	return diffPrefix + strconv.Itoa(int(mode)) + "\x00" + file
}

// commitDiffPath is the path of the diff tab showing file in commitHash.
func commitDiffPath(commitHash, relPath string) string {
	return diffPrefix + strconv.Itoa(int(diffCommit)) + "\x00" + commitHash + "\x00" + relPath
}

// diffName is the name of a diff tab.
func diffName(mode diffMode, file string) string {
	name := filepath.Base(file)
	switch mode {
	case diffStaged:
		return locales.DiffStaged(name)
	case diffDisk:
		return locales.DiffDisk(name)
	}
	return locales.DiffWorking(name)
}

// diffTabName is the title of the diff tab d.
func diffTabName(d *diffDoc) string {
	if d == nil {
		return ""
	}
	if d.mode == diffCommit || d.mode == diffRange {
		return locales.DiffCommit(filepath.Base(d.file), d.commitShort)
	}
	return diffName(d.mode, d.file)
}

// blobText is the text of a version of the file name as Git holds it,
// decoded as the file loads (fallback is the encoding of text that is not
// UTF-8): its lines ended by line feeds, as the editor holds it; false for
// bytes that are not text, or too large to compare.
func blobText(name string, b []byte, fallback document.Encoding) (string, bool) {
	doc, err := document.Decode(name, b, document.LoadOptions{Fallback: fallback})
	if err != nil || doc.Kind != document.Text {
		return "", false
	}
	return doc.Text, true
}

// openDiff shows the diff of file by mode in a tab, going to the change at
// line of its new side (the first change for 0).
func (w *Workbench) openDiff(mode diffMode, file string, line int) {
	path := diffPath(mode, file)
	d := &diffDoc{mode: mode, file: file, goLine: line}
	w.openDiffDoc(path, d)
}

// openCommitDiff shows a file's diff for a historical commit in a read-only
// diff tab, comparing its first parent (if any) with the commit.
func (w *Workbench) openCommitDiff(detail gitx.CommitDetail, file gitx.CommitFile) {
	if detail.Hash == "" || file.Path == "" {
		return
	}
	parent := ""
	if len(detail.Parents) > 0 {
		parent = detail.Parents[0]
	}
	w.openRevisionDiff(diffCommit, parent, detail.Hash, detail.Short, file)
}

// revisionFileGroup preserves the list's order and rename metadata.
func revisionFileGroup(changes []gitx.FileChange) []gitx.CommitFile {
	files := make([]gitx.CommitFile, len(changes))
	for i, change := range changes {
		files[i] = change.CommitFile
	}
	return files
}

func (w *Workbench) openRevisionDiff(mode diffMode, from, to, caption string, file gitx.CommitFile, files ...gitx.CommitFile) {
	w.openRevisionDiffAt(mode, from, to, caption, file, 0, files)
}
func (w *Workbench) openRevisionDiffAt(mode diffMode, from, to, caption string, file gitx.CommitFile, line int, files []gitx.CommitFile) {
	abs := w.git.absPath(file.Path)
	d := &diffDoc{
		mode:        mode,
		file:        abs,
		commitHash:  to,
		commitShort: caption,
		parentHash:  from,
		relPath:     file.Path,
		origPath:    file.OrigPath,
		fileStatus:  file.Status,
		goLine:      line,
		files:       files,
	}
	w.openDiffDoc(commitDiffPath(strconv.Itoa(int(mode))+"\x00"+from+"\x00"+to, file.Path), d)
}

func (w *Workbench) openDiffDoc(path string, d *diffDoc) {
	if source := w.activeTab(); source != nil && source.path != path {
		d.origin = source.path
		if source.review != nil || source.commit != nil {
			source.preview = false
		}
		if prior := source.diff; prior != nil && prior.mode == d.mode && prior.commitHash == d.commitHash && prior.parentHash == d.parentHash {
			d.origin = prior.origin
			if d.files == nil {
				d.files = prior.files
			}
		}
	}
	if t := w.tabFor(path); t != nil {
		t.diff.goLine = d.goLine
		if d.files != nil {
			t.diff.files = d.files
		}
		if d.origin != "" {
			t.diff.origin = d.origin
		}
		w.activate(t.id, true)
		return
	}
	w.nav.Visit(w.place())
	t := w.insertDocTab(docTab{group: w.activeGroup, path: path, kind: kindDiff, preview: true, diff: d})
	w.loadDiff(t)
	if d.mode == diffCommit && d.files == nil {
		use := func(detail gitx.CommitDetail) {
			if !w.hasTab(t) || t.diff != d || d.files != nil {
				return
			}
			for _, group := range detail.ParentGroups {
				if group.Parent.Hash == d.parentHash {
					for _, f := range group.Files {
						d.files = append(d.files, f.CommitFile)
					}
					break
				}
			}
		}
		if detail, ok := w.git.details[d.commitHash]; ok {
			use(detail)
		} else {
			gitReadUI(w, func(ctx context.Context, r *gitx.Repo) (gitx.CommitDetail, error) {
				return r.CommitDetailsLimit(ctx, d.commitHash, commitDetailFileLimit)
			}, use)
		}
	}
}

func (w *Workbench) leaveReadOnlyDiff() {
	t := w.activeTab()
	if t == nil || t.diff == nil || t.diff.st != nil && t.diff.st.Editable {
		return
	}
	origin := t.diff.origin
	if prev := w.tabFor(origin); prev != nil && prev != t {
		w.activate(prev.id, true)
		return
	}
	if origin != "" && !strings.HasPrefix(origin, "\x00") {
		w.openFile(origin, true)
		return
	}
	w.showGitLog()
}

// diffSides is the texts a diff compares, as read in the background: a
// nil New takes the editor's buffer.
type diffSides struct {
	old, new string
	editor   bool
	notText  bool
	err      error
	patch    *gitx.DiffFile
}

// loadDiff reads the texts t compares in the background, and shows them:
// its viewer keeps its place, as they are read again.
func (w *Workbench) loadDiff(t *docTab) {
	d := t.diff
	w.gen++
	gen := w.gen
	d.gen = gen
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
	ignoreWhitespace := d.ignoreWhitespace && w.git.repo != nil
	d.projecting = ignoreWhitespace
	var buf *editor.Buffer
	diskFile := document.File{Path: d.file, Workspace: w.ws}
	if ft := w.tabFor(d.file); ft != nil && ft.kind == kindText && ft.st != nil {
		buf = ft.st.Buffer
		if d.mode == diffDisk {
			diskFile = ft.documentFile()
		}
	}
	repo := w.git.repo
	rel, inRepo := w.git.relPath(d.file)
	mode, file := d.mode, d.file
	commitHash, parentHash, commitRel, commitOrig, fileStatus := d.commitHash, d.parentHash, d.relPath, d.origPath, d.fileStatus
	if mode == diffDisk && buf == nil {
		d.err, d.projecting = locales.FileReadMissing(), false
		return
	}
	var source editor.Snapshot
	if buf != nil {
		source = buf.Snapshot()
	}
	ctx := w.git.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithCancel(ctx)
	d.cancel = cancel
	full := d.fullPatch
	fallback := w.fallbackEncoding()
	go func() {
		defer cancel()
		var s diffSides
		var parsed *gitx.DiffFile
		if repo != nil && inRepo && mode != diffDisk {
			q := gitx.DiffQuery{Scope: "working", Path: rel, IgnoreWhitespace: ignoreWhitespace, FullContext: full}
			switch mode {
			case diffCommit:
				q.Scope, q.Path, q.OrigPath, q.From, q.To = "commit", commitRel, commitOrig, parentHash, commitHash
			case diffRange:
				q.Scope, q.Path, q.OrigPath, q.From, q.To = "range", commitRel, commitOrig, parentHash, commitHash
			case diffStaged:
				q.Scope = "staged"
			}
			f, err := repo.ReadDiff(ctx, q)
			s.err = err
			if err == nil {
				parsed = &f
				live := mode == diffWorking && buf != nil
				switch {
				case live && !f.Gitlink && f.OldSize > gitx.DiffFileMaxBytes:
					actual, err := repo.DiffBlobBuffer(ctx, "HEAD", rel, source.String(), ignoreWhitespace, full)
					s.editor, s.patch, s.err, s.notText = true, &actual, err, actual.Binary
				case mode == diffRange || f.Gitlink || !live && (f.TruncatedReason != "" || f.OldSize > gitx.DiffFileMaxBytes || f.NewSize > gitx.DiffFileMaxBytes):
					s.patch, s.notText = &f, f.Binary
				}
			}
		}
		blobAt := func(rev, repoRel string) string {
			if repo == nil || repoRel == "" || s.err != nil || s.notText {
				return ""
			}
			b, err := repo.ShowLimited(ctx, rev, repoRel, gitx.DiffFileMaxBytes)
			if err != nil {
				if !errors.Is(err, fs.ErrNotExist) {
					s.err = err
				}
				return ""
			}
			text, ok := blobText(file, b, fallback)
			s.notText = s.notText || !ok
			return text
		}
		blob := func(rev string) string {
			if !inRepo {
				return ""
			}
			return blobAt(rev, rel)
		}
		disk := func() string {
			opts := document.LoadOptions{Fallback: fallback}
			if inRepo && mode != diffDisk {
				opts.MaxSize = gitx.DiffFileMaxBytes
			}
			doc, err := diskFile.Load(opts)
			switch {
			case errors.Is(err, fs.ErrNotExist):
				return ""
			case err != nil:
				s.err = err
				return ""
			case doc.Kind != document.Text:
				s.notText = true
			}
			return doc.Text
		}
		if s.patch == nil && s.err == nil {
			switch mode {
			case diffCommit:
				if parentHash != "" && fileStatus != 'A' {
					oldRel := commitOrig
					if oldRel == "" {
						oldRel = commitRel
					}
					s.old = blobAt(parentHash, oldRel)
				}
				if fileStatus != 'D' {
					s.new = blobAt(commitHash, commitRel)
				}
			case diffStaged:
				if parsed != nil && parsed.OldPath != "" {
					s.old = blobAt("HEAD", parsed.OldPath)
				} else {
					s.old = blob("HEAD")
				}
				s.new = blob("")
			case diffDisk:
				s.old, s.editor = disk(), true
			default:
				s.old = blob("HEAD")
				if buf != nil {
					s.editor = true
				} else {
					s.new = disk()
				}
			}
		}
		if s.patch == nil && s.editor && repo != nil && s.err == nil && !s.notText && (len(s.old) > gitx.DiffFileMaxBytes || source.Len() > gitx.DiffFileMaxBytes || source.LineCount() > gitx.DiffFileMaxLines) {
			f, err := repo.DiffBuffers(ctx, s.old, source.String(), ignoreWhitespace, full)
			f.OldPath, f.NewPath = file, file
			s.patch, s.err, s.notText = &f, err, f.Binary
		}
		if ignoreWhitespace && s.patch == nil && s.err == nil && !s.notText {
			if s.editor {
				s.new = source.String()
			}
			s.old, s.err = repo.IgnoreWhitespaceBase(ctx, s.old, s.new)
		}
		if s.notText && s.patch == nil {
			s.patch = parsed
		}
		if s.patch != nil && !s.notText {
			for _, h := range s.patch.Hunks {
				for _, l := range h.Lines {
					if !utf8.ValidString(l.Text) {
						s.err = errDiffPatchEncoding
						break
					}
				}
				if s.err != nil {
					break
				}
			}
		}
		w.update(func() {
			if !w.hasTab(t) || t.diff != d || d.gen != gen {
				return
			}
			d.cancel, d.projecting = nil, false
			if (ignoreWhitespace || s.patch != nil) && s.editor {
				ft := w.tabFor(d.file)
				if ft == nil || ft.st == nil || ft.st.Buffer != buf || buf.Version() != source.Version() {
					w.loadDiff(t)
					return
				}
				d.sourceVersion = source.Version()
			}
			w.diffLoaded(t, s, buf)
		})
	}()
}

// diffLoaded shows the texts read for t's diff: Reset keeps the viewer's
// place where the texts are as they were.
func (w *Workbench) diffLoaded(t *docTab, s diffSides, buf *editor.Buffer) {
	d := t.diff
	d.err, d.notText = "", s.notText
	if s.err != nil {
		if errors.Is(s.err, errDiffPatchEncoding) {
			d.err = locales.DiffEncodingUnsupported()
		} else {
			d.err = locales.DiffFailed(gitMessage(s.err))
		}
		return
	}
	wasPatch := d.patch != nil
	d.patch = s.patch
	if s.patch != nil {
		d.linked = nil
		if s.editor {
			d.linked = buf
		}
		if d.st == nil {
			d.st = &editor.DiffState{ScrollPastEnd: true}
		}
		if !s.notText {
			d.st.SetPatch(nativeFilePatch(*s.patch))
		}
		return
	}
	if s.notText {
		return
	}
	if wasPatch && d.st != nil {
		d.st = &editor.DiffState{Layout: d.st.Layout, Inline: d.st.Inline, ExpandUnchanged: d.st.ExpandUnchanged, ScrollPastEnd: true}
	}
	lang := editor.LanguageFor(d.file)
	if d.st == nil {
		d.st = &editor.DiffState{Old: editor.NewBuffer(s.old), ScrollPastEnd: true}
		d.st.Old.SetLanguage(lang)
	} else if d.st.Old == nil {
		d.st.Old = editor.NewBuffer(s.old)
		d.st.Old.SetLanguage(lang)
	} else if d.st.Old.String() != s.old {
		d.st.Old.Reset(s.old)
	}
	switch {
	case s.editor && !d.ignoreWhitespace:
		d.st.New = buf
	case d.st.New == nil || d.linked != nil && d.st.New == d.linked:
		d.st.New = editor.NewBuffer(s.new)
		d.st.New.SetLanguage(lang)
	case d.st.New.String() != s.new:
		d.st.New.Reset(s.new)
	}
	d.linked = nil
	if s.editor {
		d.linked = buf
	}
	d.st.Editable = d.linked != nil && !d.ignoreWhitespace && !w.readOnly(d.file)
}

// readOnly tells whether the editor of file is read-only.
func (w *Workbench) readOnly(file string) bool {
	t := w.tabFor(file)
	return t != nil && t.st != nil && t.st.ReadOnly
}

// refreshDiffs reads the texts of the diff tabs again, as the status
// changes. Historical commit diffs are immutable and skipped.
func (w *Workbench) refreshDiffs() {
	for _, t := range w.tabs {
		if t.diff != nil && t.diff.mode != diffCommit {
			w.loadDiff(t)
		}
	}
}

// diffArea is the viewer of t's diff, or a page telling why it cannot
// show.
func (w *Workbench) diffArea(c *ui.Context, p *theme.Palette, t *docTab) {
	d := t.diff
	if (d.mode == diffWorking || d.mode == diffDisk) && d.st != nil && d.cancel == nil && !d.notText && d.err == "" {
		var source *editor.Buffer
		if ft := w.tabFor(d.file); ft != nil && ft.kind == kindText && ft.st != nil {
			source = ft.st.Buffer
		}
		if source != d.linked || source != nil && (d.ignoreWhitespace || d.patch != nil) && source.Version() != d.sourceVersion {
			w.loadDiff(t)
		}
	}
	switch {
	case d.err != "":
		if d.ignoreWhitespace {
			w.diffToolbar(c, p, t, nil)
		}
		notice(c, p, icons.Warning, locales.NoticeFailedTitle(), d.err, func() {
			textButton(c.Key("diff-retry"), p, locales.ActionRetry(), buttonNormal).
				OnClick(func() { w.loadDiff(t) })
		})
		return
	case d.notText:
		w.diffToolbar(c, p, t, nil)
		notice(c, p, icons.Binary, locales.DiffNotText(), diffPatchSummary(d.patch), nil)
		return
	case d.projecting:
		w.diffToolbar(c, p, t, nil)
		notice(c, p, icons.Diff, locales.DiffComparing(), "", nil)
		return
	case d.st == nil:
		ui.Box(c).Grow(1).MinHeight(0)
		return
	}
	st := d.st
	if d.patch != nil {
		ui.Text(c, diffPatchSummary(d.patch)).Padding(theme.Space4, theme.Space8).FontSize(theme.FontCaption).TextColor(p.Text2).Role(ui.RoleStatus)
	}
	width := d.viewport.Bounds(c).W
	narrow := width > 0 && width < theme.LeftPanelWidth*2
	st.Layout = editor.DiffUnified
	if w.set.GitDiffMode == "split" && !narrow {
		st.Layout = editor.DiffSplit
	}
	st.Bindings = nil
	if !st.Editable {
		st.Bindings = w.diffBindings()
	}
	st.Font = w.codeFont()
	st.TabSize, _ = w.indentOf(t)
	st.Wrap = w.wrap
	st.Theme = w.editorTheme(p)
	toolbar := w.diffToolbar(c, p, t, st)
	view := editor.DiffView(c.Key("diff-"+strconv.Itoa(t.id)), st).Bind(&d.viewport).Grow(1).MinHeight(0)
	if !st.Editable && view.FocusWithin() && !w.hasModalOrOverlay() && w.gitShortcut("git.diffBack", c.Shortcut) {
		w.leaveReadOnlyDiff()
	}
	// Build change controls after DiffView has registered the window for
	// background comparison of large documents.
	toolbar.Children(func() { w.diffNavigation(c, p, st) })
	if d.goLine >= 0 && !st.Comparing() {
		line := d.goLine
		if d.patch != nil {
			line = patchLineOffset(d.patch, line)
		}
		if i := hunkAt(st.Hunks(), line); i >= 0 {
			st.GoToHunk(i)
			st.Focus()
		}
		d.goLine = -1
	}
}

// hunkAt is the index of the change of hunks at line of the new side, or
// the first after it, else the last; -1 for none.
func hunkAt(hunks []editor.DiffHunk, line int) int {
	for i, h := range hunks {
		if line < max(h.NewEnd, h.NewStart+1) {
			return i
		}
	}
	return len(hunks) - 1
}

// loadBase reads the HEAD version of t's file in the background, which the
// editor's gutter marks its changes against: none for a file Git does not
// track, or not as text.
func (w *Workbench) loadBase(t *docTab) {
	if t.kind != kindText || t.st == nil {
		return
	}
	w.gen++
	gen := w.gen
	t.baseGen = gen
	repo, ctx := w.git.repo, w.git.ctx
	rel, ok := w.git.relPath(t.path)
	if repo == nil || !ok {
		w.setBase(t, nil)
		return
	}
	path, fallback := t.path, w.fallbackEncoding()
	go func() {
		b, err := repo.ShowLimited(ctx, "HEAD", rel, gitx.DiffFileMaxBytes)
		text, isText := blobText(path, b, fallback)
		w.update(func() {
			if !w.hasTab(t) || t.baseGen != gen || t.st == nil {
				return
			}
			if err != nil || !isText {
				w.setBase(t, nil)
				return
			}
			if base := t.st.DiffBase; base != nil {
				if base.String() != text {
					base.Reset(text)
				}
				return
			}
			w.setBase(t, editor.NewBuffer(text))
		})
	}()
}

// setBase makes base what t's gutter marks changes against: a click on
// a mark opens the diff at its change.
func (w *Workbench) setBase(t *docTab, base *editor.Buffer) {
	t.st.DiffBase = base
	t.st.OnGutterClick = nil
	if base != nil {
		t.st.OnGutterClick = func(line int) { w.gutterClick(t, line) }
	}
}

// gutterClick is a click on line's number in t's gutter: on a mark of a
// change, it opens the diff at it; elsewhere it selects the line, as the
// editor does by itself.
func (w *Workbench) gutterClick(t *docTab, line int) {
	st := t.st
	if st == nil || st.DiffBase == nil {
		return
	}
	base, cur := st.DiffBase.String(), st.Buffer.String()
	path, ver := t.path, st.Buffer.Version()
	go func() {
		hit := lineChanged(gitx.LineChanges(base, cur), line)
		w.update(func() {
			if !w.hasTab(t) || t.path != path || t.st != st {
				return
			}
			if hit && st.Buffer.Version() == ver {
				w.openDiff(diffWorking, path, line)
				return
			}
			start := st.Buffer.Offset(editor.Pos{Line: line})
			end := st.Buffer.Len()
			if line+1 < st.Buffer.LineCount() {
				end = st.Buffer.Offset(editor.Pos{Line: line + 1})
			}
			st.Select(start, end)
		})
	}()
}

// lineChanged tells whether the gutter marks line as changed: in an added
// or modified range, or where lines were deleted.
func lineChanged(hunks []gitx.Hunk, line int) bool {
	for _, h := range hunks {
		if h.Count == 0 {
			if line == h.Start || line == h.Start-1 {
				return true
			}
			continue
		}
		if line >= h.Start && line < h.Start+h.Count {
			return true
		}
	}
	return false
}

// patchLineOffset maps an original zero-based file line to SetPatch's concatenated new-side text.
func patchLineOffset(f *gitx.DiffFile, line int) int {
	offset := 0
	for _, h := range f.Hunks {
		for _, l := range h.Lines {
			if l.Kind == '-' {
				continue
			}
			if l.NewLine > line {
				return offset
			}
			offset++
		}
	}
	return offset
}
