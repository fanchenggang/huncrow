package gitx

import (
	"bytes"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	urlUserInfo   = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^\s/?#]*@`)
	urlQuery      = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://[^\s?#]+)[?#][^\s]*`)
	secretField   = regexp.MustCompile(`(?i)(\b(?:[a-z0-9]+[_-])*(?:password|passwd|access[_-]?token|refresh[_-]?token|api[_-]?key|client[_-]?secret|token)\s*[:=]\s*)(?:bearer\s+|basic\s+)?[^\s&,;]+`)
	authHeader    = regexp.MustCompile(`(?im)(\b(?:proxy-)?authorization\s*:\s*)[^\r\n]+`)
	providerToken = regexp.MustCompile(`\b(?:gh[pousr]_|github_pat_|glpat-)[A-Za-z0-9_-]+`)
)

func redactGitText(s string) string {
	s = authHeader.ReplaceAllString(s, "${1}***")
	s = urlUserInfo.ReplaceAllString(s, "${1}***@")
	s = urlQuery.ReplaceAllString(s, "${1}?***")
	s = secretField.ReplaceAllString(s, "${1}***")
	return providerToken.ReplaceAllString(s, "***")
}
func limitedText(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	end := limit - len("…")
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end] + "…"
}

// These commands emit metadata or transport progress. Other commands can include
// arbitrary repository contents, hook output, messages, patches or credential config.
func (r *CommandRecord) summarize(args []string, stdout, stderr []byte, hasInput bool) {
	var name string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-c" || arg == "-C":
			i++
			continue
		case arg == "--version":
			name = arg
		case strings.HasPrefix(arg, "-"):
			continue
		default:
			name = arg
		}
		break
	}
	safe := false
	switch name {
	case "--version", "rev-parse", "status", "ls-files", "ls-tree", "rev-list", "symbolic-ref", "merge-base", "remote", "fetch", "push", "pull", "init":
		safe = true
	}
	// rev-list can print commit bodies with --format/-p. Keep only OID/count invocations.
	if name == "rev-list" {
		for _, arg := range args {
			if strings.HasPrefix(arg, "--format") || strings.HasPrefix(arg, "--pretty") || arg == "-p" || arg == "--header" {
				safe = false
				break
			}
		}
	}
	delimited := slices.Contains(args, "-z") && (name == "ls-files" || name == "status" || name == "ls-tree")
	r.Stdout, r.StdoutTruncated, r.StdoutHidden = consoleStream(stdout, safe && !hasInput, delimited)
	r.Stderr, r.StderrTruncated, r.StderrHidden = consoleStream(stderr, safe && !hasInput, false)
}

func consoleStream(raw []byte, allowed, delimited bool) (text string, truncated, hidden bool) {
	if len(raw) == 0 {
		return "", false, false
	}
	if !allowed || (!delimited && bytes.IndexByte(raw, 0) >= 0) {
		return "", false, true
	}
	const limit = 4096
	// Drop an incomplete last line before redaction: a secret may cross the boundary.
	if len(raw) > limit*2 {
		end := bytes.LastIndexAny(raw[:limit*2], "\n\r\x00")
		if end < 0 {
			return "…", true, false
		}
		raw = raw[:end+1]
		truncated = true
	}
	if !utf8.Valid(raw) {
		return "", false, true
	}
	s := strings.ReplaceAll(string(raw), "\x00", "\n")
	for _, c := range s {
		if unicode.IsControl(c) && c != '\r' && c != '\n' && c != '\t' {
			return "", false, true
		}
	}
	s = redactGitText(s)
	return limitedText(s, limit), truncated || len(s) > limit, false
}
