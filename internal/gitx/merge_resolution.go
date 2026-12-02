package gitx

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Licoy/huncrow/internal/fsutil"
)

// MergeDecision records the choice and byte range in the editable result.
type MergeDecision struct {
	Choice               string
	Start, End           int
	OursDone, TheirsDone bool
	NoRange              bool // An unaligned chunk has no saved result range.
}

// MergeDraft contains a user-edited result and the associated chunk choices.
// Treat Decisions as immutable when sharing a draft.
type MergeDraft struct {
	Result    string
	Decisions []MergeDecision
	SavedAt   time.Time
}
type storedMergeDraft struct {
	Version         int
	Path, Operation string
	Entries         mergeEntries
	Draft           MergeDraft
}

const draftRefPrefix = "refs/worktree/huncrow/merge-draft/"

func draftRef(path string) string {
	return fmt.Sprintf("%s%x", draftRefPrefix, sha256.Sum256([]byte(path)))
}

func validMergeText(s string) bool {
	return len(s) <= mergeResultLimit && utf8.ValidString(s) && strings.IndexByte(s, 0) < 0
}

func validMergeDraft(d MergeDraft) bool {
	if !validMergeText(d.Result) || len(d.Decisions) > 100000 {
		return false
	}
	for _, v := range d.Decisions {
		if v.Start < 0 || v.End < v.Start || v.End > len(d.Result) || v.NoRange && (v.Start != 0 || v.End != 0) {
			return false
		}
		switch v.Choice {
		case "pending", "base", "ours", "theirs", "both-ours-first", "both-theirs-first", "ignored", "edited":
		default:
			return false
		}
	}
	return true
}

// SaveMergeDraft persists the editor result without modifying the conflict.
// It survives restart and is offered only for this worktree, path and stages.
func (r *Repo) SaveMergeDraft(ctx context.Context, f MergeFile, draft MergeDraft) error {
	if !f.Editable() || !validMergeDraft(draft) {
		return errors.New("gitx: invalid merge draft")
	}
	return r.write(ctx, func() error {
		v, err := r.checkMergeVersion(ctx, f)
		if err != nil {
			return err
		}
		draft.SavedAt = time.Now().UTC()
		data, err := json.Marshal(storedMergeDraft{2, f.Path, v.op, v.entries, draft})
		if err != nil {
			return err
		}
		out, err := r.runWith(ctx, commandOptions{stdin: bytes.NewReader(data)}, "hash-object", "-w", "--stdin")
		if err != nil {
			return err
		}
		oid := strings.TrimSpace(string(out))
		if !validObjectID(oid) {
			return errors.New("gitx: invalid draft blob")
		}
		_, err = r.run(ctx, "update-ref", draftRef(f.Path), oid)
		return err
	})
}

func (r *Repo) readMergeDraft(ctx context.Context, f MergeFile) (*MergeDraft, bool, error) {
	out, err := r.run(ctx, "rev-parse", "--verify", "--quiet", draftRef(f.Path))
	if hasExitCode(err, 1) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	oid := strings.TrimSpace(string(out))
	if !validObjectID(oid) {
		return nil, true, nil
	}
	size, err := r.run(ctx, "cat-file", "-s", oid)
	if err != nil {
		return nil, false, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(size)))
	if err != nil {
		return nil, false, err
	}
	if n > 8*mergeResultLimit {
		return nil, true, nil
	}
	data, err := r.run(ctx, "cat-file", "blob", oid)
	if err != nil {
		return nil, false, err
	}
	var stored storedMergeDraft
	if err = json.Unmarshal(data, &stored); err != nil || (stored.Version != 1 && stored.Version != 2) || stored.Path != f.Path || stored.Entries != f.version.entries || stored.Operation != f.version.op || !validMergeDraft(stored.Draft) {
		return nil, true, nil
	}
	if stored.Version == 1 {
		for i := range stored.Draft.Decisions {
			d := &stored.Draft.Decisions[i]
			switch d.Choice {
			case "ours":
				d.OursDone = true
			case "theirs":
				d.TheirsDone = true
			case "both-ours-first", "both-theirs-first", "ignored", "base", "edited":
				d.OursDone, d.TheirsDone = true, true
			}
		}
	}
	return &stored.Draft, false, nil
}

func (r *Repo) pruneMergeDrafts(ctx context.Context, op OperationState) {
	// Draft refs are per worktree. Keep drafts for paths which still need
	// resolution after the sequencer advances; immutable stage IDs validate them.
	out, err := r.run(ctx, "for-each-ref", "--format=%(refname)", draftRefPrefix)
	if err != nil {
		return
	}
	keep := map[string]bool{}
	if op.Kind != "" {
		unmerged, err := r.run(ctx, "ls-files", "-u", "-z")
		if err != nil {
			return
		}
		entries, err := parseConflictEntries(unmerged)
		if err != nil {
			return
		}
		for p := range entries {
			keep[draftRef(p)] = true
		}
	}
	for ref := range strings.FieldsSeq(string(out)) {
		if !keep[ref] {
			_, _ = r.run(ctx, "update-ref", "-d", ref)
		}
	}
}

// ApplyMerge writes a manual result and stages just that path. Before publishing
// the file it verifies the operation, index stages and working copy again.
func (r *Repo) ApplyMerge(ctx context.Context, f MergeFile, result string) error {
	return r.applyMerge(ctx, f, result, false)
}

func (r *Repo) applyMerge(ctx context.Context, f MergeFile, result string, preserveDraft bool) error {
	if !f.Editable() || !validMergeText(result) {
		return errors.New("gitx: conflict requires a regular text result")
	}
	return r.write(ctx, func() error {
		if preserveDraft {
			exists, err := r.branchExists(ctx, draftRef(f.Path))
			if err != nil {
				return err
			}
			if exists {
				return ErrConflictChanged
			}
		}
		if _, err := r.checkMergeVersion(ctx, f); err != nil {
			return err
		}
		// Let Git run both directions of the path's attribute conversion before
		// publishing anything. This includes autocrlf and working-tree-encoding.
		out, err := r.runWith(ctx, commandOptions{stdin: strings.NewReader(result)}, "hash-object", "-w", "--stdin", "--path="+f.Path)
		if err != nil {
			return err
		}
		oid := strings.TrimSpace(string(out))
		if !validObjectID(oid) {
			return errors.New("gitx: invalid resolution blob")
		}
		disk, err := r.runWith(ctx, commandOptions{outputLimit: 4 * mergeResultLimit}, "cat-file", "--filters", "--path="+f.Path, oid)
		if err != nil {
			return err
		}
		indexArgs := []string{"--literal-pathspecs", "ls-files", "--stage", "-z", "--", f.Path}
		previous, err := r.run(ctx, indexArgs...)
		if err != nil {
			return err
		}
		root, err := os.OpenRoot(r.root)
		if err != nil {
			return err
		}
		defer root.Close()
		name := filepath.FromSlash(f.Path)
		parent, err := root.OpenRoot(filepath.Dir(name))
		if err != nil {
			return err
		}
		defer parent.Close()
		perm := os.FileMode(0644)
		if f.Ours.Mode == "100755" {
			perm = 0755
		}
		// Stage only after the worktree replacement is ready. A locked index
		// then leaves the worktree intact. A failed publish restores this
		// path's former stages without disturbing unrelated index entries.
		var stageAttempted, staged bool
		written, err := fsutil.WriteRootAtomic(parent, filepath.Base(name), disk, fsutil.AtomicWriteOptions{Perm: perm, BeforeCommit: func() error {
			if staged {
				return nil
			}
			if _, err := r.checkMergeVersion(ctx, f); err != nil {
				return err
			}
			stageAttempted = true
			_, err := r.run(ctx, "update-index", "--add", "--cacheinfo", f.Ours.Mode, oid, f.Path)
			staged = err == nil
			return err
		}})
		if err != nil {
			if stageAttempted {
				if current, statErr := parent.Lstat(filepath.Base(name)); statErr == nil && written != nil && os.SameFile(current, written) {
					// Publication succeeded; only post-publish cleanup failed.
					return err
				}
				recoverCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
				defer cancel()
				actual, readErr := r.run(recoverCtx, indexArgs...)
				if readErr == nil && bytes.Equal(actual, previous) {
					return err
				}
				want := f.Ours.Mode + " " + oid + " 0\t" + f.Path + "\x00"
				if readErr != nil || string(actual) != want {
					return errors.Join(err, readErr, ErrConflictChanged)
				}
				remove := "0 " + strings.Repeat("0", len(oid)) + "\t" + f.Path + "\x00"
				_, restoreErr := r.runWith(recoverCtx, commandOptions{stdin: bytes.NewReader(append([]byte(remove), previous...))}, "update-index", "-z", "--index-info")
				return errors.Join(err, restoreErr)
			}
			return err
		}
		_, _ = r.run(ctx, "update-ref", "-d", draftRef(f.Path))
		return nil
	})
}

// ResolveConflict selects "ours", "theirs", "delete", or "mark-resolved".
// Selecting a missing side records its deletion. Marking a working copy with
// conflict markers returns ErrConflictMarkers unless choice is "mark-with-markers".
func (r *Repo) ResolveConflict(ctx context.Context, f MergeFile, choice string) error {
	return r.write(ctx, func() error {
		v, err := r.checkMergeVersion(ctx, f)
		if err != nil {
			return err
		}
		if v.resolved {
			return ErrConflictChanged
		}
		args := []string{"--literal-pathspecs"}
		write := func(cmd ...string) error { _, err := r.run(ctx, append(args, cmd...)...); return err }
		switch choice {
		case "ours", "theirs":
			stage := 2
			if choice == "theirs" {
				stage = 3
			}
			if v.entries[stage].Hash == "" {
				return write("rm", "-q", "--", f.Path)
			}
			if v.entries[stage].Mode == "160000" {
				return errors.New("gitx: resolve submodule conflicts in the submodule")
			}
			if err := write("checkout", "--"+choice, "--", f.Path); err != nil {
				return err
			}
		case "delete":
			return write("rm", "-q", "--", f.Path)
		case "mark-resolved":
			markers, err := r.hasConflictMarkers(ctx, f.Path)
			if err != nil {
				return err
			}
			if markers {
				return ErrConflictMarkers
			}
		case "mark-with-markers":
		default:
			return fmt.Errorf("gitx: invalid conflict resolution %q", choice)
		}
		return write("add", "--", f.Path)
	})
}

func (r *Repo) hasConflictMarkers(ctx context.Context, path string) (bool, error) {
	_, err := r.run(ctx, "--literal-pathspecs", "grep", "-q", "-I", "-E", "-e", "^(<{7,}|={7,}|>{7,}|[|]{7,})([[:space:]]|$)", "--", path)
	if hasExitCode(err, 1) {
		return false, nil
	}
	return err == nil, err
}

// UnresolveConflict reopens a resolved two-sided path using Git's resolve-undo
// information. It refuses to overwrite worktree changes since review.
func (r *Repo) UnresolveConflict(ctx context.Context, f MergeFile) error {
	return r.write(ctx, func() error {
		v, err := r.checkMergeVersion(ctx, f)
		if err != nil {
			return err
		}
		if !v.resolved {
			return ErrConflictChanged
		}
		_, err = r.run(ctx, "--literal-pathspecs", "checkout", "-m", "--", f.Path)
		return err
	})
}
