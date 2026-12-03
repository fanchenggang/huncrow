package userpath

import (
	"crypto/rand"
	"errors"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func TestUpdateUserPathPreservesType(t *testing.T) {
	t.Setenv("HUNCROW_TEST_APPS", `C:\Apps`)
	// This exceeds the NSIS string buffer and includes an unexpanded variable.
	original := `%HUNCROW_TEST_APPS%\Tool` + strings.Repeat(`;C:\Other`, 140)
	for _, tc := range []struct {
		name string
		kind uint32
		set  func(registry.Key, string, string) error
	}{
		{"REG_SZ", registry.SZ, registry.Key.SetStringValue},
		{"REG_EXPAND_SZ", registry.EXPAND_SZ, registry.Key.SetExpandStringValue},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, key := newTestPathKey(t)
			if err := tc.set(key, pathValueName, original); err != nil {
				t.Fatal(err)
			}
			if changed, err := updateUserPath(path, true, installDir); !changed || err != nil {
				t.Fatalf("add = (%t, %v), want (true, nil)", changed, err)
			}
			checkPathValue(t, key, original+";"+installDir, tc.kind)
			if changed, err := updateUserPath(path, false, installDir); !changed || err != nil {
				t.Fatalf("remove = (%t, %v), want (true, nil)", changed, err)
			}
			checkPathValue(t, key, original, tc.kind)
		})
	}
}

func TestUpdateUserPathMissingValue(t *testing.T) {
	path, key := newTestPathKey(t)
	if changed, err := updateUserPath(path, false, installDir); changed || err != nil {
		t.Fatalf("remove missing value = (%t, %v), want (false, nil)", changed, err)
	}
	if _, _, err := key.GetStringValue(pathValueName); !errors.Is(err, registry.ErrNotExist) {
		t.Fatalf("GetStringValue after remove = %v, want ErrNotExist", err)
	}
	if changed, err := updateUserPath(path, true, installDir); !changed || err != nil {
		t.Fatalf("add missing value = (%t, %v), want (true, nil)", changed, err)
	}
	checkPathValue(t, key, installDir, registry.EXPAND_SZ)
}

func TestUpdateUserPathNoWrite(t *testing.T) {
	t.Setenv("HUNCROW_TEST_APPS", `C:\Apps`)
	path, key := newTestPathKey(t)
	if err := key.SetExpandStringValue(pathValueName, `%HUNCROW_TEST_APPS%\Huncrow`); err != nil {
		t.Fatal(err)
	}
	event, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := windows.CloseHandle(event); err != nil {
			t.Error(err)
		}
	})
	const filter = windows.REG_NOTIFY_CHANGE_LAST_SET | windows.REG_NOTIFY_THREAD_AGNOSTIC
	if err := windows.RegNotifyChangeKeyValue(windows.Handle(key), false, filter, event, true); err != nil {
		t.Fatal(err)
	}

	if changed, err := updateUserPath(path, true, installDir); changed || err != nil {
		t.Fatalf("add existing expanded entry = (%t, %v), want (false, nil)", changed, err)
	}
	if changed, err := updateUserPath(path, false, `C:\Missing`); changed || err != nil {
		t.Fatalf("remove absent entry = (%t, %v), want (false, nil)", changed, err)
	}
	if status, err := windows.WaitForSingleObject(event, 0); status != uint32(windows.WAIT_TIMEOUT) || err != nil {
		t.Fatalf("registry notification after no-op = (%d, %v), want timeout", status, err)
	}
	if changed, err := updateUserPath(path, false, installDir); !changed || err != nil {
		t.Fatalf("remove existing expanded entry = (%t, %v), want (true, nil)", changed, err)
	}
	if status, err := windows.WaitForSingleObject(event, 1000); status != windows.WAIT_OBJECT_0 || err != nil {
		t.Fatalf("registry notification after write = (%d, %v), want signaled", status, err)
	}
	checkPathValue(t, key, "", registry.EXPAND_SZ)
}

func TestUpdateUserPathUnsupportedType(t *testing.T) {
	path, key := newTestPathKey(t)
	const original = 123
	if err := key.SetDWordValue(pathValueName, original); err != nil {
		t.Fatal(err)
	}
	for _, add := range []bool{true, false} {
		if changed, err := updateUserPath(path, add, installDir); changed || !errors.Is(err, registry.ErrUnexpectedType) {
			t.Fatalf("update with add=%t = (%t, %v), want (false, ErrUnexpectedType)", add, changed, err)
		}
	}
	if got, kind, err := key.GetIntegerValue(pathValueName); got != original || kind != registry.DWORD || err != nil {
		t.Fatalf("GetIntegerValue after rejected update = (%d, %d, %v), want (%d, DWORD, nil)", got, kind, err, original)
	}
}

func newTestPathKey(t *testing.T) (string, registry.Key) {
	t.Helper()
	path := `Software\Huncrow-UserPath-Test-` + rand.Text()
	key, existing, err := registry.CreateKey(registry.CURRENT_USER, path, registry.QUERY_VALUE|registry.SET_VALUE|registry.NOTIFY)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := key.Close(); err != nil {
			t.Error(err)
		}
		if !existing {
			if err := registry.DeleteKey(registry.CURRENT_USER, path); err != nil {
				t.Error(err)
			}
		}
	})
	if existing {
		t.Fatalf("random test registry key already exists: %s", path)
	}
	return path, key
}

func checkPathValue(t *testing.T, key registry.Key, want string, wantKind uint32) {
	t.Helper()
	if value, kind, err := key.GetStringValue(pathValueName); value != want || kind != wantKind || err != nil {
		t.Fatalf("GetStringValue() = (%q, %d, %v), want (%q, %d, nil)", value, kind, err, want, wantKind)
	}
}
