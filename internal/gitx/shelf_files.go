package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func (r *Repo) shelfSnapshot(ctx context.Context, head string, file CommitFile) (shelfFile, error) {
	f := shelfFile{File: file}
	path, err := discardPath(file.Path)
	if err != nil {
		return f, err
	}
	root, err := os.OpenRoot(r.root)
	if err != nil {
		return f, err
	}
	defer root.Close()
	info, err := r.discardFile(root, path)
	if err != nil {
		return f, err
	}
	out, err := r.run(ctx, "--literal-pathspecs", "ls-tree", "-z", head, "--", path)
	if err != nil {
		return f, err
	}
	if len(out) > 0 {
		fields := strings.Fields(strings.SplitN(string(out), "\t", 2)[0])
		if len(fields) != 3 || fields[1] != "blob" {
			return f, fmt.Errorf("gitx: cannot shelve tree or submodule %q", path)
		}
		f.Base = shelfBlob{fields[0], fields[2]}
	}
	out, err = r.run(ctx, "--literal-pathspecs", "ls-files", "--stage", "-z", "--", path)
	if err != nil {
		return f, err
	}
	if len(out) > 0 {
		line, name, ok := strings.Cut(string(out), "\t")
		fields := strings.Fields(line)
		if !ok || name != path+"\x00" || len(fields) != 3 || fields[2] != "0" || fields[0] == "160000" {
			return f, fmt.Errorf("gitx: cannot shelve unmerged path, directory or submodule %q", path)
		}
		f.Index = shelfBlob{fields[0], fields[1]}
	}
	if info == nil {
		return f, nil
	}
	f.Work.Mode = "100644"
	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := root.Readlink(filepath.FromSlash(path))
		if err != nil {
			return f, err
		}
		f.Work.Mode = "120000"
		out, err = r.runWith(ctx, commandOptions{stdin: strings.NewReader(target)}, "hash-object", "-w", "--stdin")
		if err != nil {
			return f, err
		}
	} else {
		if info.Mode().Perm()&0o111 != 0 {
			f.Work.Mode = "100755"
		}
		mode, err := r.run(ctx, "config", "--bool", "--get", "core.fileMode")
		if err != nil && !hasExitCode(err, 1) {
			return f, err
		}
		if strings.TrimSpace(string(mode)) == "false" && f.Index.Mode == "100755" {
			f.Work.Mode = "100755"
		}
		data, err := root.Open(filepath.FromSlash(path))
		if err != nil {
			return f, err
		}
		defer data.Close()
		out, err = r.runWith(ctx, commandOptions{stdin: data}, "hash-object", "-w", "--path="+path, "--stdin")
		if err != nil {
			return f, err
		}
		// Git may represent a symlink as a regular file on Windows.
		if f.Index.Mode == "120000" {
			v, e := r.run(ctx, "config", "--bool", "--get", "core.symlinks")
			if e != nil && !hasExitCode(e, 1) {
				return f, e
			}
			if strings.TrimSpace(string(v)) == "false" {
				f.Work.Mode = "120000"
			}
		}
	}
	f.Work.OID = strings.TrimSpace(string(out))
	return f, nil
}

type shelfWrite struct {
	Before      shelfFile
	Work, Index shelfBlob
	Conflict    bool
	Theirs      shelfBlob
}

func (r *Repo) mergeShelfFile(ctx context.Context, f, now shelfFile) (shelfWrite, error) {
	w := shelfWrite{Before: now, Work: now.Work, Index: now.Index, Theirs: f.Work}
	switch {
	case now.Work == f.Work || f.Work == f.Base:
		return w, nil
	case now.Work == f.Base:
		w.Work = f.Work
		return w, nil
	case now.Work.OID == "" || f.Work.OID == "" || now.Work.Mode == "120000" || f.Work.Mode == "120000":
		w.Conflict = true
		return w, nil
	}
	if !r.git.Capabilities().MergeFileObjectID {
		return w, errors.New("gitx: three-way unshelve requires Git 2.43 or newer")
	}
	base := f.Base.OID
	if base == "" {
		raw, err := r.run(ctx, "hash-object", "-w", "--stdin")
		if err != nil {
			return w, err
		}
		base = strings.TrimSpace(string(raw))
	}
	out, err := r.run(ctx, "merge-file", "--object-id", "-L", "current", "-L", "base", "-L", "shelf", now.Work.OID, base, f.Work.OID)
	oid := strings.TrimSpace(string(out))
	if err != nil {
		if strings.Contains(stashStderr(err), "Cannot merge binary files") {
			w.Conflict = true
			return w, nil
		}
		if !validObjectID(oid) {
			return w, err
		}
		w.Conflict = true
	}
	if !validObjectID(oid) {
		return w, errors.New("gitx: invalid merge result")
	}
	w.Work = shelfBlob{f.Work.Mode, oid}
	return w, nil
}

func shelfIndexLine(out *bytes.Buffer, path string, blob shelfBlob, stage int, zero string) {
	if blob.OID == "" {
		fmt.Fprintf(out, "0 %s\t%s\x00", zero, path)
		return
	}
	fmt.Fprintf(out, "%s %s %s\t%s\x00", blob.Mode, blob.OID, strconv.Itoa(stage), path)
}

func (r *Repo) publishShelf(ctx context.Context, writes []shelfWrite, oidLen int) error {
	zero := strings.Repeat("0", oidLen)
	var index bytes.Buffer
	for _, w := range writes {
		p := w.Before.File.Path
		shelfIndexLine(&index, p, shelfBlob{}, 0, zero)
		if !w.Conflict {
			if w.Index.OID != "" {
				shelfIndexLine(&index, p, w.Index, 0, zero)
			}
			continue
		}
		for i, b := range []shelfBlob{w.Before.Base, w.Before.Work, w.Theirs} {
			if b.OID != "" {
				shelfIndexLine(&index, p, b, i+1, zero)
			}
		}
	}
	// Use a private index for materialization. Only publish the actual index after
	// all chosen worktree files have been written. A failing filter leaves it intact.
	dir, err := os.MkdirTemp("", "huncrow-shelf-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(dir, "index")}
	write := func(c context.Context, path string, blob shelfBlob) error {
		var line bytes.Buffer
		shelfIndexLine(&line, path, blob, 0, zero)
		if _, err := r.runWith(c, commandOptions{env: env, stdin: &line}, "update-index", "-z", "--index-info"); err != nil {
			return err
		}
		if blob.OID != "" {
			_, err := r.runWith(c, commandOptions{env: env}, "--literal-pathspecs", "checkout-index", "-f", "--", path)
			return err
		}
		root, err := os.OpenRoot(r.root)
		if err != nil {
			return err
		}
		defer root.Close()
		info, err := r.discardFile(root, path)
		if err != nil || info == nil {
			return err
		}
		return root.Remove(filepath.FromSlash(path))
	}
	attempted := 0
	rollback := func(cause error) error {
		recoverCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		for i := attempted - 1; i >= 0; i-- {
			w := writes[i]
			if w.Work != w.Before.Work {
				cause = errors.Join(cause, write(recoverCtx, w.Before.File.Path, w.Before.Work))
			}
		}
		return cause
	}
	for i, w := range writes {
		attempted = i + 1
		if w.Work == w.Before.Work {
			continue
		}
		if err := write(ctx, w.Before.File.Path, w.Work); err != nil {
			return rollback(err)
		}
	}
	if _, err := r.runWith(ctx, commandOptions{stdin: &index}, "update-index", "-z", "--index-info"); err != nil {
		return rollback(err)
	}
	return nil
}
