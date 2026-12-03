//go:build !windows

package userpath

import "errors"

// UpdateUser adds or removes dir in the current user's Windows PATH.
func UpdateUser(add bool, dir string) (changed bool, err error) {
	return false, errors.ErrUnsupported
}
