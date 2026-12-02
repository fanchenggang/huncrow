package gitx

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestShelfPatchReplaysPathsAndBytes(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	files := map[string]string{"modified": "old", "deleted": "removed", "rename from": "keep exact contents", "ignored change": "base"}
	for name, data := range files {
		putGitFile(t, r, name, data)
	}
	repoGit(t, r, "add", "-A")
	repoGit(t, r, "commit", "-m", "base")
	dst := filepath.Join(t.TempDir(), "independent")
	if _, err := r.git.run(ctx, "", commandOptions{}, "clone", "--no-local", r.root, dst); err != nil {
		t.Fatal(err)
	}
	clean, err := r.git.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	repoGit(t, r, "mv", "rename from", "rename to")
	putGitFile(t, r, "ignored change", "not selected")
	putGitFile(t, r, "modified", "two\nlines\n")
	putGitFile(t, r, "new empty", "")
	binary := string([]byte{0, 0x80, 0xff, 1})
	putGitFile(t, r, "[new].bin", binary)
	if err := os.Remove(filepath.Join(r.root, "deleted")); err != nil {
		t.Fatal(err)
	}
	entry, err := r.ShelfCreate(ctx, "export", []string{"modified", "deleted", "rename to", "new empty", "[new].bin"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := r.ShelfPatch(ctx, entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"rename from rename from", "new file mode", "deleted file mode", "GIT binary patch"} {
		if !bytes.Contains(raw, []byte(fragment)) {
			t.Fatalf("missing %q in patch: %s", fragment, raw)
		}
	}
	for _, mode := range [][]string{{"--check", "--binary"}, {"--binary"}} {
		if _, err := clean.runWith(ctx, commandOptions{stdin: bytes.NewReader(raw)}, append([]string{"apply"}, mode...)...); err != nil {
			t.Fatal(err)
		}
	}
	for p, data := range map[string]string{"modified": "two\nlines\n", "rename to": "keep exact contents", "ignored change": "base", "new empty": "", "[new].bin": binary} {
		got, err := os.ReadFile(filepath.Join(clean.root, p))
		if err != nil || string(got) != data {
			t.Errorf("path %q: %q, %v", p, got, err)
		}
	}
	for _, name := range []string{"deleted", "rename from"} {
		if _, err := os.Stat(filepath.Join(clean.root, name)); !os.IsNotExist(err) {
			t.Errorf("path %q remained: %v", name, err)
		}
	}
}
