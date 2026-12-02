package gitx

import (
	"slices"
	"strings"
	"sync"
	"time"
)

// CommandRecord describes a completed command. Snapshot returns caller-owned argv slices.
type CommandRecord struct {
	ID                               uint64 // Monotonic within this log, in completion order.
	At                               time.Time
	Dir                              string
	Args                             []string
	Duration                         time.Duration
	ExitCode                         int // -1 if Git could not start or was killed.
	StdoutBytes, StderrBytes         int
	Stdout, Stderr                   string
	StdoutTruncated, StderrTruncated bool
	StdoutHidden, StderrHidden       bool
	Canceled, TimedOut               bool
}

// CommandLog is a concurrent, bounded, in-memory log of commands and short diagnostic summaries.
type CommandLog struct {
	mu         sync.Mutex
	ring       []CommandRecord
	next, size int
	lastID     uint64
	listeners  map[chan struct{}]struct{}
}

// NewCommandLog keeps at most capacity records (default 200, maximum 1000).
func NewCommandLog(capacity int) *CommandLog {
	if capacity <= 0 {
		capacity = 200
	}
	return &CommandLog{ring: make([]CommandRecord, min(capacity, 1000)), listeners: make(map[chan struct{}]struct{})}
}

// Subscribe coalesces changes. Subscribe before taking the initial Snapshot.
// Calling the returned cancellation function closes the channel.
func (l *CommandLog) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	l.mu.Lock()
	l.listeners[ch] = struct{}{}
	l.mu.Unlock()
	return ch, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if _, ok := l.listeners[ch]; ok {
			delete(l.listeners, ch)
			close(ch)
		}
	}
}

// Snapshot returns records from oldest to newest.
func (l *CommandLog) Snapshot() []CommandRecord {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.snapshotAfter(0)
}

// snapshotAfter requires the log lock and returns caller-owned records.
func (l *CommandLog) snapshotAfter(after uint64) []CommandRecord {
	count := int(min(l.lastID-min(after, l.lastID), uint64(l.size)))
	out := make([]CommandRecord, count)
	for i := range out {
		entry := l.ring[(l.next-count+len(l.ring)+i)%len(l.ring)]
		entry.Args = slices.Clone(entry.Args)
		out[i] = entry
	}
	return out
}

func (l *CommandLog) record(r CommandRecord) {
	r.Args = commandLogArgs(r.Args)
	r.Dir = limitedText(redactGitText(r.Dir), 1024)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lastID++
	r.ID = l.lastID
	l.ring[l.next] = r
	l.next = (l.next + 1) % len(l.ring)
	l.size = min(l.size+1, len(l.ring))
	for ch := range l.listeners {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func commandLogArgs(args []string) []string {
	const maxArgs = 32
	out := make([]string, 0, min(len(args), maxArgs+1))
	hideNext := false
	for i, arg := range args {
		if i == maxArgs {
			out = append(out, "…")
			break
		}
		switch {
		case hideNext:
			arg = "***"
			hideNext = false
		case arg == "-c" && i+1 < len(args) && args[i+1] == "core.quotepath=false":
			// Huncrow injects this public setting for every command.
		case arg == "-c" || arg == "-m" || arg == "--message" || arg == "--config-env":
			hideNext = true
		case arg == "config":
			// Config values may be arbitrary credentials or credential helper commands.
			return append(out, "config", "…")
		case strings.HasPrefix(arg, "--message="):
			arg = "--message=***"
		case strings.HasPrefix(arg, "-m") && len(arg) > 2:
			arg = "-m***"
		case strings.HasPrefix(arg, "-c") && len(arg) > 2:
			arg = "-c***"
		case strings.ContainsAny(arg, "\r\n\x00"):
			arg = "…"
		default:
			arg = limitedText(redactGitText(arg), 256)
		}
		out = append(out, arg)
	}
	return out
}
