package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/dexianta/dxh/internal/backend"
	"github.com/muesli/termenv"
)

func hostPickerModel(t *testing.T, width int) *Model {
	t.Helper()
	m, _ := newPixelTestModel(t)
	m.width, m.height = width, 30
	m.catalogLocalName, m.catalogLocalSessions = "MacBook-Pro-3.local", 89
	m.catalogHosts = map[string]catalogHost{
		"mini":   {ref: backend.PeerRef{Name: "dexians-mac-mini", ID: "mini"}, online: true, tasks: make([]backend.PeerCatalogSession, 16)},
		"direct": {ref: backend.PeerRef{Name: "dexians-mac-mini-direct", ID: "direct"}, online: true, tasks: make([]backend.PeerCatalogSession, 7)},
		"away":   {ref: backend.PeerRef{Name: "old-laptop", ID: "away"}},
	}
	return m
}

// hostPickerRow finds the row that names a host, in columns (the marks are multi-byte).
func hostPickerRow(t *testing.T, lines []string, name string) []rune {
	t.Helper()
	for _, l := range lines {
		if strings.Contains(l, " "+name+" ") {
			return []rune(l)
		}
	}
	t.Fatalf("no row for %s in\n%s", name, strings.Join(lines, "\n"))
	return nil
}

// On a wide window the session counts sit in a column just past the longest host name, their
// digits lined up, instead of out at the window's far edge; All hosts counts them all.
func TestHostPickerCountsSitBesideTheNames(t *testing.T) {
	m := hostPickerModel(t, 333)
	lines := strings.Split(stripANSI(m.viewCatalogHostPicker()), "\n")
	colOf := func(name, text string) int {
		row := string(hostPickerRow(t, lines, name))
		at := strings.Index(row, text)
		if at < 0 {
			t.Fatalf("%s: want %q on its row, got %q", name, text, row)
		}
		return len([]rune(row[:at]))
	}
	// The digits line up, so the word "sessions" starts in one column on every counted row.
	words := colOf("All hosts", "112 sessions") + len("112 ")
	for name, count := range map[string]string{"MacBook-Pro-3.local": "89 sessions", "dexians-mac-mini": "16 sessions", "dexians-mac-mini-direct": "7 sessions"} {
		if at := colOf(name, count) + strings.Index(count, "sessions"); at != words {
			t.Fatalf("%s: sessions at column %d, All hosts' at %d", name, at, words)
		}
	}
	// The column starts just past the longest name; an offline host's word ends where it ends.
	column := colOf("All hosts", "112 sessions")
	if end, want := colOf("old-laptop", "offline")+len("offline"), column+len("112 sessions"); end != want {
		t.Fatalf("offline ends at column %d, the counts at %d", end, want)
	}
	if nameEnd := len(" ▌ ● MacBook-Pro-3.local  this host"); column > nameEnd+6 {
		t.Fatalf("counts start at column %d, far from the names (they end by %d)", column, nameEnd)
	}
	if !strings.Contains(string(hostPickerRow(t, lines, "MacBook-Pro-3.local")), "this host") {
		t.Fatal("this computer should say it's this host")
	}
}

// This computer is green and the selected row carries the catalog's ▌ bar.
func TestHostPickerThisHostIsGreen(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prev)
	m := hostPickerModel(t, 160)
	m.catalogHostCursor = 1 // the first other computer
	view := m.viewCatalogHostPicker()
	green := lipgloss.NewStyle().Foreground(colorGreen).Render("MacBook-Pro-3.local")
	if !strings.Contains(view, green) {
		t.Fatalf("this host's name isn't green:\n%q", view)
	}
	lines := strings.Split(stripANSI(view), "\n")
	if row := string(hostPickerRow(t, lines, "dexians-mac-mini")); !strings.HasPrefix(row, " ▌") {
		t.Fatalf("the selected row should start with the ▌ bar: %q", row)
	}
	if row := string(hostPickerRow(t, lines, "MacBook-Pro-3.local")); strings.Contains(row, "▌") {
		t.Fatalf("only the selected row has the bar: %q", row)
	}
}

// On a narrow window a long name gives way to its count, which stays on the row.
func TestHostPickerNarrowKeepsTheCount(t *testing.T) {
	m, _ := newPixelTestModel(t)
	m.width, m.height = 30, 20
	m.catalogLocalName, m.catalogLocalSessions = "a-very-long-machine-name.local", 89
	m.catalogHosts = map[string]catalogHost{"mini": {ref: backend.PeerRef{Name: "mini", ID: "mini"}, online: true}}
	view := stripANSI(m.viewCatalogHostPicker())
	for _, l := range strings.Split(view, "\n") {
		if w := lipgloss.Width(l); w > 30 {
			t.Fatalf("row wider than the window (%d): %q", w, l)
		}
	}
	if !strings.Contains(view, "89 sessions") {
		t.Fatalf("the local count was cut off:\n%s", view)
	}
	if title := strings.Split(view, "\n")[0]; strings.Contains(title, "sess") && !strings.Contains(title, "sessions") {
		t.Fatalf("the title's summary was cut mid-word: %q", title)
	}
}

func TestHostPickerRefreshKeyAndHint(t *testing.T) {
	m := hostPickerModel(t, 68)
	m.catalogHostPicker = true
	m.hostPicker.explicit = true
	view := stripANSI(m.viewCatalogHostPicker())
	for _, want := range []string{"x Remove", "r Refresh", "→/Enter Open"} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected %q cleanly wrapped (not clipped) in 68-col host picker footer:\n%s", want, view)
		}
	}
	for _, l := range strings.Split(view, "\n") {
		if w := lipgloss.Width(l); w > 68 {
			t.Fatalf("row exceeded 68 cols (%d): %q", w, l)
		}
	}
	_, cmd := m.updateCatalogHostPicker(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	if cmd == nil {
		t.Fatal("expected pressing 'r' in host picker to trigger a refresh command")
	}
}

func TestHostPickerShowsAlignedServerVersions(t *testing.T) {
	m := hostPickerModel(t, 120)
	m.catalogLocalServerVer = "0.4.22"
	m.catalogHosts["mini"] = catalogHost{
		ref:     backend.PeerRef{Name: "mac-mini-1", ID: "mini"},
		online:  true,
		version: "0.4.20",
		tasks:   make([]backend.PeerCatalogSession, 18),
	}
	lines := strings.Split(stripANSI(m.viewCatalogHostPicker()), "\n")
	localRow := string(hostPickerRow(t, lines, "MacBook-Pro-3.local"))
	miniRow := string(hostPickerRow(t, lines, "mac-mini-1"))
	if !strings.Contains(localRow, "v0.4.22") {
		t.Fatalf("expected local host row to show server version v0.4.22, got %q", localRow)
	}
	if !strings.Contains(miniRow, "v0.4.20") {
		t.Fatalf("expected remote host row to show version v0.4.20, got %q", miniRow)
	}
	localVerCol := len([]rune(localRow[:strings.Index(localRow, "v0.4.22")]))
	miniVerCol := len([]rune(miniRow[:strings.Index(miniRow, "v0.4.20")]))
	if localVerCol != miniVerCol {
		t.Fatalf("expected versions aligned in one column: local=%d mini=%d\n%s\n%s", localVerCol, miniVerCol, localRow, miniRow)
	}
}

func TestHostPickerReadsLiveServerVersionFromController(t *testing.T) {
	m := hostPickerModel(t, 120)
	m.SetServerController(&ServerController{
		Status: func(_ context.Context) (ServerStatusSnapshot, error) {
			return ServerStatusSnapshot{Version: "0.4.19"}, nil
		},
	})
	m.refreshLocalHostSummary()
	if m.catalogLocalServerVer != "0.4.19" {
		t.Fatalf("expected live server version 0.4.19 from ServerController, got %q", m.catalogLocalServerVer)
	}
	view := stripANSI(m.viewCatalogHostPicker())
	if !strings.Contains(view, "v0.4.19") {
		t.Fatalf("expected live server version rendered on Hosts page:\n%s", view)
	}
}
