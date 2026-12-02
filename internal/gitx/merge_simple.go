package gitx

import (
	"context"
	"errors"
)

// OpenMergeEditor also reconstructs automatic decisions for a resolved file
// whose worktree result exactly matches the automatic merge.
func (r *Repo) OpenMergeEditor(ctx context.Context, f MergeFile) (MergeEditor, error) {
	m, err := NewMergeEditor(f)
	if err != nil || !f.Resolved || f.Draft != nil {
		return m, err
	}
	auto, _, err := r.ResolveSimpleChunks(ctx, m.Revert().ApplyNonConflicting("all"))
	if err != nil {
		return m, err
	}
	if auto.Draft.Result == m.Draft.Result {
		return auto, nil
	}
	return m, nil
}

// ResolveSimpleChunks tries disjoint token edits on each untouched conflict
// in the editor and returns a new snapshot and the number of resolved chunks.
func (r *Repo) ResolveSimpleChunks(ctx context.Context, m MergeEditor) (MergeEditor, int, error) {
	changes := make(map[int]chunkChange)
	for i, c := range m.Chunks {
		if err := ctx.Err(); err != nil {
			return m, 0, err
		}
		d := m.Draft.Decisions[i]
		if !c.Conflict || d.Choice != "pending" || d.OursDone || d.TheirsDone {
			continue
		}
		text, ok, err := r.SimpleMergeChunk(ctx, c)
		if err != nil {
			return m, 0, err
		}
		if ok {
			d.Choice, d.OursDone, d.TheirsDone = "edited", true, true
			changes[i] = chunkChange{d, text}
		}
	}
	return m.rebuild(changes), len(changes), nil
}

// SimpleMergeOutcome lists staged resolutions and paths kept for manual work.
// Slices in this snapshot are caller-owned.
type SimpleMergeOutcome struct{ Resolved, Manual []string }

// ResolveAllSimple applies complete automatic results to selected paths in
// one operation, keeping drafts, non-text files and hand-edited worktrees.
// Cancellation returns the partial outcome for already processed files.
func (r *Repo) ResolveAllSimple(ctx context.Context, paths []string) (SimpleMergeOutcome, error) {
	var outcome SimpleMergeOutcome
	op, err := r.operationIdentity(ctx)
	if err != nil {
		return outcome, err
	}
	seen := make(map[string]bool)
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return outcome, err
		}
		if seen[path] {
			continue
		}
		seen[path] = true
		applied, err := r.resolveSimpleFile(ctx, path, op.identity)
		if applied {
			outcome.Resolved = append(outcome.Resolved, path)
			continue
		}
		if errors.Is(err, ErrOperationChanged) {
			return outcome, err
		}
		if err := ctx.Err(); err != nil {
			return outcome, err
		}
		outcome.Manual = append(outcome.Manual, path)
	}
	return outcome, nil
}

func (r *Repo) resolveSimpleFile(ctx context.Context, path, operation string) (bool, error) {
	f, err := r.MergeFile(ctx, path)
	if err != nil {
		return false, err
	}
	if f.version.op != operation {
		return false, ErrOperationChanged
	}
	if !f.Editable() || f.Resolved || !f.WorktreeTextAvailable || !f.HasMarkers || f.Draft != nil || f.DraftStale {
		return false, nil
	}
	m, err := NewMergeEditor(f)
	if err != nil {
		return false, err
	}
	m, _, err = r.ResolveSimpleChunks(ctx, m.ApplyNonConflicting("all"))
	if err != nil {
		return false, err
	}
	if _, _, pending := m.Progress(); pending != 0 {
		return false, nil
	}
	err = r.applyMerge(ctx, f, m.Draft.Result, true)
	return err == nil, err
}
