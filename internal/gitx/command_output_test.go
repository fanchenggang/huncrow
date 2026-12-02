package gitx

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestConsoleShowsRedactedDiagnosticsAndSuppressesContent(t *testing.T) {
	ctx := t.Context()
	r := newTestRepo(t)
	log := NewCommandLog(20)
	r.git.Commands = log
	const url = "https://u:credential@part@example.test/r?token=credential#credential"
	var progress string
	writer := progressWriter{progress: func(s string) { progress = s }}
	_, _ = writer.Write([]byte("GITHUB_TOKEN=credential " + url + " Authorization: Digest username=credential,nonce=credential\r"))
	if strings.Contains(progress, "credential") || !strings.Contains(progress, "example.test") {
		t.Fatal(progress)
	}
	repoGit(t, r, "remote", "add", "origin", url)
	repoGit(t, r, "remote", "-v")
	last := func() CommandRecord { records := log.Snapshot(); return records[len(records)-1] }
	if row := last(); strings.Contains(row.Stdout, "credential") || !strings.Contains(row.Stdout, "example.test") || row.StdoutHidden {
		t.Fatal(row)
	}
	if _, err := r.run(ctx, "rev-parse", "--verify", "missing"); err == nil || last().Stderr == "" {
		t.Fatal(last())
	}
	raw := "CONFIDENTIAL body\x00blob"
	oid, err := r.runWith(ctx, commandOptions{stdin: strings.NewReader(raw)}, "hash-object", "-w", "--stdin")
	if err != nil {
		t.Fatal(err)
	}
	repoGit(t, r, "cat-file", "blob", strings.TrimSpace(string(oid)))
	row := last()
	if !row.StdoutHidden || row.Stdout != "" || row.StdoutBytes != len(raw) {
		t.Fatal(row)
	}
	helper := gitTestHelper(t, "hold-pipes")
	helper.Commands = log
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	_, err = helper.run(stopped, "", commandOptions{}, "status")
	if !errors.Is(err, context.Canceled) || !last().Canceled || last().TimedOut {
		t.Fatal(last(), err)
	}
	timed, cancel := context.WithTimeout(ctx, time.Millisecond*50)
	defer cancel()
	_, err = helper.run(timed, "", commandOptions{}, "status")
	if !errors.Is(err, context.DeadlineExceeded) || !last().TimedOut || last().Canceled {
		t.Fatal(last(), err)
	}
	multiline := strings.Repeat("note\n", 1500) + "https://" + strings.Repeat("a", 7000) + "@example.test"
	s, cut, hidden := consoleStream([]byte(multiline), true, false)
	if !cut || hidden || len(s) > 4096 || strings.Contains(s, "aaaa") {
		t.Fatal(len(s), cut, hidden)
	}
	if _, _, hidden := consoleStream([]byte("a\x00b"), true, false); !hidden {
		t.Fatal("binary visible")
	}
}
