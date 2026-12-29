package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestFindInLines(t *testing.T) {
	lines := []string{
		0:  "  We should confirm the migration order before the release.",
		1:  "",
		2:  "  The deploy script lives in scripts/deploy-prod.sh and runs",
		3:  "  nightly on the staging host.",
		4:  "",
		5:  "  \x1b[1mTopics\x1b[0m button: spinner and count",
		6:  "  renderHQMeta was renamed",
		7:  "",
		8:  "  Release notes for v0.6.40 are ready",
		9:  "  日本語 の テスト",
		10: "  from the main branch",
	}
	for _, tc := range []struct {
		query string
		want  []int // newest first
		near  bool
	}{
		{"release", []int{8, 0}, false},
		{"RELEASE  Notes", []int{8}, false},
		{"order migration", []int{0}, false}, // any order
		{"topics button", []int{5}, false},   // across a style change
		{"hqmeta", []int{6}, false},          // inside a word
		{"v0.6.40", []int{8}, false},
		{"deploy-prod.sh", []int{2}, false},
		{"runs nightly", []int{2}, false}, // across a wrap
		{"テスト", []int{9}, false},
		{"migratoin", []int{0}, true}, // swapped letters
		{"relase", []int{8, 0}, true}, // a letter missing
		{"spiner cuont", []int{5}, true},
		{"form", []int{10}, true}, // "from" with two letters swapped, but not "for"
		{"zebra", nil, false},
		{"v0.6.41", nil, false}, // a number is never close enough
		{"", nil, false},
		{"--", nil, false},
	} {
		hits, near := findInLines(lines, tc.query)
		var got []int
		for _, h := range hits {
			got = append(got, h.line)
		}
		if fmt.Sprint(got) != fmt.Sprint(tc.want) || (len(got) > 0 && near != tc.near) {
			t.Errorf("%q: got %v near=%v, want %v near=%v", tc.query, got, near, tc.want, tc.near)
		}
	}
}

func TestFindHighlightKeepsTextAndWidth(t *testing.T) {
	line := "  \x1b[1mTopics\x1b[0m 日本 button: \x1b[32mspinner\x1b[0m and count"
	for _, q := range []string{"topics", "button", "本 button", "spinner count", "s"} {
		out := markFindMatches([]string{line}, q, 0)[0]
		if ansi.StringWidth(out) != ansi.StringWidth(line) || !strings.HasSuffix(ansi.Strip(out), ansi.Strip(line)[1:]) {
			t.Errorf("%q changed the text: %q", q, ansi.Strip(out))
		}
		if out == line {
			t.Errorf("%q is not marked", q)
		}
	}
}

func TestFindIsFastInALongChat(t *testing.T) {
	lines := make([]string, 40000)
	for i := range lines {
		lines[i] = fmt.Sprintf("  \x1b[38;5;12mline %d\x1b[0m of a long conversation about deployment and migrations", i)
	}
	start := time.Now()
	if hits, near := findInLines(lines, "migratoins deploymnet"); len(hits) != len(lines) || !near {
		t.Fatalf("got %d hits, near=%v", len(hits), near)
	}
	took := time.Since(start)
	t.Logf("40,000 lines in %v", took)
	if took > 5*time.Second {
		t.Fatalf("search took %v", took)
	}
}

func TestGrepAndFindBothSearchTheChat(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m.jumpToTask(f.idleID)
	for _, cmd := range []string{"/grep completed", "/find completed"} {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(cmd)})
		m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		if m.mode != modeFind || string(m.findInput) != "completed" || m.findTotalMatches == 0 {
			t.Fatalf("%s: mode=%v query=%q matches=%d", cmd, m.mode, string(m.findInput), m.findTotalMatches)
		}
		m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	}
}

func TestCtrlFSearchesTheChat(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m.jumpToTask(f.idleID)
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlF})
	if m.mode != modeFind {
		t.Fatalf("Ctrl+F should open the search, mode=%v", m.mode)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("compelted")})
	view := stripANSI(m.View())
	if m.findTotalMatches == 0 || !strings.Contains(view, "close spelling 1/") {
		t.Fatalf("a typo should find the reply (%d matches):\n%s", m.findTotalMatches, view)
	}
	assertLayoutFits(t, "search with a typo", m.View(), 120, 30)
	for range "compelted" {
		m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("zebra")})
	if view := stripANSI(m.View()); !strings.Contains(view, "no matches") {
		t.Fatalf("expected no matches:\n%s", view)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat {
		t.Fatal("Esc should close the search")
	}
}
