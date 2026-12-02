package app

import (
	"testing"

	"github.com/Licoy/huncrow/internal/gitx"
)

func TestNativePartialPatchKeepsOnlyReturnedLines(t *testing.T) {
	f := gitx.DiffFile{NewPath: "x", TruncatedReason: "lines", Hunks: []gitx.DiffPatchHunk{
		{Header: "@@ -20,8 +21,9 @@ fn", OldStart: 20, NewStart: 21, OldLines: 8, NewLines: 9, Lines: []gitx.DiffPatchLine{
			{Kind: ' ', Text: "same", OldLine: 20, NewLine: 21}, {Kind: '-', Text: "old", OldLine: 21}, {Kind: '+', Text: "new", NewLine: 22, NoNewline: true},
		}},
		{Header: "@@ -40 +40 @@", OldStart: 40, NewStart: 40},
	}}
	p := nativeFilePatch(f)
	if len(p.Hunks) != 1 || p.Hunks[0].OldLines != 2 || p.Hunks[0].NewLines != 2 || p.Hunks[0].Section != "fn" || p.Hunks[0].Lines[3] != "\\ No newline at end of file" {
		t.Fatalf("bad native partial patch %#v", p)
	}
	if patchLineOffset(&f, 20) != 0 || patchLineOffset(&f, 21) != 1 {
		t.Fatal("patch navigation lost the original file line numbers")
	}
}
