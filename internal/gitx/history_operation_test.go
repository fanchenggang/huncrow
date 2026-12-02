package gitx

import (
	"errors"
	"testing"
)

func TestSequencerFinishesSmartStash(t *testing.T) {
	for _, action := range []string{"abort", "continue", "external-abort"} {
		t.Run(action, func(t *testing.T) {
			r := newTestRepo(t)
			ctx := t.Context()
			commitGitFile(t, r, "f", "base")
			repoGit(t, r, "switch", "-c", "side")
			commitGitFile(t, r, "f", "side")
			repoGit(t, r, "switch", "main")
			commitGitFile(t, r, "f", "main")
			putGitFile(t, r, "local", "staged")
			repoGit(t, r, "add", "local")
			putGitFile(t, r, "local", "work")
			res, err := r.Integrate(ctx, IntegrationRequest{Operation: "merge", Revision: "side", Stash: true})
			if err == nil || !res.Open || res.StashID == "" {
				t.Fatal(res, err)
			}
			s, err := r.OperationState(ctx)
			if err != nil || !s.PendingStash {
				t.Fatal(s, err)
			}
			if err := r.ControlOperation(ctx, s, "continue"); !errors.Is(err, ErrUnresolved) {
				t.Fatal(err)
			}
			p, err := r.pendingStash(ctx)
			if err != nil || p.Hash != res.StashID {
				t.Fatal(p, err)
			}
			if action == "continue" {
				putGitFile(t, r, "f", "resolved")
				repoGit(t, r, "add", "f")
			}
			control := action
			if action == "external-abort" {
				repoGit(t, r, "merge", "--abort")
				s, err = r.OperationState(ctx)
				if err != nil || s.Kind != "" || !s.PendingStash {
					t.Fatal(s, err)
				}
				control = "continue"
			}
			if err := r.ControlOperation(ctx, s, control); err != nil {
				t.Fatal(err)
			}
			if got := string(repoGit(t, r, "show", ":local")); got != "staged" {
				t.Fatalf("index: %q", got)
			}
			if p, err := r.pendingStash(ctx); err != nil || p.Hash != "" {
				t.Fatal(p, err)
			}
			if entries, err := r.Stashes(ctx); err != nil || len(entries) > 0 {
				t.Fatal(entries, err)
			}
		})
	}
}
