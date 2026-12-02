package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

var ErrConflictChanged = errors.New("gitx: conflict changed; reload before writing")
var ErrConflictMarkers = errors.New("gitx: working copy still has conflict markers")

const mergeSideLimit = 2 << 20
const mergeSideLineLimit = 20000
const mergeResultLimit = 8 << 20

type mergeEntry struct{ Mode, Hash string }
type mergeEntries [4]mergeEntry

// MergeSide is one index stage. A missing file has an empty Hash.
type MergeSide struct {
	Hash, Mode, Text string
	Size             int64
	Binary, TooLarge bool
}

// MergeFile is a versioned conflict snapshot. Treat the sides, chunks and draft
// as immutable and pass this snapshot back when saving or applying changes.
type MergeFile struct {
	Path                                               string
	Base, Ours, Theirs                                 MergeSide
	Resolved, Binary, TooLarge, HasMarkers, DraftStale bool
	Special, WorktreeText                              string
	WorktreeTextAvailable                              bool // Includes an intentionally empty regular file.
	Chunks                                             []MergeChunk
	Draft                                              *MergeDraft
	version                                            mergeVersion
}

type mergeVersion struct {
	entries       mergeEntries
	op            string
	resolved      bool
	textAvailable bool
	disk          discardFingerprint
	path          string
}

func parseConflictEntries(data []byte) (map[string]mergeEntries, error) {
	result := map[string]mergeEntries{}
	for len(data) > 0 {
		record, rest, ok := bytes.Cut(data, []byte{0})
		if !ok {
			return nil, errors.New("gitx: unterminated conflict record")
		}
		data = rest
		meta, path, ok := bytes.Cut(record, []byte{'\t'})
		fields := strings.Fields(string(meta))
		if !ok || len(fields) != 3 || !validObjectID(fields[1]) || len(fields[2]) != 1 || fields[2][0] < '1' || fields[2][0] > '3' {
			return nil, fmt.Errorf("gitx: invalid conflict record %q", record)
		}
		name := string(path)
		stages := result[name]
		stages[fields[2][0]-'0'] = mergeEntry{fields[0], fields[1]}
		result[name] = stages
	}
	return result, nil
}

func (r *Repo) conflictVersion(ctx context.Context, name string, readText bool) (mergeVersion, string, error) {
	v := mergeVersion{path: name}
	if err := r.validateHistoryPath(name); err != nil {
		return v, "", err
	}
	op, err := r.operationIdentity(ctx)
	if err != nil {
		return v, "", err
	}
	v.op = op.identity
	read := func(flag string) (mergeEntries, error) {
		out, err := r.run(ctx, "--literal-pathspecs", "ls-files", flag, "-z", "--", name)
		if err != nil {
			return mergeEntries{}, err
		}
		entries, err := parseConflictEntries(out)
		return entries[name], err
	}
	v.entries, err = read("--unmerged")
	if err != nil {
		return v, "", err
	}
	if v.entries == (mergeEntries{}) {
		if v.op == "" {
			return v, "", ErrConflictChanged
		}
		v.entries, err = read("--resolve-undo")
		if err != nil {
			return v, "", err
		}
		if v.entries[2].Hash == "" || v.entries[3].Hash == "" {
			return v, "", ErrConflictChanged
		}
		v.resolved = true
	}
	root, err := os.OpenRoot(r.root)
	if err != nil {
		return v, "", err
	}
	defer root.Close()
	info, err := root.Lstat(filepath.FromSlash(name))
	if errors.Is(err, fs.ErrNotExist) {
		return v, "", nil
	}
	if err != nil {
		return v, "", err
	}
	// Gitlinks are directories; the merge UI does not write their contents.
	if info.IsDir() {
		v.disk = discardFingerprint{Exists: true, Mode: info.Mode()}
		return v, "", nil
	}
	if !info.Mode().IsRegular() && info.Mode()&fs.ModeSymlink == 0 {
		return v, "", errors.New("gitx: unsupported conflict file type")
	}
	capture := mergeTextCapture{ctx: ctx, keep: readText && info.Mode().IsRegular() && info.Size() <= mergeSideLimit}
	v.disk, err = fingerprintDiscardFile(root, name, info, &capture)
	if err != nil {
		return v, "", err
	}
	data := capture.buf.Bytes()
	if !capture.keep || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 || mergeLineCount(data) > mergeSideLineLimit {
		return v, "", nil
	}
	v.textAvailable = true
	return v, capture.buf.String(), nil
}

// Hash the complete worktree file while retaining only bounded text. A file
// that grows after the initial stat cannot grow the buffer without limit.
type mergeTextCapture struct {
	ctx  context.Context
	buf  bytes.Buffer
	keep bool
}

func (w *mergeTextCapture) Write(data []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if w.keep {
		if w.buf.Len()+len(data) > mergeSideLimit {
			w.keep = false
			w.buf = bytes.Buffer{}
		} else {
			return w.buf.Write(data)
		}
	}
	return len(data), nil
}
func mergeLineCount(data []byte) int {
	lines := bytes.Count(data, []byte{'\n'})
	if len(data) > 0 && data[len(data)-1] != '\n' {
		lines++
	}
	return lines
}

func (r *Repo) mergeSide(ctx context.Context, entry mergeEntry) (MergeSide, error) {
	side := MergeSide{Hash: entry.Hash, Mode: entry.Mode}
	if side.Hash == "" || side.Mode == "120000" || side.Mode == "160000" {
		return side, nil
	}
	var err error
	side.Size, err = r.blobSize(ctx, side.Hash)
	if err != nil {
		return side, err
	}
	if side.Size > mergeSideLimit {
		side.TooLarge = true
		return side, nil
	}
	out, err := r.runWith(ctx, commandOptions{outputLimit: mergeSideLimit}, "cat-file", "blob", side.Hash)
	if err != nil {
		return side, err
	}
	if !utf8.Valid(out) || bytes.IndexByte(out, 0) >= 0 {
		side.Binary = true
		return side, nil
	}
	if mergeLineCount(out) > mergeSideLineLimit {
		side.TooLarge = true
		return side, nil
	}
	side.Text = string(out)
	return side, nil
}

// MergeFile opens the three index versions, automatic merge and a matching
// saved draft. Previously resolved two-sided conflicts remain reviewable while
// the operation is active. Files deleted on one side have an empty side Hash.
func (r *Repo) MergeFile(ctx context.Context, name string) (MergeFile, error) {
	f := MergeFile{Path: name}
	var err error
	f.version, f.WorktreeText, err = r.conflictVersion(ctx, name, true)
	if err != nil {
		return f, err
	}
	f.Resolved = f.version.resolved
	f.WorktreeTextAvailable = f.version.textAvailable
	for i, side := range []*MergeSide{&f.Base, &f.Ours, &f.Theirs} {
		*side, err = r.mergeSide(ctx, f.version.entries[i+1])
		if err != nil {
			return f, err
		}
		f.Binary = f.Binary || side.Binary
		f.TooLarge = f.TooLarge || side.TooLarge
		switch side.Mode {
		case "120000":
			f.Special = "symlink"
		case "160000":
			f.Special = "submodule"
		}
	}
	f.HasMarkers = containsMergeMarkers(f.WorktreeText)
	if !f.Resolved && f.Editable() && !f.WorktreeTextAvailable {
		f.HasMarkers, err = r.hasConflictMarkers(ctx, f.Path)
		if err != nil {
			return f, err
		}
	}
	if f.Editable() {
		f.Chunks, err = r.mergeChunks(ctx, f.Base.Text, f.Ours.Text, f.Theirs.Text)
		if err != nil {
			return f, err
		}
	}
	f.Draft, f.DraftStale, err = r.readMergeDraft(ctx, f)
	return f, err
}

// Editable reports whether both sides may be reconciled as UTF-8 text.
func (f MergeFile) Editable() bool {
	return f.Ours.Hash != "" && f.Theirs.Hash != "" && !f.Binary && !f.TooLarge && f.Special == ""
}

func containsMergeMarkers(text string) bool {
	for line := range strings.SplitSeq(text, "\n") {
		for _, mark := range []byte{'<', '>', '|', '='} {
			n := 0
			for n < len(line) && line[n] == mark {
				n++
			}
			if n >= 7 && (n == len(line) || line[n] == ' ' || line[n] == '\r') {
				return true
			}
		}
	}
	return false
}

func (r *Repo) checkMergeVersion(ctx context.Context, f MergeFile) (mergeVersion, error) {
	if f.Path == "" || f.Path != f.version.path {
		return mergeVersion{}, ErrConflictChanged
	}
	v, _, err := r.conflictVersion(ctx, f.Path, false)
	if err != nil {
		return v, err
	}
	if v.entries != f.version.entries || v.op != f.version.op || v.resolved != f.version.resolved || !v.disk.sameContents(f.version.disk) {
		return v, ErrConflictChanged
	}
	return v, nil
}
