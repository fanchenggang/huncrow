package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// CommitOptions selects the options for a Git commit.
type CommitOptions struct {
	Amend, All, Signoff, AllowEmpty bool
	// AmendHead pins the commit shown to the user. AllowPushed confirms
	// rewriting that particular published commit.
	AmendHead   string
	AllowPushed bool
}

var ErrCommitChanged = errors.New("gitx: the selected commit is no longer HEAD")

func (r *Repo) checkAmend(ctx context.Context, options CommitOptions) error {
	if !options.Amend {
		return nil
	}
	head, err := r.head(ctx)
	if err != nil {
		return err
	}
	if options.AmendHead != "" && head != options.AmendHead {
		return ErrCommitChanged
	}
	if options.AllowPushed && options.AmendHead == head {
		return nil
	}
	branch, err := r.currentBranchRef(ctx)
	if err != nil {
		return err
	}
	return r.checkUnpushed(ctx, branch, head)
}

// Commit records the selected changes using msg as the commit message.
func (r *Repo) Commit(ctx context.Context, msg string, options CommitOptions) error {
	args := []string{"commit", "-F", "-"}
	if options.Amend {
		args = append(args, "--amend")
	}
	if options.All {
		args = append(args, "--all")
	}
	if options.Signoff {
		args = append(args, "--signoff")
	}
	if options.AllowEmpty {
		args = append(args, "--allow-empty")
	}
	return r.write(ctx, func() error {
		if err := r.checkAmend(ctx, options); err != nil {
			return err
		}
		out, err := r.runWith(ctx, commandOptions{stdin: strings.NewReader(msg)}, args...)
		if err != nil {
			return r.commitFailure(ctx, out, err)
		}
		return nil
	})
}

// Commit is the identifying information and author date of a commit.
type Commit struct {
	Hash, Short, Subject, Author string
	When                         time.Time
}

// LastCommit reads the commit at HEAD.
func (r *Repo) LastCommit(ctx context.Context) (Commit, error) {
	head, err := r.head(ctx)
	if err != nil {
		return Commit{}, err
	}
	out, err := r.run(ctx, "log", "-1", "--no-show-signature", "--format=format:%H%x00%h%x00%s%x00%an%x00%aI", head, "--")
	if err != nil {
		return Commit{}, err
	}
	fields := strings.Split(string(out), "\x00")
	if len(fields) != 5 {
		return Commit{}, fmt.Errorf("gitx: unexpected git log output %q", out)
	}
	when, err := time.Parse(time.RFC3339, fields[4])
	if err != nil {
		return Commit{}, fmt.Errorf("gitx: parse commit author date: %w", err)
	}
	return Commit{Hash: fields[0], Short: fields[1], Subject: fields[2], Author: fields[3], When: when}, nil
}

// UndoLastCommit moves HEAD back one commit and preserves staged changes.
// A detached HEAD at the root commit cannot be moved back.
func (r *Repo) UndoLastCommit(ctx context.Context) error {
	return r.undoLastCommit(ctx, "")
}

// UndoLastCommitAt is the history-row action. Only the commit that the user
// confirmed may move, and its tree changes stay staged.
func (r *Repo) UndoLastCommitAt(ctx context.Context, expected string) error {
	if !validObjectID(expected) {
		return ErrCommitChanged
	}
	return r.undoLastCommit(ctx, expected)
}

func (r *Repo) undoLastCommit(ctx context.Context, expected string) error {
	return r.write(ctx, func() error {
		head, err := r.head(ctx)
		if err != nil {
			return err
		}
		if expected != "" && head != expected {
			return ErrCommitChanged
		}
		branch, err := r.currentBranchRef(ctx)
		if err != nil {
			return err
		}
		if err := r.checkUnpushed(ctx, branch, head); err != nil {
			return err
		}
		hasParent, err := r.hasCommitParent(ctx, head)
		if err != nil {
			return err
		}
		if hasParent {
			if expected != "" {
				if err := r.checkNoGitOperation(ctx); err != nil {
					return err
				}
				unmerged, err := r.run(ctx, "ls-files", "--unmerged", "-z")
				if err != nil {
					return err
				}
				if len(unmerged) > 0 {
					return ErrUnresolved
				}
				parent, err := r.resolveRevision(ctx, head+"^1", "^{commit}")
				if err != nil {
					return err
				}
				// Compare-and-swap HEAD and record the previous tip together.
				updates := "update HEAD " + parent + " " + head + "\nupdate ORIG_HEAD " + head + "\n"
				_, err = r.runWith(ctx, commandOptions{stdin: strings.NewReader(updates)}, "update-ref", "-m", "reset: moving to "+parent, "--stdin")
				return err
			}
			_, err = r.run(ctx, "reset", "--soft", "HEAD~1")
			return err
		}
		if branch == "" {
			return errors.New("gitx: cannot undo the root commit with a detached HEAD")
		}
		_, err = r.run(ctx, "update-ref", "-d", "HEAD", head)
		return err
	})
}

func (r *Repo) head(ctx context.Context) (string, error) {
	out, err := r.run(ctx, "rev-parse", "--verify", "--quiet", "HEAD")
	if err == nil {
		return strings.TrimSuffix(string(out), "\n"), nil
	}
	if !hasExitCode(err, 1) {
		return "", err
	}
	// A broken HEAD can also make rev-parse exit 1. Git can still resolve
	// the symbolic HEAD reference when its target branch is genuinely unborn.
	branch, branchErr := r.currentBranchRef(ctx)
	if branchErr != nil {
		return "", branchErr
	}
	if branch == "" {
		return "", err
	}
	return "", ErrNoCommits
}

func (r *Repo) currentBranchRef(ctx context.Context) (string, error) {
	out, err := r.run(ctx, "symbolic-ref", "-q", "HEAD")
	if hasExitCode(err, 1) {
		return "", nil
	}
	return strings.TrimSuffix(string(out), "\n"), err
}

func (r *Repo) checkUnpushed(ctx context.Context, branch, head string) error {
	if branch == "" {
		return nil
	}
	out, err := r.run(ctx, "for-each-ref", "--format=%(upstream)", "--", branch)
	if err != nil {
		return err
	}
	upstream := strings.TrimSuffix(string(out), "\n")
	if upstream == "" {
		return nil
	}
	out, err = r.run(ctx, "rev-parse", "--verify", "--quiet", upstream)
	if hasExitCode(err, 1) {
		return nil // The configured tracking ref may have been pruned.
	}
	if err != nil {
		return err
	}
	_, err = r.run(ctx, "merge-base", "--is-ancestor", head, strings.TrimSuffix(string(out), "\n"))
	if err == nil {
		return ErrPushed
	}
	if hasExitCode(err, 1) {
		return nil
	}
	return err
}

func (r *Repo) hasCommitParent(ctx context.Context, head string) (bool, error) {
	// The raw object retains the parent at a shallow clone's boundary.
	out, err := r.run(ctx, "cat-file", "commit", head)
	if err != nil {
		return false, err
	}
	firstLine, rest, ok := bytes.Cut(out, []byte{'\n'})
	if !ok || !bytes.HasPrefix(firstLine, []byte("tree ")) || len(firstLine) != len(head)+len("tree ") {
		return false, fmt.Errorf("gitx: invalid commit object %s", head)
	}
	return bytes.HasPrefix(rest, []byte("parent ")), nil
}

func hasExitCode(err error, code int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == code &&
		!errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded)
}
