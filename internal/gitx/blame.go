package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// BlameLine attributes one 1-based line to a commit and its original path.
type BlameLine struct {
	Number, OriginalLine     int
	Text, Hash, OriginalPath string
}

// BlameCommit contains the author and predecessor reported by git blame.
type BlameCommit struct {
	Hash, Short, Author, Email, Subject string
	When                                time.Time
	PreviousHash, PreviousPath          string
	Uncommitted, Boundary               bool
}

// BlamePage contains annotations for the requested lines. Treat slices and
// maps as immutable when sharing a page. Unavailable is "missing" or "untracked".
type BlamePage struct {
	Revision                string
	TotalLines, Start, Next int
	Lines                   []BlameLine
	Commits                 map[string]BlameCommit
	Binary, TooLarge        bool
	Unavailable             string
	TerminalArgs            []string // Suggested argv when TooLarge prevents native display.
}

const blameMaxBytes = 8 << 20
const blameMaxLines = 2000

// Blame annotates lines starting at start (1-based). Zero start or limit selects
// the default. An empty revision includes uncommitted working-tree changes.
func (r *Repo) Blame(ctx context.Context, name, rev string, start, limit int) (BlamePage, error) {
	page := BlamePage{}
	if err := r.validateHistoryPath(name); err != nil {
		return page, err
	}
	if start < 0 || limit < 0 {
		return page, errors.New("gitx: negative blame range")
	}
	page.Start = max(1, start)
	if limit == 0 || limit > blameMaxLines {
		limit = blameMaxLines
	}
	var err error
	if rev != "" {
		page.Revision, err = r.resolveRevision(ctx, rev, "^{commit}")
		if err != nil {
			return page, err
		}
	}
	data, err := r.blameContent(ctx, name, &page)
	if err == nil && page.TooLarge {
		page.TerminalArgs = []string{"git", "blame"}
		if page.Revision != "" {
			page.TerminalArgs = append(page.TerminalArgs, page.Revision)
		}
		page.TerminalArgs = append(page.TerminalArgs, "--", name)
	}
	if err != nil || page.Unavailable != "" || page.TooLarge {
		return page, err
	}
	if bytes.IndexByte(data, 0) >= 0 {
		page.Binary = true
		return page, nil
	}
	page.TotalLines = bytes.Count(data, []byte{'\n'})
	if len(data) > 0 && data[len(data)-1] != '\n' {
		page.TotalLines++
	}
	if page.Start > max(1, page.TotalLines) {
		return page, errors.New("gitx: blame starts past end of file")
	}
	if page.TotalLines == 0 {
		return page, nil
	}
	count := min(limit, page.TotalLines-page.Start+1)
	args := []string{"--literal-pathspecs", "blame", "--line-porcelain", "--root", "--no-textconv", "-L", fmt.Sprintf("%d,+%d", page.Start, count)}
	opts := commandOptions{outputLimit: 64 << 20}
	if rev == "" {
		opts.stdin = bytes.NewReader(data)
		args = append(args, "--contents", "-")
	} else {
		args = append(args, page.Revision)
	}
	out, err := r.runWith(ctx, opts, append(args, "--", name)...)
	if err != nil {
		return page, err
	}
	page.Lines, page.Commits, err = parseBlame(out)
	if err != nil {
		return page, err
	}
	if len(page.Lines) != count {
		return page, errors.New("gitx: unexpected blame line count")
	}
	if page.Start+count <= page.TotalLines {
		page.Next = page.Start + count
	}
	// --root removes ordinary root boundaries. A shallow edge is still
	// incomplete history and is marked explicitly in the shared shallow file.
	shallow, err := os.ReadFile(filepath.Join(r.commonDir, "shallow"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return page, err
	}
	for _, hash := range strings.Fields(string(shallow)) {
		if commit, ok := page.Commits[hash]; ok {
			commit.Boundary = true
			page.Commits[hash] = commit
		}
	}
	return page, nil
}

func (r *Repo) blameContent(ctx context.Context, name string, page *BlamePage) ([]byte, error) {
	oid, err := r.blameBlob(ctx, name, page.Revision)
	if err != nil {
		return nil, err
	}
	if page.Revision != "" {
		if oid == "" {
			page.Unavailable = "missing"
			return nil, nil
		}
		n, err := r.blobSize(ctx, oid)
		if err != nil {
			return nil, err
		}
		if n > blameMaxBytes {
			page.TooLarge = true
			return nil, nil
		}
		return r.runWith(ctx, commandOptions{outputLimit: blameMaxBytes}, "cat-file", "blob", oid)
	}
	root, err := os.OpenRoot(r.root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	rel := filepath.FromSlash(name)
	info, err := root.Lstat(rel)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.Mode().IsRegular()) {
		page.Unavailable = "missing"
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if oid == "" {
		page.Unavailable = "untracked"
		return nil, nil
	}
	if info.Size() > blameMaxBytes {
		page.TooLarge = true
		return nil, nil
	}
	file, err := root.Open(rel)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, blameMaxBytes+1))
	if len(data) > blameMaxBytes {
		page.TooLarge = true
		return nil, nil
	}
	return data, err
}

func (r *Repo) blameBlob(ctx context.Context, name, rev string) (string, error) {
	if rev == "" {
		head, err := r.head(ctx)
		if errors.Is(err, ErrNoCommits) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		rev = head
	}
	out, err := r.run(ctx, "--literal-pathspecs", "ls-tree", "-z", "--full-tree", rev, "--", name)
	if err != nil {
		return "", err
	}
	oid, err := showObject(out, name, false)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return oid, err
}

func parseBlame(data []byte) ([]BlameLine, map[string]BlameCommit, error) {
	var lines []BlameLine
	commits := make(map[string]BlameCommit)
	for len(data) > 0 {
		header, rest, ok := bytes.Cut(data, []byte{'\n'})
		fields := strings.Fields(string(header))
		if !ok || len(fields) < 3 || !validObjectID(fields[0]) {
			return nil, nil, errors.New("gitx: invalid blame header")
		}
		line := BlameLine{Hash: fields[0]}
		var err error
		line.OriginalLine, err = strconv.Atoi(fields[1])
		if err != nil {
			return nil, nil, err
		}
		line.Number, err = strconv.Atoi(fields[2])
		if err != nil {
			return nil, nil, err
		}
		commit := BlameCommit{Hash: line.Hash, Short: line.Hash[:7], Uncommitted: strings.Trim(line.Hash, "0") == ""}
		var epoch int64
		zone := "+0000"
		data = rest
		for {
			raw, rest, ok := bytes.Cut(data, []byte{'\n'})
			if !ok {
				return nil, nil, errors.New("gitx: incomplete blame line")
			}
			data = rest
			if len(raw) > 0 && raw[0] == '\t' {
				line.Text = strings.TrimSuffix(string(raw[1:]), "\r")
				break
			}
			key, value, _ := strings.Cut(string(raw), " ")
			switch key {
			case "author":
				commit.Author = value
			case "author-mail":
				commit.Email = strings.TrimSuffix(strings.TrimPrefix(value, "<"), ">")
			case "author-time":
				epoch, err = strconv.ParseInt(value, 10, 64)
				if err != nil {
					return nil, nil, err
				}
			case "author-tz":
				zone = value
			case "boundary":
				commit.Boundary = true
			case "summary":
				commit.Subject = value
			case "filename":
				line.OriginalPath = blamePath(value)
			case "previous":
				commit.PreviousHash, commit.PreviousPath, _ = strings.Cut(value, " ")
				commit.PreviousPath = blamePath(commit.PreviousPath)
			}
		}
		if _, exists := commits[line.Hash]; !exists {
			z, err := time.Parse("-0700", zone)
			if err != nil {
				return nil, nil, err
			}
			commit.When = time.Unix(epoch, 0).In(z.Location())
			commits[line.Hash] = commit
		}
		lines = append(lines, line)
	}
	return lines, commits, nil
}

func blamePath(value string) string {
	if strings.HasPrefix(value, "\"") {
		if path, err := strconv.Unquote(value); err == nil {
			return path
		}
	}
	return value
}
