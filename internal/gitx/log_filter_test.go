package gitx

import (
	"slices"
	"strings"
	"testing"
)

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
