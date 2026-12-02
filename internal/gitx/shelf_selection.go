package gitx

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// ShelfSelection lists the originally selected paths, including any rows the
// form should disable. Treat its slices as immutable when sharing it.
type ShelfSelection struct{ Paths, Submodules []string }

// ShelfSubmodulesError identifies all selected gitlinks and embedded repositories.
// The selection can be corrected before any paths are saved or changed.
type ShelfSubmodulesError struct{ Paths []string }

func (e *ShelfSubmodulesError) Error() string {
	return fmt.Sprintf("gitx: cannot shelve submodules: %q", e.Paths)
}

// ShelfSelection uses all checked rows when invoked on a checked row; otherwise
// it uses just the invoked row. An empty row opens the form on the checked set.
func (r *Repo) ShelfSelection(ctx context.Context, row string, checked []string) (ShelfSelection, error) {
	paths := checked
	if row != "" && !slices.Contains(checked, row) {
		paths = []string{row}
	}
	return r.shelfSelection(ctx, paths)
}

func (r *Repo) shelfSelection(ctx context.Context, paths []string) (ShelfSelection, error) {
	result := ShelfSelection{}
	wanted := slices.Clone(paths)
	sort.Strings(wanted)
	wanted = slices.Compact(wanted)
	if len(wanted) == 0 {
		return result, ErrNothingToStash
	}
	ignoreCase, err := r.discardIgnoreCase(ctx)
	if err != nil {
		return result, err
	}
	modes := discardModes{wanted: make(map[string]*discardPathState), ignoreCase: ignoreCase}
	for _, input := range wanted {
		name, err := discardPath(strings.TrimSuffix(input, "/"))
		if err != nil {
			return result, err
		}
		if strings.HasSuffix(input, "/") {
			// With --untracked-files=all the directory row denotes an embedded repository.
			result.Submodules = append(result.Submodules, input)
			continue
		}
		modes.wanted[modes.key(name)] = &discardPathState{}
	}
	if len(modes.wanted) > 0 {
		if _, err := r.discardPathStates(ctx, modes); err != nil {
			return result, err
		}
	}
	for _, input := range wanted {
		if strings.HasSuffix(input, "/") {
			continue
		}
		name, _ := discardPath(input)
		if modes.wanted[modes.key(name)].gitlink {
			result.Submodules = append(result.Submodules, input)
		} else {
			result.Paths = append(result.Paths, input)
		}
	}
	sort.Strings(result.Submodules)
	return result, nil
}
