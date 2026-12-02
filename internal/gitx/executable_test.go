package gitx

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWorkbenchExecutableBoundaryVersionAndReplacement(t *testing.T) {
	real := newTestGit(t)
	ctx := t.Context()
	dir := t.TempDir()
	log := NewCommandLog(4)
	detected, err := DetectWorkbenchGit(ctx, real.Env, "", []string{dir}, log)
	if err != nil || !detected.Capabilities().Supported || len(log.Snapshot()) != 1 {
		t.Fatalf("%+v %v", detected, err)
	}
	name := "git"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	target := filepath.Join(dir, name)
	helper := gitTestHelper(t, "version", "HUNCROW_GITX_TEST_VERSION=git version 2.39.3.windows.1")
	data, err := os.ReadFile(helper.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, data, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := DetectWorkbenchGit(ctx, helper.Env, target, []string{dir}, log); !errors.Is(err, ErrInvalidExecutable) {
		t.Fatalf("accepted workspace executable: %v", err)
	}
	if _, err := DetectWorkbenchGit(ctx, helper.Env, name, nil, nil); !errors.Is(err, ErrInvalidExecutable) {
		t.Fatal(err)
	}
	selected, err := DetectWorkbenchGit(ctx, helper.Env, target, nil, log)
	if err != nil || !selected.Capabilities().UpdateRefs || selected.Capabilities().MergeFileObjectID {
		t.Fatalf("%+v %v", selected.Capabilities(), err)
	}
	if err := os.Rename(target, target+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, data, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := selected.run(ctx, "", commandOptions{}, "--version"); !errors.Is(err, ErrExecutableChanged) {
		t.Fatalf("accepted replacement: %v", err)
	}
}
