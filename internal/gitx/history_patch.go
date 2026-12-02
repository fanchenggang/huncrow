package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/Licoy/huncrow/internal/fsutil"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// CommitPatch is a mailbox patch and its suggested download name. Read Data as immutable when shared.
type CommitPatch struct {
	Name string
	Data []byte
}

// FormatPatch exports one to one hundred selected commits, ordered by ancestry.
func (r *Repo) FormatPatch(ctx context.Context, ids []string) (CommitPatch, error) {
	if len(ids) == 0 || len(ids) > 100 {
		return CommitPatch{}, errors.New("gitx: select 1 to 100 commits")
	}
	type item struct {
		sha, subject string
		depth        int
	}
	var selected []item
	seen := map[string]bool{}
	for _, id := range ids {
		if !validObjectID(id) || seen[id] {
			return CommitPatch{}, errors.New("gitx: invalid or duplicate commit id")
		}
		seen[id] = true
		if err := r.rejectMergePick(ctx, id); err != nil {
			return CommitPatch{}, err
		}
		out, err := r.run(ctx, "rev-list", "--count", id, "--")
		if err != nil {
			return CommitPatch{}, err
		}
		depth, err := strconv.Atoi(strings.TrimSpace(string(out)))
		if err != nil {
			return CommitPatch{}, err
		}
		var subject string
		if len(ids) == 1 {
			out, err := r.runWith(ctx, commandOptions{outputLimit: PatchMaxBytes}, "log", "-1", "--no-show-signature", "--format=%s", id, "--")
			if errors.Is(err, ErrGitOutputTooLarge) {
				return CommitPatch{}, ErrPatchTooLarge
			}
			if err != nil {
				return CommitPatch{}, err
			}
			subject = strings.TrimSpace(string(out))
		}
		selected = append(selected, item{id, subject, depth})
	}
	sort.SliceStable(selected, func(i, j int) bool { return selected[i].depth < selected[j].depth })
	var patch bytes.Buffer
	for i, c := range selected {
		flags := []string{"format-patch", "--stdout", "--binary", "--full-index", "--no-signature", "--no-stat", "--no-ext-diff", "--no-textconv", "--no-numbered", "--src-prefix=a/", "--dst-prefix=b/"}
		if len(selected) > 1 {
			flags = append(flags, fmt.Sprintf("--subject-prefix=PATCH %d/%d", i+1, len(selected)))
		}
		remaining := PatchMaxBytes - patch.Len()
		// A zero limit disables the runner's bound. Allow one byte of lookahead
		// for an empty commit when the previous patches fit the limit exactly.
		out, err := r.runWith(ctx, commandOptions{outputLimit: max(1, remaining)}, append(flags, "-1", "--root", c.sha, "--")...)
		if errors.Is(err, ErrGitOutputTooLarge) || len(out) > remaining {
			return CommitPatch{}, ErrPatchTooLarge
		}
		if err != nil {
			return CommitPatch{}, err
		}
		patch.Write(out)
	}
	name := fmt.Sprintf("%d-commits.patch", len(selected))
	if len(selected) == 1 {
		parts := strings.FieldsFunc(selected[0].subject, func(c rune) bool {
			return !unicode.IsLetter(c) && !unicode.IsDigit(c) && !strings.ContainsRune("._-", c)
		})
		slug := []rune(strings.Join(parts, "-"))
		if len(slug) == 0 {
			slug = []rune("commit")
		}
		name = selected[0].sha[:7] + "-" + string(slug[:min(50, len(slug))]) + ".patch"
	}
	return CommitPatch{name, patch.Bytes()}, nil
}

// PatchPreview lists changes in a plain diff or mailbox. Its slices are immutable when shared.
type PatchPreview struct {
	Format  string
	Files   []string
	Commits int
	Applied bool
}

var mailboxSeparator = regexp.MustCompile("(?m)^From (?:[0-9a-f]{40}|[0-9a-f]{64}) Mon Sep 17 00:00:00 2001(?:\\r)?$")

// PatchMaxBytes bounds both imported patches and the entire exported mailbox.
const PatchMaxBytes = 8 << 20

var ErrPatchTooLarge = errors.New("gitx: patch exceeds 8 MiB")

// ReadPatchFile reads the original bytes of a path chosen in the file picker.
func ReadPatchFile(ctx context.Context, path string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(filepath.Dir(resolved))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, info, err := fsutil.OpenRegular(root, filepath.Base(resolved))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if info.Size() > PatchMaxBytes {
		return nil, ErrPatchTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(file, PatchMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(data) > PatchMaxBytes {
		return nil, ErrPatchTooLarge
	}
	return data, nil
}

// ApplyPatch previews or applies a patch. Mailboxes create commits with original
// messages and authors; plain diffs update the index and working tree.
func (r *Repo) ApplyPatch(ctx context.Context, patch []byte, check bool) (PatchPreview, error) {
	var preview PatchPreview
	if len(patch) > PatchMaxBytes {
		return preview, ErrPatchTooLarge
	}
	if len(bytes.TrimSpace(patch)) == 0 {
		return preview, errors.New("gitx: patch must be nonempty")
	}
	err := r.write(ctx, func() error {
		if err := r.checkNoGitOperation(ctx); err != nil {
			return err
		}
		headers := mailboxSeparator.FindAllIndex(patch, -1)
		preview.Format = "diff"
		preview.Commits = len(headers)
		var chunks [][]byte
		if len(headers) == 0 {
			chunks = [][]byte{patch}
		} else {
			preview.Format = "mbox"
			for i, h := range headers {
				end := len(patch)
				if i+1 < len(headers) {
					end = headers[i+1][0]
				}
				chunks = append(chunks, patch[h[0]:end])
			}
		}
		paths := map[string]bool{}
		for _, chunk := range chunks {
			raw, err := r.runWith(ctx, commandOptions{stdin: bytes.NewReader(chunk)}, "apply", "--numstat", "-z", "-")
			if err != nil {
				return err
			}
			parts := strings.Split(string(raw), "\x00")
			for i := 0; i < len(parts); i++ {
				fields := strings.SplitN(parts[i], "\t", 3)
				if len(fields) != 3 {
					continue
				}
				path := fields[2]
				if path == "" && i+2 < len(parts) {
					path = parts[i+2]
					i += 2
				}
				if path != "" {
					paths[path] = true
				}
			}
		}
		for path := range paths {
			preview.Files = append(preview.Files, path)
		}
		slices.Sort(preview.Files)
		if check {
			return nil
		}
		run := func(args ...string) error {
			_, err := r.runWith(ctx, commandOptions{stdin: bytes.NewReader(patch), env: []string{"GIT_EDITOR=true"}}, args...)
			return err
		}
		if preview.Format == "diff" {
			if err := run("apply", "--check", "--index", "-"); err != nil {
				return err
			}
			if err := run("apply", "--index", "-"); err != nil {
				return err
			}
		} else if err := run("am", "--3way"); err != nil {
			rec, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			active, inspectErr := r.hasMarker("rebase-apply/applying")
			if inspectErr != nil {
				return errors.Join(err, inspectErr)
			}
			if active {
				_, e := r.run(rec, "am", "--abort")
				return errors.Join(err, e)
			}
			return err
		}
		preview.Applied = true
		return nil
	})
	return preview, err
}
