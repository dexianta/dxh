package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

func TestTerminalFileLinks(t *testing.T) {
	// A terminal may open the OSC 8 target itself on Cmd-click, bypassing
	// DXH's regular click handler. Check the actual bytes sent to it.
	t.Setenv("HOME", "/Users/demo")
	for _, tt := range []struct{ markdown, want string }{
		{"[See the screenshot](/Users/demo/prod/chart.png)", "file:///Users/demo/prod/chart.png"},
		{"[Open the preview](/Users/demo/navigation.html)", "file:///Users/demo/navigation.html"},
		{"![image](/tmp/my #1 50%.png)", "file:///tmp/my%20%231%2050%25.png"},
		{"`/tmp/main.go:42:2`", "file:///tmp/main.go"},
		{"[read](~/notes.md#L7-L9)", "file:///Users/demo/notes.md"},
		{"[image](file:///tmp/my%20photo.png)", "file:///tmp/my%20photo.png"},
		{"[page](https://example.com/p?q=1#view)", "https://example.com/p?q=1#view"},
		{"[editor](vscode://file/tmp/main.go:42)", "vscode://file/tmp/main.go:42"},
	} {
		t.Run(tt.markdown, func(t *testing.T) {
			lines := renderMarkdownProse(tt.markdown, 14)
			if len(lines) == 0 {
				t.Fatal("missing rendered link")
			}
			for _, line := range lines {
				if !strings.Contains(line, "\x1b]8;;"+tt.want+"\x1b\\") {
					t.Fatalf("want terminal link %q in %q", tt.want, line)
				}
			}
		})
	}
}

func TestRenderMarkdownMultiLineBoldAndLinks(t *testing.T) {
	input := strings.Join([]string{
		"The only times you'd really notice it are:",
		"- **Splitting tiny transforms into lots of separate Python steps** — e.g. 10 trivial Python nodes in a row means paying cold `pandas`/`pyarrow`/ML imports 10 times.",
		"- **Passing very large tables or big artifact files through multiple hops** — see [074_app_records.sql](file:///Users/demo/code/webapp/migrations/074_app_records.sql#L1-L27) and `recorded_visit_register`.",
	}, "\n")

	lines := renderMarkdownProse(input, 56)
	joined := stripANSI(strings.Join(lines, "\n"))

	if strings.Contains(joined, "**") {
		t.Fatalf("expected zero raw ** markers after multi-line wrapping:\n%s", joined)
	}
	if strings.Contains(joined, "file:///") {
		t.Fatalf("expected markdown link URL hidden, showing clean label:\n%s", joined)
	}
	for _, want := range []string{
		"• Splitting tiny transforms",
		"steps",
		"pandas/pyarrow/ML",
		"074_app_records.sql",
		"recorded_visit_register",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in rendered markdown:\n%s", want, joined)
		}
	}
	for i, ln := range lines {
		if w := lipgloss.Width(ln); w > 58 { // 2-space outer indent + width 56
			t.Fatalf("line %d exceeds max width 58 (got %d): %q", i, w, stripANSI(ln))
		}
	}

	// Verify rendered Markdown links carry OSC 8 hyperlinks and are hit-testable by column for direct click!
	shotLines := renderMarkdownProse("- [compact-jobs.png](file:///Users/demo/code/webapp/compact-jobs.png)", 72)
	if len(shotLines) != 1 {
		t.Fatalf("expected 1 rendered line, got %d", len(shotLines))
	}
	plainShot := stripANSI(shotLines[0])
	col := strings.Index(plainShot, "compact-jobs.png")
	if col < 0 {
		t.Fatalf("expected label in rendered line, got %q", plainShot)
	}
	gotURL, ok := extractOSC8LinkAt(shotLines[0], col+3)
	if !ok || gotURL != "file:///Users/demo/code/webapp/compact-jobs.png" {
		t.Fatalf("expected clickable OSC 8 URL at col %d, got ok=%v url=%q raw=%q", col+3, ok, gotURL, shotLines[0])
	}
	if _, ok := extractOSC8LinkAt(shotLines[0], 0); ok {
		t.Fatalf("expected leading indent outside link NOT to match")
	}
	origW := lipgloss.Width(shotLines[0])
	hovered := highlightOSC8LinkAt(shotLines[0], col+3)
	if lipgloss.Width(hovered) != origW {
		t.Fatalf("highlightOSC8LinkAt changed visual width: %d -> %d", origW, lipgloss.Width(hovered))
	}
	if hoveredURL, ok := extractOSC8LinkAt(hovered, col+3); !ok || hoveredURL != gotURL {
		t.Fatalf("highlightOSC8LinkAt broke OSC 8 URL: ok=%v url=%q", ok, hoveredURL)
	}
	if highlightOSC8LinkAt(shotLines[0], 0) != shotLines[0] {
		t.Fatalf("expected non-link column to return line unchanged")
	}
}

func TestRenderMarkdownUnderscoresNestedAndLinks(t *testing.T) {
	// Snake_case and dunder identifiers must NOT become italic/bold, while real _italic_ and __bold__ do.
	runs := parseInlineMarkdown("check `app_records.*`, recorded_visit_register, __init__, **bold `code`**, _emph_, ~~old~~, [wiki](https://en.wikipedia.org/wiki/Foo_(bar))", mdStylePlain)
	var plain strings.Builder
	var sawCode, sawBoldCode, sawItalic, sawStrike, sawLink bool
	for _, r := range runs {
		plain.WriteString(r.text)
		if r.text == "app_records.*" && r.style&mdStyleCode != 0 {
			sawCode = true
		}
		if r.text == "code" && r.style&mdStyleBold != 0 && r.style&mdStyleCode != 0 {
			sawBoldCode = true
		}
		if r.text == "emph" && r.style&mdStyleItalic != 0 {
			sawItalic = true
		}
		if r.text == "old" && r.style&mdStyleStrike != 0 {
			sawStrike = true
		}
		if r.text == "wiki" && r.style&mdStyleLink != 0 {
			sawLink = true
		}
		if strings.Contains(r.text, "recorded_visit_register") && r.style&mdStyleItalic != 0 {
			t.Fatalf("snake_case must not be italicized: %+v", r)
		}
		if strings.Contains(r.text, "init") && r.style&mdStyleBold != 0 {
			// __init__ has word-boundary underscores, wait: __init__ IS surrounded by spaces/comma,
			// so check foo__bar__baz instead below.
		}
	}
	if !sawCode || !sawBoldCode || !sawItalic || !sawStrike || !sawLink {
		t.Fatalf("missing expected span styles: code=%v boldCode=%v italic=%v strike=%v link=%v runs=%+v",
			sawCode, sawBoldCode, sawItalic, sawStrike, sawLink, runs)
	}
	if !strings.Contains(plain.String(), "recorded_visit_register") {
		t.Fatalf("expected snake_case preserved verbatim, got %q", plain.String())
	}

	dunderRuns := parseInlineMarkdown("foo__bar__baz and a_b_c", mdStylePlain)
	for _, r := range dunderRuns {
		if r.style != mdStylePlain {
			t.Fatalf("in-word underscores must stay plain, got %+v", dunderRuns)
		}
	}
}

func TestRenderMarkdownBlocksTableChecklistCodeAndStreaming(t *testing.T) {
	doc := strings.Join([]string{
		"## Summary of `dxh`",
		"",
		"> [!TIP]",
		"> Use **inline** panels instead of popups.",
		"",
		"- [x] Fix multi-line **bold wrapping**",
		"- [ ] Polish GFM tables",
		"",
		"| Harness | Status | Notes |",
		"| --- | :---: | ---: |",
		"| `agy` | **ready** | Fast ACP streaming across turns |",
		"| `codex` | ready | App-server JSON-RPC |",
		"",
		"---",
		"",
		"```go",
		"fmt.Println(\"hello world\")",
		"```",
		"",
		"Streaming partial **unclosed bold and `unclosed code and [link](file://partial",
	}, "\n")

	for _, w := range []int{44, 72} {
		lines := renderMarkdownProse(doc, w)
		plain := stripANSI(strings.Join(lines, "\n"))
		for _, want := range []string{
			"Summary of dxh",
			"Tip",
			"✓ Fix multi-line bold wrapping",
			"○ Polish GFM tables",
			"Harness",
			"agy",
			"╭─ go",
			"fmt.Println",
			"╰───",
			"Streaming partial",
		} {
			if !strings.Contains(plain, want) {
				t.Fatalf("width=%d: missing %q in rendered markdown:\n%s", w, want, plain)
			}
		}
		for i, ln := range lines {
			if lw := lipgloss.Width(ln); lw > w+2 {
				t.Fatalf("width=%d: line %d exceeded max width %d (got %d): %q", w, i, w+2, lw, stripANSI(ln))
			}
		}
	}
}

func TestInlineCodeFilePathsClickable(t *testing.T) {
	lines := renderMarkdownProse("Updated `internal/tui/app.go:42` and ran `/reload` (see `console.log`, `v0.2.75`).", 120)
	if len(lines) == 0 {
		t.Fatal("expected rendered line")
	}
	plain := stripANSI(lines[0])
	col := strings.Index(plain, "internal/tui/app.go:42")
	if col < 0 {
		t.Fatalf("missing inline file path in %q", plain)
	}
	if got, ok := extractOSC8LinkAt(lines[0], col+2); !ok || got != "internal/tui/app.go:42" {
		t.Fatalf("expected inline file path to be clickable OSC 8 link, got ok=%v url=%q", ok, got)
	}
	for _, nonFile := range []string{"/reload", "console.log", "v0.2.75"} {
		c := strings.Index(plain, nonFile)
		if c < 0 {
			t.Fatalf("missing %q in %q", nonFile, plain)
		}
		if got, ok := extractOSC8LinkAt(lines[0], c+1); ok {
			t.Fatalf("non-file %q should not be clickable, got url=%q", nonFile, got)
		}
	}

	// Verify resolveClickedLink resolves relative paths and basenames against cwd.
	root := t.TempDir()
	sub := filepath.Join(root, "internal", "tui")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(sub, "app.go")
	if err := os.WriteFile(target, []byte("package tui\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := resolveClickedLink("internal/tui/app.go:42", root); got != "file://"+target {
		t.Fatalf("expected relative path resolution to %q, got %q", "file://"+target, got)
	}
	if got := resolveClickedLink("app.go:42", root); got != "file://"+target {
		t.Fatalf("expected basename resolution to %q, got %q", "file://"+target, got)
	}
	if got := resolveClickedLink("https://example.com/a", root); got != "https://example.com/a" {
		t.Fatalf("expected web URL unchanged, got %q", got)
	}
}

func TestOpenLinkTargetRejectsFlagInjectionAndInvalidSchemes(t *testing.T) {
	for _, bad := range []string{"-a://foo", "--flag://bar", "123://baz", "://empty"} {
		if hasValidURLScheme(bad) {
			t.Errorf("hasValidURLScheme(%q) = true, want false", bad)
		}
		if _, err := openLinkTarget(bad); err == nil {
			t.Errorf("openLinkTarget(%q) unexpectedly succeeded", bad)
		}
	}
	for _, good := range []string{"https://example.com", "vscode://file/tmp/a", "x-man-page://ls", "obsidian+open://vault"} {
		if !hasValidURLScheme(good) {
			t.Errorf("hasValidURLScheme(%q) = false, want true", good)
		}
	}
	if _, err := openLinkTarget("https://example.com/\x1b]0;pwn\x07"); err == nil {
		t.Error("openLinkTarget should reject control characters")
	}
}
