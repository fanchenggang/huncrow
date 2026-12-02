package gitx

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/Licoy/huncrow/internal/fsutil"
)

// CommitMessageState is a caller-owned snapshot with the newest successful message first.
type CommitMessageState struct {
	Draft   string
	History []string
}

// CommitMessages reads the workspace's draft and recent successful commit messages.
func (r *Repo) CommitMessages(ctx context.Context, stateDir string) (CommitMessageState, error) {
	return r.editCommitMessages(ctx, stateDir, nil)
}

// SaveCommitDraft stores the complete editor text, including whitespace.
func (r *Repo) SaveCommitDraft(ctx context.Context, stateDir, message string) error {
	_, err := r.editCommitMessages(ctx, stateDir, func(s *CommitMessageState) { s.Draft = message })
	return err
}

// RecordCommitMessage records a successful commit, clearing only its matching draft.
func (r *Repo) RecordCommitMessage(ctx context.Context, stateDir, message string) error {
	if strings.TrimSpace(message) == "" {
		return errors.New("gitx: empty commit history message")
	}
	_, err := r.editCommitMessages(ctx, stateDir, func(s *CommitMessageState) {
		if s.Draft == message {
			s.Draft = ""
		}
		old := slices.DeleteFunc(s.History, func(m string) bool { return m == message })
		s.History = append([]string{message}, old[:min(19, len(old))]...)
	})
	return err
}

func (r *Repo) editCommitMessages(ctx context.Context, stateDir string, edit func(*CommitMessageState)) (s CommitMessageState, err error) {
	if stateDir == "" {
		return s, errors.New("gitx: commit messages require an application state directory")
	}
	scope := r.root
	if r.trust != nil {
		scope = r.trust.Workspace.Path
	}
	if runtime.GOOS == "windows" {
		scope = strings.ToLower(scope)
	}
	file := filepath.Join(stateDir, "git-messages", fmt.Sprintf("%x.json", sha256.Sum256([]byte(filepath.Clean(scope)))))
	err = r.write(ctx, func() error {
		data, err := os.ReadFile(file)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil {
			if err := json.Unmarshal(data, &s); err != nil {
				return err
			}
		}
		if edit == nil {
			return nil
		}
		edit(&s)
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err = json.Marshal(s)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			return err
		}
		return fsutil.WriteFileAtomic(file, data, 0600)
	})
	return s, err
}
