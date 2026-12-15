package core

import "testing"

// TestTruncateNeverSplitsACharacter: the cut is by rune, so a multi-byte character (and the
// ellipsis) is never split into invalid UTF-8.
func TestTruncateNeverSplitsACharacter(t *testing.T) {
	for _, c := range []struct {
		in   string
		max  int
		want string
	}{
		{"hello", 10, "hello"},
		{"hello world", 5, "hell…"},
		{"日本語のエラー", 4, "日本語…"},
		{"héllo", 3, "hé…"},
		{"abc", 0, ""},
		{"abc", 1, "…"},
	} {
		if got := Truncate(c.in, c.max); got != c.want {
			t.Errorf("Truncate(%q, %d) = %q, want %q", c.in, c.max, got, c.want)
		}
	}
	if got := OneLine("  two\n\tlines  here ", 100); got != "two lines here" {
		t.Errorf("OneLine should collapse whitespace, got %q", got)
	}
	if got := OneLine("エラー:\n接続できません", 7); got != "エラー: 接…" {
		t.Errorf("OneLine(CJK) = %q", got)
	}
}
