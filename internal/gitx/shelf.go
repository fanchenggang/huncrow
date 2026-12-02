package gitx

import (
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"
	"time"
)

const shelfPrefix = "refs/worktree/huncrow/shelf/"

// ShelfEntry identifies a worktree-local saved change set. Its fields are immutable when shared.
type ShelfEntry struct {
	ID, Name, Branch, Base string
	Created                time.Time
	Files                  []CommitFile
}

// ShelfApplyResult describes a completed application. Treat Conflicts as immutable when shared.
type ShelfApplyResult struct {
	Kept      bool
	Conflicts []string
}

type shelfBlob struct{ Mode, OID string }
type shelfFile struct {
	File              CommitFile
	Base, Index, Work shelfBlob
}
type shelfRecord struct {
	Name, Branch, Base string
	Created            time.Time
	Files              []shelfFile
}

func (s shelfRecord) entry(id string) ShelfEntry {
	e := ShelfEntry{ID: id, Name: s.Name, Branch: s.Branch, Base: s.Base, Created: s.Created}
	for _, f := range s.Files {
		e.Files = append(e.Files, f.File)
	}
	return e
}

// ShelfCreate saves the selected paths, including their separate staged changes,
// before restoring those paths to HEAD. If cleanup fails, the returned ID is recoverable.
func (r *Repo) ShelfCreate(ctx context.Context, name string, paths []string) (ShelfEntry, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 200 || strings.IndexByte(name, 0) >= 0 {
		return ShelfEntry{}, errors.New("gitx: invalid shelf name")
	}
	var entry ShelfEntry
	err := r.write(ctx, func() error {
		if err := r.checkNoGitOperation(ctx); err != nil {
			return err
		}
		status, err := r.Status(ctx)
		if err != nil {
			return err
		}
		if status.Head == "" {
			return ErrNoCommits
		}
		wanted, err := shelfPaths(status.Files, paths)
		if err != nil {
			return err
		}
		changed := make(map[string]bool, len(wanted))
		for _, file := range wanted {
			changed[file.Path] = true
		}
		// Status omits clean submodules. An explicit selection containing one
		// must fail as a whole before any of its sibling paths are touched.
		for _, path := range paths {
			if changed[path] {
				continue
			}
			if _, err := r.shelfSnapshot(ctx, status.Head, CommitFile{Path: path}); err != nil {
				return err
			}
		}
		record := shelfRecord{Name: name, Branch: status.Branch, Base: status.Head, Created: time.Now().UTC()}
		if status.Detached {
			record.Branch = ""
		}
		for _, file := range wanted {
			f, err := r.shelfSnapshot(ctx, status.Head, file)
			if err != nil {
				return err
			}
			record.Files = append(record.Files, f)
		}
		id, err := r.saveShelf(ctx, record)
		if err != nil {
			return err
		}
		entry = record.entry(id)
		writes := make([]shelfWrite, 0, len(record.Files))
		for _, f := range record.Files {
			current, err := r.shelfSnapshot(ctx, status.Head, f.File)
			if err != nil {
				return err
			}
			if current != f {
				return fmt.Errorf("gitx: path changed while shelving: %q", f.File.Path)
			}
			writes = append(writes, shelfWrite{Before: f, Index: f.Base, Work: f.Base})
		}
		head, err := r.head(ctx)
		if err != nil {
			return err
		}
		if head != status.Head {
			return errors.New("gitx: HEAD changed while shelving")
		}
		return r.publishShelf(ctx, writes, len(status.Head))
	})
	return entry, err
}

func shelfPaths(status []FileStatus, paths []string) ([]CommitFile, error) {
	requested := map[string]bool{}
	for _, p := range paths {
		if _, err := discardPath(p); err != nil {
			return nil, err
		}
		requested[p] = true
	}
	changes := map[string]byte{}
	for _, f := range status {
		rename := f.Index == 'R' || f.Worktree == 'R'
		if !requested[f.Path] && !(rename && requested[f.OrigPath]) {
			continue
		}
		if f.Submodule || f.Conflict {
			return nil, fmt.Errorf("gitx: cannot shelve submodule or conflict %q", f.Path)
		}
		code := f.Index
		if code == '.' {
			code = f.Worktree
		}
		if rename {
			changes[f.OrigPath] = 'D'
			code = 'A'
		}
		changes[f.Path] = code
	}
	if len(changes) == 0 {
		return nil, ErrNothingToStash
	}
	files := make([]CommitFile, 0, len(changes))
	for path, status := range changes {
		files = append(files, CommitFile{Path: path, Status: status})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

func (r *Repo) checkNoGitOperation(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, m := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply", "sequencer"} {
		found, err := r.hasMarker(m)
		if err != nil {
			return err
		}
		if found {
			return errors.New("gitx: Git operation in progress")
		}
	}
	return nil
}

func (r *Repo) saveShelf(ctx context.Context, s shelfRecord) (string, error) {
	var meta bytes.Buffer
	if err := gob.NewEncoder(&meta).Encode(s); err != nil {
		return "", err
	}
	raw, err := r.runWith(ctx, commandOptions{stdin: &meta}, "hash-object", "-w", "--stdin")
	if err != nil {
		return "", err
	}
	var tree strings.Builder
	fmt.Fprintf(&tree, "100644 blob %s\tmeta\n", strings.TrimSpace(string(raw)))
	seen := map[string]bool{}
	for _, f := range s.Files {
		for _, obj := range []shelfBlob{f.Base, f.Index, f.Work} {
			if obj.OID != "" && !seen[obj.OID] {
				fmt.Fprintf(&tree, "100644 blob %s\t%s\n", obj.OID, obj.OID)
				seen[obj.OID] = true
			}
		}
	}
	raw, err = r.runWith(ctx, commandOptions{stdin: strings.NewReader(tree.String())}, "mktree")
	if err != nil {
		return "", err
	}
	// Keep the base commit reachable as long as this shelf survives.
	raw, err = r.run(ctx, "-c", "user.name=Huncrow", "-c", "user.email=huncrow@localhost",
		"commit-tree", strings.TrimSpace(string(raw)), "-p", s.Base, "-m", "Huncrow shelf")
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(raw))
	_, err = r.run(ctx, "update-ref", shelfPrefix+id, id, strings.Repeat("0", len(id)))
	return id, err
}

func (r *Repo) loadShelf(ctx context.Context, id string) (shelfRecord, error) {
	if !validObjectID(id) {
		return shelfRecord{}, errors.New("gitx: invalid shelf id")
	}
	out, err := r.run(ctx, "show-ref", "--verify", "--hash", shelfPrefix+id)
	if err != nil {
		return shelfRecord{}, err
	}
	if strings.TrimSpace(string(out)) != id {
		return shelfRecord{}, errors.New("gitx: shelf changed")
	}
	raw, err := r.run(ctx, "cat-file", "blob", id+":meta")
	if err != nil {
		return shelfRecord{}, err
	}
	var s shelfRecord
	if err := gob.NewDecoder(bytes.NewReader(raw)).Decode(&s); err != nil {
		return s, err
	}
	if !validObjectID(s.Base) || len(s.Files) == 0 {
		return s, errors.New("gitx: invalid shelf record")
	}
	for _, f := range s.Files {
		if _, err := discardPath(f.File.Path); err != nil {
			return s, err
		}
		for _, blob := range []shelfBlob{f.Base, f.Index, f.Work} {
			if blob != (shelfBlob{}) && (!slices.Contains([]string{"100644", "100755", "120000"}, blob.Mode) || !validObjectID(blob.OID)) {
				return s, errors.New("gitx: invalid shelf blob")
			}
		}
	}
	return s, nil
}

// Shelves lists this worktree's named shelves, newest first.
func (r *Repo) Shelves(ctx context.Context) ([]ShelfEntry, error) {
	raw, err := r.run(ctx, "for-each-ref", "--format=%(refname)", shelfPrefix)
	if err != nil {
		return nil, err
	}
	var entries []ShelfEntry
	for _, ref := range strings.Fields(string(raw)) {
		id := strings.TrimPrefix(ref, shelfPrefix)
		s, err := r.loadShelf(ctx, id)
		if err != nil {
			return nil, err
		}
		entries = append(entries, s.entry(id))
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Created.After(entries[j].Created) })
	return entries, nil
}

// ShelfDrop deletes exactly the entry represented by id.
func (r *Repo) ShelfDrop(ctx context.Context, id string) error {
	if !validObjectID(id) {
		return errors.New("gitx: invalid shelf id")
	}
	return r.write(ctx, func() error { _, err := r.run(ctx, "update-ref", "-d", shelfPrefix+id, id); return err })
}

// ShelfPatch returns a binary-capable diff preview for the saved working files.
func (r *Repo) ShelfPatch(ctx context.Context, id string) ([]byte, error) {
	s, err := r.loadShelf(ctx, id)
	if err != nil {
		return nil, err
	}
	empty, err := r.run(ctx, "hash-object", "-w", "--stdin")
	if err != nil {
		return nil, err
	}
	// A binary patch can exceed available memory; Git streams the full diff
	// to disk while the UI receives only the bounded preview.
	tmp, err := os.CreateTemp("", "huncrow-shelf-preview-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	const limit = 4 << 20
	var preview bytes.Buffer
	for _, f := range s.Files {
		a, b := f.Base.OID, f.Work.OID
		if a == "" {
			a = strings.TrimSpace(string(empty))
		}
		if b == "" {
			b = strings.TrimSpace(string(empty))
		}
		_, err := r.run(ctx, "diff", "--binary", "--output="+tmp.Name(), "--no-color", "--no-textconv", "--no-ext-diff", a, b)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&preview, "# %s\n", f.File.Path)
		in, err := os.Open(tmp.Name())
		if err != nil {
			return nil, err
		}
		_, err = io.Copy(&preview, io.LimitReader(in, max(0, int64(limit-preview.Len()))))
		if err = errors.Join(err, in.Close()); err != nil {
			return nil, err
		}
		if preview.Len() >= limit {
			return preview.Bytes()[:limit], nil
		}
	}
	return preview.Bytes(), nil
}

// ShelfApply restores the saved worktree and index independently. Three-way mode
// merges divergent working files and retains the shelf if conflicts remain.
func (r *Repo) ShelfApply(ctx context.Context, id string, keep, threeWay bool) (ShelfApplyResult, error) {
	var result ShelfApplyResult
	err := r.write(ctx, func() error {
		if err := r.checkNoGitOperation(ctx); err != nil {
			return err
		}
		s, err := r.loadShelf(ctx, id)
		if err != nil {
			return err
		}
		writes := make([]shelfWrite, 0, len(s.Files))
		for _, f := range s.Files {
			now, err := r.shelfSnapshot(ctx, s.Base, f.File)
			if err != nil {
				return err
			}
			w := shelfWrite{Before: now, Work: f.Work, Index: f.Index}
			if now.Work != f.Base || now.Index != f.Base {
				if !threeWay {
					return fmt.Errorf("%w: %q", ErrLocalChanges, f.File.Path)
				}
				w, err = r.mergeShelfFile(ctx, f, now)
				if err != nil {
					return err
				}
				if w.Conflict {
					result.Conflicts = append(result.Conflicts, f.File.Path)
				}
			}
			writes = append(writes, w)
		}
		for _, w := range writes {
			current, err := r.shelfSnapshot(ctx, s.Base, w.Before.File)
			if err != nil {
				return err
			}
			if current != w.Before {
				return fmt.Errorf("gitx: %q changed while applying shelf", w.Before.File.Path)
			}
		}
		if err := r.publishShelf(ctx, writes, len(id)); err != nil {
			return err
		}
		result.Kept = keep || len(result.Conflicts) != 0
		if !result.Kept {
			_, err = r.run(ctx, "update-ref", "-d", shelfPrefix+id, id)
		}
		return err
	})
	return result, err
}
