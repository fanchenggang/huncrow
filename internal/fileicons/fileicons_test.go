package fileicons

import (
	"io/fs"
	"strings"
	"testing"
)

func TestLookupName(t *testing.T) {
	for _, tc := range []struct {
		name        string
		isDir, open bool
		want        string
	}{
		{"main.go", false, false, "go"},
		{"go.mod", false, false, "go-mod"},
		{"README.md", false, false, "readme"},
		{"index.d.ts", false, false, "typescript-def"},
		{"app.test.ts", false, false, "test-ts"},
		{"app.ts", false, false, "typescript"},
		{"index.ets", false, false, "typescript"},
		{"index.d.ets", false, false, "typescript-def"},
		{"Index.ETS", false, false, "typescript"},
		{".gitignore", false, false, "git"},
		{"archive.unknownext", false, false, "file"},
		{"noext", false, false, "file"},
		{".github", true, false, "folder-github"},
		{".GitHub", true, true, "folder-github-open"},
		{"locales", true, false, "folder-i18n"},
		{"whatever", true, false, "folder"},
		{"whatever", true, true, "folder-open"},
	} {
		if got := lookupName(strings.ToLower(tc.name), tc.isDir, tc.open); got != tc.want {
			t.Errorf("lookupName(%q, %v, %v) = %q, want %q", tc.name, tc.isDir, tc.open, got, tc.want)
		}
	}
}

func TestEveryMappedIconIsEmbedded(t *testing.T) {
	for _, m := range []map[string]string{fileNames, fileExtensions, folderNames, folderNamesExpanded} {
		for k, v := range m {
			if _, err := fs.Stat(files, "svg/"+v+".svg"); err != nil {
				t.Errorf("%q maps to %q, which is not embedded", k, v)
			}
		}
	}
	for _, n := range []string{defaultFile, defaultFolder, defaultFolderOpen} {
		if _, err := fs.Stat(files, "svg/"+n+".svg"); err != nil {
			t.Errorf("default icon %q is not embedded", n)
		}
	}
}

func TestEmbeddedIconsDrawWhole(t *testing.T) {
	entries, err := fs.ReadDir(files, "svg")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := strings.TrimSuffix(e.Name(), ".svg")
		if missing := icon(name).Unsupported(); len(missing) > 0 {
			t.Errorf("%s: MyGo leaves out %v", name, missing)
		}
	}
}
