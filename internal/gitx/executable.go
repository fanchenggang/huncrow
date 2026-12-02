package gitx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/Licoy/huncrow/internal/fsutil"
	"github.com/Licoy/huncrow/internal/shellenv"
)

var ErrInvalidExecutable = errors.New("gitx: unsafe Git executable")
var ErrExecutableChanged = errors.New("gitx: Git executable changed; detect Git again")

// ExecutableRejection explains a rejected path using a stable reason for
// settings UI localization. The wrapped error retains the detection category.
type ExecutableRejection struct {
	Reason string
	cause  error
}

func (e *ExecutableRejection) Error() string { return e.cause.Error() }
func (e *ExecutableRejection) Unwrap() error { return e.cause }

// GitCapabilities describes options available in the detected Git version.
type GitCapabilities struct{ Supported, UpdateRefs, MergeFileObjectID bool }

// Capabilities reports feature thresholds for Git's existing version string.
func (g Git) Capabilities() GitCapabilities {
	parts := strings.SplitN(g.Version, ".", 3)
	if len(parts) < 2 {
		return GitCapabilities{}
	}
	major, e := strconv.Atoi(parts[0])
	minor, f := strconv.Atoi(parts[1])
	if e != nil || f != nil {
		return GitCapabilities{}
	}
	atLeast := func(v int) bool { return major > 2 || major == 2 && minor >= v }
	return GitCapabilities{Supported: atLeast(25), UpdateRefs: atLeast(38), MergeFileObjectID: atLeast(43)}
}

// DetectWorkbenchGit validates the executable outside all workspace and Git metadata
// roots before probing it. Supply a new result to replace a previous binding only on
// success. The executable is rechecked before each subsequent invocation.
func DetectWorkbenchGit(ctx context.Context, env []string, path string, forbiddenRoots []string, commands *CommandLog) (Git, error) {
	if err := ctx.Err(); err != nil {
		return Git{}, err
	}
	source := "setting"
	if path == "" {
		source = "path"
		var err error
		path, err = shellenv.LookPath(env, "git")
		if err != nil {
			return Git{}, fmt.Errorf("%w: %w", ErrGitMissing, err)
		}
	}
	validName := func(p string) bool {
		name := filepath.Base(p)
		return strings.EqualFold(name, "git") || strings.EqualFold(name, "git.exe")
	}
	validatePath := func(p string) error {
		if !filepath.IsAbs(p) {
			return &ExecutableRejection{"not-absolute", ErrInvalidExecutable}
		}
		if runtime.GOOS == "windows" && strings.HasPrefix(filepath.ToSlash(p), "//") {
			return &ExecutableRejection{"not-local", ErrInvalidExecutable}
		}
		if !validName(p) {
			return &ExecutableRejection{"not-git", ErrInvalidExecutable}
		}
		return nil
	}
	if err := validatePath(path); err != nil {
		return Git{}, err
	}
	real, err := filepath.EvalSymlinks(path)
	if errors.Is(err, os.ErrNotExist) {
		return Git{}, &ExecutableRejection{"not-found", fmt.Errorf("%w: %w", ErrGitMissing, err)}
	}
	if err != nil {
		return Git{}, err
	}
	if err := validatePath(real); err != nil {
		return Git{}, err
	}
	for _, root := range forbiddenRoots {
		if root == "" {
			continue
		}
		within, err := fsutil.Within(root, real)
		if err != nil {
			return Git{}, err
		}
		if within {
			return Git{}, &ExecutableRejection{"inside-workspace", ErrInvalidExecutable}
		}
	}
	st, err := os.Stat(real)
	if err != nil {
		return Git{}, err
	}
	if !st.Mode().IsRegular() || (runtime.GOOS != "windows" && st.Mode().Perm()&0111 == 0) {
		return Git{}, &ExecutableRejection{"not-executable", ErrInvalidExecutable}
	}
	g, err := (Git{Path: real, Source: source, Env: slices.Clone(env), Commands: commands, executable: st}).probe(ctx, os.TempDir())
	if err != nil && g.RawVersion != "" && g.Version == "" {
		return g, &ExecutableRejection{"not-git", errors.Join(ErrInvalidExecutable, err)}
	}
	return g, err
}

func (g Git) validateExecutable() error {
	if g.executable == nil {
		return nil
	}
	now, err := os.Stat(g.Path)
	if err != nil {
		return errors.Join(ErrExecutableChanged, err)
	}
	if !os.SameFile(now, g.executable) || now.Size() != g.executable.Size() || !now.ModTime().Equal(g.executable.ModTime()) {
		return ErrExecutableChanged
	}
	return nil
}
