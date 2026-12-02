package gitx

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLogECMAScript(t *testing.T) {
	r := newTestRepo(t)
	repoGit(t, r, "commit", "--allow-empty", "-m", "work", "-m", "工单：1212\n合并🚀\nKK")
	for _, tc := range []struct {
		pattern        string
		sensitive, hit bool
	}{
		{"(?<=工单：)(?<n>\\p{Decimal_Number}+)\\k<n>", true, true},
		{"^\\p{Script=Han}+🚀$", true, true},
		{"^(k)\\1$", false, true},
		{"^(k)\\1$", true, false},
		{"(?<!工单：)1212", false, false},
	} {
		opts := LogOptions{Scope: LogHead, Filter: LogFilter{Query: tc.pattern, Regex: true, CaseSensitive: tc.sensitive}}
		got, err := r.Log(t.Context(), opts)
		if err != nil || (len(got.Commits) == 1) != tc.hit {
			t.Errorf("pattern %q, sensitive %t: %d commits, %v", tc.pattern, tc.sensitive, len(got.Commits), err)
		}
	}
	for _, pattern := range []string{"(", "\\1", "\\A", "(?i)", "(?>x)", strings.Repeat("🚀", 101), strings.Repeat(" ", 201)} {
		f := LogFilter{Query: pattern, Regex: true}
		if f.ValidateQuery() == nil {
			t.Errorf("accepted invalid ECMAScript pattern %q", pattern)
		}
	}
	if err := (LogFilter{Query: strings.Repeat("🚀", 100), Regex: true}).ValidateQuery(); err != nil {
		t.Fatal(err)
	}
}

func TestLogECMAScriptDeadlineAndCancellation(t *testing.T) {
	r := newTestRepo(t)
	repoGit(t, r, "commit", "--allow-empty", "-m", strings.Repeat("a", 70)+"!")
	opts := LogOptions{Scope: LogHead, Filter: LogFilter{Regex: true, Query: "^(a|aa)+$"}}
	ctx, cancel := context.WithTimeout(t.Context(), 350*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := r.Log(ctx, opts); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > time.Second {
		t.Fatalf("cancel: %v in %s", err, time.Since(start))
	}
	if _, err := r.Log(t.Context(), opts); !errors.Is(err, ErrLogRegexTimeout) {
		t.Fatalf("batch deadline: %v", err)
	}
}

func TestLogFilters(t *testing.T) {
	repo := newTestRepo(t)
	repoGit(t, repo, "commit", "--allow-empty", "-m", "start", "-m", "ticket: Release 70")
	root := readLastCommit(t, repo).Hash
	repoGit(t, repo, "checkout", "-b", "topic")
	repoGit(t, repo, "commit", "--allow-empty", "--author", "Nora [QA] <nora@example.test>", "-m", "topic work", "-m", "Ticket: release 71")
	topic := readLastCommit(t, repo).Hash
	repoGit(t, repo, "checkout", "main")
	repoGit(t, repo, "commit", "--allow-empty", "-m", "main work")
	main := readLastCommit(t, repo).Hash
	repoGit(t, repo, "merge", "--no-ff", "topic", "-m", "integrate")
	merge := readLastCommit(t, repo).Hash

	for _, tt := range []struct {
		name   string
		filter LogFilter
		want   []string
	}{
		{"body and branch", LogFilter{Query: "release", Branches: []string{"topic"}}, []string{topic, root}},
		{"case sensitive", LogFilter{Query: "Release", CaseSensitive: true}, []string{root}},
		{"regex multiline", LogFilter{Query: "^ticket: RELEASE 7[01]$", Regex: true}, []string{topic, root}},
		{"author literal", LogFilter{Authors: []string{"[QA]", "missing"}}, []string{topic}},
		{"email", LogFilter{Query: "NORA@"}, []string{topic}},
		{"author name", LogFilter{Query: "Nora"}, []string{topic}},
		{"hash prefix", LogFilter{Query: strings.ToUpper(main[:12])}, []string{main}},
		{"first parent", LogFilter{FirstParent: true}, []string{merge, main, root}},
		{"first parent without merges", LogFilter{FirstParent: true, NoMerges: true}, []string{main, root}},
		{"multiple heads", LogFilter{Branches: []string{"topic", "main"}, Query: "release"}, []string{topic, root}},
		{"no hits", LogFilter{Query: "nobody matched"}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			page, err := repo.Log(t.Context(), LogOptions{Scope: LogHead, Filter: tt.filter})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, c := range page.Commits {
				got = append(got, c.Hash)
			}
			if !slices.Equal(got, tt.want) || page.HasMore || page.Next != nil {
				t.Fatalf("page=%v more=%v; want %v", got, page.HasMore, tt.want)
			}
		})
	}
	for _, f := range []LogFilter{{Query: "(", Regex: true}, {Branches: []string{"--all"}}, {Branches: []string{"main..topic"}}, {Branches: []string{"missing"}}} {
		if _, err := repo.Log(t.Context(), LogOptions{Filter: f}); err == nil {
			t.Errorf("accepted invalid filter %+v", f)
		}
	}
}

func TestFilteredLogCursorPinsHistory(t *testing.T) {
	repo := newTestRepo(t)
	for _, message := range []string{"match oldest", "skip", "match newest"} {
		repoGit(t, repo, "commit", "--allow-empty", "-m", message)
	}
	opts := LogOptions{Filter: LogFilter{Query: "match", Branches: []string{"main"}}, Limit: 1}
	first, err := repo.Log(t.Context(), opts)
	if err != nil || len(first.Commits) != 1 || first.Commits[0].Subject != "match newest" || !first.HasMore || first.Next == nil {
		t.Fatalf("first page=%+v err=%v", first, err)
	}
	repoGit(t, repo, "commit", "--allow-empty", "-m", "match added during pagination")
	opts.Cursor = first.Next
	last, err := repo.Log(t.Context(), opts)
	if err != nil || len(last.Commits) != 1 || last.Commits[0].Subject != "match oldest" || last.HasMore || last.Next != nil {
		t.Fatalf("last page=%+v err=%v", last, err)
	}
	opts.Filter.Query = "skip"
	if _, err := repo.Log(t.Context(), opts); err == nil {
		t.Fatal("accepted cursor for a different query")
	}
}

func TestLogBoundedBatchRetries(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	payload := strings.Repeat("z", 800<<10)
	for _, subject := range []string{"one", "two", "three"} {
		if err := r.Commit(ctx, subject+"\n\n"+payload+" needle", CommitOptions{AllowEmpty: true}); err != nil {
			t.Fatal(err)
		}
	}
	o := LogOptions{Scope: LogHead, Limit: 1, Filter: LogFilter{Query: "needle", Branches: []string{"main", "main"}}}
	for i, want := range []string{"three", "two", "one"} {
		page, err := r.Log(ctx, o)
		if err != nil || len(page.Commits) != 1 || page.Commits[0].Subject != want || page.HasMore != (i < 2) {
			t.Fatalf("page %d: %+v, %v", i, page, err)
		}
		o.Cursor = page.Next
		o.Filter.Branches = []string{"main"}
	}
	for _, filter := range []LogFilter{{Authors: make([]string, 33)}, {Authors: []string{""}}, {Branches: []string{strings.Repeat("🚀", 129)}}} {
		if _, err := r.Log(ctx, LogOptions{Filter: filter}); err == nil {
			t.Fatal("accepted oversized or empty filter")
		}
	}
}
