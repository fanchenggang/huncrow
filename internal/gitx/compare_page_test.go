package gitx

import "testing"

func TestCompareDirectionalPagesAndWorktree(t *testing.T) {
	repo := newTestRepo(t)
	ctx := t.Context()
	putGitFile(t, repo, "old name", "original\n")
	repoGit(t, repo, "add", "--all")
	base := commitEmptyBranchTest(t, repo, "base")
	repoGit(t, repo, "branch", "topic")
	putGitFile(t, repo, "main file", "main\n")
	repoGit(t, repo, "add", "--all")
	main := commitEmptyBranchTest(t, repo, "main")
	repoGit(t, repo, "switch", "topic")
	repoGit(t, repo, "mv", "old name", "new name")
	rename := commitEmptyBranchTest(t, repo, "rename")
	putGitFile(t, repo, "bin", "\x00\x01\x02")
	repoGit(t, repo, "add", "--all")
	tip := commitEmptyBranchTest(t, repo, "binary")
	p, err := repo.Compare(ctx, "topic", "main", 0, 1)
	if err != nil || p.Left != tip || p.Right != main || p.Base != base || p.Next != 1 || len(p.Commits) != 1 || p.Commits[0].Hash != tip || len(p.Files) != 2 {
		t.Fatalf("page=%+v err=%v", p, err)
	}
	if !p.Files[0].Binary || p.Files[1].OrigPath != "old name" || p.Files[1].Path != "new name" {
		t.Fatal(p.Files)
	}
	p, err = repo.Compare(ctx, p.Left, p.Right, p.Next, 1)
	if err != nil || len(p.Commits) != 1 || p.Commits[0].Hash != rename || p.Next != 0 {
		t.Fatalf("next=%+v err=%v", p, err)
	}
	p, err = repo.Compare(ctx, "main", "topic", 0, 10)
	if err != nil || len(p.Files) != 1 || p.Files[0].Path != "main file" || p.Files[0].Additions != 1 || len(p.Commits) != 1 || p.Commits[0].Hash != main {
		t.Fatalf("swap=%+v err=%v", p, err)
	}
	putGitFile(t, repo, "new name", "index\n")
	repoGit(t, repo, "add", "--all")
	putGitFile(t, repo, "new name", "working tree\nwith a second line\n")
	putGitFile(t, repo, "untracked", "ignored")
	p, err = repo.Compare(ctx, "topic", "", 0, 0)
	if err != nil || len(p.Files) != 1 || p.Files[0].Path != "new name" || p.Files[0].Additions != 2 || p.Files[0].Deletions != 1 || len(p.Commits) != 0 {
		t.Fatalf("worktree=%+v err=%v", p, err)
	}
	repoGit(t, repo, "restore", "--source=HEAD", "--staged", "--worktree", "--", "new name")
	repoGit(t, repo, "switch", "--orphan", "other")
	other := commitEmptyBranchTest(t, repo, "unrelated")
	p, err = repo.Compare(ctx, "main", "other", 0, 5)
	if err != nil || p.Base != other || len(p.Files) != 2 {
		t.Fatalf("unrelated=%+v err=%v", p, err)
	}
}
