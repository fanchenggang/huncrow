package userpath

import (
	"os"
	"path/filepath"
)

// InstallerFlag is the hidden argument the Windows installer passes to the
// app: "<exe> --installer-user-path add|remove".
const InstallerFlag = "--installer-user-path"

// RunInstaller handles args when they are the installer's hidden command and
// returns the process exit code: 0 on success (changed or already right),
// 1 on failure, 2 on bad arguments. ok is false for any other args.
func RunInstaller(args []string) (code int, ok bool) {
	if len(args) == 0 || len(args) > 2 || args[0] != InstallerFlag {
		return 0, false
	}
	if len(args) != 2 || (args[1] != "add" && args[1] != "remove") {
		return 2, true
	}
	exe, err := os.Executable()
	if err != nil {
		return 1, true
	}
	if _, err := UpdateUser(args[1] == "add", filepath.Dir(exe)); err != nil {
		return 1, true
	}
	return 0, true
}
