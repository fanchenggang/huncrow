package gitx

import (
	"errors"
	"os"
	"strings"
	"unicode"
)

// User-authored commit messages are bounded in bytes, like Git workbench writes.
func workbenchMessage(input string) (string, error) {
	message := strings.TrimRightFunc(input, unicode.IsSpace)
	if strings.TrimSpace(message) == "" || strings.ContainsRune(message, 0) || len(message) > 64<<10 {
		return "", errors.New("gitx: invalid commit message (empty, contains NUL or exceeds 64 KiB)")
	}
	return message, nil
}

// File selections use stdin for Git's NUL pathspec; -F keeps the independent
// message out of both the Windows command-line limit and process listings.
func storeCommitMessage(message string) (string, error) {
	f, err := os.CreateTemp("", "huncrow-commit-*.msg")
	if err != nil {
		return "", err
	}
	_, writeErr := f.WriteString(message)
	err = errors.Join(writeErr, f.Close())
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}
