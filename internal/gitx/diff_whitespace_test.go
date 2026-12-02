package gitx

import (
	"context"
	"errors"
	"testing"
)

func TestIgnoreWhitespaceBase(t *testing.T) {
	r := newTestRepo(t)
	for _, tt := range []struct{ name, old, new, want string }{
		{"unchanged whitespace and EOF", "  你好 = 世界", "你好=世界\r\n", "你好=世界\r\n"},
		{"mixed real and whitespace edits", "旧值\n\tkey = 你好\r\n末行", "新值\nkey=你好\n末尾\n", "旧值\nkey=你好\n末行"},
		{"trailing empty line", "a\n \n末行", " a\n末行\n", " a\n \n末行\n"},
		{"insertion at start", " 当前行", "新增\n当前行\n", "当前行\n"},
		{"deletion at end", " a\nremoved", "a\n", "a\nremoved"},
		{"complete addition", "", "新增\n", ""},
		{"complete deletion", "a\tb", "", "a\tb"},
		{"keep content resembling header", " a\n@@ -1 +1 @@\n", "a\n@@ 更新\n", "a\n@@ -1 +1 @@\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := r.IgnoreWhitespaceBase(t.Context(), tt.old, tt.new)
			if err != nil || got != tt.want {
				t.Fatalf("display base %q err=%v, want %q", got, err, tt.want)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.IgnoreWhitespaceBase(ctx, "a", "b"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled diff: %v", err)
	}
}
