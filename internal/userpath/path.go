// Package userpath edits the current user's Windows PATH.
package userpath

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf16"
)

// ErrMalformed indicates an unbalanced quote in the PATH value.
var ErrMalformed = errors.New("userpath: unbalanced quote in PATH")

const maxPathUnits = 32767

var errPathTooLong = errors.New("userpath: PATH exceeds 32767 UTF-16 code units")

// Add returns value with dir appended as one more entry of a Windows PATH
// list, and whether it changed. dir is quoted when it contains ';'.
func Add(value, dir string, expand func(string) string) (string, bool, error) {
	entries, err := splitEntries(value)
	if err != nil {
		return value, false, err
	}
	if slices.ContainsFunc(entries, matchDir(dir, expand)) {
		return value, false, nil
	}
	if strings.Contains(dir, ";") && !hasOuterQuotes(dir) {
		dir = `"` + dir + `"`
	}
	result := value
	if value != "" && !strings.HasSuffix(value, ";") {
		result += ";"
	}
	result += dir
	units := 0
	for _, r := range result {
		units += utf16.RuneLen(r)
		if units > maxPathUnits {
			return value, false, errPathTooLong
		}
	}
	return result, true, nil
}

// Remove returns value without the entries that name dir, and whether it
// changed. Other entries, including empty ones, keep their exact text.
func Remove(value, dir string, expand func(string) string) (string, bool, error) {
	entries, err := splitEntries(value)
	if err != nil {
		return value, false, err
	}
	kept := slices.DeleteFunc(entries, matchDir(dir, expand))
	if len(kept) == len(entries) {
		return value, false, nil
	}
	result := strings.Join(kept, ";")
	return result, result != value, nil
}

func splitEntries(value string) ([]string, error) {
	var entries []string
	start := 0
	quoted := false
	for i, r := range value {
		switch r {
		case '"':
			quoted = !quoted
		case ';':
			if !quoted {
				entries = append(entries, value[start:i])
				start = i + 1
			}
		}
	}
	if quoted {
		return nil, ErrMalformed
	}
	return append(entries, value[start:]), nil
}

func matchDir(dir string, expand func(string) string) func(string) bool {
	normalizedDir := normalize(dir)
	var expandedDir string
	if expand != nil {
		expandedDir = normalize(expand(dir))
	}
	return func(entry string) bool {
		return strings.EqualFold(normalize(entry), normalizedDir) ||
			expand != nil && strings.EqualFold(normalize(expand(entry)), expandedDir)
	}
}

func hasOuterQuotes(value string) bool {
	return len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"'
}

func normalize(entry string) string {
	if hasOuterQuotes(entry) {
		entry = entry[1 : len(entry)-1]
	}
	return strings.TrimRight(entry, `\/`)
}
