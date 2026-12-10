package tui

import "testing"

// A run of glyphs in one colour keeps the colour on instead of resetting and reopening it per
// glyph; anything else is left exactly as it was.
func TestMergeSGRRunsKeepsWhatTheTerminalShows(t *testing.T) {
	const blue, red, bold, reset = "\x1b[38;2;10;20;30m", "\x1b[38;2;200;0;0m", "\x1b[1m", "\x1b[0m"
	for _, tc := range []struct{ in, want string }{
		{blue + "⠁" + reset + blue + "⠂" + reset + blue + "⠃" + reset, blue + "⠁⠂⠃" + reset},
		{blue + "⠁" + reset + red + "⠂" + reset, blue + "⠁" + reset + red + "⠂" + reset},
		{blue + "⠁" + reset + " " + blue + "⠂" + reset, blue + "⠁" + reset + " " + blue + "⠂" + reset},
		// Bold set before the colour: a reset then the colour alone would drop the bold, and
		// keeping it on wouldn't match, so the row stays as it was.
		{bold + blue + "⠁" + reset + blue + "⠂" + reset, bold + blue + "⠁" + reset + blue + "⠂" + reset},
		{"plain text", "plain text"},
		{"text " + blue + "⠁" + reset + blue + "⠂" + reset + " more", "text " + blue + "⠁⠂" + reset + " more"},
	} {
		if got := mergeSGRRuns(tc.in); got != tc.want {
			t.Errorf("mergeSGRRuns(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if stripANSI(mergeSGRRuns(tc.in)) != stripANSI(tc.in) {
			t.Errorf("the text changed for %q", tc.in)
		}
	}
}

// Light scenes glide at 20 fps; a frame heavy for the terminal comes less often, but never
// less often than a tick.
func TestPixelFramesPaceToWhatTheTerminalGets(t *testing.T) {
	if got := pixelFrameInterval(20 << 10); got != pixelFrameEvery {
		t.Fatalf("a light frame should come every %v, got %v", pixelFrameEvery, got)
	}
	if got := pixelFrameInterval(150 << 10); got <= pixelFrameEvery || got >= pixelTickLength {
		t.Fatalf("a 150 KB frame should come less often than 20 fps but more than once a tick, got %v", got)
	}
	if got := pixelFrameInterval(10 << 20); got != pixelTickLength {
		t.Fatalf("a huge frame still comes once a tick, got %v", got)
	}
}
