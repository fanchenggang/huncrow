package app

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"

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
)

// diffPrefix starts the paths of diff tabs, which no file has.
const diffPrefix = "\x00diff"

// diffDoc is what a diff tab compares, and its viewer's state.
type diffDoc struct {
	mode diffMode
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
	if d.mode == diffCommit {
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
	abs := w.git.absPath(file.Path)
	parent := ""
	if len(detail.Parents) > 0 {
		parent = detail.Parents[0]
	}
	d := &diffDoc{
		mode:        diffCommit,
		file:        abs,
		commitHash:  detail.Hash,
		commitShort: detail.Short,
		parentHash:  parent,
		relPath:     file.Path,
		origPath:    file.OrigPath,
		fileStatus:  file.Status,
		goLine:      0,
	}
	w.openDiffDoc(commitDiffPath(detail.Hash, file.Path), d)
}

func (w *Workbench) openDiffDoc(path string, d *diffDoc) {
	if t := w.tabFor(path); t != nil {
		t.diff.goLine = d.goLine
		w.activate(t.id, true)
		return
	}
	w.nav.Visit(w.place())
	var t *docTab
	for _, p := range w.tabs {
		if p.preview && !p.dirty() && !p.saving {
			releaseMedia(p)
			*p = docTab{id: p.id, path: path, preview: true}
			t = p
			break
		}
	}
	if t == nil {
		t = &docTab{id: w.nextID, path: path, preview: true}
		w.nextID++
		at := len(w.tabs)
		if i := slices.Index(w.tabIDs(), w.active); i >= 0 {
			at = i + 1
		}
		w.tabs = slices.Insert(w.tabs, at, t)
	}
	t.kind, t.diff = kindDiff, d
	w.active = t.id
	w.loadDiff(t)
}

// diffSides is the texts a diff compares, as read in the background: a
// nil New takes the editor's buffer.
type diffSides struct {
	old, new string
	editor   bool
	notText  bool
	err      error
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
	if ignoreWhitespace && buf != nil {
		source = buf.Snapshot()
	}
	ctx := w.git.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithCancel(ctx)
	d.cancel = cancel
	fallback := w.fallbackEncoding()
	go func() {
		defer cancel()
		var s diffSides
		blobAt := func(rev, repoRel string) string {
			if repo == nil || repoRel == "" || s.err != nil || s.notText {
				return ""
			}
			b, err := repo.Show(ctx, rev, repoRel)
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
			doc, err := diskFile.Load(document.LoadOptions{Fallback: fallback})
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
			s.old, s.new = blob("HEAD"), blob("")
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
		if ignoreWhitespace && s.err == nil && !s.notText {
			if s.editor {
				s.new = source.String()
			}
			s.old, s.err = repo.IgnoreWhitespaceBase(ctx, s.old, s.new)
		}
		w.update(func() {
			if !w.hasTab(t) || t.diff != d || d.gen != gen {
				return
			}
			d.cancel, d.projecting = nil, false
			if ignoreWhitespace && s.editor {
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
		d.err = locales.DiffFailed(gitMessage(s.err))
		return
	}
	if s.notText {
		return
	}
	lang := editor.LanguageFor(d.file)
	if d.st == nil {
		d.st = &editor.DiffState{Old: editor.NewBuffer(s.old), ScrollPastEnd: true}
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
	if d.linked != nil {
		// The file's editor closed, or loaded anew: compare with the file
		// on disk, or with the editor's new text.
		if ft := w.tabFor(d.file); ft == nil || ft.st == nil || ft.st.Buffer != d.linked {
			if d.cancel == nil && d.err == "" {
				w.loadDiff(t)
			}
		} else if d.ignoreWhitespace && !d.projecting && d.err == "" && d.linked.Version() != d.sourceVersion {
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
		notice(c, p, icons.Binary, locales.DiffNotText(), "", nil)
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
	st.Font = w.codeFont()
	st.TabSize, _ = w.indentOf(t)
	st.Wrap = w.wrap
	st.Theme = w.editorTheme(p)
	toolbar := w.diffToolbar(c, p, t, st)
	editor.DiffView(c.Key("diff-"+strconv.Itoa(t.id)), st).Grow(1).MinHeight(0)
	// Build change controls after DiffView has registered the window for
	// background comparison of large documents.
	toolbar.Children(func() { diffNavigation(c, p, st) })
	if d.goLine >= 0 && !st.Comparing() {
		if i := hunkAt(st.Hunks(), d.goLine); i >= 0 {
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
		b, err := repo.Show(ctx, "HEAD", rel)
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
