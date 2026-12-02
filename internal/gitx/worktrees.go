package gitx

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Licoy/huncrow/internal/fsutil"
)

// Worktree describes a registered checkout at the instant it was listed.
type Worktree struct {
	Path, Head, Branch                    string
	Main, Current, Bare, Locked, Prunable bool
}

// WorktreeAddOptions names a repository-relative directory and local branch.
type WorktreeAddOptions struct {
	Path, Branch, StartPoint string
	CreateBranch             bool
}

var worktreePathSeparator = regexp.MustCompile(`[^a-zA-Z0-9_.-]+`)

// DefaultWorktreePath suggests a repository-relative directory for a branch.
func DefaultWorktreePath(branch string) string {
	if branch == "" {
		return ""
	}
	return ".worktrees/" + worktreePathSeparator.ReplaceAllString(branch, "-")
}

// WithBranch updates an automatically suggested directory while preserving
// a manually edited destination. Its receiver is a value snapshot.
func (o WorktreeAddOptions) WithBranch(branch string) WorktreeAddOptions {
	if o.Path == "" || o.Path == DefaultWorktreePath(o.Branch) {
		o.Path = DefaultWorktreePath(branch)
	}
	o.Branch = branch
	return o
}

// RemoveBlockReason identifies protected rows before opening the confirmation.
func (t Worktree) RemoveBlockReason() string {
	switch {
	case t.Main || t.Bare:
		return "main-worktree"
	case t.Current:
		return "current-worktree"
	case t.Locked:
		return "worktree-locked"
	default:
		return ""
	}
}

var ErrWorktreeDirty = errors.New("gitx: worktree has modified or untracked files")
var ErrWorktreeChanged = errors.New("gitx: worktree changed since selection")
var ErrWorktreeProtected = errors.New("gitx: worktree is main, current, bare or locked")

func (r *Repo) Worktrees(ctx context.Context) ([]Worktree, error) {
	sep := "\x00"
	out, err := r.run(ctx, "worktree", "list", "--porcelain", "-z")
	if hasExitCode(err, 129) {
		sep = "\n"
		out, err = r.run(ctx, "-c", "core.quotePath=false", "worktree", "list", "--porcelain")
	}
	if err != nil {
		return nil, err
	}
	var trees []Worktree
	for block := range strings.SplitSeq(strings.TrimSuffix(string(out), sep+sep), sep+sep) {
		if block == "" {
			continue
		}
		tree := Worktree{Main: len(trees) == 0}
		for field := range strings.SplitSeq(block, sep) {
			key, value, _ := strings.Cut(field, " ")
			switch key {
			case "worktree":
				if sep == "\n" && strings.HasPrefix(value, "\"") {
					value, err = strconv.Unquote(value)
					if err != nil {
						return nil, err
					}
				}
				tree.Path = filepath.Clean(filepath.FromSlash(value))
				tree.Current = fsutil.EqualPath(tree.Path, r.root)
			case "HEAD":
				tree.Head = value
			case "branch":
				tree.Branch = strings.TrimPrefix(value, localBranchPrefix)
			case "bare":
				tree.Bare = true
			case "locked":
				tree.Locked = true
			case "prunable":
				tree.Prunable = true
			}
		}
		if !filepath.IsAbs(tree.Path) {
			return nil, errors.New("gitx: invalid worktree path in list")
		}
		trees = append(trees, tree)
	}
	if sep == "\n" && len(trees) > 1 {
		if err := r.legacyWorktreeFlags(ctx, trees); err != nil {
			return nil, err
		}
	}
	return trees, nil
}

// Older porcelain output omits lock/prune flags. Match by the gitdir
// back-pointer because the metadata directory name can differ from the branch.
func (r *Repo) legacyWorktreeFlags(ctx context.Context, trees []Worktree) error {
	base := filepath.Join(r.commonDir, "worktrees")
	entries, err := os.ReadDir(base)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(base, entry.Name())
		target, err := readGitPointer(filepath.Join(dir, "gitdir"), "")
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		file := filepath.Clean(pointerPath(dir, filepath.FromSlash(target)))
		i := slices.IndexFunc(trees, func(t Worktree) bool { return fsutil.EqualPath(t.Path, filepath.Dir(file)) })
		if i < 0 || trees[i].Main {
			continue
		}
		_, err = os.Lstat(filepath.Join(dir, "locked"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		trees[i].Locked = err == nil
		if !trees[i].Locked {
			_, err = os.Lstat(file)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			trees[i].Prunable = errors.Is(err, fs.ErrNotExist)
		}
	}
	return nil
}

func (r *Repo) AddWorktree(ctx context.Context, o WorktreeAddOptions) (Worktree, error) {
	var added Worktree
	err := r.write(ctx, func() error {
		if !r.ValidRefName(ctx, o.Branch) {
			return errors.New("gitx: invalid worktree branch")
		}
		if strings.ContainsAny(o.Path, "\r\n") {
			return outsideRepo(o.Path)
		}
		target, err := r.Abs(filepath.ToSlash(o.Path))
		if err != nil {
			return err
		}
		info, err := os.Lstat(target)
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			return outsideRepo(o.Path)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		rel, err := r.Rel(target)
		if err != nil {
			return err
		}
		if rel == "." {
			return outsideRepo(rel)
		}
		target, err = r.Abs(rel)
		if err != nil {
			return err
		}
		exists, err := r.branchExists(ctx, localBranchPrefix+o.Branch)
		if err != nil {
			return err
		}
		if exists == o.CreateBranch {
			return errors.New("gitx: worktree branch existence differs from requested action")
		}
		args := []string{"worktree", "add"}
		start := o.Branch
		if o.CreateBranch {
			start = o.StartPoint
			if start == "" {
				start = "HEAD"
			}
			start, err = r.resolveRevision(ctx, start, "^{commit}")
			if err != nil {
				return err
			}
			args = append(args, "-b", o.Branch)
		}
		if _, err = r.run(ctx, append(args, "--", target, start)...); err != nil {
			return err
		}
		added = Worktree{Path: target, Branch: o.Branch}
		trees, err := r.Worktrees(ctx)
		if err != nil {
			return err
		}
		for _, tree := range trees {
			if fsutil.EqualPath(tree.Path, target) {
				added = tree
				actual, err := r.Rel(tree.Path)
				if err != nil {
					return err
				}
				if actual != rel {
					return ErrWorktreeChanged
				}
				return r.excludeNestedWorktree(actual)
			}
		}
		return ErrWorktreeChanged
	})
	return added, err
}

func (r *Repo) excludeNestedWorktree(rel string) error {
	if _, err := r.Rel(r.commonDir); errors.Is(err, ErrOutsideRepo) {
		return nil
	} else if err != nil {
		return err
	}
	dir, err := os.OpenRoot(r.commonDir)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err = dir.MkdirAll("info", 0755); err != nil {
		return err
	}
	name := filepath.Join("info", "exclude")
	old, err := dir.ReadFile(name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	line := "/" + strings.NewReplacer("\\", "\\\\", "[", "\\[", "?", "\\?", "*", "\\*").Replace(rel) + "/"
	if slices.Contains(strings.Split(strings.ReplaceAll(string(old), "\r\n", "\n"), "\n"), line) {
		return nil
	}
	if len(old) > 0 && old[len(old)-1] != '\n' {
		line = "\n" + line
	}
	file, err := dir.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, err = file.WriteString(line + "\n")
	return errors.Join(err, file.Close())
}

func (r *Repo) RemoveWorktree(ctx context.Context, selected Worktree, force bool) error {
	return r.write(ctx, func() error {
		trees, err := r.Worktrees(ctx)
		if err != nil {
			return err
		}
		for _, tree := range trees {
			if !fsutil.EqualPath(tree.Path, selected.Path) {
				continue
			}
			if tree.RemoveBlockReason() != "" {
				return ErrWorktreeProtected
			}
			if tree.Head != selected.Head || tree.Branch != selected.Branch {
				return ErrWorktreeChanged
			}
			args := []string{"worktree", "remove"}
			if force {
				args = append(args, "--force")
			}
			_, err = r.run(ctx, append(args, "--", tree.Path)...)
			if err != nil && !force {
				output := strings.ToLower(stashStderr(err))
				if strings.Contains(output, "contains modified or untracked files") || strings.Contains(output, "is dirty") {
					return errors.Join(ErrWorktreeDirty, err)
				}
			}
			return err
		}
		return fmt.Errorf("%w: %s", ErrWorktreeChanged, selected.Path)
	})
}

func (r *Repo) PruneWorktrees(ctx context.Context) (int, error) {
	count := 0
	err := r.write(ctx, func() error {
		before, err := r.Worktrees(ctx)
		if err != nil {
			return err
		}
		if _, err = r.run(ctx, "worktree", "prune"); err != nil {
			return err
		}
		after, err := r.Worktrees(ctx)
		if err != nil {
			return err
		}
		for _, tree := range before {
			if tree.Prunable && !slices.ContainsFunc(after, func(v Worktree) bool { return fsutil.EqualPath(v.Path, tree.Path) }) {
				count++
			}
		}
		return nil
	})
	return count, err
}
