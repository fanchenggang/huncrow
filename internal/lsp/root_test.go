package lsp

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
)

func TestServerRootChecksSymlinkTargets(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	nested := filepath.Join(root, "nested")
	inside := filepath.Join(root, "inside")
	for _, dir := range []string{nested, inside, outside} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if dir == nested {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	externalLink := filepath.Join(nested, "external")
	internalLink := filepath.Join(nested, "internal")
	makeRootSymlink(t, outside, externalLink)
	makeRootSymlink(t, inside, internalLink)
	markers := []string{"go.mod"}
	if got := serverRoot(root, filepath.Join(externalLink, "unsaved.go"), markers); got != root {
		t.Errorf("root with external symlink = %q, want %q", got, root)
	}
	if got := serverRoot(root, filepath.Join(internalLink, "unsaved.go"), markers); got != internalLink {
		t.Errorf("root with internal symlink = %q, want %q", got, internalLink)
	}
}

func makeRootSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		const privilegeNotHeld = syscall.Errno(1314) // Windows ERROR_PRIVILEGE_NOT_HELD
		if errors.Is(err, errors.ErrUnsupported) || errors.Is(err, os.ErrPermission) ||
			(runtime.GOOS == "windows" && errors.Is(err, privilegeNotHeld)) {
			t.Skipf("directory symlinks unavailable: %v", err)
		}
		t.Fatal(err)
	}
}
