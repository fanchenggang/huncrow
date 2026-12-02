package settings

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestGitWorkbenchSettingsPersistenceAndValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.jsonc")
	settings := Defaults()
	settings.GitAutoRefresh = false
	settings.GitRefreshIntervalSec = 9
	settings.GitDiffMode = "split"
	settings.GitLogPageSize = 200
	settings.GitAfterCommit = "log"
	settings.GitDateFormat = "relative"
	settings.GitCompact = true
	settings.GitAutoOpenConflicts = false
	settings.GitMergeAutoApplyNonConflicting = true
	settings.GitBlameRenderer = true
	settings.GitChangelistGrouping = true
	if err := Save(path, settings); err != nil {
		t.Fatal(err)
	}
	got, warnings, err := Load(path)
	if err != nil || len(warnings) != 0 || !reflect.DeepEqual(got, settings) {
		t.Fatalf("round trip: %+v %v %v", got, warnings, err)
	}
	settings.GitLogPageSize = 30
	if err := Save(path, settings); err == nil {
		t.Fatal("invalid page size accepted")
	}
	if err := os.WriteFile(path, []byte(`{"git.refreshIntervalSec":0,"git.diffMode":"sideways","git.logPageSize":13,"git.compact":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	got, warnings, err = Load(path)
	if err != nil || len(warnings) != 3 || got.GitRefreshIntervalSec != 3 || got.GitLogPageSize != 100 || got.GitDiffMode != "unified" || !got.GitCompact {
		t.Fatalf("fallback: %+v %v %v", got, warnings, err)
	}
}
