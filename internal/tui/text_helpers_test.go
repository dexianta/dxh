package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// TestTruncateDisplayKeepsStylesWhole: shortening styled text (a coloured card title) cuts
// by visible cells and keeps escape sequences whole, so the text isn't cut short by codes
// counted as width and the style doesn't leak past the cut.
func TestTruncateDisplayKeepsStylesWhole(t *testing.T) {
	styled := "\x1b[1mhello world\x1b[0m"
	got := truncateDisplay(styled, 6)
	if plain := ansi.Strip(got); plain != "hello…" {
		t.Fatalf("visible text = %q, want %q (raw %q)", plain, "hello…", got)
	}
	if !strings.Contains(got, "\x1b[0m") || ansi.StringWidth(got) > 6 {
		t.Fatalf("want the style closed and at most 6 cells, got %q", got)
	}
	if plain := truncateDisplay("hello world", 6); plain != "hello…" {
		t.Fatalf("plain text unchanged: got %q", plain)
	}
}

// TestWrapPlainCountsCellsNotRunes: CJK and emoji take two cells each, so a wrapped line
// never runs wider than the width it was wrapped to.
func TestWrapPlainCountsCellsNotRunes(t *testing.T) {
	for _, text := range []string{
		"日本語のテキストを 折り返して 表示する テスト",
		"とても長い単語ですがスペースがありません",
		"emoji 🎉🎉🎉🎉🎉🎉🎉🎉 party 🎉",
		"plain ascii words wrap exactly as before",
	} {
		lines := wrapPlain(text, 10)
		for _, ln := range lines {
			if w := ansi.StringWidth(ln); w > 10 {
				t.Fatalf("%q: line %q is %d cells wide, over 10", text, ln, w)
			}
		}
		if strings.ReplaceAll(strings.Join(lines, ""), " ", "") != strings.ReplaceAll(text, " ", "") {
			t.Fatalf("%q: wrapping lost text: %q", text, lines)
		}
	}
	// Two CJK words that don't fit together go on separate lines, whole, rather than being
	// joined by rune count and then broken mid-word.
	if got := wrapPlain("日本語 テキスト", 10); strings.Join(got, "|") != "日本語|テキスト" {
		t.Fatalf("CJK words: got %q", got)
	}
	if got := wrapPlain("plain ascii words wrap exactly as before", 10); strings.Join(got, "|") != "plain|ascii|words wrap|exactly as|before" {
		t.Fatalf("ASCII wrapping changed: %q", got)
	}
}

// TestTruncateLeftCountsCells: the kept end of a path fits the cells it's given, CJK or not.
func TestTruncateLeftCountsCells(t *testing.T) {
	got := truncateLeft("/Users/me/プロジェクト/ソースコード", 12)
	if w := ansi.StringWidth(got); w > 12 || !strings.HasPrefix(got, "…") || !strings.HasSuffix(got, "コード") {
		t.Fatalf("got %q (%d cells)", got, ansi.StringWidth(got))
	}
	if got := truncateLeft("/Users/me/code/dxh", 8); got != "…ode/dxh" {
		t.Fatalf("ASCII unchanged: got %q", got)
	}
}

// TestStripANSIForDock: background-command output loses its escape codes and control bytes,
// and tabs become two spaces, so it can't corrupt the layout.
func TestStripANSIForDock(t *testing.T) {
	if got := stripANSIForDock("\x1b[31mred\x1b[0m\tx\x07y\x1b]8;;http://e\x1b\\link\x1b]8;;\x1b\\"); got != "red  xylink" {
		t.Fatalf("got %q", got)
	}
}
