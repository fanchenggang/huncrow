package gitx

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// AddToVCS stages only the selected untracked files. A stale or directory selection
// rejects the entire request. Stage remains available for staging tracked edits.
func (r *Repo) AddToVCS(ctx context.Context, paths ...string) error {
	if len(paths) == 0 {
		return errors.New("gitx: no files selected")
	}
	return r.write(ctx, func() error {
		s, err := r.commitFileStatus(ctx)
		if err != nil {
			return err
		}
		untracked := make(map[string]bool)
		for _, f := range s.Files {
			if f.Index == '?' {
				untracked[f.Path] = true
			}
		}
		for _, p := range paths {
			if !untracked[p] {
				return fmt.Errorf("gitx: path is no longer untracked: %q", p)
			}
		}
		return r.runCommitPaths(ctx, paths, "add")
	})
}

// RefEntry is a displayed reference and its fully peeled target object.
type RefEntry struct {
	CommitRef
	Ref, Target string
}

// RefIndex lists public local/remote branches and tags in stable order. The snapshot
// is caller-owned. A nonpositive limit uses the workbench limit of 5000 entries.
func (r *Repo) RefIndex(ctx context.Context, limit int) (entries []RefEntry, truncated bool, err error) {
	if limit <= 0 {
		limit = 5000
	}
	const format = "--format=%(refname)%00%(symref)%00%(objecttype)%00%(objectname)%00%(*objecttype)%00%(*objectname)"
	out, err := r.run(ctx, "for-each-ref", "--sort=refname", format, "--", "refs/heads", "refs/remotes", "refs/tags")
	if err != nil {
		return nil, false, err
	}
	for line := range strings.SplitSeq(strings.TrimSuffix(string(out), "\n"), "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\x00")
		if len(f) != 6 {
			return nil, false, errors.New("gitx: malformed reference")
		}
		if f[1] != "" {
			continue
		}
		if len(entries) == limit {
			return entries, true, nil
		}
		entry := RefEntry{Ref: f[0], Target: f[3]}
		switch {
		case strings.HasPrefix(entry.Ref, localBranchPrefix):
			entry.Kind = RefLocal
			entry.Name = strings.TrimPrefix(entry.Ref, localBranchPrefix)
		case strings.HasPrefix(entry.Ref, remoteBranchPrefix):
			entry.Kind = RefRemote
			entry.Name = strings.TrimPrefix(entry.Ref, remoteBranchPrefix)
		case strings.HasPrefix(entry.Ref, tagPrefix):
			entry.Kind = RefTag
			entry.Name = strings.TrimPrefix(entry.Ref, tagPrefix)
		default:
			continue
		}
		if f[2] == "tag" {
			entry.Target = f[5]
			if f[4] == "tag" {
				entry.Target, err = r.resolveRevision(ctx, entry.Ref, "^{}")
				if err != nil {
					return nil, false, err
				}
			}
		}
		entries = append(entries, entry)
	}
	return entries, false, nil
}
