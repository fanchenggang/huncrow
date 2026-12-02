package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
)

// FileChange includes the paths and line counts reported by Git. Counts are
// unavailable for binary files.
type FileChange struct {
	CommitFile
	Additions, Deletions int
	Binary               bool
}

// FileHistoryEntry identifies a commit and the path that existed at that time.
type FileHistoryEntry struct {
	LogCommit
	FileChange
}

// FileHistoryPage is a page of changes, newest first. Treat Entries as immutable.
type FileHistoryPage struct {
	Revision       string
	Entries        []FileHistoryEntry
	Next           int
	FollowedRename bool
}

const historyOutputLimit = 16 << 20

func historyPageSize(limit int) int {
	if limit <= 0 {
		return defaultLogLimit
	}
	return min(limit, 200)
}

func (r *Repo) validateHistoryPath(name string) error {
	if name == "." || path.Clean(name) != name {
		return outsideRepo(name)
	}
	_, err := r.Abs(name)
	return err
}

// FileHistory follows renames from the specified revision (empty means HEAD).
// For subsequent pages pass the returned Revision and Next offset.
func (r *Repo) FileHistory(ctx context.Context, name, rev string, skip, limit int) (FileHistoryPage, error) {
	if err := r.validateHistoryPath(name); err != nil {
		return FileHistoryPage{}, err
	}
	var head string
	var err error
	if rev == "" {
		head, err = r.head(ctx)
		if errors.Is(err, ErrNoCommits) {
			return FileHistoryPage{}, nil
		}
	} else {
		head, err = r.resolveRevision(ctx, rev, "^{commit}")
	}
	if err != nil {
		return FileHistoryPage{}, err
	}
	limit = historyPageSize(limit)
	skip = max(skip, 0)
	// An explicit NUL after the header separates arbitrary subject bytes from
	// diff metadata. Git -z terminates every raw and numstat pathname with NUL.
	format := strings.Replace(logFormat, "--format=format:", "--format=tformat:", 1) + "%x00"
	out, err := r.runWith(ctx, commandOptions{outputLimit: historyOutputLimit}, "--literal-pathspecs", "log", "--follow", "--find-renames", "--raw", "--numstat", "--no-ext-diff", "--no-textconv", "--no-show-signature", "--decorate=full", "-z", format,
		"-n", strconv.Itoa(limit+1), "--skip="+strconv.Itoa(skip), head, "--", name)
	if err != nil {
		return FileHistoryPage{}, err
	}
	page := FileHistoryPage{Revision: head}
	current := name
	for len(out) > 0 {
		out = bytes.TrimLeft(out, "\x00")
		if len(out) == 0 {
			break
		}
		if len(page.Entries) == limit {
			page.Next = skip + limit
			break
		}
		header, rest, ok := bytes.Cut(out, []byte{0})
		if !ok {
			return FileHistoryPage{}, errors.New("gitx: unterminated file history header")
		}
		commit, err := parseLogRecord(header, "")
		if err != nil {
			return FileHistoryPage{}, err
		}
		out = bytes.TrimPrefix(bytes.TrimLeft(rest, "\x00"), []byte{'\n'})
		var changes []FileChange
		changes, out, err = readDiffStats(out)
		if err != nil {
			return FileHistoryPage{}, err
		}
		change := FileChange{CommitFile: CommitFile{Path: current, Status: 'M'}}
		if len(changes) > 0 {
			change = changes[0]
		}
		page.Entries = append(page.Entries, FileHistoryEntry{commit, change})
		current = change.Path
		if change.Status == 'R' {
			current = change.OrigPath
			page.FollowedRename = true
		}
	}
	return page, nil
}

// readDiffStats consumes one --raw --numstat -z group. Git emits all raw
// records first, followed by one numstat record per path (two names on rename).
func readDiffStats(data []byte) (changes []FileChange, rest []byte, err error) {
	token := func() (string, error) {
		part, next, ok := bytes.Cut(data, []byte{0})
		if !ok {
			return "", errors.New("gitx: unterminated diff record")
		}
		data = next
		return string(part), nil
	}
	for bytes.HasPrefix(data, []byte{':'}) {
		meta, err := token()
		if err != nil {
			return nil, nil, err
		}
		fields := strings.Fields(meta)
		if len(fields) != 5 {
			return nil, nil, fmt.Errorf("gitx: invalid raw diff %q", meta)
		}
		change := FileChange{}
		change.Status = fields[4][0]
		change.Path, err = token()
		if err != nil {
			return nil, nil, err
		}
		if change.Status == 'R' || change.Status == 'C' {
			change.OrigPath = change.Path
			change.Path, err = token()
			if err != nil {
				return nil, nil, err
			}
		}
		changes = append(changes, change)
	}
	for i := range changes {
		record, err := token()
		if err != nil {
			return nil, nil, err
		}
		fields := strings.SplitN(record, "\t", 3)
		if len(fields) != 3 {
			return nil, nil, fmt.Errorf("gitx: invalid numstat %q", record)
		}
		name := fields[2]
		if name == "" {
			orig, err := token()
			if err != nil {
				return nil, nil, err
			}
			if orig != changes[i].OrigPath {
				return nil, nil, errors.New("gitx: inconsistent rename in numstat")
			}
			name, err = token()
			if err != nil {
				return nil, nil, err
			}
		}
		if name != changes[i].Path {
			return nil, nil, errors.New("gitx: inconsistent path in numstat")
		}
		if fields[0] == "-" && fields[1] == "-" {
			changes[i].Binary = true
			continue
		}
		changes[i].Additions, err = strconv.Atoi(fields[0])
		if err != nil {
			return nil, nil, err
		}
		changes[i].Deletions, err = strconv.Atoi(fields[1])
		if err != nil {
			return nil, nil, err
		}
	}
	return changes, data, nil
}
