package app

import (
	"slices"
	"testing"

	"github.com/Licoy/huncrow/internal/gitx"
)

func TestHistoryFilterRowsAndBranches(t *testing.T) {
	if got := historyFilterLines("feature/one\n  \r\nJane Doe\r\n"); !slices.Equal(got, []string{"feature/one", "Jane Doe"}) {
		t.Fatalf("filter lines = %q", got)
	}
	for _, f := range []gitx.LogFilter{{Query: "needle"}, {Authors: []string{"Ann"}}, {NoMerges: true}, {FirstParent: true}} {
		if !historyRowsFiltered(f) || !historyFilterActive(f) {
			t.Fatalf("sparse history must hide continuous lanes: %+v", f)
		}
	}
	f := gitx.LogFilter{Branches: []string{"topic"}}
	if historyRowsFiltered(f) || !historyFilterActive(f) {
		t.Fatal("a branch filter still walks a connected history")
	}
}
