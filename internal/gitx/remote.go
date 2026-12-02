package gitx

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// RemoteOptions selects an optional remote and branch or refspec. Force sets
// the force-with-lease option for pushes. Tags includes tags in the operation.
type RemoteOptions struct {
	Remote, Branch string
	Force, Tags    bool
}

// A transport error retains the exact validated operation, so a terminal
// retry uses the same branch, tag selection and force lease as the form.
type authRetry struct {
	cause error
	argv  []string
}

func (e *authRetry) Error() string { return e.cause.Error() }
func (e *authRetry) Unwrap() error { return e.cause }

// AuthRetryCommand returns a command for PowerShell or a POSIX shell.
// It returns an empty string when err has no credential-free retry.
func AuthRetryCommand(err error, powerShell bool) string {
	var retry *authRetry
	if !errors.As(err, &retry) {
		return ""
	}
	return terminalCommand(retry.argv, powerShell)
}

func (r *Repo) withAuthRetry(err error, args []string) error {
	if !errors.Is(err, ErrAuthRequired) {
		return err
	}
	argv := append([]string{r.git.Path, "-C", r.root}, args...)
	for _, a := range argv {
		if strings.ContainsAny(a, "\r\n\x00") || redactGitText(a) != a {
			return err
		}
	}
	return &authRetry{cause: err, argv: argv}
}

func (r *Repo) runNetwork(ctx context.Context, args ...string) ([]byte, error) {
	out, err := r.run(ctx, args...)
	return out, r.withAuthRetry(err, args)
}

// Fetch retrieves objects and updates remote-tracking refs. Progress runs
// synchronously under the repository write lock and must not call a write
// method on the same repository.
func (r *Repo) Fetch(ctx context.Context, o RemoteOptions, progress func(string)) error {
	return r.runRemote(ctx, "fetch", o, progress)
}

// Pull updates the working tree by fast-forwarding. Progress runs under the
// repository write lock and must not write to the same repository.
func (r *Repo) Pull(ctx context.Context, o RemoteOptions, progress func(string)) error {
	return r.runRemote(ctx, "pull", o, progress)
}

// Push updates remote refs and configures missing upstreams for local
// branches. Progress runs under the repository write lock and must not write
// to the same repository.
func (r *Repo) Push(ctx context.Context, o RemoteOptions, progress func(string)) error {
	return r.runRemote(ctx, "push", o, progress)
}

// CommandLine returns a Git command's argv for a terminal, without the
// forced progress flag. It returns nil when command construction fails.
func (r *Repo) CommandLine(op string, o RemoteOptions) []string {
	args, err := r.remoteArgs(context.Background(), op, o)
	if err != nil {
		return nil
	}
	return append([]string{"git"}, args...)
}

func (r *Repo) runRemote(ctx context.Context, op string, o RemoteOptions, progress func(string)) error {
	return r.write(ctx, func() error {
		args, err := r.remoteArgs(ctx, op, o)
		if err != nil {
			return err
		}
		_, err = r.runWith(ctx, commandOptions{progress: progress}, slices.Insert(slices.Clone(args), 1, "--progress")...)
		return r.withAuthRetry(err, args)
	})
}

func (r *Repo) remoteArgs(ctx context.Context, op string, o RemoteOptions) ([]string, error) {
	if strings.HasPrefix(o.Remote, "-") || strings.HasPrefix(o.Branch, "-") {
		return nil, errors.New("gitx: remote and branch cannot begin with a dash")
	}
	args := []string{op}
	switch op {
	case "fetch":
	case "pull":
		args = append(args, "--ff-only", "--no-rebase")
	case "push":
		if strings.HasPrefix(o.Branch, "+") {
			return nil, errors.New("gitx: unconditional force push is not supported")
		}
		if o.Force {
			args = append(args, "--force-with-lease")
		}
	default:
		return nil, fmt.Errorf("gitx: unknown remote operation %q", op)
	}
	if o.Tags {
		args = append(args, "--tags")
	}
	if op == "push" {
		source, err := r.untrackedPushSource(ctx, o.Branch)
		if err != nil {
			return nil, err
		}
		if source != "" {
			args = append(args, "--set-upstream")
			if o.Branch == "" {
				o.Branch = source
				// A raw local ref name can start with an option or force marker.
				if strings.HasPrefix(source, "-") || strings.HasPrefix(source, "+") {
					o.Branch = localBranchPrefix + source
				}
			}
		}
	}
	if o.Remote == "" && o.Branch != "" {
		o.Remote = "origin"
	}
	if o.Remote != "" {
		args = append(args, o.Remote)
	}
	if o.Branch != "" {
		args = append(args, o.Branch)
	}
	return args, nil
}

func (r *Repo) untrackedPushSource(ctx context.Context, refspec string) (string, error) {
	source, dest, explicitDestination := strings.Cut(refspec, ":")
	if explicitDestination && (source == "" || strings.HasPrefix(dest, "refs/") && !strings.HasPrefix(dest, localBranchPrefix)) {
		return "", nil
	}
	var ref string
	switch {
	case source == "", source == "HEAD":
		current, err := r.currentBranchRef(ctx)
		if err != nil {
			return "", err
		}
		ref = current
	case strings.HasPrefix(source, localBranchPrefix):
		ref = source
	case !strings.HasPrefix(source, "refs/"):
		ref = localBranchPrefix + source
	}
	if ref == "" {
		return "", nil
	}
	out, err := r.run(ctx, "for-each-ref", "--format=%(refname)%00%(upstream)", "--", ref)
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(out)) {
		branch, upstream, found := strings.Cut(strings.TrimSuffix(line, "\n"), "\x00")
		if !found {
			return "", fmt.Errorf("gitx: invalid upstream record %q", line)
		}
		if branch == ref && upstream == "" {
			return strings.TrimPrefix(ref, localBranchPrefix), nil
		}
	}
	return "", nil
}
