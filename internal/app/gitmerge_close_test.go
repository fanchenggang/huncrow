package app

import (
	"github.com/egoist/mygo/ui/editor"
	"testing"
)

func TestClosingMergeReviewPreservesUnsavedResult(t *testing.T) {
	m := &mergeWorkspace{result: &editor.State{Buffer: editor.NewBuffer("initial")}}
	m.version = m.result.Buffer.Version()
	tab := &docTab{id: 1, kind: kindGitReview, review: &gitReview{result: reviewResult{merge: m}}}
	w := setupSplitWorkbench(tab)
	m.result.Buffer.Set("typed immediately before close")
	w.closeTabs([]int{tab.id})
	if w.confirm == nil || !w.hasTab(tab) {
		t.Fatal("close did not protect the unobserved result edit")
	}
	w.confirm = nil
	m.version = m.result.Buffer.Version()
	m.generation++
	m.saving = true
	w.closeTabs([]int{tab.id})
	if w.closing == nil || !w.hasTab(tab) {
		t.Fatal("close did not await the draft write")
	}
	m.saving = false
	w.continueClose()
	if w.confirm == nil || !w.hasTab(tab) {
		t.Fatal("an unsuccessful draft write closed the tab")
	}
	w.confirm = nil
	m.savedGeneration = m.generation
	w.closeTabs([]int{tab.id})
	if w.hasTab(tab) {
		t.Fatal("a persisted draft unnecessarily prevented close")
	}
}
