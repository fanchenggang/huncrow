package gitx

import "cmp"

// RefActionOptions describes the displayed repository and selected ref.
// CurrentBranch and Upstream are short names; detached HEAD has no branch.
// Operation's slices must be treated as immutable when sharing this snapshot.
type RefActionOptions struct {
	Writable, Remotes, Worktrees bool
	CurrentBranch, Upstream      string
	Operation                    OperationState
}

// RefActions lists the actions applicable to a local branch, remote branch
// or tag. It reads no repository state and never starts an operation.
func RefActions(ref CommitRef, o RefActionOptions) []GitActionItem {
	if ref.Name == "" || (ref.Kind != RefLocal && ref.Kind != RefRemote && ref.Kind != RefTag) {
		return nil
	}
	current := ref.Kind == RefLocal && ref.Name == o.CurrentBranch
	block := writeActionReason(o.Writable, o.Operation)
	isCurrent := actionReason(current, "isCurrent")
	other := cmp.Or(block, isCurrent)
	items := []GitActionItem{
		{"checkout", 1, other, false},
		{"newFrom", 1, block, false},
	}
	if ref.Kind != RefTag {
		items = append(items,
			GitActionItem{"merge", 2, other, false},
			GitActionItem{"rebaseOnto", 2, other, false})
		if ref.Kind == RefRemote || (!current && o.Upstream != "") {
			items = append(items, GitActionItem{"pull", 2, cmp.Or(block, actionReason(o.CurrentBranch == "", "detached")), false})
		}
		if current {
			items = append(items, GitActionItem{"push", 2, block, false})
		}
	}
	if ref.Kind == RefLocal {
		items = append(items,
			GitActionItem{"rename", 3, block, false},
			GitActionItem{"delete", 3, cmp.Or(block, actionReason(current, "deleteCurrent")), true})
	}
	items = append(items, GitActionItem{"copyName", 4, "", false}, GitActionItem{"copyRef", 4, "", false})
	if ref.Kind != RefTag {
		items = append(items, GitActionItem{"filterLog", 5, "", false})
	}
	items = append(items,
		GitActionItem{"showInLog", 5, "", false},
		GitActionItem{"compareWithCurrent", 6, isCurrent, false},
		GitActionItem{"compareWithWorktree", 6, "", false})
	if !o.Remotes {
		return items
	}
	switch ref.Kind {
	case RefTag:
		items = append(items, GitActionItem{"pushTag", 7, block, false}, GitActionItem{"deleteTag", 7, block, true})
	case RefRemote:
		items = append(items, GitActionItem{"deleteRemoteBranch", 7, block, true})
	case RefLocal:
		items = append(items,
			GitActionItem{"setUpstream", 7, block, false},
			GitActionItem{"unsetUpstream", 7, cmp.Or(block, actionReason(o.Upstream == "", "noUpstream")), false})
		if o.Worktrees {
			items = append(items, GitActionItem{"checkoutInWorktree", 7, other, false})
		}
	}
	return items
}

// BranchQuickActions supplies the Branches page commands from the same write
// policy as RefActions. Commit opens the commit view even in a read-only repo.
func BranchQuickActions(o RefActionOptions) []GitActionItem {
	block := writeActionReason(o.Writable, o.Operation)
	readOnly := actionReason(!o.Writable, "readOnly")
	items := []GitActionItem{
		{"update", 1, block, false},
		{"commit", 1, "", false},
		{"push", 1, cmp.Or(readOnly, actionReason(o.CurrentBranch == "", "detached")), false},
	}
	if o.Operation.Kind != "" {
		items = append(items, GitActionItem{"continue", 1, readOnly, false}, GitActionItem{"abort", 1, readOnly, true})
	}
	return append(items, GitActionItem{"newBranch", 1, block, false}, GitActionItem{"checkoutRevision", 1, block, false})
}
