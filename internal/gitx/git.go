// Package gitx runs Git commands for local working trees.
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Licoy/huncrow/internal/fsutil"
	"github.com/Licoy/huncrow/internal/recovery"
	"github.com/Licoy/huncrow/internal/shellenv"
)

var (
	ErrGitMissing        = errors.New("gitx: git is not installed")
	ErrGitTooOld         = errors.New("gitx: git 2.25 or newer is required")
	ErrNotRepo           = errors.New("gitx: not a git repository")
	ErrLocked            = errors.New("gitx: the repository is locked by another git process")
	ErrAuthRequired      = errors.New("gitx: authentication required")
	ErrPushed            = errors.New("gitx: the last commit has been pushed")
	ErrNoCommits         = errors.New("gitx: the repository has no commits")
	ErrGitOutputTooLarge = errors.New("gitx: command output exceeds its byte limit")
)

// Git describes an executable and the environment in which it runs. Treat its
// fields as immutable while its methods are in use.
type Git struct {
	Path, Version string
	// RawVersion retains the vendor suffix. Source is "setting" or "path".
	RawVersion, Source string
	Env                []string
	// Commands optionally records completed invocations for the workbench console.
	Commands   *CommandLog
	executable fs.FileInfo
}

// Detect finds Git and checks that it meets the minimum supported version.
func Detect(env []string, path string) (Git, error) {
	return DetectContext(context.Background(), env, path)
}

// DetectContext finds Git and checks its version within ctx.
func DetectContext(ctx context.Context, env []string, path string) (Git, error) {
	var err error
	source := "setting"
	if path == "" {
		source = "path"
		path, err = shellenv.LookPath(env, "git")
		if err != nil {
			return Git{}, fmt.Errorf("%w: %w", ErrGitMissing, err)
		}
	} else if path, err = fsutil.Abs(path); err != nil {
		return Git{}, err
	}
	return (Git{Path: path, Source: source, Env: slices.Clone(env)}).probe(ctx, "")
}

func (git Git) probe(ctx context.Context, dir string) (Git, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := git.run(ctx, dir, commandOptions{outputLimit: 4096}, "--version")
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, exec.ErrNotFound) {
		return Git{}, fmt.Errorf("%w: %w", ErrGitMissing, err)
	}
	if err != nil {
		return git, err
	}
	git.RawVersion = strings.TrimSpace(string(out))
	git.Version, err = parseVersion(git.RawVersion)
	return git, err
}

func parseVersion(output string) (string, error) {
	fields := strings.Fields(output)
	if len(fields) < 3 || fields[0] != "git" || fields[1] != "version" {
		return "", fmt.Errorf("gitx: unexpected version output %q", output)
	}
	version := fields[2]
	parts := strings.SplitN(version, ".", 3)
	if len(parts) < 2 {
		return "", fmt.Errorf("gitx: invalid Git version %q", version)
	}
	major, majorErr := strconv.ParseUint(parts[0], 10, 32)
	minor, minorErr := strconv.ParseUint(parts[1], 10, 32)
	if majorErr != nil || minorErr != nil {
		return "", fmt.Errorf("gitx: invalid Git version %q", version)
	}
	if major < 2 || major == 2 && minor < 25 {
		return version, ErrGitTooOld
	}
	return version, nil
}

// Trasher moves a local file to the platform's trash.
type Trasher interface {
	Trash(path string) error
}

// Repo represents a Git working tree and is safe for concurrent use.
type Repo struct {
	git       Git
	root      string
	gitDir    string
	commonDir string
	trust     *WorkspaceIdentity

	settingsMu sync.RWMutex
	trasher    Trasher
	quarantine recovery.QuarantineFunc
	backupDir  string
}

// Open finds the working tree containing dir.
func (g Git) Open(dir string) (*Repo, error) {
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	dir, err = fsutil.Abs(dir)
	if err != nil {
		return nil, err
	}
	root, err := g.revParsePath(dir, "--show-toplevel")
	if err != nil {
		return nil, err
	}
	gitDir, err := g.revParsePath(dir, "--absolute-git-dir")
	if err != nil {
		return nil, err
	}
	commonDir, err := g.revParsePath(dir, "--git-common-dir")
	if err != nil {
		return nil, err
	}
	commonDir, err = filepath.EvalSymlinks(commonDir)
	if err != nil {
		return nil, err
	}
	g.Env = slices.Clone(g.Env)
	return &Repo{git: g, root: root, gitDir: gitDir, commonDir: commonDir}, nil
}

func (g Git) revParsePath(dir, arg string) (string, error) {
	out, err := g.run(context.Background(), dir, commandOptions{}, "rev-parse", arg)
	if err != nil {
		return "", err
	}
	path := filepath.FromSlash(strings.TrimSuffix(string(out), "\n"))
	if path == "" {
		return "", fmt.Errorf("gitx: rev-parse %s returned an empty path", arg)
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	return path, nil
}

// Init initializes a working tree at dir.
func (g Git) Init(dir string) error {
	_, err := g.run(context.Background(), "", commandOptions{}, "init", "--", dir)
	return err
}

// Root returns the absolute working-tree path.
func (r *Repo) Root() string { return r.root }

// GitDir returns the absolute directory holding per-worktree metadata.
func (r *Repo) GitDir() string { return r.gitDir }

// CommonDir returns the absolute directory holding shared Git refs and objects.
func (r *Repo) CommonDir() string { return r.commonDir }

type writeQueue struct {
	slot  chan struct{}
	count int
}

var repoWriters = struct {
	sync.Mutex
	queues map[string]*writeQueue
}{queues: make(map[string]*writeQueue)}

func (r *Repo) writeKey() string {
	key := r.commonDir
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}
	return key
}

// PendingWrites counts running and queued writes across this repository's
// linked worktrees. It never waits for a Git command to finish.
func (r *Repo) PendingWrites() int {
	repoWriters.Lock()
	defer repoWriters.Unlock()
	if queue := repoWriters.queues[r.writeKey()]; queue != nil {
		return queue.count
	}
	return 0
}

func (r *Repo) write(ctx context.Context, fn func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	key := r.writeKey()
	repoWriters.Lock()
	queue := repoWriters.queues[key]
	if queue == nil {
		queue = &writeQueue{slot: make(chan struct{}, 1)}
		repoWriters.queues[key] = queue
	}
	queue.count++
	repoWriters.Unlock()
	defer func() {
		repoWriters.Lock()
		queue.count--
		if queue.count == 0 {
			delete(repoWriters.queues, key)
		}
		repoWriters.Unlock()
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case queue.slot <- struct{}{}:
		defer func() { <-queue.slot }()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn()
}

type commandOptions struct {
	stdin            io.Reader
	stdoutFile       *os.File // Optional empty file receiving stdout directly from the child.
	progress         func(string)
	env              []string
	outputLimit      int  // Optional stdout and stderr byte limits. Abort the child on overflow.
	keepStdoutPrefix bool // Return buffered output on a stdout limit for text previews.
}

func (r *Repo) run(ctx context.Context, args ...string) ([]byte, error) {
	return r.runWith(ctx, commandOptions{}, args...)
}

func (r *Repo) runWith(ctx context.Context, opts commandOptions, args ...string) ([]byte, error) {
	if r.trust != nil {
		return r.git.runTrusted(ctx, *r.trust, r.root, opts, args...)
	}
	return r.git.run(ctx, r.root, opts, args...)
}

func (g Git) run(ctx context.Context, dir string, opts commandOptions, args ...string) ([]byte, error) {
	if err := g.validateExecutable(); err != nil {
		return nil, err
	}
	runCtx := ctx
	var cancel context.CancelFunc
	if opts.outputLimit > 0 {
		runCtx, cancel = context.WithCancel(ctx)
		defer cancel()
	}
	cmd := exec.CommandContext(runCtx, g.Path, append([]string{"-c", "core.quotepath=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = slices.Concat(g.Env, []string{
		"GIT_TERMINAL_PROMPT=0", "LC_ALL=C", "GCM_INTERACTIVE=never", "GIT_ASKPASS=",
	}, opts.env)
	cmd.Stdin = opts.stdin
	// Descendants may retain the Git process's stdout and stderr pipes.
	cmd.WaitDelay = 250 * time.Millisecond
	configureProcess(cmd)

	var stdout bytes.Buffer
	stderr := progressWriter{progress: opts.progress}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if opts.stdoutFile != nil {
		cmd.Stdout = opts.stdoutFile
	}
	var boundedOut, boundedErr *boundedCommandOutput
	if opts.outputLimit > 0 {
		if opts.stdoutFile == nil {
			boundedOut = &boundedCommandOutput{writer: &stdout, remaining: opts.outputLimit, cancel: cancel}
			cmd.Stdout = boundedOut
		}
		boundedErr = &boundedCommandOutput{writer: &stderr, remaining: opts.outputLimit, cancel: cancel}
		cmd.Stderr = boundedErr
	}
	started := time.Now()
	err := cmd.Run()
	if g.Commands != nil {
		code := -1
		if cmd.ProcessState != nil {
			code = cmd.ProcessState.ExitCode()
		}
		record := CommandRecord{At: started, Dir: dir, Args: cmd.Args[1:], Duration: time.Since(started), ExitCode: code, StdoutBytes: stdout.Len(), StderrBytes: stderr.buffer.Len()}
		if opts.stdoutFile != nil {
			if info, e := opts.stdoutFile.Stat(); e == nil {
				record.StdoutBytes = int(min(info.Size(), int64(math.MaxInt)))
			}
		}
		if err != nil {
			record.Canceled = errors.Is(ctx.Err(), context.Canceled)
			record.TimedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
		}
		record.summarize(args, stdout.Bytes(), stderr.buffer.Bytes(), opts.stdin != nil)
		g.Commands.record(record)
	}
	stderr.emit()
	if (boundedOut != nil && boundedOut.overflow) || (boundedErr != nil && boundedErr.overflow) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if opts.keepStdoutPrefix && boundedOut != nil && boundedOut.overflow {
			return stdout.Bytes(), ErrGitOutputTooLarge
		}
		return nil, ErrGitOutputTooLarge
	}
	if err != nil {
		return stdout.Bytes(), commandFailure(ctx, err, stderr.buffer.String())
	}
	return stdout.Bytes(), nil
}

func commandFailure(ctx context.Context, err error, stderr string) error {
	stderr = redactGitText(stderr)
	if exit, ok := err.(*exec.ExitError); ok {
		exit.Stderr = []byte(stderr)
	}
	if kind := gitErrorKind(stderr); kind != nil {
		err = fmt.Errorf("%w: %w", kind, err)
	}
	if ctxErr := ctx.Err(); ctxErr != nil && !errors.Is(err, ctxErr) {
		err = fmt.Errorf("%w: %w", ctxErr, err)
	}
	if message := strings.TrimSpace(stderr); message != "" {
		return fmt.Errorf("gitx: %s: %w", message, err)
	}
	return fmt.Errorf("gitx: %w", err)
}

func gitErrorKind(stderr string) error {
	message := strings.ToLower(stderr)
	switch {
	case strings.Contains(message, "fatal: not a git repository"),
		strings.Contains(message, "fatal: this operation must be run in a work tree"):
		return ErrNotRepo
	case strings.Contains(message, "index.lock"),
		strings.Contains(message, "unable to create ") && strings.Contains(message, ".lock"):
		return ErrLocked
	case strings.Contains(message, "could not read username"),
		strings.Contains(message, "authentication failed"),
		strings.Contains(message, "terminal prompts disabled"),
		strings.Contains(message, "permission denied (publickey"):
		return ErrAuthRequired
	default:
		return nil
	}
}

type progressWriter struct {
	buffer   bytes.Buffer
	line     []byte
	progress func(string)
}

func (w *progressWriter) Write(data []byte) (int, error) {
	n, err := w.buffer.Write(data)
	if w.progress == nil {
		return n, err
	}
	for len(data) > 0 {
		end := bytes.IndexAny(data, "\r\n")
		if end < 0 {
			w.line = append(w.line, data...)
			break
		}
		w.line = append(w.line, data[:end]...)
		w.emit()
		data = data[end+1:]
	}
	return n, err
}

func (w *progressWriter) emit() {
	if len(w.line) > 0 {
		w.progress(redactGitText(string(w.line)))
		w.line = w.line[:0]
	}
}
