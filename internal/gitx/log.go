package gitx

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// LogScope selects which references Repo.Log traverses.
type LogScope int

const (
	// LogAll traverses commits reachable from all branches, tags, and HEAD.
	LogAll LogScope = iota
	// LogHead traverses only commits reachable from HEAD.
	LogHead
)

// LogOptions configures Repo.Log.
type LogOptions struct {
	Scope  LogScope
	Skip   int // Starting offset in the structural history; use Cursor for subsequent pages.
	Limit  int
	Filter LogFilter
	Cursor *LogCursor
}

// CommitRefKind classifies a branch, remote, tag, or HEAD ref on a commit.
type CommitRefKind uint8

const (
	RefHead CommitRefKind = iota
	RefLocal
	RefRemote
	RefTag
)

// CommitRef is a branch, tag, or HEAD decoration pointing at a commit.
type CommitRef struct {
	Name string
	Kind CommitRefKind
}

// LogCommit is one commit entry returned by Repo.Log.
type LogCommit struct {
	Hash    string
	Short   string
	Parents []string
	Subject string
	Author  string
	Email   string
	When    time.Time
	Refs    []CommitRef
	IsHead  bool
}

// LogResult is a page of commits returned by Repo.Log.
type LogResult struct {
	Commits []LogCommit
	HasMore bool
	Next    *LogCursor // Set when HasMore is true.
}

// CommitFile describes a file changed by a commit.
type CommitFile struct {
	Path     string
	OrigPath string
	Status   byte
}

// CommitDetail holds the full message and changed files of one commit.
type CommitDetail struct {
	Hash                      string
	Short                     string
	Parents                   []string
	Subject                   string
	Body                      string
	Author                    string
	Email                     string
	When                      time.Time
	Files                     []CommitFile
	Committer, CommitterEmail string
	CommittedAt               time.Time
	Refs                      []CommitRef
	ParentGroups              []CommitParentGroup
	Truncated                 bool
}

// CommitParent identifies a parent for navigation. A root commit has an empty parent.
type CommitParent struct{ Hash, Short, Subject string }

// CommitParentGroup is the set of changes relative to one parent, in commit-parent order.
type CommitParentGroup struct {
	Parent CommitParent
	Files  []FileChange
}

const defaultLogLimit = 100

func parseLogOutput(out []byte, head string) ([]LogCommit, error) {
	if len(out) == 0 {
		return nil, nil
	}
	records := bytes.Split(out, []byte{0})
	commits := make([]LogCommit, 0, len(records))
	for _, rec := range records {
		if len(rec) == 0 {
			continue
		}
		commit, err := parseLogRecord(rec, head)
		if err != nil {
			return nil, err
		}
		commits = append(commits, commit)
	}
	return commits, nil
}

func parseLogRecord(rec []byte, head string) (LogCommit, error) {
	fields := strings.SplitN(string(rec), "\x1f", 8)
	if len(fields) != 8 {
		return LogCommit{}, fmt.Errorf("gitx: unexpected git log record %q", rec)
	}
	when, err := time.Parse(time.RFC3339, fields[5])
	if err != nil {
		return LogCommit{}, fmt.Errorf("gitx: parse commit author date: %w", err)
	}
	var parents []string
	if fields[2] != "" {
		parents = strings.Fields(fields[2])
	}
	refs, hasHeadRef := parseDecorations(fields[6])
	return LogCommit{
		Hash:    fields[0],
		Short:   fields[1],
		Parents: parents,
		Author:  fields[3],
		Email:   fields[4],
		When:    when,
		Refs:    refs,
		Subject: fields[7],
		IsHead:  hasHeadRef || (head != "" && fields[0] == head),
	}, nil
}

func parseDecorations(raw string) ([]CommitRef, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, false
	}
	var refs []CommitRef
	isHead := false
	for part := range strings.SplitSeq(raw, ", ") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		switch {
		case part == "HEAD":
			isHead = true
			refs = append(refs, CommitRef{Name: "HEAD", Kind: RefHead})
		case strings.HasPrefix(part, "HEAD -> "):
			isHead = true
			target := strings.TrimPrefix(part, "HEAD -> ")
			name := strings.TrimPrefix(target, "refs/heads/")
			refs = append(refs, CommitRef{Name: name, Kind: RefHead})
		case strings.HasPrefix(part, "tag: "):
			target := strings.TrimPrefix(part, "tag: ")
			name := strings.TrimPrefix(target, "refs/tags/")
			refs = append(refs, CommitRef{Name: name, Kind: RefTag})
		case strings.HasPrefix(part, "refs/heads/"):
			refs = append(refs, CommitRef{Name: strings.TrimPrefix(part, "refs/heads/"), Kind: RefLocal})
		case strings.HasPrefix(part, "refs/remotes/"):
			target := strings.TrimPrefix(part, "refs/remotes/")
			// Skip symbolic remote HEAD pointers such as origin/HEAD or origin/HEAD -> origin/main.
			if strings.Contains(target, " -> ") || strings.HasSuffix(target, "/HEAD") {
				continue
			}
			refs = append(refs, CommitRef{Name: target, Kind: RefRemote})
		}
	}
	return refs, isHead
}

// CommitDetails returns all files for existing callers; Files remains relative to the first parent.
func (r *Repo) CommitDetails(ctx context.Context, rev string) (CommitDetail, error) {
	return r.CommitDetailsLimit(ctx, rev, 0)
}

// CommitDetailsLimit returns up to limit files per parent and identifies truncated results.
// A nonpositive limit requests all changes. The root commit is compared with the empty tree.
func (r *Repo) CommitDetailsLimit(ctx context.Context, rev string, limit int) (d CommitDetail, err error) {
	head, err := r.resolveRevision(ctx, rev, "^{commit}")
	if err != nil {
		return d, err
	}
	raw, err := r.run(ctx, "show", "-s", "--no-show-signature", "--decorate=full", "--format=format:%H%x00%h%x00%P%x00%an%x00%ae%x00%aI%x00%cn%x00%ce%x00%cI%x00%D%x00%s%x00%b", head, "--")
	if err != nil {
		return d, err
	}
	fields := strings.SplitN(string(raw), "\x00", 12)
	if len(fields) != 12 {
		return d, fmt.Errorf("gitx: malformed commit %s", head)
	}
	d.Hash, d.Short, d.Parents = fields[0], fields[1], strings.Fields(fields[2])
	d.Author, d.Email = fields[3], fields[4]
	d.When, err = time.Parse(time.RFC3339, fields[5])
	if err != nil {
		return d, err
	}
	d.Committer, d.CommitterEmail = fields[6], fields[7]
	d.CommittedAt, err = time.Parse(time.RFC3339, fields[8])
	if err != nil {
		return d, err
	}
	d.Refs, _ = parseDecorations(fields[9])
	d.Subject, d.Body = fields[10], strings.TrimRight(fields[11], "\n")
	parents := map[string]CommitParent{}
	if len(d.Parents) > 0 {
		args := []string{"show", "-s", "--no-show-signature", "-z", "--format=%H%x00%h%x00%s"}
		records, err := r.run(ctx, append(append(args, d.Parents...), "--")...)
		if err != nil {
			return d, err
		}
		parts := strings.Split(strings.TrimSuffix(string(records), "\x00"), "\x00")
		if len(parts)%3 != 0 {
			return d, fmt.Errorf("gitx: malformed parents of %s", head)
		}
		for i := 0; i < len(parts); i += 3 {
			parents[parts[i]] = CommitParent{parts[i], parts[i+1], parts[i+2]}
		}
	}
	bases := d.Parents
	if len(bases) == 0 {
		bases = []string{""}
	}
	for i, base := range bases {
		files, truncated, err := r.changedFiles(ctx, base, head, limit)
		if err != nil {
			return d, err
		}
		d.Truncated = d.Truncated || truncated
		d.ParentGroups = append(d.ParentGroups, CommitParentGroup{parents[base], files})
		if i == 0 {
			for _, f := range files {
				d.Files = append(d.Files, f.CommitFile)
			}
		}
	}
	return d, nil
}

func (r *Repo) changedFiles(ctx context.Context, base, head string, limit int) ([]FileChange, bool, error) {
	args := []string{"diff-tree", "--no-commit-id", "--no-ext-diff", "--no-textconv", "--raw", "--numstat", "-r", "-M", "-z"}
	if base == "" {
		args = append(args, "--root")
	} else {
		args = append(args, base)
	}
	out, err := r.run(ctx, append(args, head, "--")...)
	if err != nil {
		return nil, false, err
	}
	files, _, err := readDiffStats(out)
	if err != nil {
		return nil, false, err
	}
	slices.SortFunc(files, func(a, b FileChange) int { return strings.Compare(a.Path, b.Path) })
	if limit > 0 && len(files) > limit {
		return files[:limit], true, nil
	}
	return files, false, nil
}

func parseDiffTreeNameStatus(out []byte) ([]CommitFile, error) {
	if len(out) == 0 {
		return nil, nil
	}
	tokens := bytes.Split(out, []byte{0})
	// Trim trailing empty element produced by the terminating NUL.
	if len(tokens) > 0 && len(tokens[len(tokens)-1]) == 0 {
		tokens = tokens[:len(tokens)-1]
	}
	var files []CommitFile
	for i := 0; i < len(tokens); {
		status := string(tokens[i])
		if status == "" {
			i++
			continue
		}
		code := status[0]
		if code == 'R' || code == 'C' {
			if i+2 >= len(tokens) {
				return nil, fmt.Errorf("gitx: truncated rename entry in diff-tree %q", status)
			}
			origPath := string(tokens[i+1])
			newPath := string(tokens[i+2])
			files = append(files, CommitFile{
				Path:     newPath,
				OrigPath: origPath,
				Status:   code,
			})
			i += 3
			continue
		}
		if i+1 >= len(tokens) {
			return nil, fmt.Errorf("gitx: truncated entry in diff-tree %q", status)
		}
		files = append(files, CommitFile{
			Path:   string(tokens[i+1]),
			Status: code,
		})
		i += 2
	}
	return files, nil
}
