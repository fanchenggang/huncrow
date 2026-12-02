package gitx

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/gob"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/Licoy/huncrow/internal/fsutil"
)

// DefaultChangelist always exists and its name is localized by the caller.
const DefaultChangelist = "default"

// Changelist describes a group in creation order. Treat values as immutable when shared.
type Changelist struct {
	ID, Name string
}

// ChangelistState is a caller-owned snapshot. Mutate it on a single goroutine.
// Assignment includes default-list members so changing Active affects only new paths.
type ChangelistState struct {
	Lists      []Changelist
	Active     string
	Assignment map[string]string
}

// NewChangelistState starts with an empty default changelist.
func NewChangelistState() ChangelistState {
	return ChangelistState{[]Changelist{{ID: DefaultChangelist}}, DefaultChangelist, map[string]string{}}
}

// ListOf resolves the group of a changed path.
func (s ChangelistState) ListOf(path string) string {
	if id := s.Assignment[path]; id != "" {
		return id
	}
	return DefaultChangelist
}

func (s ChangelistState) listIndex(id string) int {
	return slices.IndexFunc(s.Lists, func(list Changelist) bool { return list.ID == id })
}

func changelistName(name string) (string, error) {
	runes := []rune(strings.TrimSpace(name))
	if len(runes) == 0 {
		return "", errors.New("gitx: empty changelist name")
	}
	return string(runes[:min(len(runes), 100)]), nil
}

// Add appends a named list and returns its stable identifier.
func (s *ChangelistState) Add(name string) (string, error) {
	name, err := changelistName(name)
	if err != nil {
		return "", err
	}
	id := rand.Text()
	s.Lists = append(s.Lists, Changelist{id, name})
	return id, nil
}

// Rename changes a user-created list's display name.
func (s *ChangelistState) Rename(id, name string) error {
	index := s.listIndex(id)
	if index < 0 || id == DefaultChangelist {
		return errors.New("gitx: cannot rename changelist")
	}
	name, err := changelistName(name)
	if err != nil {
		return err
	}
	s.Lists[index].Name = name
	return nil
}

// Remove returns all members of a deleted list to the default list.
func (s *ChangelistState) Remove(id string) error {
	index := s.listIndex(id)
	if index < 0 || id == DefaultChangelist {
		return errors.New("gitx: cannot remove changelist")
	}
	s.Lists = slices.Delete(s.Lists, index, index+1)
	for path, assigned := range s.Assignment {
		if assigned == id {
			s.Assignment[path] = DefaultChangelist
		}
	}
	if s.Active == id {
		s.Active = DefaultChangelist
	}
	return nil
}

// SetActive chooses the list for newly changed paths.
func (s *ChangelistState) SetActive(id string) error {
	if s.listIndex(id) < 0 {
		return errors.New("gitx: unknown changelist")
	}
	s.Active = id
	return nil
}

// Move assigns all selected changed paths together. A stale selection fails as a unit.
func (s *ChangelistState) Move(paths []string, id string) error {
	if s.listIndex(id) < 0 {
		return errors.New("gitx: unknown changelist")
	}
	for _, path := range paths {
		if _, ok := s.Assignment[path]; !ok {
			return fmt.Errorf("gitx: path no longer belongs to a changelist: %q", path)
		}
	}
	for _, path := range paths {
		s.Assignment[path] = id
	}
	return nil
}

// Sync applies a complete changed-path snapshot. Nil means status is unknown;
// a non-nil empty slice clears assignments. Existing members keep their group.
func (s *ChangelistState) Sync(changed []string) error {
	if changed == nil {
		return nil
	}
	next := make(map[string]string, len(changed))
	for _, path := range changed {
		if path == "" {
			return errors.New("gitx: empty changed path")
		}
		id, ok := s.Assignment[path]
		if !ok {
			id = s.Active
		}
		next[path] = id
	}
	s.Assignment = next
	return nil
}

// Changelists loads a detached snapshot from the app's state directory for this worktree.
func (r *Repo) Changelists(ctx context.Context, stateDir string) (ChangelistState, error) {
	return r.EditChangelists(ctx, stateDir, nil)
}

// EditChangelists serializes a read/modify/write transaction across Repo instances
// within the application. The callback runs under the repository write lock and
// must not call other repository methods. Its error discards all changes.
func (r *Repo) EditChangelists(ctx context.Context, stateDir string, edit func(*ChangelistState) error) (ChangelistState, error) {
	if stateDir == "" {
		return ChangelistState{}, errors.New("gitx: changelists require an application state directory")
	}
	root := filepath.Clean(r.Root())
	if runtime.GOOS == "windows" {
		root = strings.ToLower(root)
	}
	file := filepath.Join(stateDir, "git-changelists", fmt.Sprintf("%x.v1", sha256.Sum256([]byte(root))))
	var state ChangelistState
	err := r.write(ctx, func() error {
		var err error
		state, err = readChangelists(file)
		if err != nil || edit == nil {
			return err
		}
		old := ChangelistState{slices.Clone(state.Lists), state.Active, maps.Clone(state.Assignment)}
		if err := edit(&state); err != nil {
			return err
		}
		if old.Active == state.Active && slices.Equal(old.Lists, state.Lists) && maps.Equal(old.Assignment, state.Assignment) {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			return err
		}
		// Git paths are raw bytes on Unix; binary encoding preserves them on restart.
		var data bytes.Buffer
		if err := gob.NewEncoder(&data).Encode(state); err != nil {
			return err
		}
		return fsutil.WriteFileAtomic(file, data.Bytes(), 0o600)
	})
	if err != nil {
		return ChangelistState{}, err
	}
	return state, nil
}

func readChangelists(path string) (ChangelistState, error) {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return NewChangelistState(), nil
	}
	if err != nil {
		return ChangelistState{}, err
	}
	defer file.Close()
	var state ChangelistState
	if err := gob.NewDecoder(file).Decode(&state); err != nil {
		return ChangelistState{}, err
	}
	if len(state.Lists) == 0 || state.Lists[0].ID != DefaultChangelist || state.listIndex(state.Active) < 0 || state.Assignment == nil {
		return ChangelistState{}, errors.New("gitx: invalid saved changelists")
	}
	return state, nil
}
