package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Licoy/huncrow/internal/gitx"
)

func TestChangelistRowsAndSelection(t *testing.T) {
	state := gitx.NewChangelistState()
	id, err := state.Add("Review")
	if err != nil {
		t.Fatal(err)
	}
	files := []gitx.FileStatus{{Path: "a"}, {Path: "b"}, {Path: "c"}, {Path: "conflict", Conflict: true}}
	if err := state.Sync([]string{"a", "b", "c", "conflict"}); err != nil {
		t.Fatal(err)
	}
	if err := state.Move([]string{"c"}, id); err != nil {
		t.Fatal(err)
	}
	d := &changelistPanel{state: state}
	d.rebuildGroups(files)
	if len(d.groupRows) != 5 || len(d.members[gitx.DefaultChangelist]) != 2 || len(d.members[id]) != 1 {
		t.Fatalf("wrong group membership: %#v", d.groupRows)
	}
	old := d.groupRows
	d.toggleGroup(gitx.DefaultChangelist)
	if len(d.groupRows) != 3 || old[1].file.Path != "a" {
		t.Fatal("fold changed the previous list snapshot or did not hide both children")
	}
	g := &gitState{selectedFiles: map[string]bool{"a": true, "c": true}}
	members := d.members[gitx.DefaultChangelist]
	if groupCheck(g.selectedFiles, members) != ui.CheckMixed {
		t.Fatal("partial selection did not produce a mixed group")
	}
	g.selectGroup(members, true)
	if groupCheck(g.selectedFiles, members) != ui.CheckOn {
		t.Fatal("full group was not checked")
	}
	g.selectGroup(members, false)
	if groupCheck(g.selectedFiles, members) != ui.CheckOff || !g.selectedFiles["c"] {
		t.Fatal("clearing one group touched the other group")
	}
}
