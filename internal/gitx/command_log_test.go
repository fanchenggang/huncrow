package gitx

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestCommandLogBoundsPrivacySubscription(t *testing.T) {
	r := newTestRepo(t)
	r.git.Commands = NewCommandLog(3)
	log := r.git.Commands
	changes, cancel := log.Subscribe()
	const secret = "sensitive-payload"
	repoGit(t, r, "commit", "--allow-empty", "-m", secret)
	repoGit(t, r, "log", "--format=%B", "-1")
	_, err := r.run(t.Context(), "rev-parse", "--verify", "missing-ref")
	if err == nil {
		t.Fatal("missing ref resolved")
	}
	select {
	case <-changes:
	default:
		t.Fatal("missing signal")
	}
	got := log.Snapshot()
	if len(got) != 3 || strings.Contains(fmt.Sprint(got), secret) || got[0].Duration <= 0 || got[1].StdoutBytes < len(secret) || got[2].ExitCode == 0 {
		t.Fatalf("bad console: %+v", got)
	}
	got[2].Args[0] = secret
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := r.run(t.Context(), "rev-parse", "HEAD")
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	got = log.Snapshot()
	if len(got) != 3 || !slices.Contains(got[0].Args, "HEAD") || got[0].Args[0] == secret {
		t.Fatal(got)
	}
	for _, args := range [][]string{{"fetch", "https://u:" + secret + "@example.com/p?q=" + secret}, {"config", "credential.helper", secret}, {"-c", "http.extraHeader=Authorization: Bearer " + secret, "ls-files"}, {"tag", "--message=" + secret}, {"commit", "-m" + secret}, {"am", "one\n" + secret}} {
		if strings.Contains(strings.Join(commandLogArgs(args), " "), secret) {
			t.Fatalf("credential or message retained for %q", args[0])
		}
	}
	cancel()
	cancel()
	for range changes {
	}
}
