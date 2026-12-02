package gitx

import (
	"errors"
	"slices"
	"sort"
	"strings"
)

// MergeEditor is a shareable editor snapshot. Treat Chunks and Draft.Decisions
// as immutable. Every edit returns a new snapshot suitable for undo/redo.
type MergeEditor struct {
	Chunks                       []MergeChunk
	Draft                        MergeDraft
	DraftDiffers, DraftUnaligned bool
	file                         MergeFile
	eol                          string
}

func lineOffsets(text string) []int {
	pos := []int{0}
	for i := range len(text) {
		if text[i] == '\n' {
			pos = append(pos, i+1)
		}
	}
	if pos[len(pos)-1] != len(text) {
		pos = append(pos, len(text))
	}
	return pos
}

// NewMergeEditor starts at base, restores a matching draft, or opens the
// actual worktree result of a resolved file. Result offsets are UTF-8 bytes.
func NewMergeEditor(f MergeFile) (MergeEditor, error) {
	if !f.Editable() {
		return MergeEditor{}, errors.New("gitx: merge requires two editable sides")
	}
	m := MergeEditor{file: f, eol: "\n"}
	for _, side := range []string{f.Ours.Text, f.Theirs.Text, f.Base.Text} {
		if i := strings.IndexByte(side, '\n'); i >= 0 {
			if i > 0 && side[i-1] == '\r' {
				m.eol = "\r\n"
			}
			break
		}
	}
	for _, c := range f.Chunks {
		if c.Kind != "common" {
			m.Chunks = append(m.Chunks, c)
		}
	}
	m = m.Revert()
	if f.Resolved && !f.WorktreeTextAvailable {
		return MergeEditor{}, errors.New("gitx: resolved working text is unavailable")
	}
	worktree := f.WorktreeText
	if !strings.Contains(f.Ours.Text, "\r") && !strings.Contains(f.Theirs.Text, "\r") && !strings.Contains(f.Base.Text, "\r") {
		worktree = strings.ReplaceAll(worktree, "\r\n", "\n")
	}
	if d := f.Draft; d != nil {
		m.DraftDiffers = f.Resolved && worktree != d.Result
		// Legacy drafts without usable ranges still own their entire manual text.
		if validMergeDraft(*d) && len(d.Decisions) == len(m.Chunks) {
			end := 0
			good := true
			for _, decision := range d.Decisions {
				onLine := func(pos int) bool { return pos == 0 || pos == len(d.Result) || d.Result[pos-1] == '\n' }
				if decision.NoRange || decision.Start < end || !onLine(decision.Start) || !onLine(decision.End) {
					good = false
					break
				}
				end = decision.End
			}
			if good {
				m.Draft = *d
				return m, nil
			}
		}
		m.DraftUnaligned = true
		return m.manualResult(d.Result), nil
	}
	if f.Resolved {
		switch worktree {
		case f.Ours.Text:
			return m.AcceptFile("ours"), nil
		case f.Theirs.Text:
			return m.AcceptFile("theirs"), nil
		default:
			return m.manualResult(worktree), nil
		}
	}
	return m, nil
}

func (m MergeEditor) manualResult(text string) MergeEditor {
	m.Draft = MergeDraft{Result: text, Decisions: make([]MergeDecision, len(m.Chunks))}
	for i := range m.Chunks {
		d := MergeDecision{Choice: "edited", Start: len(text), End: len(text)}
		if i == 0 {
			d.Start = 0
		}
		m.Draft.Decisions[i] = d
	}
	return m
}

// Revert resets all choices to the merge base.
func (m MergeEditor) Revert() MergeEditor {
	pos := lineOffsets(m.file.Base.Text)
	m.Draft = MergeDraft{Result: m.file.Base.Text, Decisions: make([]MergeDecision, len(m.Chunks))}
	for i, c := range m.Chunks {
		m.Draft.Decisions[i] = MergeDecision{Choice: "pending", Start: pos[c.BaseRange.Start], End: pos[c.BaseRange.End],
			OursDone: c.Kind == "theirs", TheirsDone: c.Kind == "ours"}
	}
	return m
}

// AcceptFile replaces the whole result with one side, including manual edits.
func (m MergeEditor) AcceptFile(side string) MergeEditor {
	text := m.file.Ours.Text
	if side == "theirs" {
		text = m.file.Theirs.Text
	} else if side != "ours" {
		return m
	}
	pos := lineOffsets(text)
	m.Draft = MergeDraft{Result: text, Decisions: make([]MergeDecision, len(m.Chunks))}
	for i, c := range m.Chunks {
		span := c.OursRange
		if side == "theirs" {
			span = c.TheirsRange
		}
		choice := side
		if (c.Kind == "theirs" && side == "ours") || (c.Kind == "ours" && side == "theirs") {
			choice = "ignored"
		}
		m.Draft.Decisions[i] = MergeDecision{Choice: choice, Start: pos[span.Start], End: pos[span.End], OursDone: true, TheirsDone: true}
	}
	return m
}

// Resolved reports whether a chunk was manually edited or both sides decided.
func (d MergeDecision) Resolved() bool { return d.Choice == "edited" || (d.OursDone && d.TheirsDone) }

type chunkChange struct {
	decision MergeDecision
	text     string
}

func (m MergeEditor) chunkChoice(i int, action string) (chunkChange, bool) {
	c, d := m.Chunks[i], m.Draft.Decisions[i]
	if d.Resolved() {
		return chunkChange{}, false
	}
	switch action {
	case "both-ours-first", "both-theirs-first":
		if !c.Conflict || d.OursDone || d.TheirsDone {
			return chunkChange{}, false
		}
		d.Choice, d.OursDone, d.TheirsDone = action, true, true
	default:
		whole := strings.HasPrefix(action, "whole-")
		ignore := strings.HasPrefix(action, "ignore-")
		side := strings.TrimPrefix(strings.TrimPrefix(action, "whole-"), "ignore-")
		if side != "ours" && side != "theirs" {
			return chunkChange{}, false
		}
		done := &d.OursDone
		other := "theirs"
		if side == "theirs" {
			done, other = &d.TheirsDone, "ours"
		}
		if c.Kind == other || (*done && !whole) {
			return chunkChange{}, false
		}
		*done = true
		if whole || c.Kind == "same" {
			d.OursDone, d.TheirsDone = true, true
		}
		switch {
		case ignore:
			if d.Choice == "pending" {
				d.Choice = "ignored"
			}
			return chunkChange{d, m.Draft.Result[d.Start:d.End]}, true
		case !whole && d.Choice == other:
			d.Choice = "both-" + other + "-first"
		default:
			d.Choice = side
		}
	}
	text, _ := c.Result(d.Choice)
	return chunkChange{d, text}, true
}

func (m MergeEditor) rebuild(updates map[int]chunkChange) MergeEditor {
	if len(updates) == 0 {
		return m
	}
	old := m.Draft
	m.Draft = MergeDraft{Decisions: slices.Clone(old.Decisions)}
	var lines []string
	last := 0
	for i, previous := range old.Decisions {
		lines = append(lines, splitMergeLines(old.Result[last:previous.Start])...)
		d := &m.Draft.Decisions[i]
		part := old.Result[previous.Start:previous.End]
		if update, ok := updates[i]; ok {
			*d, part = update.decision, update.text
		}
		d.Start = len(lines)
		lines = append(lines, splitMergeLines(part)...)
		d.End = len(lines)
		last = previous.End
	}
	lines = append(lines, splitMergeLines(old.Result[last:])...)
	pos := make([]int, len(lines)+1)
	var b strings.Builder
	for i, line := range lines {
		b.WriteString(line)
		if i+1 < len(lines) && !strings.HasSuffix(line, "\n") {
			b.WriteString(m.eol)
		}
		pos[i+1] = b.Len()
	}
	m.Draft.Result = b.String()
	for i := range m.Draft.Decisions {
		d := &m.Draft.Decisions[i]
		d.Start, d.End = pos[d.Start], pos[d.End]
	}
	return m
}

// Choose applies one side, ignores it, resolves the whole chunk to that side,
// or appends both sides. Repeated choices preserve the existing result.
func (m MergeEditor) Choose(index int, action string) MergeEditor {
	if index < 0 || index >= len(m.Chunks) {
		return m
	}
	change, ok := m.chunkChoice(index, action)
	if !ok {
		return m
	}
	return m.rebuild(map[int]chunkChange{index: change})
}

// ApplyNonConflicting accepts pending clean changes on "ours", "theirs" or "all".
func (m MergeEditor) ApplyNonConflicting(side string) MergeEditor {
	changes := make(map[int]chunkChange)
	for i, c := range m.Chunks {
		source := c.Kind
		if source == "same" {
			source = "ours"
		} else if c.Conflict || (source != side && side != "all") {
			continue
		}
		if change, ok := m.chunkChoice(i, source); ok {
			changes[i] = change
		}
	}
	return m.rebuild(changes)
}

// Progress counts resolved conflicts, all conflict chunks and all pending
// changes (including non-conflicting ones).
func (m MergeEditor) Progress() (resolved, conflicts, pending int) {
	for i, c := range m.Chunks {
		done := m.Draft.Decisions[i].Resolved()
		if !done {
			pending++
		}
		if c.Conflict {
			conflicts++
			if done {
				resolved++
			}
		}
	}
	return
}

// NextPending wraps forward or backward; -1 starts from the end or beginning.
func (m MergeEditor) NextPending(index int, backwards bool) int {
	n := len(m.Chunks)
	if index < 0 || index >= n {
		index = -1
		if backwards {
			index = 0
		}
	}
	for range n {
		if backwards {
			index = (index - 1 + n) % n
		} else {
			index = (index + 1) % n
		}
		if !m.Draft.Decisions[index].Resolved() {
			return index
		}
	}
	return -1
}

// EditResult transfers a native editor's changed text into the model. Changed
// lines touching chunks become user-owned; edits in gaps shift later ranges.
func (m MergeEditor) EditResult(next string) MergeEditor {
	if next == m.Draft.Result || !validMergeText(next) {
		return m
	}
	oldLines, newLines := splitMergeLines(m.Draft.Result), splitMergeLines(next)
	start := 0
	for start < min(len(oldLines), len(newLines)) && oldLines[start] == newLines[start] {
		start++
	}
	oldEnd, newEnd := len(oldLines), len(newLines)
	for oldEnd > start && newEnd > start && oldLines[oldEnd-1] == newLines[newEnd-1] {
		oldEnd--
		newEnd--
	}
	return m.editLines(next, start, oldEnd, newEnd)
}

// EditRange applies one known byte-range edit, preserving the exact location
// when several lines contain identical text.
func (m MergeEditor) EditRange(from, to int, insert string) MergeEditor {
	old := m.Draft.Result
	if from < 0 || to < from || to > len(old) || old[from:to] == insert {
		return m
	}
	next := old[:from] + insert + old[to:]
	if !validMergeText(next) {
		return m
	}
	pos := lineOffsets(old)
	start := sort.Search(len(pos), func(i int) bool { return pos[i] > from }) - 1
	if from == len(old) && from > 0 && old[from-1] != '\n' {
		start--
	}
	stays := strings.HasSuffix(insert, "\n") || (insert == "" && (from == 0 || old[from-1] == '\n'))
	end := sort.Search(len(pos)-1, func(i int) bool { return pos[i] > to || (stays && pos[i] == to) })
	end = max(start, end)
	newEnd := len(splitMergeLines(next)) - (len(pos) - 1 - end)
	return m.editLines(next, start, end, newEnd)
}

func (m MergeEditor) editLines(next string, start, oldEnd, newEnd int) MergeEditor {
	oldPos, newPos := lineOffsets(m.Draft.Result), lineOffsets(next)
	delta, floor := newEnd-oldEnd, 0
	m.Draft = MergeDraft{Result: next, Decisions: slices.Clone(m.Draft.Decisions)}
	for i := range m.Draft.Decisions {
		d := &m.Draft.Decisions[i]
		a, b := sort.SearchInts(oldPos, d.Start), sort.SearchInts(oldPos, d.End)
		touches := start < b && oldEnd > a
		if a == b {
			touches = start < a && a < oldEnd
		}
		switch {
		case touches:
			d.Choice, d.OursDone, d.TheirsDone = "edited", false, false
			a, b = min(a, start), max(b+delta, newEnd)
		case b > start || (b == start && a == b && start == oldEnd):
			a, b = a+delta, b+delta
		}
		a = max(a, floor)
		b = max(b, a)
		d.Start, d.End = newPos[a], newPos[b]
		floor = b
	}
	return m
}

// LineRanges returns each change's zero-based, half-open line range in the
// specified pane ("ours", "result", "theirs" or "base").
func (m MergeEditor) LineRanges(pane string) []LineRange {
	var pos []int
	if pane == "result" {
		pos = lineOffsets(m.Draft.Result)
	}
	spans := make([]LineRange, len(m.Chunks))
	for i, c := range m.Chunks {
		switch pane {
		case "base":
			spans[i] = c.BaseRange
		case "ours":
			spans[i] = c.OursRange
		case "theirs":
			spans[i] = c.TheirsRange
		case "result":
			d := m.Draft.Decisions[i]
			spans[i] = LineRange{sort.SearchInts(pos, d.Start), sort.SearchInts(pos, d.End)}
		default:
			return nil
		}
	}
	return spans
}

// MapMergeLine maps a fractional scroll line across two panes' LineRanges.
func MapMergeLine(from, to []LineRange, line float64) float64 {
	if len(from) != len(to) {
		return line
	}
	var a, b int
	for i, f := range from {
		t := to[i]
		if line < float64(f.Start) {
			return min(float64(b-a)+line, float64(t.Start))
		}
		if line < float64(f.End) {
			return float64(t.Start) + (line-float64(f.Start))*float64(t.End-t.Start)/float64(f.End-f.Start)
		}
		a, b = f.End, t.End
	}
	return float64(b-a) + line
}
