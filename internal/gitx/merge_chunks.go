package gitx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// LineRange is a zero-based, half-open interval in an input file.
type LineRange struct{ Start, End int }

// MergeChunk describes a changed or common region without normalizing line
// endings. Kind is common, ours, theirs, same or conflict. Text contains the
// automatically merged text for clean chunks.
type MergeChunk struct {
	Kind                              string
	Conflict                          bool
	Text, Base, Ours, Theirs          string
	BaseRange, OursRange, TheirsRange LineRange
}

// Result returns a choice's text for a region. Pending/ignored start at base;
// auto accepts a clean change. Appending unterminated sides puts the second
// side on its own line.
func (c MergeChunk) Result(choice string) (string, error) {
	if c.Kind == "common" {
		return c.Text, nil
	}
	join := func(a, b string) string {
		if a != "" && b != "" && !strings.HasSuffix(a, "\n") {
			eol := "\n"
			if strings.Contains(c.Base, "\r\n") || strings.Contains(c.Ours, "\r\n") || strings.Contains(c.Theirs, "\r\n") {
				eol = "\r\n"
			}
			return a + eol + b
		}
		return a + b
	}
	switch choice {
	case "", "pending", "base", "ignored":
		return c.Base, nil
	case "auto":
		if !c.Conflict {
			return c.Text, nil
		}
	case "ours":
		return c.Ours, nil
	case "theirs":
		return c.Theirs, nil
	case "both-ours-first":
		return join(c.Ours, c.Theirs), nil
	case "both-theirs-first":
		return join(c.Theirs, c.Ours), nil
	}
	return "", fmt.Errorf("gitx: unsupported chunk choice %q", choice)
}

type mergeEdit struct {
	base, side LineRange
	right      bool
}

var mergeHunkHeader = regexp.MustCompile("^@@ -([0-9]+)(?:,([0-9]+))? \\+([0-9]+)(?:,([0-9]+))? @@")

func mergeHunkRange(start, count string) (LineRange, error) {
	n, err := strconv.Atoi(start)
	if err != nil {
		return LineRange{}, err
	}
	size := 1
	if count != "" {
		size, err = strconv.Atoi(count)
		if err != nil {
			return LineRange{}, err
		}
	}
	if size != 0 {
		n--
	}
	return LineRange{n, n + size}, nil
}

func splitMergeLines(text string) []string {
	if text == "" {
		return nil
	}
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// Ask the installed Git for exact edit coordinates. The slices used for
// reconstruction come from the input itself, including the last terminator.
func (r *Repo) bufferEdits(ctx context.Context, base string, sides []string, ignoreWhitespace bool) ([]mergeEdit, error) {
	dir, err := os.MkdirTemp("", "huncrow-merge-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	file := func(name string) string { return filepath.Join(dir, name) }
	if err = os.WriteFile(file("base"), []byte(base), 0600); err != nil {
		return nil, err
	}
	var edits []mergeEdit
	for i, side := range sides {
		if side == base {
			continue
		}
		if err = os.WriteFile(file("side"), []byte(side), 0600); err != nil {
			return nil, err
		}
		args := []string{"-c", "core.autocrlf=false", "diff", "--no-index", "--text", "--no-ext-diff", "--no-textconv", "--no-color", "--no-indent-heuristic", "--diff-algorithm=myers", "--unified=0", "--inter-hunk-context=0"}
		if ignoreWhitespace {
			args = append(args, "--ignore-all-space")
		}
		out, err := r.run(ctx, append(args, "--", file("base"), file("side"))...)
		if err != nil && !hasExitCode(err, 1) {
			return nil, err
		}
		for line := range strings.SplitSeq(string(out), "\n") {
			if !strings.HasPrefix(line, "@@ ") {
				continue
			}
			m := mergeHunkHeader.FindStringSubmatch(line)
			if m == nil {
				return nil, errors.New("gitx: malformed merge hunk")
			}
			a, err := mergeHunkRange(m[1], m[2])
			if err != nil {
				return nil, err
			}
			b, err := mergeHunkRange(m[3], m[4])
			if err != nil {
				return nil, err
			}
			edits = append(edits, mergeEdit{a, b, i == 1})
		}
	}
	slices.SortStableFunc(edits, func(a, b mergeEdit) int {
		if a.base.Start != b.base.Start {
			return a.base.Start - b.base.Start
		}
		return a.base.End - b.base.End
	})
	return edits, nil
}

func (r *Repo) mergeChunks(ctx context.Context, base, ours, theirs string) ([]MergeChunk, error) {
	edits, err := r.bufferEdits(ctx, base, []string{ours, theirs}, false)
	if err != nil {
		return nil, err
	}
	return mergeRegions(splitMergeLines(base), splitMergeLines(ours), splitMergeLines(theirs), edits)
}

func mergeRegions(base, ours, theirs []string, edits []mergeEdit) ([]MergeChunk, error) {
	var chunks []MergeChunk
	basePos, oursPos, theirsPos := 0, 0, 0
	add := func(b, o, t LineRange, kind string) error {
		get := func(in []string, r LineRange) (string, error) {
			if r.Start < 0 || r.End < r.Start || r.End > len(in) {
				return "", errors.New("gitx: invalid merge hunk coordinates")
			}
			return strings.Join(in[r.Start:r.End], ""), nil
		}
		c := MergeChunk{BaseRange: b, OursRange: o, TheirsRange: t, Kind: kind}
		var err error
		if c.Base, err = get(base, b); err != nil {
			return err
		}
		if c.Ours, err = get(ours, o); err != nil {
			return err
		}
		if c.Theirs, err = get(theirs, t); err != nil {
			return err
		}
		switch kind {
		case "common":
			c.Text = c.Base
		case "ours":
			c.Text = c.Ours
		case "theirs":
			c.Text = c.Theirs
		case "both":
			if c.Ours == c.Theirs {
				c.Kind = "same"
				c.Text = c.Ours
			} else {
				c.Kind = "conflict"
				c.Conflict = true
			}
		}
		chunks = append(chunks, c)
		basePos, oursPos, theirsPos = b.End, o.End, t.End
		return nil
	}
	common := func(n int) error {
		if n == 0 {
			return nil
		}
		return add(LineRange{basePos, basePos + n}, LineRange{oursPos, oursPos + n}, LineRange{theirsPos, theirsPos + n}, "common")
	}
	for len(edits) > 0 {
		b := edits[0].base
		if err := common(b.Start - basePos); err != nil {
			return nil, err
		}
		depth := 0
		leftDelta, rightDelta := 0, 0
		hasLeft, hasRight := false, false
		for depth < len(edits) && edits[depth].base.Start <= b.End {
			e := edits[depth]
			depth++
			b.End = max(b.End, e.base.End)
			delta := (e.side.End - e.side.Start) - (e.base.End - e.base.Start)
			if e.right {
				rightDelta += delta
				hasRight = true
			} else {
				leftDelta += delta
				hasLeft = true
			}
		}
		size := b.End - b.Start
		kind := "both"
		if !hasRight {
			kind = "ours"
		} else if !hasLeft {
			kind = "theirs"
		}
		if err := add(b, LineRange{oursPos, oursPos + size + leftDelta}, LineRange{theirsPos, theirsPos + size + rightDelta}, kind); err != nil {
			return nil, err
		}
		edits = edits[depth:]
	}
	if err := common(len(base) - basePos); err != nil {
		return nil, err
	}
	if oursPos != len(ours) || theirsPos != len(theirs) {
		return nil, errors.New("gitx: incomplete merge hunk stream")
	}
	return chunks, nil
}

var mergeToken = regexp.MustCompile(`[\pL\pN_]+|\r\n|(?s:.)`)

// SimpleMergeChunk combines disjoint token-level edits in a conflict.
// ok=false means the result still needs a human choice.
func (r *Repo) SimpleMergeChunk(ctx context.Context, c MergeChunk) (result string, ok bool, err error) {
	if !c.Conflict {
		return "", false, nil
	}
	var tokens [3][]string
	count := 0
	for i, text := range []string{c.Base, c.Ours, c.Theirs} {
		tokens[i] = mergeToken.FindAllString(text, 60001-count)
		count += len(tokens[i])
		if count > 60000 {
			return "", false, nil
		}
	}
	ids := map[string]int{}
	encoded := [3]string{}
	for i, side := range tokens {
		var b strings.Builder
		for _, word := range side {
			id, ok := ids[word]
			if !ok {
				id = len(ids) + 1
				ids[word] = id
			}
			b.WriteString(strconv.Itoa(id))
			b.WriteByte('\n')
		}
		encoded[i] = b.String()
	}
	edits, err := r.bufferEdits(ctx, encoded[0], []string{encoded[1], encoded[2]}, false)
	if err != nil {
		return "", false, err
	}
	regions, err := mergeRegions(tokens[0], tokens[1], tokens[2], edits)
	if err != nil {
		return "", false, err
	}
	var b strings.Builder
	for _, region := range regions {
		if region.Conflict {
			return "", false, nil
		}
		b.WriteString(region.Text)
	}
	return b.String(), true, nil
}
