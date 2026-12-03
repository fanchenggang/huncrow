package cli

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseWindowsDrives(t *testing.T) {
	wd := t.TempDir()
	volume := filepath.VolumeName(wd)
	writeCLIFile(t, wd, "drive-file.txt")
	writeCLIFile(t, wd, "root-file.txt")
	rootedPath := filepath.Join(wd, "root-file.txt")[len(volume):]
	drivePath := volume + "drive-file.txt"
	args := []string{"-g", drivePath + ":9:4", "-g", rootedPath + ":2", "-g", filepath.Join(wd, "drive-file.txt") + ":1"}
	req, err := Parse(args, wd)
	want := Request{Files: []Target{
		{Path: filepath.Join(wd, "drive-file.txt"), Line: 9, Column: 4},
		{Path: filepath.Join(wd, "root-file.txt"), Line: 2},
	}}
	if err != nil || !reflect.DeepEqual(req, want) {
		t.Fatalf("Parse() = %#v, %v, want %#v", req, err, want)
	}
}

// Explorer's folder background menu passes "%V\." so that the drive root
// does not end its argument with an escaped quote.
func TestParseWindowsExplorerFolder(t *testing.T) {
	wd := t.TempDir()
	volume := filepath.VolumeName(wd)
	req, err := Parse([]string{"--", wd + `\.`, volume + `\\.`}, wd)
	want := Request{Folders: []string{wd, volume + `\`}}
	if err != nil || !reflect.DeepEqual(req, want) {
		t.Fatalf("Parse() = %#v, %v, want %#v", req, err, want)
	}
}
