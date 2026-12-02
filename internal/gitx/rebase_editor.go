package gitx

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
)

// RebasePreset initializes the editor from a log action. Kind is empty,
// reword, drop or squash. Treat SHAs as immutable.
type RebasePreset struct {
	Kind string
	SHAs []string
}

// RebaseRow is one row in todo order. Its index in the original plan is stable.
type RebaseRow struct {
	RebaseCommit
	OriginalIndex int
	Action        string
	Selected      bool
	message       string
	edited        bool
}

// RebaseEditor is the native interactive rebase form. 只能单 goroutine 使用.
// Pass a Draft to workers so subsequent edits cannot affect an active request.
type RebaseEditor struct {
	life                      *atomic.Int32
	plan                      RebasePlan
	rows                      []RebaseRow
	focus, anchor             string
	ConfirmPushed, UpdateRefs bool
}

const (
	rebaseEditOpen int32 = iota
	rebaseEditRunning
	rebaseEditClosed
)

// OpenRebaseEditor loads the requested plan. Cancel ctx when the form closes
// or another base is selected while the plan is loading.
func (r *Repo) OpenRebaseEditor(ctx context.Context, base string, preset RebasePreset) (*RebaseEditor, error) {
	p, err := r.PlanRebase(ctx, base)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return NewRebaseEditor(p, preset)
}

// NewRebaseEditor takes an immutable plan (oldest first) and optional log preset.
func NewRebaseEditor(p RebasePlan, preset RebasePreset) (*RebaseEditor, error) {
	e := &RebaseEditor{plan: p, life: new(atomic.Int32)}
	chosen := map[string]bool{}
	for _, id := range preset.SHAs {
		chosen[id] = true
	}
	switch preset.Kind {
	case "":
		if len(chosen) != 0 {
			return nil, errors.New("gitx: unexpected preset commits")
		}
	case "drop", "reword":
		if len(chosen) != 1 {
			return nil, errors.New("gitx: select one preset commit")
		}
	case "squash":
		if len(chosen) < 2 {
			return nil, errors.New("gitx: select adjacent commits to squash")
		}
	default:
		return nil, errors.New("gitx: invalid rebase preset")
	}
	first, last, matches := -1, -1, 0
	for i, c := range p.Commits {
		row := RebaseRow{RebaseCommit: c, OriginalIndex: i, Action: "pick"}
		if chosen[c.Hash] {
			if first < 0 {
				first = i
			}
			last = i
			matches++
			if preset.Kind != "squash" || i != first {
				row.Action = preset.Kind
			}
			row.Selected = true
		}
		e.rows = append(e.rows, row)
	}
	if p.Blocked != "" {
		return e, nil
	}
	if matches != len(chosen) || preset.Kind == "squash" && last-first+1 != matches {
		return nil, errors.New("gitx: preset commits do not match this plan")
	}
	if len(e.rows) > 0 {
		if first < 0 {
			first = 0
			e.rows[0].Selected = true
		}
		e.focus, e.anchor = e.rows[first].Hash, e.rows[first].Hash
	}
	return e, nil
}

// Rows returns a snapshot of the editable list, including the current selection.
// Treat commit metadata, including Branches, as immutable.
func (e *RebaseEditor) Rows() []RebaseRow { return slices.Clone(e.rows) }
func (e *RebaseEditor) indexOf(sha string) int {
	return slices.IndexFunc(e.rows, func(r RebaseRow) bool { return r.Hash == sha })
}
func (e *RebaseEditor) FocusedIndex() int { return e.indexOf(e.focus) }

// Select focuses a row. Extend selects the range from the anchor; toggle adds
// or removes the row. Combining both adds the range to the current selection.
func (e *RebaseEditor) Select(index int, extend, toggle bool) {
	if index < 0 || index >= len(e.rows) {
		return
	}
	e.focus = e.rows[index].Hash
	anchor := e.indexOf(e.anchor)
	if !extend || anchor < 0 {
		e.anchor = e.focus
		anchor = index
	}
	if !extend && toggle {
		e.rows[index].Selected = !e.rows[index].Selected
		return
	}
	for i := range e.rows {
		inside := i >= min(anchor, index) && i <= max(anchor, index)
		e.rows[i].Selected = inside || toggle && e.rows[i].Selected
	}
}

// MoveSelection inserts the selected rows as a block at the specified final
// index of its first row, preserving relative order inside each group.
func (e *RebaseEditor) MoveSelection(to int) {
	var picked, others []RebaseRow
	for _, r := range e.rows {
		if r.Selected {
			picked = append(picked, r)
		} else {
			others = append(others, r)
		}
	}
	if len(picked) == 0 {
		return
	}
	to = max(0, min(to, len(others)))
	e.rows = slices.Insert(others, to, picked...)
	e.ConfirmPushed = false
}

// StepSelection moves selected runs one position up or down, without merging
// disjoint runs. A run at the top or bottom stays at that boundary.
func (e *RebaseEditor) StepSelection(delta int) {
	if delta != -1 && delta != 1 {
		return
	}
	for n := 0; n < len(e.rows); n++ {
		i := n
		if delta == 1 {
			i = len(e.rows) - 1 - n
		}
		j := i + delta
		if j >= 0 && j < len(e.rows) && e.rows[i].Selected && !e.rows[j].Selected {
			e.rows[i], e.rows[j] = e.rows[j], e.rows[i]
			e.ConfirmPushed = false
		}
	}
}

// SetAction applies a todo action to all selected commits.
func (e *RebaseEditor) SetAction(action string) error {
	if !validRebaseAction(action) {
		return errors.New("gitx: unknown rebase action")
	}
	for i, r := range e.rows {
		if r.Selected && r.Action != action {
			e.rows[i].Action = action
			e.ConfirmPushed = false
		}
	}
	return nil
}

func validRebaseAction(action string) bool {
	return slices.Contains([]string{"pick", "reword", "edit", "squash", "fixup", "drop"}, action)
}

// RebaseMessage identifies an editable group and its current message.
type RebaseMessage struct {
	Head, Count int
	Text        string
}

type editGroup struct {
	head    int
	members []int
}

func (e *RebaseEditor) groups() []editGroup {
	var groups []editGroup
	for i, r := range e.rows {
		switch r.Action {
		case "drop":
		case "squash", "fixup":
			if n := len(groups); n > 0 {
				groups[n-1].members = append(groups[n-1].members, i)
			}
		default:
			groups = append(groups, editGroup{head: i})
		}
	}
	return groups
}
func (e *RebaseEditor) groupMessage(g editGroup) (string, bool) {
	head := e.rows[g.head]
	if head.Action != "pick" && head.Action != "reword" {
		return "", false
	}
	parts := []string{strings.TrimRight(head.Body, "\n")}
	for _, i := range g.members {
		if e.rows[i].Action == "squash" {
			parts = append(parts, strings.TrimRight(e.rows[i].Body, "\n"))
		}
	}
	if len(parts) == 1 && head.Action != "reword" {
		return "", false
	}
	if head.edited {
		return head.message, true
	}
	return strings.Join(parts, "\n\n"), true
}

// Message returns the group message edited from a reword, squash or fixup row.
func (e *RebaseEditor) Message(index int) (RebaseMessage, bool) {
	for _, g := range e.groups() {
		if index == g.head || slices.Contains(g.members, index) {
			msg, ok := e.groupMessage(g)
			return RebaseMessage{g.head, 1 + len(g.members), msg}, ok
		}
	}
	return RebaseMessage{}, false
}
func (e *RebaseEditor) SetMessage(index int, value string) bool {
	m, ok := e.Message(index)
	if !ok {
		return false
	}
	e.rows[m.Head].message = value
	e.rows[m.Head].edited = true
	e.ConfirmPushed = false
	return true
}

// RebaseDraft is immutable after creation. Invalid contains a stable reason
// for disabling Run. Preview remains available for unchanged or unconfirmed drafts.
type RebaseDraft struct {
	Plan                       RebasePlan
	Entries                    []RebaseEntry
	UpdateRefs, RewritesPushed bool
	StayingBranches            []string
	Invalid                    string
	confirmPushed              bool
	life                       *atomic.Int32
}

func (e *RebaseEditor) Draft() RebaseDraft {
	d := RebaseDraft{life: e.life, Plan: e.plan, UpdateRefs: e.UpdateRefs && e.plan.SupportsUpdateRefs, confirmPushed: e.ConfirmPushed}
	if e.plan.Head == "" {
		d.Invalid = "closed"
		return d
	}
	if e.plan.Blocked != "" {
		d.Invalid = e.plan.Blocked
		return d
	}
	d.Entries = make([]RebaseEntry, len(e.rows))
	for i, r := range e.rows {
		d.Entries[i] = RebaseEntry{SHA: r.Hash, Action: r.Action}
	}
	for _, g := range e.groups() {
		if msg, ok := e.groupMessage(g); ok {
			d.Entries[g.head].Message = msg
			if strings.TrimSpace(msg) == "" {
				d.Invalid = "missing-message"
			}
		}
	}
	if d.UpdateRefs && e.plan.Base == "" {
		for _, r := range e.rows {
			if r.Action != "drop" {
				break
			}
			for _, b := range r.Branches {
				if !slices.Contains(d.StayingBranches, b) {
					d.StayingBranches = append(d.StayingBranches, b)
				}
			}
		}
	}
	if issue := rebaseProblem(e.plan, d.Entries); issue != "" {
		d.Invalid = issue
		return d
	}
	first := firstRewritten(e.plan, d.Entries)
	d.RewritesPushed = rewritesPushed(e.plan, d.Entries, first)
	if d.Invalid == "" {
		switch {
		case first == len(d.Entries):
			d.Invalid = "unchanged"
		case d.RewritesPushed && !d.confirmPushed:
			d.Invalid = "confirmPushed"
		}
	}
	return d
}

// Cancel discards an unsubmitted edit. In-progress Git operations are managed
// separately through the operation banner and its explicit abort command.
func (e *RebaseEditor) Cancel() bool {
	if e.life != nil && !e.life.CompareAndSwap(rebaseEditOpen, rebaseEditClosed) && e.life.Load() == rebaseEditRunning {
		return false
	}
	*e = RebaseEditor{}
	return true
}

func (d RebaseDraft) Preview(ctx context.Context, r *Repo) (string, error) {
	if d.life == nil || d.life.Load() == rebaseEditClosed {
		return "", errors.New("gitx: rebase editor closed")
	}
	if d.Invalid != "" && d.Invalid != "unchanged" && d.Invalid != "confirmPushed" {
		return "", fmt.Errorf("gitx: rebase unavailable: %s", d.Invalid)
	}
	return r.PreviewRebase(ctx, d.Plan, d.Entries, d.UpdateRefs)
}
func (d RebaseDraft) Run(ctx context.Context, r *Repo, stash bool) (IntegrationResult, error) {
	if d.Invalid != "" {
		return IntegrationResult{}, fmt.Errorf("gitx: rebase unavailable: %s", d.Invalid)
	}
	if d.life == nil || !d.life.CompareAndSwap(rebaseEditOpen, rebaseEditRunning) {
		return IntegrationResult{}, errors.New("gitx: rebase editor is closed or submitting")
	}
	result, err := r.interactiveRebase(ctx, d.Plan, d.Entries, d.UpdateRefs, stash, d.confirmPushed)
	if err == nil || result.Open {
		d.life.Store(rebaseEditClosed)
	} else {
		d.life.Store(rebaseEditOpen)
	}
	return result, err
}
