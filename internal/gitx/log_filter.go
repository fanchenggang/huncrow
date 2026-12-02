package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// LogFilter restricts a history walk. Treat the slices as immutable while in use.
// Query searches messages, author names and emails. Hex queries of at least four
// characters also match a commit ID prefix. Regex uses Go regular expressions.
type LogFilter struct {
	Query                            string
	Regex, CaseSensitive             bool
	Branches, Authors                []string
	DateOrder, FirstParent, NoMerges bool
}

// LogCursor is an immutable continuation returned by Log. It pins the starting
// revisions so a branch moving between requests does not shift the next page.
type LogCursor struct {
	repo   *Repo
	heads  []string
	head   string
	offset int
	scope  LogScope
	filter LogFilter
}

const logFormat = "--format=format:%H%x1f%h%x1f%P%x1f%an%x1f%ae%x1f%aI%x1f%D%x1f%s"
const logSearchChunk = 512
const logScanBudget = 20000

// Log reads one page in topological order by default. Pass Next as Cursor to
// resume a search, including when an individual scan budget yielded no matches.
func (r *Repo) Log(ctx context.Context, opts LogOptions) (LogResult, error) {
	limit := opts.Limit
	if limit <= 0 {
		limit = defaultLogLimit
	}
	filter := opts.Filter
	filter.Query = strings.TrimSpace(filter.Query)
	match, err := filter.matcher()
	if err != nil {
		return LogResult{}, err
	}
	var cursor LogCursor
	if opts.Cursor != nil {
		cursor = *opts.Cursor
		if cursor.repo != r || opts.Scope != cursor.scope || !reflect.DeepEqual(filter, cursor.filter) {
			return LogResult{}, errors.New("gitx: log cursor belongs to a different history selection")
		}
	} else {
		filter.Branches = slices.Clone(filter.Branches)
		filter.Authors = slices.Clone(filter.Authors)
		cursor = LogCursor{repo: r, scope: opts.Scope, filter: filter, offset: max(opts.Skip, 0)}
		cursor.head, cursor.heads, err = r.logHeads(ctx, opts.Scope, filter.Branches)
		if err != nil || len(cursor.heads) == 0 {
			return LogResult{}, err
		}
	}
	chunk := logSearchChunk
	if match == nil && limit < chunk {
		chunk = limit + 1
	}
	args := filter.logArgs(match != nil)
	var page LogResult
	for scanned := 0; scanned < logScanBudget || match == nil; {
		out, err := r.runWith(ctx, commandOptions{stdin: strings.NewReader(strings.Join(cursor.heads, "\n") + "\n")},
			append(args, "-n", strconv.Itoa(chunk), "--skip="+strconv.Itoa(cursor.offset), "--stdin", "--")...)
		if err != nil {
			return LogResult{}, err
		}
		var count int
		for len(out) != 0 {
			var header, message []byte
			header, out, _ = bytes.Cut(out, []byte{0})
			if match != nil {
				message, out, _ = bytes.Cut(out, []byte{0})
			}
			commit, err := parseLogRecord(header, cursor.head)
			if err != nil {
				return LogResult{}, err
			}
			if match == nil || match(commit, message) {
				if len(page.Commits) == limit {
					page.HasMore, page.Next = true, &cursor
					return page, nil
				}
				page.Commits = append(page.Commits, commit)
			}
			cursor.offset++
			count++
		}
		if count < chunk {
			return page, nil
		}
		scanned += count
	}
	page.HasMore, page.Next = true, &cursor
	return page, nil
}

func (r *Repo) logHeads(ctx context.Context, scope LogScope, branches []string) (string, []string, error) {
	head, err := r.head(ctx)
	if err != nil && !errors.Is(err, ErrNoCommits) {
		return "", nil, err
	}
	var heads []string
	switch {
	case len(branches) > 0:
		for _, branch := range branches {
			if strings.ContainsAny(branch, " \t\r\n~^:?*[\\") || strings.Contains(branch, "..") || strings.Contains(branch, "@{") {
				return "", nil, fmt.Errorf("gitx: invalid branch %q", branch)
			}
			hash, err := r.resolveRevision(ctx, branch, "^{commit}")
			if err != nil {
				return "", nil, err
			}
			heads = append(heads, hash)
		}
	case scope == LogHead:
		if head != "" {
			heads = []string{head}
		}
	default:
		// Worktree-private refs (shelves, conflict drafts) are not user history.
		// rev-list peels tags to commits and omits legitimate blob/tree tags.
		out, err := r.run(ctx, "rev-list", "--no-walk=unsorted", "--branches", "--tags", "--remotes", "--")
		if err != nil {
			return "", nil, err
		}
		heads = strings.Fields(string(out))
		if head != "" && !slices.Contains(heads, head) {
			heads = append(heads, head)
		}
	}
	return head, heads, nil
}

func (f LogFilter) logArgs(search bool) []string {
	order := "--topo-order"
	if f.DateOrder {
		order = "--date-order"
	}
	format := logFormat
	if search {
		format += "%x00%B"
	}
	args := []string{"log", "--no-show-signature", order, "--decorate=full", "-z", format}
	if f.FirstParent {
		args = append(args, "--first-parent")
	}
	if f.NoMerges {
		args = append(args, "--no-merges")
	}
	if len(f.Authors) > 0 {
		args = append(args, "--fixed-strings")
		for _, author := range f.Authors {
			args = append(args, "--author="+author)
		}
	}
	return args
}

var logHashQuery = regexp.MustCompile("^[a-fA-F0-9]{4,64}$")

// ValidateQuery checks the query using the same matching rules as Log.
func (f LogFilter) ValidateQuery() error {
	f.Query = strings.TrimSpace(f.Query)
	_, err := f.matcher()
	return err
}

func (f LogFilter) matcher() (func(LogCommit, []byte) bool, error) {
	if f.Query == "" {
		return nil, nil
	}
	expression := f.Query
	if !f.Regex {
		expression = regexp.QuoteMeta(expression)
	}
	flags := "(?m)"
	if !f.CaseSensitive {
		flags = "(?im)"
	}
	pattern, err := regexp.Compile(flags + expression)
	if err != nil {
		return nil, fmt.Errorf("gitx: invalid log expression: %w", err)
	}
	prefix := ""
	if logHashQuery.MatchString(f.Query) {
		prefix = strings.ToLower(f.Query)
	}
	return func(c LogCommit, message []byte) bool {
		return (prefix != "" && strings.HasPrefix(c.Hash, prefix)) || pattern.Match(message) ||
			pattern.MatchString(c.Author) || pattern.MatchString(c.Email)
	}, nil
}
