package gitx

import (
	"context"
	"errors"
	"strings"
)

// IgnoreWhitespaceBase builds a display-only left buffer for a native diff.
// Unchanged lines according to git diff -w use the exact right-hand spelling;
// changed lines retain their exact left-hand content, including any terminator.
// The original buffers and the repository's working files are never written.
func (r *Repo) IgnoreWhitespaceBase(ctx context.Context, oldText, newText string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if oldText == newText {
		return oldText, nil
	}
	edits, err := r.bufferEdits(ctx, oldText, []string{newText}, true)
	if err != nil {
		return "", err
	}
	if len(edits) == 0 {
		return newText, nil
	}
	oldLines, newLines := splitMergeLines(oldText), splitMergeLines(newText)
	var out strings.Builder
	oldPos, newPos := 0, 0
	for _, e := range edits {
		if e.base.Start < oldPos || e.side.Start < newPos || e.base.End > len(oldLines) || e.side.End > len(newLines) || e.base.Start-oldPos != e.side.Start-newPos {
			return "", errors.New("gitx: invalid whitespace diff coordinates")
		}
		for _, line := range newLines[newPos:e.side.Start] {
			out.WriteString(line)
		}
		for _, line := range oldLines[e.base.Start:e.base.End] {
			out.WriteString(line)
		}
		oldPos, newPos = e.base.End, e.side.End
	}
	if len(oldLines)-oldPos != len(newLines)-newPos {
		return "", errors.New("gitx: incomplete whitespace diff")
	}
	for _, line := range newLines[newPos:] {
		out.WriteString(line)
	}
	return out.String(), nil
}
