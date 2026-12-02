package gitx

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const conflictTestPath = "folder/f [1].txt"

func startTestConflict(t *testing.T, kind string) (*Repo, OperationState) {
	t.Helper()
	r := newTestRepo(t)
	if err := os.Mkdir(filepath.Join(r.Root(), "folder"), 0755); err != nil {
		t.Fatal(err)
	}
	commitFile := func(content, msg string) string {
		putGitFile(t, r, conflictTestPath, content)
		repoGit(t, r, "add", "--all")
		return commitEmptyBranchTest(t, r, msg)
	}
	commitFile("shared\nbase\nend\n", "base")
	repoGit(t, r, "switch", "-c", "topic")
	topic := commitFile("shared\nright\nend\n", "topic")
	repoGit(t, r, "switch", "main")
	main := commitFile("shared\nleft\nend\n", "main")
	var args []string
	switch kind {
	case "merge":
		args = []string{"merge", "topic"}
	case "cherry-pick":
		args = []string{"cherry-pick", topic}
	case "rebase":
		repoGit(t, r, "switch", "topic")
		args = []string{"rebase", "main"}
	case "revert":
		commitFile("shared\nlater\nend\n", "later")
		args = []string{"revert", "--no-edit", main}
	}
	if _, err := r.run(t.Context(), args...); err == nil {
		t.Fatal("fixture did not conflict")
	}
	s, err := r.OperationState(t.Context())
	if err != nil || s.Kind != kind || !slices.Equal(s.Conflicts, []string{conflictTestPath}) {
		t.Fatalf("state=%+v err=%v", s, err)
	}
	return r, s
}

func TestMergeFileDraftApplyReview(t *testing.T) {
	r, op := startTestConflict(t, "merge")
	ctx := t.Context()
	f, err := r.MergeFile(ctx, conflictTestPath)
	if err != nil {
		t.Fatal(err)
	}
	if !f.Editable() || !f.HasMarkers || f.Resolved || len(f.Chunks) != 3 || !f.Chunks[1].Conflict || f.Chunks[1].Ours != "left\n" || f.Chunks[1].Base != "base\n" || f.Chunks[1].Theirs != "right\n" {
		t.Fatalf("chunks=%+v file=%+v", f.Chunks, f)
	}
	if err := r.ResolveConflict(ctx, f, "mark-resolved"); !errors.Is(err, ErrConflictMarkers) {
		t.Fatalf("markers: %v", err)
	}
	result := ""
	for _, c := range f.Chunks {
		part, err := c.Result("both-ours-first")
		if err != nil {
			t.Fatal(err)
		}
		result += part
	}
	d := MergeDraft{Result: result, Decisions: []MergeDecision{{Choice: "both-ours-first", Start: 7, End: 18, OursDone: true, TheirsDone: true}, {Choice: "pending", OursDone: true, NoRange: true}}}
	if err := r.SaveMergeDraft(ctx, f, d); err != nil {
		t.Fatal(err)
	}
	reopened, err := r.git.Open(r.Root())
	if err != nil {
		t.Fatal(err)
	}
	f, err = reopened.MergeFile(ctx, conflictTestPath)
	if err != nil || f.Draft == nil || f.Draft.Result != result || f.Draft.SavedAt.IsZero() || !slices.Equal(d.Decisions, f.Draft.Decisions) {
		t.Fatalf("draft=%+v err=%v", f.Draft, err)
	}
	putGitFile(t, r, conflictTestPath, "edited outside\n")
	if err := r.ApplyMerge(ctx, f, result); !errors.Is(err, ErrConflictChanged) {
		t.Fatalf("overwrote external edit: %v", err)
	}
	f, err = r.MergeFile(ctx, conflictTestPath)
	if err != nil || f.HasMarkers || f.Draft == nil {
		t.Fatalf("external=%+v err=%v", f, err)
	}
	if err := r.ApplyMerge(ctx, f, result); err != nil {
		t.Fatal(err)
	}
	state, err := r.OperationState(ctx)
	if err != nil || len(state.Conflicts) != 0 || !slices.Contains(state.Resolved, conflictTestPath) {
		t.Fatalf("resolved=%+v err=%v", state, err)
	}
	f, err = r.MergeFile(ctx, conflictTestPath)
	if err != nil || !f.Resolved || f.WorktreeText != result || f.Draft != nil {
		t.Fatalf("review=%+v err=%v", f, err)
	}
	if err := r.UnresolveConflict(ctx, f); err != nil {
		t.Fatal(err)
	}
	f, err = r.MergeFile(ctx, conflictTestPath)
	if err != nil || f.Resolved {
		t.Fatalf("reopened=%+v err=%v", f, err)
	}
	if err := r.ResolveConflict(ctx, f, "theirs"); err != nil {
		t.Fatal(err)
	}
	if err := r.CommitMerge(ctx, op, "merged via native editor"); err != nil {
		t.Fatal(err)
	}
	if readLastCommit(t, r).Subject != "merged via native editor" {
		t.Fatal("wrong merge message")
	}
	if got := string(repoGit(t, r, "show", "HEAD:"+conflictTestPath)); got != f.Theirs.Text {
		t.Fatalf("wrong result: %q", got)
	}
	if _, err := r.MergeFile(ctx, conflictTestPath); !errors.Is(err, ErrConflictChanged) {
		t.Fatalf("opened expired conflict: %v", err)
	}
}

func TestMergeApplyConvertsAndKeepsConflictOnFailure(t *testing.T) {
	r, _ := startTestConflict(t, "merge")
	ctx := t.Context()
	repoGit(t, r, "config", "core.autocrlf", "true")
	f, err := r.MergeFile(ctx, conflictTestPath)
	if err != nil {
		t.Fatal(err)
	}
	index := func() string { return string(repoGit(t, r, "ls-files", "--stage", "-z")) }
	disk := func() string {
		b, err := os.ReadFile(filepath.Join(r.Root(), conflictTestPath))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	const result = "résolu\nsecond line\nlast"
	beforeIndex, beforeWork := index(), disk()
	lock := filepath.Join(r.GitDir(), "index.lock")
	if err := os.WriteFile(lock, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := r.ApplyMerge(ctx, f, result); err == nil {
		t.Fatal("accepted a locked index")
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if beforeWork != disk() || beforeIndex != index() {
		t.Fatal("locked index left a partial merge result")
	}
	attrs := filepath.Join(r.GitDir(), "info", "attributes")
	if err := os.WriteFile(attrs, []byte("*.txt filter=required-test\n"), 0600); err != nil {
		t.Fatal(err)
	}
	repoGit(t, r, "config", "filter.required-test.clean", "cat")
	repoGit(t, r, "config", "filter.required-test.smudge", "false")
	repoGit(t, r, "config", "filter.required-test.required", "true")
	if err := r.ApplyMerge(ctx, f, result); err == nil {
		t.Fatal("accepted a failing required smudge filter")
	}
	if beforeWork != disk() || beforeIndex != index() {
		t.Fatal("failed smudge modified worktree or index")
	}
	if err := os.Remove(attrs); err != nil {
		t.Fatal(err)
	}
	if err := r.ApplyMerge(ctx, f, result); err != nil {
		t.Fatal(err)
	}
	if got := disk(); got != strings.ReplaceAll(result, "\n", "\r\n") {
		t.Fatalf("worktree = %q", got)
	}
	if got := string(repoGit(t, r, "show", ":"+conflictTestPath)); got != result {
		t.Fatalf("index = %q", got)
	}
	resolved, err := r.MergeFile(ctx, conflictTestPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.UnresolveConflict(ctx, resolved); err != nil {
		t.Fatal(err)
	}
	if index() != beforeIndex {
		t.Fatal("resolve-undo did not retain original stages")
	}
}

func TestMergeApplyRestoresIndexOnWorktreeRace(t *testing.T) {
	r, _ := startTestConflict(t, "merge")
	ctx := t.Context()
	f, err := r.MergeFile(ctx, conflictTestPath)
	if err != nil {
		t.Fatal(err)
	}
	// An external editor changes the target after update-index has staged the
	// result but before its atomic worktree publication. Keep the editor's
	// bytes and restore exactly the unresolved stages.
	hook := filepath.Join(r.GitDir(), "hooks", "post-index-change")
	const external = "external edit"
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nprintf 'external edit' > 'folder/f [1].txt'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	before := repoGit(t, r, "ls-files", "-s", "-z")
	err = r.ApplyMerge(ctx, f, "resolved\n")
	got, readErr := os.ReadFile(filepath.Join(r.Root(), conflictTestPath))
	if err == nil || readErr != nil || string(got) != external {
		t.Fatalf("concurrent edit was lost: %q, %v, apply %v", got, readErr, err)
	}
	if got := repoGit(t, r, "ls-files", "-s", "-z"); !bytes.Equal(got, before) {
		t.Fatalf("unmerged stages changed: %q, want %q", got, before)
	}
}

func TestMergeWorktreeTextAndLegacyProgress(t *testing.T) {
	r, _ := startTestConflict(t, "merge")
	ctx := t.Context()
	f, err := r.MergeFile(ctx, conflictTestPath)
	if err != nil {
		t.Fatal(err)
	}
	// v1 persisted the final choice without two independent completion flags.
	legacy := storedMergeDraft{Version: 1, Path: f.Path, Operation: f.version.op, Entries: f.version.entries, Draft: MergeDraft{Result: "result", Decisions: []MergeDecision{{Choice: "ours", End: 6}}}}
	data, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := r.runWith(ctx, commandOptions{stdin: bytes.NewReader(data)}, "hash-object", "-w", "--stdin")
	if err != nil {
		t.Fatal(err)
	}
	repoGit(t, r, "update-ref", draftRef(f.Path), strings.TrimSpace(string(raw)))
	f, err = r.MergeFile(ctx, conflictTestPath)
	if err != nil || f.Draft == nil || !f.Draft.Decisions[0].OursDone || f.Draft.Decisions[0].TheirsDone {
		t.Fatalf("legacy progress: %+v %v", f.Draft, err)
	}
	putGitFile(t, r, conflictTestPath, strings.Repeat("line\n", mergeSideLineLimit+1)+"<<<<<<< ours\n")
	f, err = r.MergeFile(ctx, conflictTestPath)
	if err != nil || f.WorktreeTextAvailable || f.WorktreeText != "" || !f.HasMarkers {
		t.Fatalf("oversized working text: available %t markers %t err %v", f.WorktreeTextAvailable, f.HasMarkers, err)
	}
	if err = r.ResolveConflict(ctx, f, "mark-resolved"); !errors.Is(err, ErrConflictMarkers) {
		t.Fatal(err)
	}
	if err = r.ApplyMerge(ctx, f, ""); err != nil {
		t.Fatal(err)
	}
	f, err = r.MergeFile(ctx, conflictTestPath)
	if err != nil || !f.Resolved || !f.WorktreeTextAvailable || f.WorktreeText != "" {
		t.Fatalf("empty resolved text: available %t, resolved %t, %v", f.WorktreeTextAvailable, f.Resolved, err)
	}
}

func TestConflictOperationControl(t *testing.T) {
	for _, kind := range []string{"merge", "rebase", "cherry-pick", "revert"} {
		for _, action := range []string{"abort", "continue", "skip"} {
			if action == "skip" && kind != "rebase" && kind != "cherry-pick" {
				continue
			}
			t.Run(kind+"/"+action, func(t *testing.T) {
				r, state := startTestConflict(t, kind)
				ctx := t.Context()
				if err := r.ControlOperation(ctx, state, "continue"); !errors.Is(err, ErrUnresolved) {
					t.Fatalf("unresolved continue: %v", err)
				}
				if action == "continue" {
					f, err := r.MergeFile(ctx, conflictTestPath)
					if err != nil {
						t.Fatal(err)
					}
					if err := r.ResolveConflict(ctx, f, "theirs"); err != nil {
						t.Fatal(err)
					}
				}
				if err := r.ControlOperation(ctx, state, action); err != nil {
					t.Fatal(err)
				}
				done, err := r.OperationState(ctx)
				if err != nil || done.Kind != "" || len(done.Conflicts) > 0 {
					t.Fatalf("state after %s: %+v err=%v", action, done, err)
				}
				if err := r.ControlOperation(ctx, state, "abort"); !errors.Is(err, ErrOperationChanged) {
					t.Fatalf("stale state: %v", err)
				}
			})
		}
	}
}

func TestMergeFileBinaryAndDelete(t *testing.T) {
	for _, deletion := range []bool{false, true} {
		r := newTestRepo(t)
		ctx := t.Context()
		putGitFile(t, r, "f", "base\x00byte")
		repoGit(t, r, "add", "--all")
		commitEmptyBranchTest(t, r, "base")
		repoGit(t, r, "switch", "-c", "other")
		if deletion {
			repoGit(t, r, "rm", "f")
		} else {
			putGitFile(t, r, "f", "theirs\x00byte")
			repoGit(t, r, "add", "f")
		}
		commitEmptyBranchTest(t, r, "other")
		repoGit(t, r, "switch", "main")
		putGitFile(t, r, "f", "ours\x00byte")
		repoGit(t, r, "add", "f")
		commitEmptyBranchTest(t, r, "main")
		if _, err := r.run(ctx, "merge", "other"); err == nil {
			t.Fatal("no conflict")
		}
		f, err := r.MergeFile(ctx, "f")
		if err != nil || !f.Binary || f.Editable() || len(f.Chunks) > 0 {
			t.Fatalf("binary: %+v %v", f, err)
		}
		if err := r.ResolveConflict(ctx, f, "theirs"); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(r.Root(), "f"))
		if deletion {
			if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("delete: %v", err)
			}
		} else if err != nil || string(data) != "theirs\x00byte" {
			t.Fatalf("binary bytes=%q err=%v", data, err)
		}
	}
}

func TestMergeChunksCleanAndNestedMarkers(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	chunks, err := r.mergeChunks(ctx, "A\nb\nc\nD\n", "left\nb\nc\nD\n", "A\nb\nc\nright\n")
	if err != nil || len(chunks) != 3 || chunks[0].Kind != "ours" || chunks[1].Kind != "common" || chunks[2].Kind != "theirs" || chunks[0].Text+chunks[1].Text+chunks[2].Text != "left\nb\nc\nright\n" {
		t.Fatalf("clean=%+v err=%v", chunks, err)
	}
	chunks, err = r.mergeChunks(ctx, "base\n", "=======\n", "right\n")
	if err != nil || len(chunks) != 1 || !chunks[0].Conflict || !strings.Contains(chunks[0].Ours, "=======") {
		t.Fatalf("nested=%+v err=%v", chunks, err)
	}
	chunks, err = r.mergeChunks(ctx, "set a = 1", "set b = 1", "set a = 2")
	if err != nil || len(chunks) != 1 || !chunks[0].Conflict {
		t.Fatalf("tokens: %+v %v", chunks, err)
	}
	text, ok, err := r.SimpleMergeChunk(ctx, chunks[0])
	if err != nil || !ok || text != "set b = 2" {
		t.Fatalf("token merge: %q %v %v", text, ok, err)
	}
	both, err := chunks[0].Result("both-ours-first")
	if err != nil || both != "set b = 1\nset a = 2" {
		t.Fatalf("unterminated sides: %q %v", both, err)
	}
}

func TestFailedContinueKeepsDraft(t *testing.T) {
	r, s := startTestConflict(t, "merge")
	ctx := t.Context()
	f, err := r.MergeFile(ctx, conflictTestPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SaveMergeDraft(ctx, f, MergeDraft{Result: "pending"}); err != nil {
		t.Fatal(err)
	}
	if err := r.ControlOperation(ctx, s, "continue"); !errors.Is(err, ErrUnresolved) {
		t.Fatal(err)
	}
	reloaded, err := r.MergeFile(ctx, conflictTestPath)
	if err != nil || reloaded.Draft == nil {
		t.Fatalf("lost draft: %+v %v", reloaded.Draft, err)
	}
	if err := r.ControlOperation(ctx, s, "abort"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.run(ctx, "rev-parse", "--verify", "--quiet", draftRef(conflictTestPath)); !hasExitCode(err, 1) {
		t.Fatalf("abort left draft: %v", err)
	}
}
