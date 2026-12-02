package gitx

import (
	"bytes"
	"context"
	"errors"
	"io"
	"runtime"
	"strconv"
	"strings"
)

const DiffFileMaxBytes = 256 << 10
const DiffFileMaxLines = 5000
const DiffResponseMaxBytes = 4 << 20

var ErrDiffTooLarge = errors.New("gitx: diff input or output exceeds its byte limit")

// Each stream has a single os/exec copy goroutine. Run waits for both writers.
type boundedCommandOutput struct {
	writer    io.Writer
	remaining int
	overflow  bool
	cancel    context.CancelFunc
}

func (w *boundedCommandOutput) Write(data []byte) (int, error) {
	if len(data) > w.remaining {
		w.overflow = true
		w.cancel()
		return 0, ErrGitOutputTooLarge
	}
	n, err := w.writer.Write(data)
	w.remaining -= n
	return n, err
}

type DiffQuery struct {
	Scope, Path, OrigPath, From, To          string
	IgnoreWhitespace, FullContext, MergeBase bool
}

// DiffFile is immutable after return. Sizes are raw byte counts, with zero for a missing side.
type DiffFile struct {
	OldPath, NewPath, OldOID, NewOID string
	OldSize, NewSize                 int64
	Hunks                            []DiffPatchHunk
	Binary                           bool
	Gitlink                          bool   // Render pointer changes from Hunks, without opening submodule contents.
	TruncatedReason                  string // "bytes", "lines", or empty
}
type DiffPatchHunk struct {
	Header                                 string
	OldStart, NewStart, OldLines, NewLines int
	Lines                                  []DiffPatchLine
}
type DiffPatchLine struct {
	Kind             byte
	Text             string
	OldLine, NewLine int
	NoNewline        bool // Git marked the content line as missing its final line terminator.
}

func parseDiffPatch(ctx context.Context, data []byte, diff *DiffFile) error {
	var h *DiffPatchHunk
	var count, size, old, next, oldLeft, newLeft int
	for len(data) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		row, rest, _ := bytes.Cut(data, []byte{'\n'})
		data = rest
		if bytes.Equal(row, []byte("\\ No newline at end of file")) {
			if h != nil && len(h.Lines) > 0 {
				h.Lines[len(h.Lines)-1].NoNewline = true
			}
			continue
		}
		if oldLeft == 0 && newLeft == 0 {
			if bytes.HasPrefix(row, []byte("Binary files ")) || bytes.Equal(row, []byte("GIT binary patch")) {
				diff.Binary = true
				return nil
			}
			if !bytes.HasPrefix(row, []byte("@@ ")) {
				continue
			}
			m := mergeHunkHeader.FindSubmatch(row)
			if m == nil {
				return errors.New("gitx: invalid diff hunk header")
			}
			nums := [4]int{0, 1, 0, 1}
			for i, raw := range m[1:] {
				if len(raw) > 0 {
					v, err := strconv.Atoi(string(raw))
					if err != nil {
						return err
					}
					nums[i] = v
				}
			}
			hunk := DiffPatchHunk{Header: string(row), OldStart: nums[0], OldLines: nums[1], NewStart: nums[2], NewLines: nums[3]}
			diff.Hunks = append(diff.Hunks, hunk)
			h = &diff.Hunks[len(diff.Hunks)-1]
			old, oldLeft, next, newLeft = nums[0], nums[1], nums[2], nums[3]
			continue
		}
		marker := byte(' ')
		text := row
		if len(row) > 0 {
			marker = row[0]
			text = row[1:]
		}
		if marker == '\\' {
			continue
		}
		if count == DiffFileMaxLines {
			diff.TruncatedReason = "lines"
			return nil
		}
		if size+len(text)+1 > DiffFileMaxBytes {
			diff.TruncatedReason = "bytes"
			return nil
		}
		line := DiffPatchLine{Kind: marker, Text: string(text)}
		switch marker {
		case '+':
			line.NewLine = next
			next++
			newLeft--
		case '-':
			line.OldLine = old
			old++
			oldLeft--
		case ' ':
			line.OldLine, line.NewLine = old, next
			old++
			next++
			oldLeft--
			newLeft--
		default:
			return errors.New("gitx: invalid diff line")
		}
		if oldLeft < 0 || newLeft < 0 {
			return errors.New("gitx: diff line outside hunk")
		}
		h.Lines = append(h.Lines, line)
		size += len(text) + 1
		count++
	}
	if oldLeft != 0 || newLeft != 0 {
		return errors.New("gitx: incomplete diff hunk")
	}
	return nil
}

func diffArguments(command string, ignoreWhitespace, full bool) []string {
	args := []string{"--literal-pathspecs", "-c", "diff.relative=false", "-c", "diff.suppressBlankEmpty=false", command, "--patch", "--no-ext-diff", "--no-textconv", "--no-color", "--src-prefix=a/", "--dst-prefix=b/", "--output-indicator-new=+", "--output-indicator-old=-", "--output-indicator-context= ", "--submodule=short", "--find-renames"}
	if full {
		args = append(args, "-U1000000")
	} else {
		args = append(args, "-U3")
	}
	if ignoreWhitespace {
		args = append(args, "-w")
	}
	return args
}

func (r *Repo) readDiffPatch(ctx context.Context, diff *DiffFile, noIndex bool, args []string) error {
	out, err := r.runWith(ctx, commandOptions{outputLimit: DiffResponseMaxBytes}, args...)
	if errors.Is(err, ErrGitOutputTooLarge) {
		diff.TruncatedReason = "bytes"
		return nil
	}
	if err != nil && !(noIndex && hasExitCode(err, 1)) {
		return err
	}
	return parseDiffPatch(ctx, out, diff)
}

func validateDiffPath(r *Repo, name string) error {
	if _, err := r.Abs(name); err != nil {
		return err
	}
	if strings.Contains(name, ":") && runtime.GOOS == "windows" {
		return outsideRepo(name)
	}
	for segment := range strings.SplitSeq(name, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return outsideRepo(name)
		}
	}
	return nil
}
