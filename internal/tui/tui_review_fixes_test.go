package tui

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
	"github.com/dexianta/dxh/internal/store"
)

// TestFolderSearchFallsBackToAllWhenTheFolderIsHidden: with folder X selected and a harness
// filter that hides all of X's sessions, X has no tab and the list shows All. A search must
// search All too (not X, where it can only find nothing), and Tab must still reach All.
func TestFolderSearchFallsBackToAllWhenTheFolderIsHidden(t *testing.T) {
	m := newSearchTestModel(t)
	m.width, m.height = 120, 30
	now := time.Now()
	m.discoverRes.Sessions = []discover.Session{
		{Harness: core.HarnessCodex, SessionID: "x", Title: "codex only", Cwd: "/work/x", Status: "idle", UpdatedAt: now},
		{Harness: core.HarnessClaude, SessionID: "y", Title: "alpha work", Cwd: "/work/y", Status: "idle", UpdatedAt: now.Add(-time.Minute)},
		{Harness: core.HarnessClaude, SessionID: "z", Title: "beta work", Cwd: "/work/z", Status: "idle", UpdatedAt: now.Add(-2 * time.Minute)},
	}
	m.catalogLoading = false
	m.catalogFolder = "/work/x"
	m.catalogFilterH = core.HarnessClaude
	m.catalogQuery = []rune("alpha")
	m.catalogSearchMode = true
	_, _, flat := m.buildCatalog()
	if len(flat) != 1 || flat[0].Title != "alpha work" {
		t.Fatalf("a search from a hidden folder should search All, got %d results", len(flat))
	}

	// Tab and Shift+Tab cycle from All (where the list is) and come back to it.
	m.catalogQuery = []rune("work")
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if m.catalogFolder == "/work/x" || m.catalogFolder == "" {
		t.Fatalf("Tab should move from All to the next folder, got %q", m.catalogFolder)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if m.catalogFolder != "" {
		t.Fatalf("Shift+Tab should come back to All, got %q", m.catalogFolder)
	}
}

// TestLinkLabelURLWinsOverACodeSpan: [`app.go`](https://…) opens the web page, not a local
// file named after the code span.
func TestLinkLabelURLWinsOverACodeSpan(t *testing.T) {
	const web = "https://github.com/x/y/blob/main/README.md#L4"
	for _, r := range parseInlineMarkdown("see [`README.md`]("+web+") here", mdStylePlain) {
		if strings.Contains(r.text, "README.md") && r.url != web {
			t.Fatalf("the link label should carry the link's URL, got %q", r.url)
		}
	}
	// A bare code span that looks like a path still links to the file.
	runs := parseInlineMarkdown("open `internal/tui/app.go`", mdStylePlain)
	if last := runs[len(runs)-1]; last.url != "internal/tui/app.go" {
		t.Fatalf("a bare code span should still link to its file, got %q", last.url)
	}
}

// TestOtherURLSchemesGoStraightToTheOpener: vscode://, obsidian:// and the like are not
// relative paths to resolve (or walk the session folder for).
func TestOtherURLSchemesGoStraightToTheOpener(t *testing.T) {
	cwd := t.TempDir()
	for _, link := range []string{"vscode://file/tmp/x.go:3", "obsidian://open?vault=notes", "slack://channel?id=C1"} {
		if got, walk := resolveClickedLinkFast(link, cwd); got != link || walk {
			t.Fatalf("%s should pass through untouched, got %q (walk=%v)", link, got, walk)
		}
		if got := resolveClickedLink(link, cwd); got != link {
			t.Fatalf("%s should pass through untouched, got %q", link, got)
		}
	}
}

// peerCardModel is a chat with one session, for /peer and /btw card tests.
func peerCardModel(t *testing.T) (*Model, manager.TaskSnapshot) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	task, err := mgr.CreateTask("demo", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := newTestModel(mgr)
	t.Cleanup(m.Close)
	m.width, m.height, m.mode, m.activeTaskID = 100, 28, modeChat, task.ID
	snap, _ := mgr.Snapshot(task.ID)
	return m, snap
}

// TestPeerResultAwayFromChatDoesNotLeaveTheCardSpinning: a /peer result that lands while
// you're in the Catalog toasts, and the card it belongs to shows the result, not a spinner,
// when you come back.
func TestPeerResultAwayFromChatDoesNotLeaveTheCardSpinning(t *testing.T) {
	results := map[string]func(seq int) tea.Msg{
		"pair":       func(seq int) tea.Msg { return peerPairDoneMsg{seq: seq, peerName: "mini", peerURL: "http://mini"} },
		"pair error": func(seq int) tea.Msg { return peerPairDoneMsg{seq: seq, err: errors.New("refused")} },
		"ping": func(seq int) tea.Msg {
			return peerPingDoneMsg{seq: seq, summary: "@mini ok", lines: []string{"@mini ok"}}
		},
		"ping error": func(seq int) tea.Msg { return peerPingDoneMsg{seq: seq, err: errors.New("timeout")} },
		"update": func(seq int) tea.Msg {
			return peerUpdateDoneMsg{seq: seq, peerName: "mini", resp: peer.UpdatePeerResponse{UpToDate: true, LatestVersion: "0.2.80"}}
		},
		"update error": func(seq int) tea.Msg {
			return peerUpdateDoneMsg{seq: seq, peerName: "mini", err: errors.New("offline")}
		},
		"tasks":       func(seq int) tea.Msg { return peerTasksDoneMsg{seq: seq, peerName: "mini"} },
		"tasks error": func(seq int) tea.Msg { return peerTasksDoneMsg{seq: seq, peerName: "mini", err: errors.New("offline")} },
	}
	for name, result := range results {
		m, _ := peerCardModel(t)
		seq := m.showPeerCardLoading("peer", "Working…")
		m.mode = modeCatalog
		m.toast = ""
		m.Update(result(seq))
		if m.toast == "" {
			t.Fatalf("%s: away from chat the result should toast", name)
		}
		if m.peerCard == nil || m.peerCard.Loading {
			t.Fatalf("%s: the card should hold the result, not keep spinning", name)
		}
	}
}

// TestLatePeerResultDoesNotTakeOverBtw: /btw opened after a /peer command owns the slot; the
// peer result that arrives later only toasts.
func TestLatePeerResultDoesNotTakeOverBtw(t *testing.T) {
	m, snap := peerCardModel(t)
	seq := m.showPeerCardLoading("ping", "Pinging…")
	_ = m.startBtwCmd(snap, "what changed?") // not run: only the card swap matters here
	if st := m.activeBtw(); st == nil || !st.Visible {
		t.Fatal("/btw should be showing")
	}
	m.Update(peerPingDoneMsg{seq: seq, summary: "@mini ok", lines: []string{"@mini ok"}})
	if st := m.activeBtw(); st == nil || !st.Visible {
		t.Fatal("a late /peer result hid the /btw answer")
	}
	if m.peerCard != nil && m.peerCard.Visible {
		t.Fatal("a late /peer result reappeared over /btw")
	}
}

// TestTrimmedFrameStillMapsRowsToTheirLines: when a /btw card and a tall composer make the
// frame taller than the window, its top rows are trimmed; a press on a prose row must still
// land on that row's line, and a box whose top went off screen keeps its visible rows.
func TestTrimmedFrameStillMapsRowsToTheirLines(t *testing.T) {
	var reply []string
	for i := range 40 {
		reply = append(reply, "Line "+string(rune('A'+i%26))+string(rune('a'+i/26))+" of the answer.")
	}
	trimmed := 0
	// The frameless /btw card is short, so the frame overflows only in small windows.
	for height := 20; height >= 8; height-- {
		m := selectChatModel(t, 100, height, "status?", strings.Join(reply, "\n"))
		m.pixelArtOff = true
		snap, _ := m.mgr.Snapshot(m.activeTaskID)
		_ = m.startBtwCmd(snap, "what changed?")
		m.inputRunes = []rune("one\ntwo\nthree\nfour")
		m.inputPos = len(m.inputRunes)
		m.scrollFromBottom = 6 // up into the answer, past the turn's closing rows
		m.View()
		if m.chatViewShift == 0 {
			continue
		}
		if m.btwBoxEndY >= 0 && m.btwBoxTopY < 0 {
			t.Fatalf("height %d: a partly visible /btw box should keep its rows, top %d end %d", height, m.btwBoxTopY, m.btwBoxEndY)
		}
		checked := 0
		for y, ln := range m.lastFrameLines {
			plain := stripANSI(ln)
			i := strings.Index(plain, "Line ")
			if i < 0 || !strings.Contains(plain, "of the answer.") {
				continue
			}
			want := plain[i : i+len("Line Aa")]
			if !m.inChatProse(i, y) {
				t.Fatalf("height %d: row %d (%q) should be prose", height, y, want)
			}
			pos, ok := m.chatTimelinePos(i, y)
			if !ok || !strings.Contains(stripANSI(m.chatViewLines[pos.line]), want) {
				got := ""
				if ok {
					got = stripANSI(m.chatViewLines[pos.line])
				}
				t.Fatalf("height %d (trimmed %d): row %d shows %q but maps to %q", height, m.chatViewShift, y, want, got)
			}
			checked++
		}
		if checked > 0 {
			trimmed++ // a trimmed frame that still shows prose, checked row by row
		}
	}
	if trimmed == 0 {
		t.Fatal("no height in range trimmed the frame and still showed prose")
	}

	// A window shorter than the /btw box itself trims the box's own top rows: the rows left
	// keep their hit area (top 0), so the wheel still scrolls it.
	clamped := 0
	for height := 6; height >= 3; height-- {
		m := selectChatModel(t, 100, height, "status?", strings.Join(reply, "\n"))
		m.pixelArtOff = true
		snap, _ := m.mgr.Snapshot(m.activeTaskID)
		_ = m.startBtwCmd(snap, "what changed?")
		m.inputRunes = []rune("one\ntwo\nthree\nfour")
		m.inputPos = len(m.inputRunes)
		m.View()
		if m.btwBoxEndY < 0 {
			continue
		}
		if m.btwBoxTopY < 0 {
			t.Fatalf("height %d: a partly visible /btw box lost its hit area: top %d end %d", height, m.btwBoxTopY, m.btwBoxEndY)
		}
		clamped++
	}
	if clamped == 0 {
		t.Fatal("no short window showed part of the /btw box")
	}
}
