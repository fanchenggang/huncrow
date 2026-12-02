package gitx

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestFormatPatchBoundsSingleAndCombinedOutput(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	text := strings.Repeat("x", PatchMaxBytes/2) + "\n"
	first := commitGitFile(t, r, "first", text)
	second := commitGitFile(t, r, "second", text)
	for _, sha := range []string{first, second} {
		p, err := r.FormatPatch(ctx, []string{sha})
		if err != nil || len(p.Data) < len(text) || len(p.Data) >= PatchMaxBytes {
			t.Fatalf("single export = %d bytes, %v", len(p.Data), err)
		}
	}
	large := commitGitFile(t, r, "large", text+text)
	for _, ids := range [][]string{{first, second}, {large}} {
		p, err := r.FormatPatch(ctx, ids)
		if !errors.Is(err, ErrPatchTooLarge) || len(p.Data) != 0 || p.Name != "" {
			t.Fatalf("oversize export = %q, %d bytes, %v", p.Name, len(p.Data), err)
		}
	}
}

func TestHistoryPatchPreservesCommitOrderAndAuthor(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	base := commitGitFile(t, r, "base", "base")
	repoGit(t, r, "config", "user.name", "Original")
	a := commitGitFile(t, r, "first", "one")
	b := commitGitFile(t, r, "first", "two")
	c := commitGitFile(t, r, "binary", string([]byte{0, 255}))
	p, err := r.FormatPatch(ctx, []string{c, b, a})
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "3-commits.patch" {
		t.Fatal(p.Name)
	}
	dst := filepath.Join(t.TempDir(), "dst")
	if _, err := r.git.run(ctx, "", commandOptions{}, "clone", "--no-local", r.root, dst); err != nil {
		t.Fatal(err)
	}
	d, err := r.git.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	repoGit(t, d, "reset", "--hard", base)
	repoGit(t, d, "config", "user.name", "Applier")
	repoGit(t, d, "config", "user.email", "applier@example.test")
	pr, err := d.ApplyPatch(ctx, p.Data, true)
	if err != nil || pr.Commits != 3 || !slices.Equal(pr.Files, []string{"binary", "first"}) || pr.Applied {
		t.Fatalf("preview: %+v %v", pr, err)
	}
	result, err := d.ApplyPatch(ctx, p.Data, false)
	if err != nil || !result.Applied {
		t.Fatalf("apply: %+v %v", result, err)
	}
	if got := readLastCommit(t, d); got.Author != "Original" || got.Subject != "binary" {
		t.Fatal(got)
	}
	if _, err := d.ApplyPatch(ctx, p.Data, false); err == nil {
		t.Fatal("duplicate mailbox accepted")
	}
	if active, err := d.integrationOpen(ctx); active || err != nil {
		t.Fatal("am not cleaned", err)
	}
}
func TestApplyPlainPatchStagesBinary(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	commitGitFile(t, r, "raw", string([]byte{0, 2}))
	putGitFile(t, r, "raw", string([]byte{0, 3}))
	raw := repoGit(t, r, "diff", "--binary")
	repoGit(t, r, "restore", "raw")
	p, err := r.ApplyPatch(ctx, raw, false)
	if err != nil || !p.Applied || p.Format != "diff" {
		t.Fatal(p, err)
	}
	out, err := os.ReadFile(filepath.Join(r.root, "raw"))
	if err != nil || !bytes.Equal(out, []byte{0, 3}) || !bytes.Equal(repoGit(t, r, "show", ":raw"), out) {
		t.Fatal(out, err)
	}
}
