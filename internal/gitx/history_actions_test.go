package gitx

import (
	"slices"
	"testing"
)

func TestCommitActionTopologyAndSelection(t *testing.T) {
	loaded := []LogCommit{
		{Hash: "head", Parents: []string{"merge"}},
		{Hash: "merge", Parents: []string{"main", "side"}},
		{Hash: "side", Parents: []string{"root"}},
		{Hash: "main", Parents: []string{"root"}},
		{Hash: "root"},
	}
	opts := CommitActionOptions{Writable: true, HeadSHA: "head", InteractiveRebase: true, Selection: []string{"root", "main"}}
	selected := CommitActions(loaded, loaded[3], opts)
	if selected.Chain != "on" || selected.LoadedChild != "merge" || selected.LoadedParent != "root" ||
		selected.CompareOther != "root" || selected.SquashBase != "" || !slices.Equal(selected.SquashSelection, []string{"main", "root"}) {
		t.Fatalf("adjacent selection to root: %+v", selected)
	}
	side := CommitActions(loaded, loaded[2], opts)
	if side.Chain != "off" || side.CompareOther != "" || side.LoadedChild != "merge" {
		t.Fatalf("second-parent side: %+v", side)
	}
	if child := CommitActions(loaded, loaded[4], opts).LoadedChild; child != "side" {
		t.Fatalf("newest loaded child = %q", child)
	}
	for _, sel := range [][]string{{"head", "root"}, {"head", "side"}, {"main", "main"}, {"main"}} {
		opts.Selection = sel
		if state := CommitActions(loaded, loaded[3], opts); len(state.SquashSelection) != 0 {
			t.Fatalf("squashable %v: %+v", sel, state)
		}
	}
	opts.Selection = []string{"merge", "head"}
	page := CommitActions(loaded[:3], loaded[2], opts)
	if page.Chain != "unknown" || page.LoadedParent != "" || page.SquashBase != "main" || !slices.Equal(page.SquashSelection, []string{"head", "merge"}) {
		t.Fatalf("truncated first-parent chain: %+v", page)
	}
}

func TestCommitActionReasons(t *testing.T) {
	loaded := []LogCommit{{Hash: "M", Parents: []string{"A", "B"}}, {Hash: "A", Parents: []string{"C"}}, {Hash: "B", Parents: []string{"C"}}, {Hash: "C"}}
	base := CommitActionOptions{Writable: true, InteractiveRebase: true, HeadSHA: "M"}
	check := func(state CommitActionState, expected map[string]string) {
		t.Helper()
		for id, want := range expected {
			i := slices.IndexFunc(state.Items, func(item GitActionItem) bool { return item.ID == id })
			if i < 0 {
				t.Fatalf("missing action %q", id)
			}
			if item := state.Items[i]; item.DisabledReason != want || item.Danger != (id == "drop" || id == "resetTo") {
				t.Errorf("action %s = %+v; expected reason %q", id, item, want)
			}
		}
	}
	check(CommitActions(loaded, loaded[0], base), map[string]string{"revert": "mergeParent", "cherryPick": "mergeParent", "resetTo": "", "createPatch": "rebaseMerge", "drop": "rebaseMerge", "undoCommit": "rebaseMerge", "pushUpTo": ""})
	check(CommitActions(loaded, loaded[2], base), map[string]string{"reword": "rebaseOffBranch", "fixupInto": "rebaseOffBranch", "undoCommit": "undoNotHead", "pushUpTo": "rebaseOffBranch"})
	check(CommitActions(loaded[:3], loaded[2], base), map[string]string{"reword": "", "fixupInto": "fixupNeedsFiles", "goParent": "parentNotLoaded", "goChild": "", "compareSelected": "compareNeedsTwo"})
	base.CheckedCount = 2
	base.Selection = []string{"A", "M", "C"}
	check(CommitActions(loaded, loaded[1], base), map[string]string{"fixupInto": "", "squashInto": "", "squashSelected": "", "compareSelected": "compareTooMany"})
	base.Selection = []string{"A", "B"}
	check(CommitActions(loaded, loaded[1], base), map[string]string{"compareSelected": "", "squashSelected": "squashNeedsAdjacent"})
	base.HeadSHA = "C"
	check(CommitActions(loaded, loaded[3], base), map[string]string{"undoCommit": "noParent", "reword": "", "goParent": "noParent"})
	base.Operation.Kind = "merge"
	check(CommitActions(loaded, loaded[0], base), map[string]string{"checkout": "operation", "drop": "operation", "fixupInto": "operation", "resetTo": "operation", "copyHash": "", "goParent": "", "goChild": "noChild"})
	base.Writable = false
	check(CommitActions(loaded, loaded[1], base), map[string]string{"createTag": "readOnly", "revert": "readOnly", "undoCommit": "readOnly", "createPatch": "", "compareWorktree": ""})
	base.InteractiveRebase = false
	items := CommitActions(loaded, loaded[1], base).Items
	if len(items) != 18 || slices.ContainsFunc(items, func(item GitActionItem) bool { return item.ID == "drop" }) {
		t.Fatalf("interactive actions visible: %v", items)
	}
	base.HeadSHA = ""
	if items := CommitActions(loaded, loaded[1], base).Items; len(items) != 12 {
		t.Fatalf("unknown HEAD: %v", items)
	}
}
