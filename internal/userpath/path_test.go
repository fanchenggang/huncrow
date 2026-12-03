package userpath

import (
	"errors"
	"runtime"
	"strings"
	"testing"
)

const installDir = `C:\Apps\Huncrow`

func expandApps(value string) string {
	return strings.ReplaceAll(value, `%APPS%`, `C:\Apps`)
}

func TestAdd(t *testing.T) {
	long := strings.Repeat(`C:\Other;`, 150)
	boundary := strings.Repeat("🦉", 16383)
	overLimitWithMatch := boundary + ";" + installDir
	expandRaw := strings.NewReplacer(`"%APPS%\Huncrow/"`, `"c:\apps\huncrow/"`, `"%TARGET%\Huncrow/"`, `"C:\Apps\Huncrow\\"`).Replace
	for _, tc := range []struct {
		name, value, dir, want string
		changed                bool
		expand                 func(string) string
		err                    error
	}{
		{"empty", "", installDir, installDir, true, nil, nil},
		{"existing normalized", `;"c:\apps\HUNCROW\\/";C:\Other`, installDir, `;"c:\apps\HUNCROW\\/";C:\Other`, false, nil, nil},
		{"existing expanded", `"%APPS%\Huncrow"`, installDir, `"%APPS%\Huncrow"`, false, expandApps, nil},
		{"expand directory too", installDir, `%APPS%\Huncrow`, installDir, false, expandApps, nil},
		{"expand before normalizing", `"%APPS%\Huncrow/"`, `"%TARGET%\Huncrow/"`, `"%APPS%\Huncrow/"`, false, expandRaw, nil},
		{"without expansion", `%APPS%\Huncrow`, installDir, `%APPS%\Huncrow;` + installDir, true, nil, nil},
		{"keep empty entries", `;C:\Other;;`, installDir, `;C:\Other;;` + installDir, true, nil, nil},
		{"insert separator", `C:\Other`, installDir, `C:\Other;` + installDir, true, nil, nil},
		{"quote semicolon", `C:\Other;`, `C:\Apps;Tools\Huncrow`, `C:\Other;"C:\Apps;Tools\Huncrow"`, true, nil, nil},
		{"already quoted directory", "", `"C:\Apps;Tools\Huncrow"`, `"C:\Apps;Tools\Huncrow"`, true, nil, nil},
		{"match quoted semicolon", `"c:\apps;tools\huncrow/"`, `C:\Apps;Tools\Huncrow`, `"c:\apps;tools\huncrow/"`, false, nil, nil},
		{"malformed after match", installDir + `;"unclosed`, installDir, installDir + `;"unclosed`, false, nil, ErrMalformed},
		{"long PATH", long, installDir, long + installDir, true, nil, nil},
		{"UTF-16 limit", "", boundary + "a", boundary + "a", true, nil, nil},
		{"above UTF-16 limit", "", boundary + "🦉", "", false, nil, errPathTooLong},
		{"existing match above UTF-16 limit", overLimitWithMatch, installDir, overLimitWithMatch, false, nil, nil},
		{"separator and quotes count", boundary, `a;b`, boundary, false, nil, errPathTooLong},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, changed, err := Add(tc.value, tc.dir, tc.expand)
			if got != tc.want || changed != tc.changed || !errors.Is(err, tc.err) {
				t.Errorf("Add() = (%q, %t, %v), want (%q, %t, %v)", got, changed, err, tc.want, tc.changed, tc.err)
			}
		})
	}
}

func TestRemove(t *testing.T) {
	for _, tc := range []struct {
		name, value, dir, want string
		changed                bool
		expand                 func(string) string
		err                    error
	}{
		{"empty", "", installDir, "", false, nil, nil},
		{"nonmatch unchanged", `;C:\Other;;`, installDir, `;C:\Other;;`, false, nil, nil},
		{"only entry", installDir, installDir, "", true, nil, nil},
		{"all matches, preserve other entries", `;C:\Apps\Huncrow;;"C:\Other;Tools";"c:\apps\huncrow\\/"; C:\Apps\Huncrow;`, installDir, `;;"C:\Other;Tools"; C:\Apps\Huncrow;`, true, nil, nil},
		{"expanded match", `;"%APPS%\Huncrow";C:\Other;`, installDir, `;C:\Other;`, true, expandApps, nil},
		{"quoted semicolon", `C:\Other;"C:\Apps;Tools\Huncrow";`, `C:\Apps;Tools\Huncrow`, `C:\Other;`, true, nil, nil},
		{"malformed after match", installDir + `;"unclosed`, installDir, installDir + `;"unclosed`, false, nil, ErrMalformed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, changed, err := Remove(tc.value, tc.dir, tc.expand)
			if got != tc.want || changed != tc.changed || !errors.Is(err, tc.err) {
				t.Errorf("Remove() = (%q, %t, %v), want (%q, %t, %v)", got, changed, err, tc.want, tc.changed, tc.err)
			}
		})
	}
}

func TestRunInstaller(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		code int
		ok   bool
	}{
		{"empty", nil, 0, false},
		{"ordinary flag", []string{"--help"}, 0, false},
		{"flag after first argument", []string{"--", InstallerFlag, "add"}, 0, false},
		{"missing operation", []string{InstallerFlag}, 2, true},
		{"invalid operation", []string{InstallerFlag, "ADD"}, 2, true},
		{"extra argument", []string{InstallerFlag, "add", installDir}, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if code, ok := RunInstaller(tc.args); code != tc.code || ok != tc.ok {
				t.Errorf("RunInstaller(%q) = (%d, %t), want (%d, %t)", tc.args, code, ok, tc.code, tc.ok)
			}
		})
	}
}

func TestUpdateUserUnsupported(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a non-Windows platform")
	}
	if changed, err := UpdateUser(true, installDir); changed || !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("UpdateUser() = (%t, %v), want (false, errors.ErrUnsupported)", changed, err)
	}
	for _, operation := range []string{"add", "remove"} {
		if code, ok := RunInstaller([]string{InstallerFlag, operation}); code != 1 || !ok {
			t.Errorf("RunInstaller(%q) = (%d, %t), want (1, true)", operation, code, ok)
		}
	}
}
