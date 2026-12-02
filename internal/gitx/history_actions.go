package gitx

import (
	"cmp"
	"slices"
)

// GitActionItem describes menu availability. ID and DisabledReason are stable
// identifiers for localization. An empty reason means the action is enabled.
type GitActionItem struct {
	ID             string
	Section        int
	DisabledReason string
	Danger         bool
}

// CommitActionOptions is a snapshot of the repository and current UI selection.
// Callers sharing it between goroutines must treat its slices as immutable.
type CommitActionOptions struct {
	Writable, InteractiveRebase bool
	Operation                   OperationState
	HeadSHA                     string
	Selection                   []string
	CheckedCount                int
}

// CommitActionState describes one log row. Chain is "on", "off", or
// "unknown" if the loaded first-parent chain did not reach its root.
// SquashSelection is ordered newest first; an empty SquashBase means the
// oldest selected commit is the root. Treat result slices as immutable.
type CommitActionState struct {
	Items                            []GitActionItem
	Chain, LoadedParent, LoadedChild string
	CompareOther, SquashBase         string
	SquashSelection                  []string
}

func actionReason(blocked bool, reason string) string {
	if blocked {
		return reason
	}
	return ""
}

func writeActionReason(writable bool, op OperationState) string {
	return cmp.Or(actionReason(!writable, "readOnly"), actionReason(op.Kind != "", "operation"))
}

func firstParentOf(commit LogCommit) string {
	if len(commit.Parents) == 0 {
		return ""
	}
	return commit.Parents[0]
}

func loadedCommitActions(loaded []LogCommit, clicked LogCommit, o CommitActionOptions) CommitActionState {
	state := CommitActionState{Chain: "unknown"}
	byHash := make(map[string]*LogCommit, len(loaded))
	for i := range loaded {
		c := &loaded[i]
		byHash[c.Hash] = c
		if state.LoadedChild == "" && slices.Contains(c.Parents, clicked.Hash) {
			state.LoadedChild = c.Hash
		}
	}
	if parent := firstParentOf(clicked); byHash[parent] != nil {
		state.LoadedParent = parent
	}
	if len(o.Selection) == 2 && o.Selection[0] != o.Selection[1] {
		switch clicked.Hash {
		case o.Selection[0]:
			state.CompareOther = o.Selection[1]
		case o.Selection[1]:
			state.CompareOther = o.Selection[0]
		}
	}
	selected := make(map[string]bool, len(o.Selection))
	for _, sha := range o.Selection {
		selected[sha] = true
	}
	var match []string
	first, last := 0, 0
	for sha, index := o.HeadSHA, 0; sha != "" && index < len(byHash); index++ {
		c := byHash[sha]
		if c == nil {
			break
		}
		if sha == clicked.Hash {
			state.Chain = "on"
		}
		if selected[sha] {
			if len(match) == 0 {
				first = index
			}
			last = index
			match = append(match, sha)
		}
		sha = firstParentOf(*c)
		if sha == "" && state.Chain != "on" {
			state.Chain = "off"
		}
	}
	if len(match) >= 2 && len(match) == len(o.Selection) && last-first+1 == len(match) {
		state.SquashSelection = match
		state.SquashBase = firstParentOf(*byHash[match[len(match)-1]])
	}
	return state
}

// CommitActions evaluates a clicked log row using the loaded pages, newest
// first. It performs no Git I/O. Write operations recheck repository state.
func CommitActions(loaded []LogCommit, clicked LogCommit, o CommitActionOptions) CommitActionState {
	state := loadedCommitActions(loaded, clicked, o)
	block := writeActionReason(o.Writable, o.Operation)
	merge := len(clicked.Parents) > 1
	root := actionReason(len(clicked.Parents) == 0, "noParent")
	mergeParent := cmp.Or(block, actionReason(merge, "mergeParent"))
	parent := cmp.Or(root, actionReason(state.LoadedParent == "", "parentNotLoaded"))
	compare := cmp.Or(actionReason(len(o.Selection) > 2, "compareTooMany"), actionReason(state.CompareOther == "", "compareNeedsTwo"))
	state.Items = []GitActionItem{
		{"copyHash", 1, "", false},
		{"copyShortHash", 1, "", false},
		{"copyMessage", 1, "", false},
		{"checkout", 2, block, false},
		{"newBranch", 2, block, false},
		{"cherryPick", 3, mergeParent, false},
		{"revert", 3, mergeParent, false},
		{"resetTo", 3, block, true},
		{"goParent", 4, parent, false},
		{"goChild", 4, actionReason(state.LoadedChild == "", "noChild"), false},
		{"compareWorktree", 5, "", false},
		{"compareSelected", 5, compare, false},
	}
	if o.HeadSHA == "" {
		return state
	}
	rebaseMerge := actionReason(merge, "rebaseMerge")
	offBranch := actionReason(state.Chain == "off", "rebaseOffBranch")
	rebase := cmp.Or(block, rebaseMerge, offBranch)
	if o.InteractiveRebase {
		squash := cmp.Or(block, actionReason(len(state.SquashSelection) < 2, "squashNeedsAdjacent"))
		state.Items = append(state.Items,
			GitActionItem{"interactiveRebaseFrom", 6, rebase, false},
			GitActionItem{"reword", 6, rebase, false},
			GitActionItem{"drop", 6, rebase, true},
			GitActionItem{"squashSelected", 6, squash, false})
	}
	undo := cmp.Or(block, actionReason(clicked.Hash != o.HeadSHA, "undoNotHead"), rebaseMerge, root)
	fold := cmp.Or(rebase, actionReason(o.CheckedCount < 1, "fixupNeedsFiles"))
	state.Items = append(state.Items,
		GitActionItem{"undoCommit", 7, undo, false},
		GitActionItem{"pushUpTo", 7, cmp.Or(block, offBranch), false},
		GitActionItem{"createTag", 7, block, false},
		GitActionItem{"fixupInto", 8, fold, false},
		GitActionItem{"squashInto", 8, fold, false},
		GitActionItem{"createPatch", 8, rebaseMerge, false})
	return state
}
