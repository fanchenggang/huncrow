package gitx

import (
	"regexp"
	"runtime"
	"slices"
	"strings"
)

// Failed includes errors with an unavailable exit code, timeouts and cancellations.
func (r CommandRecord) Failed() bool { return r.ExitCode != 0 || r.Canceled || r.TimedOut }

// OutputSummary is the first nonempty diagnostic line, capped at 120 characters.
// Failed commands prefer stderr; successful commands prefer stdout.
func (r CommandRecord) OutputSummary() string {
	first, second := r.Stdout, r.Stderr
	if r.Failed() {
		first, second = second, first
	}
	for _, s := range []string{first, second} {
		for line := range strings.SplitSeq(strings.ReplaceAll(s, "\r", "\n"), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			chars := []rune(line)
			if len(chars) > 120 {
				return string(chars[:119]) + "…"
			}
			return line
		}
	}
	return ""
}

var plainCommandArg = regexp.MustCompile(`^[a-zA-Z0-9_./:-]+$`)
var powershellQuotes = strings.NewReplacer("'", "''", "‘", "‘‘", "’", "’’", "‚", "‚‚", "‛", "‛‛")

// CopyCommand quotes the recorded, redacted argv for the native shell.
func (r CommandRecord) CopyCommand() string { return r.CommandForShell(runtime.GOOS == "windows") }

// CommandForShell supports a PowerShell or POSIX terminal, including Git Bash
// on Windows. Redaction markers remain in the copied text.
func (r CommandRecord) CommandForShell(powershell bool) string {
	var b strings.Builder
	b.WriteString("git")
	for _, arg := range r.Args {
		b.WriteByte(' ')
		if plainCommandArg.MatchString(arg) {
			b.WriteString(arg)
			continue
		}
		b.WriteByte('\'')
		if powershell {
			b.WriteString(powershellQuotes.Replace(arg))
		} else {
			b.WriteString(strings.ReplaceAll(arg, "'", "'\\''"))
		}
		b.WriteByte('\'')
	}
	return b.String()
}

// SplitArgs identifies the command after global options for syntax highlighting.
// Slices returned from a Snapshot belong to the caller.
func (r CommandRecord) SplitArgs() (globals []string, command string, args []string) {
	for i := 0; i < len(r.Args); i++ {
		v := r.Args[i]
		if !strings.HasPrefix(v, "-") {
			return r.Args[:i], v, r.Args[i+1:]
		}
		switch v {
		case "-c", "-C", "--git-dir", "--work-tree", "--namespace", "--exec-path", "--config-env":
			i++
		}
	}
	return r.Args, "", nil
}

// ConsoleView tracks a single window's view onto a CommandLog. Its methods
// are concurrent-safe. Reuse the log's Subscribe for new record notifications.
type ConsoleView struct {
	log               *CommandLog
	through, lastSeen uint64
	cleared, paused   bool
	expanded          map[uint64]bool
}

// NewConsoleView creates an independent view over the same bounded records.
func (l *CommandLog) NewConsoleView() *ConsoleView {
	return &ConsoleView{log: l, expanded: map[uint64]bool{}}
}

// ConsoleSnapshot is caller-owned. Evicted counts records dropped by capacity
// since this view's most recent clear. Paused affects only automatic scrolling.
type ConsoleSnapshot struct {
	Records         []CommandRecord
	Expanded        map[uint64]bool
	Evicted, LastID uint64
	FailedCount     int
	Paused, Cleared bool
}

func (v *ConsoleView) Snapshot() ConsoleSnapshot {
	l := v.log
	l.mu.Lock()
	defer l.mu.Unlock()
	v.lastSeen = l.lastID
	state := ConsoleSnapshot{Records: l.snapshotAfter(v.through), LastID: l.lastID, Paused: v.paused, Cleared: v.cleared, Expanded: make(map[uint64]bool, len(v.expanded))}
	// Commands complete concurrently. Display them in start-time order, with
	// the completion ID as a stable tie breaker when timestamps coincide.
	slices.SortStableFunc(state.Records, func(a, b CommandRecord) int { return a.At.Compare(b.At) })
	removed := l.lastID - uint64(l.size)
	if removed > v.through {
		state.Evicted = removed - v.through
	}
	for id := range v.expanded {
		if id <= max(removed, v.through) {
			delete(v.expanded, id)
		} else {
			state.Expanded[id] = true
		}
	}
	for _, r := range state.Records {
		if r.Failed() {
			state.FailedCount++
		}
	}
	return state
}

// Clear hides the records in this window's latest snapshot, preserving newer
// arrivals and every other window's view.
func (v *ConsoleView) Clear() {
	v.log.mu.Lock()
	defer v.log.mu.Unlock()
	v.clearThrough(v.lastSeen)
}

// ClearThrough clears exactly the snapshot rendered by the window, even if a
// worker has fetched another snapshot while the user was clicking Clear.
func (v *ConsoleView) ClearThrough(lastRenderedID uint64) {
	v.log.mu.Lock()
	defer v.log.mu.Unlock()
	v.clearThrough(min(lastRenderedID, v.lastSeen))
}
func (v *ConsoleView) clearThrough(id uint64) {
	v.through = max(v.through, id)
	v.cleared = true
	for expanded := range v.expanded {
		if expanded <= v.through {
			delete(v.expanded, expanded)
		}
	}
}

func (v *ConsoleView) SetPaused(paused bool) {
	v.log.mu.Lock()
	defer v.log.mu.Unlock()
	v.paused = paused
}

// ToggleExpanded changes only currently visible rows with diagnostic output.
func (v *ConsoleView) ToggleExpanded(id uint64) {
	l := v.log
	l.mu.Lock()
	defer l.mu.Unlock()
	if id <= max(v.through, l.lastID-uint64(l.size)) || id > v.lastSeen {
		return
	}
	offset := int(l.lastID-id) + 1
	r := l.ring[(l.next-offset+len(l.ring))%len(l.ring)]
	if r.Stdout == "" && r.Stderr == "" {
		return
	}
	if v.expanded[id] {
		delete(v.expanded, id)
	} else {
		v.expanded[id] = true
	}
}
