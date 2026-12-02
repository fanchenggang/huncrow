package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
)

type stashSnapshot struct {
	hash, base, untracked string
}

func (r *Repo) stashSnapshot(ctx context.Context, index int) (stashSnapshot, error) {
	hash, err := r.stashHash(ctx, index, "")
	if err != nil {
		return stashSnapshot{}, err
	}
	return r.stashSnapshotByHash(ctx, hash)
}

func (r *Repo) stashSnapshotByHash(ctx context.Context, hash string) (stashSnapshot, error) {
	if !validObjectID(hash) {
		return stashSnapshot{}, errors.New("gitx: invalid stash object ID")
	}
	out, err := r.run(ctx, "log", "-1", "--no-show-signature", "--format=format:%P", hash, "--")
	if err != nil {
		return stashSnapshot{}, err
	}
	parents := strings.Fields(string(out))
	if len(parents) < 2 || len(parents) > 3 || slices.ContainsFunc(parents, func(id string) bool { return !validObjectID(id) }) {
		return stashSnapshot{}, fmt.Errorf("gitx: invalid parents for stash %s: %q", hash, out)
	}
	snapshot := stashSnapshot{hash: hash, base: parents[0]}
	if len(parents) == 3 {
		snapshot.untracked = parents[2]
	}
	return snapshot, nil
}

// StashFiles lists the changes against the stash's base and any separately
// saved untracked files.
func (r *Repo) StashFiles(ctx context.Context, index int) ([]CommitFile, error) {
	snapshot, err := r.stashSnapshot(ctx, index)
	if err != nil {
		return nil, err
	}
	args := []string{"diff-tree", "--no-commit-id", "--name-status", "-r", "-M", "-z"}
	out, err := r.run(ctx, append(args, snapshot.base, snapshot.hash, "--")...)
	if err != nil {
		return nil, err
	}
	files, err := parseDiffTreeNameStatus(out)
	if err != nil || snapshot.untracked == "" {
		return files, err
	}

	// The third parent is an independent root commit in Git's stash format.
	out, err = r.run(ctx, append(args, "--root", snapshot.untracked, "--")...)
	if err != nil {
		return nil, err
	}
	untracked, err := parseDiffTreeNameStatus(out)
	if err != nil {
		return nil, err
	}
	byPath := make(map[string]int, len(files))
	for i, file := range files {
		byPath[file.Path] = i
	}
	for _, file := range untracked {
		if i, found := byPath[file.Path]; found {
			if files[i].Status == 'D' {
				files[i].Status = 'M'
			}
			continue
		}
		files = append(files, file)
	}
	return files, nil
}

// StashShow reads the named path in the base and the saved working tree
// (including saved untracked files). A missing side is nil.
func (r *Repo) StashShow(ctx context.Context, index int, rel string) (before, after []byte, err error) {
	if rel == "" || rel == "." || rel == ".." || path.IsAbs(rel) || path.Clean(rel) != rel ||
		strings.HasPrefix(rel, "../") || strings.IndexByte(rel, 0) >= 0 {
		return nil, nil, fmt.Errorf("gitx: invalid repository path %q", rel)
	}
	snapshot, err := r.stashSnapshot(ctx, index)
	if err != nil {
		return nil, nil, err
	}
	before, beforeErr := r.stashBlob(ctx, snapshot.base, rel)
	if beforeErr != nil && !errors.Is(beforeErr, fs.ErrNotExist) {
		return nil, nil, beforeErr
	}
	after, err = r.stashBlob(ctx, snapshot.hash, rel)
	if errors.Is(err, fs.ErrNotExist) && snapshot.untracked != "" {
		after, err = r.stashBlob(ctx, snapshot.untracked, rel)
	}
	if errors.Is(err, fs.ErrNotExist) && beforeErr == nil {
		err = nil
	}
	return before, after, err
}

func (r *Repo) stashBlob(ctx context.Context, rev, rel string) ([]byte, error) {
	out, err := r.run(ctx, "--literal-pathspecs", "ls-tree", "-z", "--full-tree", rev, "--", rel)
	if err != nil {
		return nil, err
	}
	// A directory at the same path is the missing side of a file preview.
	if bytes.HasPrefix(out, []byte("040000 tree ")) {
		return nil, missingBlob(rel)
	}
	oid, err := showObject(out, rel, false)
	if err != nil {
		return nil, err
	}
	blob, err := r.run(ctx, "cat-file", "blob", oid)
	if blob == nil && err == nil {
		return []byte{}, nil
	}
	return blob, err
}
