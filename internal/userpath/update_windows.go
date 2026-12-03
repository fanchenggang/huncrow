package userpath

import (
	"errors"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const pathValueName = "Path"

// UpdateUser adds (add=true) or removes dir in HKCU\Environment\Path. It keeps
// the value's type (REG_SZ or REG_EXPAND_SZ) and writes REG_EXPAND_SZ when it
// creates the value. It does not write when nothing changes.
func UpdateUser(add bool, dir string) (changed bool, err error) {
	return updateUserPath("Environment", add, dir)
}

func updateUserPath(keyPath string, add bool, dir string) (bool, error) {
	readKey, err := registry.OpenKey(registry.CURRENT_USER, keyPath, registry.QUERY_VALUE)
	missingKey := errors.Is(err, registry.ErrNotExist)
	if err != nil && !missingKey {
		return false, err
	}
	value, kind := "", uint32(registry.EXPAND_SZ)
	if !missingKey {
		defer readKey.Close()
		value, kind, err = readKey.GetStringValue(pathValueName)
		switch {
		case errors.Is(err, registry.ErrNotExist):
			kind = registry.EXPAND_SZ
		case err != nil:
			return false, err
		}
	}

	result, changed, err := editUserPath(value, dir, add)
	if err != nil || !changed {
		return false, err
	}
	var writeKey registry.Key
	if missingKey {
		writeKey, _, err = registry.CreateKey(registry.CURRENT_USER, keyPath, registry.SET_VALUE)
	} else {
		writeKey, err = registry.OpenKey(registry.CURRENT_USER, keyPath, registry.SET_VALUE)
	}
	if err != nil {
		return false, err
	}
	defer writeKey.Close()

	if kind == registry.SZ {
		err = writeKey.SetStringValue(pathValueName, result)
	} else {
		err = writeKey.SetExpandStringValue(pathValueName, result)
	}
	return err == nil, err
}

func editUserPath(value, dir string, add bool) (string, bool, error) {
	var expandErr error
	expand := func(value string) string {
		if expandErr != nil || !strings.Contains(value, "%") {
			return value
		}
		var expanded string
		expanded, expandErr = registry.ExpandString(value)
		return expanded
	}
	edit := Remove
	if add {
		edit = Add
	}
	result, changed, err := edit(value, dir, expand)
	if expandErr != nil {
		return value, false, expandErr
	}
	return result, changed, err
}
