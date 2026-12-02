package gitx

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestCommitMessagesPersistenceIsolationAndConcurrentHistory(t *testing.T) {
	r := newTestRepo(t)
	ctx := t.Context()
	state := t.TempDir()
	const draft = "subject\n\nbody "
	if err := r.SaveCommitDraft(ctx, state, draft); err != nil {
		t.Fatal(err)
	}
	reopened, err := r.git.Open(r.root)
	if err != nil {
		t.Fatal(err)
	}
	s, err := reopened.CommitMessages(ctx, state)
	if err != nil || s.Draft != draft {
		t.Fatalf("%+v %v", s, err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := reopened.RecordCommitMessage(ctx, state, fmt.Sprint(i)); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	s, err = r.CommitMessages(ctx, state)
	if err != nil || len(s.History) != 20 || s.Draft != draft {
		t.Fatalf("%+v %v", s, err)
	}
	for _, m := range []string{draft, draft} {
		if err := r.RecordCommitMessage(ctx, state, m); err != nil {
			t.Fatal(err)
		}
	}
	s, err = r.CommitMessages(ctx, state)
	if err != nil || s.Draft != "" || s.History[0] != draft || len(s.History) != 20 {
		t.Fatalf("%+v %v", s, err)
	}
	sub := filepath.Join(r.root, "sub")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	id, err := InspectWorkspace(sub)
	if err != nil {
		t.Fatal(err)
	}
	other, err := r.git.OpenTrusted(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	s, err = other.CommitMessages(ctx, state)
	if err != nil || len(s.History) != 0 {
		t.Fatalf("workspace leak %+v %v", s, err)
	}
}
