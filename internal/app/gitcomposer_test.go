package app

import (
	"slices"
	"testing"
)

func TestComposerMessageOrder(t *testing.T) {
	w := &Workbench{}
	release := make(chan struct{})
	var stored []string
	w.queueMessageIO(func() {
		<-release
		stored = append(stored, "first draft")
	})
	w.queueMessageIO(func() { stored = append(stored, "newer draft") })
	w.queueMessageIO(func() { stored = append(stored, "commit") })
	close(release)
	<-w.git.messageIO
	if !slices.Equal(stored, []string{"first draft", "newer draft", "commit"}) {
		t.Fatal(stored)
	}
}

func TestComposerPreservesNewDraftAndFullHistory(t *testing.T) {
	w := &Workbench{}
	w.git.messages = &composerState{}
	first := "subject\n\nbody"
	w.setComposerDraft("new draft")
	w.recordComposerMessage(first, true)
	if w.git.msg != "new draft" {
		t.Fatalf("successful commit cleared a newer draft: %q", w.git.msg)
	}
	items := w.messageHistoryEntries()
	if len(items) != 1 || items[0].Label != "subject" {
		t.Fatal(items)
	}
	items[0].Do()
	if w.git.msg != first {
		t.Fatalf("restored only part of the message: %q", w.git.msg)
	}
	w.recordComposerMessage(first, true)
	if w.git.msg != "" || len(w.git.messages.history) != 1 {
		t.Fatalf("duplicate message or stale draft: %q %#v", w.git.msg, w.git.messages.history)
	}
}
