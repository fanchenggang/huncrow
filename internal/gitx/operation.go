package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// ErrOperationChanged indicates a different operation or step is now active.
var ErrOperationChanged = errors.New("gitx: operation changed; refresh before continuing")
var ErrUnresolved = errors.New("gitx: unresolved conflicts remain")

// OperationState describes the current sequencer step. Treat its slices as
// immutable when sharing a result. Kind is empty outside an operation.
type OperationState struct {
	Kind, Head, Branch, Target, Onto, Message string
	Step, Total                               int
	Conflicts, Resolved                       []string
	RebaseStop                                string
	PendingStash                              bool
	identity, pendingID                       string
}

func (r *Repo) operationIdentity(ctx context.Context) (OperationState, error) {
	var s OperationState
	if err := ctx.Err(); err != nil {
		return s, err
	}
	if r.trust != nil {
		if err := r.trust.Validate(); err != nil {
			return s, err
		}
	}
	read := func(name string) (string, error) {
		data, err := os.ReadFile(filepath.Join(r.gitDir, filepath.FromSlash(name)))
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		return strings.TrimSpace(string(data)), err
	}
	for _, m := range []struct{ file, kind string }{{"rebase-merge", "rebase"}, {"rebase-apply", "rebase"}, {"MERGE_HEAD", "merge"}, {"CHERRY_PICK_HEAD", "cherry-pick"}, {"REVERT_HEAD", "revert"}, {"sequencer/todo", "sequence"}, {"BISECT_START", "bisect"}} {
		info, err := os.Stat(filepath.Join(r.gitDir, filepath.FromSlash(m.file)))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return s, err
		}
		s.Kind = m.kind
		head, err := r.head(ctx)
		if err != nil {
			return s, err
		}
		s.Head = head
		branch, err := r.currentBranchRef(ctx)
		if err != nil {
			return s, err
		}
		s.Branch = strings.TrimPrefix(branch, "refs/heads/")
		if m.kind == "rebase" {
			name, err := read(m.file + "/head-name")
			if err != nil {
				return s, err
			}
			s.Branch = strings.TrimPrefix(name, "refs/heads/")
			s.Onto, err = read(m.file + "/onto")
			if err != nil {
				return s, err
			}
			s.Target, err = read("REBASE_HEAD")
			if err != nil {
				return s, err
			}
			stepFile, totalFile := "msgnum", "end"
			if m.file == "rebase-apply" {
				stepFile, totalFile = "next", "last"
			}
			step, err := read(m.file + "/" + stepFile)
			if err != nil {
				return s, err
			}
			total, err := read(m.file + "/" + totalFile)
			if err != nil {
				return s, err
			}
			s.Step, _ = strconv.Atoi(step)
			s.Total, _ = strconv.Atoi(total)
		} else {
			v, err := read(m.file)
			if err != nil {
				return s, err
			}
			if m.kind == "sequence" {
				fields := strings.Fields(v)
				if len(fields) < 2 {
					return s, errors.New("gitx: incomplete sequencer state")
				}
				switch fields[0] {
				case "pick":
					s.Kind = "cherry-pick"
				case "revert":
					s.Kind = "revert"
				default:
					return s, errors.New("gitx: unknown sequencer state")
				}
				s.Target = fields[1]
			} else {
				s.Target = v
			}
		}
		s.identity = fmt.Sprintf("%s/%s/%s/%d/%d", s.Kind, s.Head, s.Target, s.Step, info.ModTime().UnixNano())
		break
	}
	return s, nil
}

// OperationState reads the active operation, its message, conflicted paths
// and resolve-undo paths still available for review.
func (r *Repo) OperationState(ctx context.Context) (OperationState, error) {
	s, err := r.operationIdentity(ctx)
	if err != nil {
		return s, err
	}
	out, err := r.run(ctx, "diff", "--name-only", "--diff-filter=U", "-z", "--")
	if err != nil {
		return s, err
	}
	for _, p := range bytes.Split(out, []byte{0}) {
		if len(p) > 0 {
			s.Conflicts = append(s.Conflicts, string(p))
		}
	}
	pending, err := r.pendingStash(ctx)
	if err != nil {
		return s, err
	}
	s.PendingStash = pending.Hash != ""
	s.pendingID = pending.Hash
	if s.Kind == "rebase" {
		s.RebaseStop, err = r.rebaseStop(len(s.Conflicts) > 0)
		if err != nil {
			return s, err
		}
	}
	if s.Kind == "" {
		return s, nil
	}
	msg, err := os.ReadFile(filepath.Join(r.gitDir, "MERGE_MSG"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return s, err
	}
	var lines []string
	for line := range strings.SplitSeq(string(msg), "\n") {
		if !strings.HasPrefix(line, "#") {
			lines = append(lines, line)
		}
	}
	s.Message = strings.TrimSpace(strings.Join(lines, "\n"))
	undo, err := r.run(ctx, "ls-files", "--resolve-undo", "-z")
	if err != nil {
		return s, err
	}
	entries, err := parseConflictEntries(undo)
	if err != nil {
		return s, err
	}
	for name := range entries {
		if !slices.Contains(s.Conflicts, name) {
			s.Resolved = append(s.Resolved, name)
		}
	}
	slices.Sort(s.Resolved)
	return s, nil
}

// ControlOperation continues, skips or aborts the operation from a prior read.
// Skip is available during rebase and cherry-pick. Git hooks run normally.
func (r *Repo) ControlOperation(ctx context.Context, expected OperationState, action string) error {
	return r.finishOperation(ctx, expected, action, "")
}

// CommitMerge records the completed merge using a user-supplied message.
func (r *Repo) CommitMerge(ctx context.Context, expected OperationState, message string) error {
	if strings.TrimSpace(message) == "" {
		return errors.New("gitx: empty merge message")
	}
	return r.finishOperation(ctx, expected, "commit", message)
}

func (r *Repo) finishOperation(ctx context.Context, expected OperationState, action, message string) error {
	return r.write(ctx, func() error {
		s, err := r.OperationState(ctx)
		if err != nil {
			return err
		}
		if s.Kind == "" && action == "continue" && s.pendingID != "" && s.pendingID == expected.pendingID {
			if err := r.restorePendingIntegrationStash(ctx); err != nil {
				return err
			}
			r.pruneMergeDrafts(ctx, s)
			return nil
		}
		if expected.identity == "" || s.identity != expected.identity {
			return ErrOperationChanged
		}
		if s.Kind != "merge" && s.Kind != "rebase" && s.Kind != "cherry-pick" && s.Kind != "revert" {
			return errors.New("gitx: operation has no sequencer controls")
		}
		var args []string
		switch action {
		case "continue", "commit":
			if len(s.Conflicts) > 0 {
				return ErrUnresolved
			}
			if action == "commit" {
				if s.Kind != "merge" {
					return errors.New("gitx: custom commit is only available for a merge")
				}
				args = []string{"commit", "-F", "-"}
			} else if s.Kind == "merge" {
				args = []string{"commit", "--no-edit"}
			} else {
				args = []string{s.Kind, "--continue"}
			}
		case "skip":
			if s.Kind != "cherry-pick" && s.Kind != "rebase" {
				return errors.New("gitx: skip unavailable for this operation")
			}
			args = []string{s.Kind, "--skip"}
		case "abort":
			args = []string{s.Kind, "--abort"}
		default:
			return fmt.Errorf("gitx: invalid operation action %q", action)
		}
		_, err = r.runWith(ctx, commandOptions{stdin: strings.NewReader(message), env: []string{"GIT_EDITOR=true"}}, args...)
		after, stateErr := r.operationIdentity(ctx)
		if stateErr == nil && after.identity != s.identity {
			r.pruneMergeDrafts(ctx, after)
		}
		if err != nil || stateErr != nil {
			return errors.Join(err, stateErr)
		}
		if after.Kind == "" {
			pending, err := r.pendingStash(ctx)
			if err != nil {
				return err
			}
			if pending.Hash != "" && pending.Operation == s.Kind {
				return r.restorePendingIntegrationStash(ctx)
			}
		}
		return nil
	})
}
