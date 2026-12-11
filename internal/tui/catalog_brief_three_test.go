package tui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

// TestBriefTurnsJoinRepliesAndMarkOtherSessions: a turn's replies are joined (a report then a
// one-line follow-up), and a message another session sent is marked as theirs, not the user's.
func TestBriefTurnsJoinRepliesAndMarkOtherSessions(t *testing.T) {
	turns := briefTurns([]discover.HistoryMessage{
		{Role: "user", Text: "Add the copy icon, strip the scene from copies, and rejoin wrapped lines"},
		{Role: "assistant", Text: "Added the copy icon and stripped the scene."},
		{Role: "assistant", Text: "Tests passed."},
		{Role: "user", Text: "[Message from pixel-art]: released v0.2.55, please rebase"},
		{Role: "assistant", Text: "Rebased."},
	})
	if len(turns) != 2 || turns[0].reply != "Added the copy icon and stripped the scene.\nTests passed." || turns[0].from != "" {
		t.Fatalf("expected the first turn's replies joined, got %+v", turns)
	}
	if turns[1].from != "pixel-art" {
		t.Fatalf("a message from another session should be marked as theirs, got %+v", turns[1])
	}
}

// TestBriefPromptReadsWholeTurns: the prompt keeps a long message's last asks, every reply in
// a turn, and says which messages came from other sessions.
func TestBriefPromptReadsWholeTurns(t *testing.T) {
	long := "First, fix the toast. " + strings.Repeat("Some context about the bug. ", 60) + "Finally, also add a copy icon to each reply."
	src := catalogInsightSource{entry: catalogEntry{Title: "work", Cwd: "/work/dxh", Harness: core.HarnessClaude}, turns: []briefTurn{
		{text: long, reply: "Fixed the toast.\nTests passed."},
		{from: "pixel-art", text: "[Message from pixel-art]: released v0.2.55", reply: "Thanks."},
	}}
	prompt := catalogBriefPrompt([]catalogInsightSource{src})
	for _, want := range []string{"Turn 1 · You:", "First, fix the toast.", "also add a copy icon to each reply", "Fixed the toast. Tests passed.", "Turn 2 · Message from pixel-art:", `"forgotten"`} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("expected %q in the prompt:\n%s", want, prompt)
		}
	}
	if strings.Count(prompt, "Some context about the bug.") > 30 {
		t.Fatal("a long message should be cut in the middle, not sent whole")
	}
}

// TestCheckBriefItems: only what the evidence supports survives. A forgotten item needs a
// source and a turn where the user asked; its quote must be the user's words; a running
// session's current turn is doing; each list keeps four; unknown lists are dropped.
func TestCheckBriefItems(t *testing.T) {
	sources := []catalogInsightSource{
		{entry: catalogEntry{SessionKey: "a"}, turns: []briefTurn{
			{text: "Add the copy icon, strip the scene, and rejoin wrapped lines"},
			{from: "pixel-art", text: "[Message from pixel-art]: please rebase"},
		}},
		{entry: catalogEntry{SessionKey: "b", Working: true}, turns: []briefTurn{{text: "earlier"}, {text: "rename the pipelines now"}}},
	}
	raw := `{"items":[
		{"kind":"forgotten","text":"Wrapped lines are not rejoined.","sources":[1],"turn":1,"ask":"rejoin  wrapped lines"},
		{"kind":"forgotten","text":"Invented quote.","sources":[1],"turn":1,"ask":"make it purple"},
		{"kind":"forgotten","text":"Asked by another session.","sources":[1],"turn":2},
		{"kind":"forgotten","text":"No such turn.","sources":[1],"turn":9},
		{"kind":"forgotten","text":"No turn at all.","sources":[1]},
		{"kind":"forgotten","text":"Still being done.","sources":[2],"turn":2},
		{"kind":"maybe","text":"Unknown list.","sources":[1]},
		{"kind":"done","text":"One.","sources":[1]},{"kind":"done","text":"Two.","sources":[1]},
		{"kind":"done","text":"Three.","sources":[1]},{"kind":"done","text":"Four.","sources":[1]},
		{"kind":"done","text":"Five.","sources":[1]}
	]}`
	items, err := parseCatalogInsights(raw, len(sources), false, false)
	if err != nil {
		t.Fatal(err)
	}
	items = checkBriefItems(items, sources)
	var got []string
	for _, it := range items {
		got = append(got, it.Kind+":"+it.Text+"|"+it.Ask+"|"+it.anchor)
	}
	want := []string{
		"forgotten:Wrapped lines are not rejoined.|rejoin wrapped lines|Add the copy icon, strip the scene, and rejoin wrapped lines",
		"forgotten:Invented quote.||Add the copy icon, strip the scene, and rejoin wrapped lines",
		"doing:Still being done.||",
		"done:One.||", "done:Two.||", "done:Three.||", "done:Four.||",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestBriefListsShowAndJump: Done, Doing and Dropped come in that order, a dropped item shows
// the user's words, and Enter on it opens the session at the turn that asked. While the
// summary loads or after it fails, there's no "nothing dropped".
func TestBriefListsShowAndJump(t *testing.T) {
	m := briefPaneModel(t)
	m.width, m.height = 120, 44
	m.catalogFolder = "/work/alpha"
	m.discoverRes.Sessions[1].Status = "needs_input" // Alpha docs is waiting on you
	m.btwRunner = func(_ context.Context, _ adapter.BtwOptions, _ string) (string, error) {
		return `{"items":[
			{"kind":"done","text":"Added it.","sources":[1]},
			{"kind":"forgotten","text":"It was never tested.","sources":[1],"turn":1,"ask":"test it"}
		]}`, nil
	}
	m.View()
	brief := pressKey(m, "B")
	if view := stripANSI(m.View()); !strings.Contains(view, "Reading recent turns") || strings.Contains(view, "Dropped") || !strings.Contains(view, "Alpha docs") {
		t.Fatalf("while loading: no Dropped list, but who's waiting shows at once:\n%s", view)
	}
	m.Update(brief())
	view := stripANSI(m.View())
	d, g, x := strings.Index(view, "Done (1)"), strings.Index(view, "Doing (1)"), strings.Index(view, "Dropped (1)")
	if d < 0 || g < d || x < g || !strings.Contains(view, "“test it”") {
		t.Fatalf("expected Done, Doing, Dropped in order with the user's words:\n%s", view)
	}
	s := &m.catalogAssistant
	last := len(s.sources) - 1
	if last < 0 || s.sources[last].ask != "Add it and test it" {
		t.Fatalf("the last source should be the dropped ask's turn, got %+v", s.sources)
	}
	for s.cursor < last {
		pressKey(m, "down")
	}
	pressKey(m, "enter")
	if m.catalogJump.anchor != "Add it and test it" {
		t.Fatalf("Enter should open the session at the turn that asked, got anchor %q", m.catalogJump.anchor)
	}

	// A failed refresh with nothing cached: no lists that would read as "nothing dropped".
	m.mode, m.catalogImporting = modeCatalog, false
	m.catalogAssistant.briefs = nil
	m.btwRunner = func(context.Context, adapter.BtwOptions, string) (string, error) { return "", context.DeadlineExceeded }
	m.View()
	pressKey(m, "B") // the pane takes the keys again
	runTopicsCmd(m, pressKey(m, "r"))
	if view := stripANSI(m.View()); strings.Contains(view, "Dropped") || strings.Contains(view, "Done (") || !strings.Contains(view, "Doing") {
		t.Fatalf("after a failure only Doing (from the Catalog) should show:\n%s", view)
	}
}

// TestBriefAnchorMatchesTheOpenedTimeline: the turn the brief cites is found again when the
// session opens: its message as the brief read it is the prompt dxh shows for that turn.
func TestBriefAnchorMatchesTheOpenedTimeline(t *testing.T) {
	ask := "Add the copy icon\n\nand also strip the scene from copies"
	path := writeCatalogFixture(t, "claude.jsonl",
		`{"type":"user","message":{"role":"user","content":`+jsonString(ask)+`}}`+"\n"+
			`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Added the icon."}]}}`+"\n")
	s := discover.Session{Harness: core.HarnessClaude, SessionID: "s", Transcript: path}
	turns := briefTurns(discover.CatalogTextHistory(context.Background(), s, briefHistoryMsgs))
	opened := discover.HydrateHistory(context.Background(), s, 50)
	if len(turns) != 1 || len(opened) == 0 || turns[0].text != discover.CleanUserPrompt(opened[0].Text) {
		t.Fatalf("the brief's turn %+v should match the opened session's prompt %+v", turns, opened)
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// TestBriefReadsRunningSessions: a running session is read too, since an ask can be dropped
// in a session now busy with something else.
func TestBriefReadsRunningSessions(t *testing.T) {
	now := time.Now()
	brief := catalogBriefEntries([]catalogEntry{
		{SessionKey: "busy", Cwd: "/work/alpha", Working: true, UpdatedAt: now.Add(-72 * time.Hour)},
		{SessionKey: "idle", Cwd: "/work/alpha", UpdatedAt: now.Add(-time.Hour)},
	}, "/work/alpha", now)
	if len(brief.recent) != 2 {
		t.Fatalf("expected the running session among the ones read, got %d", len(brief.recent))
	}
}
