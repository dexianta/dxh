package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// Inside a sub-agent, the rule above the input box says so and names the chat that started it.
func TestSubAgentRuleNamesMainAboveInput(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	rule := func() string { return strings.Split(stripANSI(m.View()), "\n")[m.chatComposerTopY] }
	for _, sz := range [][2]int{{44, 20}, {60, 20}, {80, 24}, {120, 30}, {200, 50}} {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		m.toast = ""

		m.jumpToTask(f.rootID)
		if got := rule(); strings.Contains(got, "sub-agent") {
			t.Fatalf("%v: the main chat is not a sub-agent: %q", sz, got)
		}

		m.jumpToTask(f.idleID)
		m.toast = ""
		got := rule()
		want := "── ↳ sub-agent of project-chat ─"
		if sz[0] < 60 {
			want = "── ↳ sub-agent of "
		}
		if !strings.HasPrefix(got, want) {
			t.Fatalf("%v: want %q, got %q", sz, want, got)
		}
		assertLayoutFits(t, "sub-agent rule", m.View(), sz[0], sz[1])

		// A toast and the scroll note still fit beside it, or have the rule to themselves.
		m.setToast("Copied 3 lines")
		if got := rule(); !strings.Contains(got, "Copied 3 lines") {
			t.Fatalf("%v: the toast is missing: %q", sz, got)
		}
		assertLayoutFits(t, "sub-agent rule with a toast", m.View(), sz[0], sz[1])
		m.toast = ""
		m.scrollFromBottom = 12
		if got := stripANSI(m.renderBottomDivider(sz[0])); sz[0] >= 80 && !strings.Contains(got, "12 lines above") {
			t.Fatalf("%v: the scroll note is missing: %q", sz, got)
		}
		m.scrollFromBottom = 0
	}
}
