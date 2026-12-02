package gitx

import (
	"context"
	"errors"
	"strings"
)

var ErrStagedChanges = errors.New("gitx: changes are staged")

// AmendPreview describes the commit and index that a message-only amend will inspect.
type AmendPreview struct {
	Head, Message  string
	Staged, Pushed bool
}

// PreviewAmend reads the full HEAD message, local index and configured upstream.
func (r *Repo) PreviewAmend(ctx context.Context) (AmendPreview, error) {
	head, err := r.head(ctx)
	if err != nil {
		return AmendPreview{}, err
	}
	msg, err := r.run(ctx, "show", "-s", "--no-show-signature", "--format=format:%B", head, "--")
	if err != nil {
		return AmendPreview{}, err
	}
	p := AmendPreview{Head: head, Message: strings.TrimSuffix(string(msg), "\n")}
	_, err = r.run(ctx, "diff", "--quiet", "--cached", "--no-ext-diff", head, "--")
	if hasExitCode(err, 1) {
		p.Staged = true
	} else if err != nil {
		return AmendPreview{}, err
	}
	branch, err := r.currentBranchRef(ctx)
	if err != nil {
		return AmendPreview{}, err
	}
	err = r.checkUnpushed(ctx, branch, head)
	if errors.Is(err, ErrPushed) {
		p.Pushed = true
		err = nil
	}
	return p, err
}

// AmendMessage changes only the supplied HEAD's message. A published HEAD requires confirmation.
func (r *Repo) AmendMessage(ctx context.Context, expectedHead, message string, allowPushed bool) error {
	message, err := workbenchMessage(message)
	if err != nil {
		return err
	}
	return r.write(ctx, func() error {
		p, err := r.PreviewAmend(ctx)
		if err != nil {
			return err
		}
		if p.Head != expectedHead {
			return errors.New("gitx: HEAD changed since preview")
		}
		if p.Staged {
			return ErrStagedChanges
		}
		if p.Pushed && !allowPushed {
			return ErrPushed
		}
		status, err := r.commitFileStatus(ctx)
		if err != nil {
			return err
		}
		if err = r.checkFileCommitOperation(status); err != nil {
			return err
		}
		out, err := r.runWith(ctx, commandOptions{stdin: strings.NewReader(message)}, "commit", "--amend", "--only", "-F", "-")
		if err != nil {
			return r.commitFailure(ctx, out, err)
		}
		return nil
	})
}
