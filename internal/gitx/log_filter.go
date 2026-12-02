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
	"time"
	"unicode/utf16"

	"github.com/dlclark/regexp2/v2"
)

// LogFilter restricts a history walk. Treat the slices as immutable while in use.
// Query searches messages, author names and emails. Hex queries of at least four
// characters also match a commit ID prefix. Regex uses ECMAScript Unicode and multiline modes.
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
const logSearchChunk = 2000
const logScanBudget = 20000
const logRegexTimeout = 2 * time.Second
const logOutputLimit = 2 << 20

var ErrLogRegexTimeout = errors.New("gitx: regular expression search timed out")

// Log reads one page in topological order by default. Pass Next as Cursor to
// resume a search, including when an individual scan budget yielded no matches.
func (r *Repo) Log(ctx context.Context, opts LogOptions) (LogResult, error) {
	if err := ctx.Err(); err != nil {
		return LogResult{}, err
	}
	var err error
	opts.Filter.Branches, err = normalizeLogNames(opts.Filter.Branches)
	if err != nil {
		return LogResult{}, err
	}
	opts.Filter.Authors, err = normalizeLogNames(opts.Filter.Authors)
	if err != nil {
		return LogResult{}, err
	}
	match, err := opts.Filter.matcher()
	if err != nil {
		return LogResult{}, err
	}
	opts.Filter.Query = strings.TrimSpace(opts.Filter.Query)
	if opts.Filter.Query == "" {
		opts.Filter.Regex = false
		opts.Filter.CaseSensitive = false
	}
	if match == nil || match.pattern == nil {
		return r.logPage(ctx, opts, match)
	}
	// The engine bounds backtracking by time. A canceled caller can leave
	// immediately while the in-flight match finishes within its batch budget.
	type result struct {
		page LogResult
		err  error
	}
	done := make(chan result, 1)
	go func() { page, err := r.logPage(ctx, opts, match); done <- result{page, err} }()
	select {
	case <-ctx.Done():
		return LogResult{}, ctx.Err()
	case v := <-done:
		return v.page, v.err
	}
}

func (r *Repo) logPage(ctx context.Context, opts LogOptions, match *logTextMatcher) (LogResult, error) {
	limit := historyPageSize(opts.Limit)
	filter := opts.Filter
	var err error
	var cursor LogCursor
	if opts.Cursor != nil {
		cursor = *opts.Cursor
		if cursor.repo != r || opts.Scope != cursor.scope || !reflect.DeepEqual(filter, cursor.filter) {
			return LogResult{}, errors.New("gitx: log cursor belongs to a different history selection")
		}
	} else {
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
		out, err := r.runWith(ctx, commandOptions{stdin: strings.NewReader(strings.Join(cursor.heads, "\n") + "\n"), outputLimit: logOutputLimit},
			append(args, "-n", strconv.Itoa(chunk), "--skip="+strconv.Itoa(cursor.offset), "--stdin", "--")...)
		if errors.Is(err, ErrGitOutputTooLarge) && chunk > limit+1 {
			chunk = max(limit+1, chunk/2)
			continue
		}
		if err != nil {
			return LogResult{}, err
		}
		var count int
		deadline := time.Now().Add(logRegexTimeout)
		for len(out) != 0 {
			if err := ctx.Err(); err != nil {
				return LogResult{}, err
			}
			var header, message []byte
			header, out, _ = bytes.Cut(out, []byte{0})
			if match != nil {
				message, out, _ = bytes.Cut(out, []byte{0})
			}
			commit, err := parseLogRecord(header, cursor.head)
			if err != nil {
				return LogResult{}, err
			}
			hit, err := match.test(commit, message, deadline)
			if err != nil {
				return LogResult{}, err
			}
			if hit {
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
		out, err := r.runWith(ctx, commandOptions{outputLimit: logOutputLimit}, "rev-list", "--no-walk=unsorted", "--branches", "--tags", "--remotes", "--")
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

func exceedsLogLength(text string, limit int) bool {
	for _, c := range text {
		limit -= utf16.RuneLen(c)
		if limit < 0 {
			return true
		}
	}
	return false
}

func normalizeLogNames(names []string) ([]string, error) {
	if len(names) > 32 {
		return nil, errors.New("gitx: log filter exceeds 32 names")
	}
	var clean []string
	for _, name := range names {
		if strings.TrimSpace(name) == "" || exceedsLogLength(name, 256) {
			return nil, errors.New("gitx: invalid log filter name")
		}
		if !slices.Contains(clean, name) {
			clean = append(clean, name)
		}
	}
	return clean, nil
}

// ValidateQuery checks the query using the same matching rules as Log.
func (f LogFilter) ValidateQuery() error {
	_, err := f.matcher()
	return err
}

type logTextMatcher struct {
	query, hashPrefix string
	caseSensitive     bool
	pattern           *regexp2.Regexp
}

func (f LogFilter) matcher() (*logTextMatcher, error) {
	const maxQueryLength = 200
	if exceedsLogLength(f.Query, maxQueryLength) {
		return nil, errors.New("gitx: log query exceeds 200 UTF-16 code units")
	}
	f.Query = strings.TrimSpace(f.Query)
	if f.Query == "" {
		return nil, nil
	}
	m := &logTextMatcher{query: f.Query, caseSensitive: f.CaseSensitive}
	if logHashQuery.MatchString(f.Query) {
		m.hashPrefix = strings.ToLower(f.Query)
	}
	if !f.Regex {
		if !f.CaseSensitive {
			m.query = strings.ToLower(m.query)
		}
		return m, nil
	}
	if !jsLogSyntax(f.Query) {
		return nil, errors.New("gitx: invalid ECMAScript log expression")
	}
	flags := regexp2.ECMAScript | regexp2.Unicode | regexp2.Multiline
	if !f.CaseSensitive {
		flags |= regexp2.IgnoreCase
	}
	pattern, err := regexp2.Compile(f.Query, flags)
	if err != nil {
		return nil, fmt.Errorf("gitx: invalid log expression: %w", err)
	}
	m.pattern = pattern
	return m, nil
}

// regexp2 also recognizes .NET anchors and group extensions in ECMAScript
// mode. Exclude those forms while leaving escaped text and character classes alone.
func jsLogSyntax(pattern string) bool {
	inClass := false
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '\\':
			i++
			if i < len(pattern) && strings.ContainsRune("AGZz", rune(pattern[i])) {
				return false
			}
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '(':
			if inClass || i+2 >= len(pattern) || pattern[i+1] != '?' {
				continue
			}
			rest := pattern[i+2:]
			switch rest[0] {
			case ':', '!', '=':
			case '<':
				if end := strings.IndexByte(rest, '>'); end >= 0 && !strings.HasPrefix(rest, "<!") && !strings.HasPrefix(rest, "<=") && strings.Contains(rest[:end], "-") {
					return false
				}
			default:
				// ECMAScript scoped modifiers support i, m and s, e.g. (?im-s:...).
				flags, _, ok := strings.Cut(rest, ":")
				if !ok || !validJSLogModifiers(flags) {
					return false
				}
			}
		}
	}
	return true
}

func validJSLogModifiers(flags string) bool {
	if flags == "" || flags[len(flags)-1] == '-' {
		return false
	}
	for i, c := range flags {
		if !strings.ContainsRune("ims-", c) || strings.ContainsRune(flags[:i], c) {
			return false
		}
	}
	return true
}

func (m *logTextMatcher) test(c LogCommit, message []byte, deadline time.Time) (bool, error) {
	if m == nil || m.hashPrefix != "" && strings.HasPrefix(c.Hash, m.hashPrefix) {
		return true, nil
	}
	for _, value := range []string{string(message), c.Author, c.Email} {
		if m.pattern == nil {
			if !m.caseSensitive {
				value = strings.ToLower(value)
			}
			if strings.Contains(value, m.query) {
				return true, nil
			}
			continue
		}
		timeLeft := time.Until(deadline)
		if timeLeft <= 0 {
			return false, ErrLogRegexTimeout
		}
		m.pattern.MatchTimeout = timeLeft
		hit, err := m.pattern.MatchString(value)
		if errors.Is(err, regexp2.ErrMatchTimeout) || time.Now().After(deadline) {
			return false, ErrLogRegexTimeout
		}
		if err != nil || hit {
			return hit, err
		}
	}
	return false, nil
}
