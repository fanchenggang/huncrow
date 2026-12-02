package gitx

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type diffEndpoints struct {
	old, new string
	disk     bool
	args     []string
}

func (r *Repo) emptyTree(ctx context.Context) (string, error) {
	out, err := r.run(ctx, "hash-object", "-t", "tree", "--stdin")
	return strings.TrimSpace(string(out)), err
}

func (r *Repo) diffEndpoints(ctx context.Context, q DiffQuery) (diffEndpoints, error) {
	var e diffEndpoints
	var err error
	switch q.Scope {
	case "working", "staged", "unstaged":
		if q.From != "" || q.To != "" || q.MergeBase {
			return e, errors.New("gitx: revisions require commit or range scope")
		}
		e.disk = q.Scope != "staged"
		if q.Scope == "unstaged" {
			return e, nil
		}
		e.old, err = r.head(ctx)
		if errors.Is(err, ErrNoCommits) {
			e.old, err = r.emptyTree(ctx)
		}
		if err != nil {
			return e, err
		}
		if q.Scope == "staged" {
			e.args = append(e.args, "--cached")
		}
		e.args = append(e.args, e.old)
	case "range":
		e.old, err = r.resolveRevision(ctx, q.From, "^{commit}")
		if err != nil {
			return e, err
		}
		if q.To == "" {
			if q.MergeBase {
				return e, errors.New("gitx: merge base needs two revisions")
			}
			e.disk = true
			e.args = []string{e.old}
			return e, nil
		}
		e.new, err = r.resolveRevision(ctx, q.To, "^{commit}")
		if err != nil {
			return e, err
		}
		if q.MergeBase {
			out, err := r.run(ctx, "merge-base", e.old, e.new)
			if err == nil {
				e.old = strings.TrimSpace(string(out))
			} else if !hasExitCode(err, 1) {
				return e, err
			}
		}
		e.args = []string{e.old, e.new}
	case "commit":
		if q.MergeBase {
			return e, errors.New("gitx: merge base requires range scope")
		}
		e.new, err = r.resolveRevision(ctx, q.To, "^{commit}")
		if err != nil {
			return e, err
		}
		out, err := r.run(ctx, "rev-list", "--parents", "-1", e.new, "--")
		if err != nil {
			return e, err
		}
		fields := strings.Fields(string(out))
		if len(fields) == 0 {
			return e, ErrNoCommits
		}
		parents := fields[1:]
		if q.From != "" {
			e.old, err = r.resolveRevision(ctx, q.From, "^{commit}")
			if err != nil {
				return e, err
			}
			if !slices.Contains(parents, e.old) {
				return e, errors.New("gitx: expected a parent of the selected commit")
			}
		} else if len(parents) > 0 {
			e.old = parents[0]
		} else {
			e.old, err = r.emptyTree(ctx)
			if err != nil {
				return e, err
			}
		}
		e.args = []string{e.old, e.new}
	default:
		return e, errors.New("gitx: invalid diff scope")
	}
	return e, nil
}

func (r *Repo) diffBlobInfo(ctx context.Context, rev, path string, gitlink *bool) (string, int64, error) {
	oid, err := r.showOID(ctx, rev, path)
	if errors.Is(err, errGitlink) {
		*gitlink = true
		return oid, 0, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return "", 0, nil
	}
	if err != nil {
		return "", 0, err
	}
	size, err := r.blobSize(ctx, oid)
	return oid, size, err
}

func (r *Repo) diffDiskInfo(ctx context.Context, path string, gitlink *bool) (size int64, exists bool, err error) {
	if r.trust != nil {
		if err = r.trust.Validate(); err != nil {
			return
		}
	}
	// Git compares the link itself. Resolve only its parent so a link
	// naming a directory cannot turn a working-file request into a .git read.
	parent, err := r.Rel(filepath.Dir(filepath.Join(r.root, filepath.FromSlash(path))))
	if err != nil {
		return 0, false, err
	}
	if _, err = r.Abs(parent); err != nil {
		return 0, false, err
	}
	dir, err := os.OpenRoot(r.root)
	if err != nil {
		return
	}
	defer dir.Close()
	entry, err := dir.Lstat(filepath.FromSlash(path))
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return
	}
	if entry.IsDir() {
		_, err := r.showOID(ctx, "", path)
		if errors.Is(err, errGitlink) {
			*gitlink = true
			return 0, true, nil
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return 0, false, err
		}
	}
	if !entry.Mode().IsRegular() && entry.Mode()&os.ModeSymlink == 0 {
		return 0, false, errors.New("gitx: diff requires a regular file or symbolic link")
	}
	return entry.Size(), true, nil
}

func (r *Repo) originalDiffPath(ctx context.Context, e diffEndpoints, path string) (string, error) {
	args := append([]string{"--literal-pathspecs", "-c", "diff.relative=false", "diff", "--no-ext-diff", "--no-textconv", "--find-renames", "--name-status", "-z"}, e.args...)
	out, err := r.runWith(ctx, commandOptions{outputLimit: DiffResponseMaxBytes}, append(args, "--")...)
	if err != nil {
		return "", err
	}
	entries, err := parseDiffTreeNameStatus(out)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if entry.Path == path && entry.OrigPath != "" {
			return entry.OrigPath, nil
		}
	}
	return path, nil
}

// ReadDiff returns a bounded, read-only patch while retaining the byte sizes
// and identities of the original sides for callers that also open editable buffers.
func (r *Repo) ReadDiff(ctx context.Context, q DiffQuery) (DiffFile, error) {
	var d DiffFile
	if err := ctx.Err(); err != nil {
		return d, err
	}
	if err := validateDiffPath(r, q.Path); err != nil {
		return d, err
	}
	oldPath := q.OrigPath
	if oldPath == "" {
		oldPath = q.Path
	} else if err := validateDiffPath(r, oldPath); err != nil {
		return d, err
	}
	e, err := r.diffEndpoints(ctx, q)
	if err != nil {
		return d, err
	}
	d.OldOID, d.OldSize, err = r.diffBlobInfo(ctx, e.old, oldPath, &d.Gitlink)
	if err != nil {
		return d, err
	}
	if d.OldOID == "" && q.OrigPath == "" && (q.Scope == "staged" || q.Scope == "commit") {
		oldPath, err = r.originalDiffPath(ctx, e, q.Path)
		if errors.Is(err, ErrGitOutputTooLarge) {
			d.TruncatedReason = "bytes"
			return d, nil
		}
		if err != nil {
			return d, err
		}
		if oldPath != q.Path {
			if err = validateDiffPath(r, oldPath); err != nil {
				return d, err
			}
			d.OldOID, d.OldSize, err = r.diffBlobInfo(ctx, e.old, oldPath, &d.Gitlink)
			if err != nil {
				return d, err
			}
		}
	}
	if d.OldOID != "" {
		d.OldPath = oldPath
	}
	if e.disk {
		var exists bool
		d.NewSize, exists, err = r.diffDiskInfo(ctx, q.Path, &d.Gitlink)
		if err != nil {
			return d, err
		}
		if exists {
			d.NewPath = q.Path
		}
	} else {
		d.NewOID, d.NewSize, err = r.diffBlobInfo(ctx, e.new, q.Path, &d.Gitlink)
		if err != nil {
			return d, err
		}
		if d.NewOID != "" {
			d.NewPath = q.Path
		}
	}
	args := diffArguments("diff", q.IgnoreWhitespace, q.FullContext)
	if e.disk && d.OldOID == "" && d.NewPath != "" {
		out, err := r.run(ctx, "--literal-pathspecs", "ls-files", "--others", "--exclude-standard", "-z", "--", q.Path)
		if err != nil {
			return d, err
		}
		if string(out) == q.Path+"\x00" {
			// A revision-range comparison only includes Git-tracked files.
			if q.Scope == "range" {
				return DiffFile{}, nil
			}
			err = r.readDiffPatch(ctx, &d, true, append(args, "--no-index", "--", "/dev/null", q.Path))
			return d, err
		}
	}
	args = append(args, e.args...)
	args = append(args, "--", q.Path)
	if oldPath != q.Path {
		args = append(args, oldPath)
	}
	err = r.readDiffPatch(ctx, &d, false, args)
	return d, err
}

// DiffBuffers reads immutable editor snapshots without writing to the repository.
func (r *Repo) DiffBuffers(ctx context.Context, old, newText string, ignoreWhitespace, fullContext bool) (DiffFile, error) {
	d := DiffFile{OldSize: int64(len(old)), NewSize: int64(len(newText))}
	if err := ctx.Err(); err != nil {
		return d, err
	}
	if old == newText {
		return d, nil
	}
	return r.diffSnapshotFiles(ctx, d, newText, ignoreWhitespace, fullContext, func(file *os.File) error { return writeDiffText(ctx, file, old) })
}

// DiffBlobBuffer compares a revision's blob (or stage zero for an empty
// revision) to the editor's unsaved text. Git writes the old object straight
// to a private temporary file, so even a large base never enters the Go heap.
func (r *Repo) DiffBlobBuffer(ctx context.Context, rev, path, newText string, ignoreWhitespace, fullContext bool) (DiffFile, error) {
	d := DiffFile{NewPath: path, NewSize: int64(len(newText))}
	if err := ctx.Err(); err != nil {
		return d, err
	}
	if err := validateDiffPath(r, path); err != nil {
		return d, err
	}
	oid, err := r.showOID(ctx, rev, path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return d, err
	}
	if oid != "" {
		d.OldSize, err = r.blobSize(ctx, oid)
		if err != nil {
			return d, err
		}
		d.OldPath, d.OldOID = path, oid
	}
	return r.diffSnapshotFiles(ctx, d, newText, ignoreWhitespace, fullContext, func(file *os.File) error {
		if oid == "" {
			return nil
		}
		_, err := r.runWith(ctx, commandOptions{stdoutFile: file, outputLimit: DiffResponseMaxBytes}, "cat-file", "blob", oid)
		return err
	})
}

func writeDiffText(ctx context.Context, file *os.File, text string) error {
	for len(text) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := min(len(text), 64<<10)
		if _, err := io.WriteString(file, text[:n]); err != nil {
			return err
		}
		text = text[n:]
	}
	return nil
}

func (r *Repo) diffSnapshotFiles(ctx context.Context, d DiffFile, newText string, ignoreWhitespace, fullContext bool, oldContent func(*os.File) error) (DiffFile, error) {
	dir, err := os.MkdirTemp("", "huncrow-diff-")
	if err != nil {
		return d, err
	}
	defer os.RemoveAll(dir)
	write := func(name string, content func(*os.File) error) error {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		return errors.Join(content(f), f.Close())
	}
	if err = write("old", oldContent); err != nil {
		return d, err
	}
	if err = write("new", func(file *os.File) error { return writeDiffText(ctx, file, newText) }); err != nil {
		return d, err
	}
	args := diffArguments("diff", ignoreWhitespace, fullContext)
	args = append([]string{"-c", "core.autocrlf=false"}, args...)
	err = r.readDiffPatch(ctx, &d, true, append(args, "--no-index", "--", filepath.Join(dir, "old"), filepath.Join(dir, "new")))
	return d, err
}
