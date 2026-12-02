package gitx

import (
	"context"
	"errors"
	"strings"
)

const stashDetailFileLimit = 2000
const stashCountLimit = 50

// StashDetails is pinned to the selected object. Treat its slices as immutable.
// Files compares the saved working tree against Base. Untracked contains the
// files that Git saved independently in UntrackedHash.
type StashDetails struct {
	Hash, Base, UntrackedHash string
	Files, Untracked          []FileChange
	Truncated                 bool
}

// StashDetails returns the first 2000 entries in each group, including rename,
// binary and line statistics. Stash positions may change while reading.
func (r *Repo) StashDetails(ctx context.Context, hash string) (StashDetails, error) {
	var d StashDetails
	s, err := r.stashSnapshotByHash(ctx, hash)
	if err != nil {
		return d, err
	}
	d.Hash, d.Base, d.UntrackedHash = s.hash, s.base, s.untracked
	d.Files, d.Truncated, err = r.changedFiles(ctx, s.base, s.hash, stashDetailFileLimit)
	if err != nil || s.untracked == "" {
		return d, err
	}
	var more bool
	d.Untracked, more, err = r.changedFiles(ctx, "", s.untracked, stashDetailFileLimit)
	d.Truncated = d.Truncated || more
	return d, err
}

// DiffQuery selects the original path for renames and the third parent for
// an untracked row. The caller can set its context/whitespace view options.
func (d StashDetails) DiffQuery(f FileChange, untracked bool) (DiffQuery, error) {
	q := DiffQuery{Scope: "commit", Path: f.Path, OrigPath: f.OrigPath, From: d.Base, To: d.Hash}
	if untracked {
		if d.UntrackedHash == "" {
			return DiffQuery{}, errors.New("gitx: stash has no untracked files")
		}
		q.From, q.To = "", d.UntrackedHash
	}
	return q, nil
}

// Count all rows in a single diff-tree process. Read raw change records to
// distinguish filenames (including ones that resemble a hash) from headers.
func (r *Repo) stashFileCounts(ctx context.Context, stashes []Stash, parents map[string][]string) error {
	if len(stashes) > stashCountLimit {
		return nil
	}
	inputs := map[string]bool{}
	var batch strings.Builder
	for _, s := range stashes {
		p := parents[s.Hash]
		if len(p) < 2 {
			continue
		}
		if !inputs[s.Hash] {
			inputs[s.Hash] = true
			batch.WriteString(s.Hash + " " + p[0] + "\n")
		}
		if len(p) == 3 && !inputs[p[2]] {
			inputs[p[2]] = true
			batch.WriteString(p[2] + "\n")
		}
	}
	if batch.Len() == 0 {
		return nil
	}
	raw, err := r.runWith(ctx, commandOptions{stdin: strings.NewReader(batch.String())}, "diff-tree", "--stdin", "--root", "-r", "-M", "--raw", "-z")
	if err != nil {
		return err
	}
	counts := map[string]int{}
	current := ""
	paths := 0
	for token := range strings.SplitSeq(strings.TrimSuffix(string(raw), "\x00"), "\x00") {
		switch {
		case paths > 0:
			paths--
		case inputs[token]:
			current = token
		case strings.HasPrefix(token, ":") && current != "":
			space := strings.LastIndexByte(token, ' ')
			if space < 0 || space == len(token)-1 {
				return errors.New("gitx: malformed stash change status")
			}
			code := token[space+1:]
			paths = 1
			if code[0] == 'R' || code[0] == 'C' {
				paths = 2
			}
			counts[current]++
		case token != "":
			return errors.New("gitx: malformed stash change record")
		}
	}
	if paths > 0 {
		return errors.New("gitx: truncated stash change record")
	}
	for i, s := range stashes {
		p := parents[s.Hash]
		if len(p) < 2 {
			continue
		}
		stashes[i].FileCount = counts[s.Hash]
		if len(p) == 3 {
			stashes[i].FileCount += counts[p[2]]
		}
	}
	return nil
}
