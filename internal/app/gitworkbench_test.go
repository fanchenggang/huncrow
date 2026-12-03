package app

import (
	"slices"
	"testing"

	"github.com/Licoy/huncrow/internal/gitx"
)

func TestDeskRefsSearchRevealsFoldedBranches(t *testing.T) {
	d := deskRefs{all: []browserRef{
		{CommitRef: gitx.CommitRef{Name: "feature/one", Kind: gitx.RefLocal}, full: "refs/heads/feature/one"},
		{CommitRef: gitx.CommitRef{Name: "feature/two", Kind: gitx.RefLocal}, full: "refs/heads/feature/two"},
		{CommitRef: gitx.CommitRef{Name: "feature/one", Kind: gitx.RefTag}, full: "refs/tags/feature/one"},
	}, folded: map[string]bool{"refs/heads/feature/": true}}
	keys := func() []string {
		d.rebuild()
		var keys []string
		for _, row := range d.rows {
			keys = append(keys, row.key)
		}
		return keys
	}
	folded := keys()
	if slices.Contains(folded, "refs/heads/feature/one") || !slices.Contains(folded, "refs/tags/feature/one") {
		t.Fatalf("folded tree: %v", folded)
	}
	d.query = "ONE"
	found := keys()
	if !slices.Contains(found, "refs/heads/feature/one") || !slices.Contains(found, "refs/tags/feature/one") || slices.Contains(found, "refs/heads/feature/two") {
		t.Fatalf("search: %v", found)
	}
	d.query = ""
	if got := keys(); !slices.Equal(got, folded) {
		t.Fatalf("clearing search changed folds: %v", got)
	}
}
