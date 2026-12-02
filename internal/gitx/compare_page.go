package gitx

import (
	"bytes"
	"context"
	"errors"
	"strconv"
)

// ComparisonPage contains commits unique to Left and files changed from Base.
// If Right is empty the file changes are from Left to the working tree.
// Treat returned slices as immutable.
type ComparisonPage struct {
	Left, Right, Base string
	Commits           []LogCommit
	Files             []FileChange
	Next              int
	FilesTruncated    bool
}

// Compare reads one page of a directional comparison. Resolve later pages
// using the returned Left and Right object IDs to keep branch tips pinned.
// Histories without a merge base compare the two revisions directly.
func (r *Repo) Compare(ctx context.Context, left, right string, skip, limit int) (ComparisonPage, error) {
	var page ComparisonPage
	var err error
	page.Left, err = r.resolveRevision(ctx, left, "^{commit}")
	if err != nil {
		return page, err
	}
	page.Base = page.Left
	diffRevs := []string{page.Left}
	if right != "" {
		page.Right, err = r.resolveRevision(ctx, right, "^{commit}")
		if err != nil {
			return page, err
		}
		base, err := r.run(ctx, "merge-base", page.Left, page.Right)
		switch {
		case err == nil:
			page.Base = string(bytes.TrimSpace(base))
		case hasExitCode(err, 1):
			page.Base = page.Right
		default:
			return page, err
		}
		diffRevs = []string{page.Base, page.Left}
		limit = historyPageSize(limit)
		skip = max(skip, 0)
		out, err := r.runWith(ctx, commandOptions{outputLimit: logOutputLimit}, "log", "--no-show-signature", "--date-order", "--decorate=full", "-z", logFormat, "-n", strconv.Itoa(limit+1), "--skip="+strconv.Itoa(skip), page.Right+".."+page.Left, "--")
		if err != nil {
			return page, err
		}
		page.Commits, err = parseLogOutput(out, "")
		if err != nil {
			return page, err
		}
		if len(page.Commits) > limit {
			page.Commits = page.Commits[:limit]
			page.Next = skip + limit
		}
	} else if skip != 0 {
		return page, errors.New("gitx: working tree comparison has no commit pages")
	}
	args := []string{"-c", "diff.relative=false", "diff", "--no-color", "--no-ext-diff", "--no-textconv", "-M", "--raw", "--numstat", "-z"}
	args = append(args, diffRevs...)
	out, err := r.runWith(ctx, commandOptions{outputLimit: historyOutputLimit}, append(args, "--")...)
	if err != nil {
		return page, err
	}
	page.Files, _, err = readDiffStats(out)
	if err != nil {
		return page, err
	}
	const filesLimit = 500
	if len(page.Files) > filesLimit {
		page.Files = page.Files[:filesLimit]
		page.FilesTruncated = true
	}
	return page, nil
}
