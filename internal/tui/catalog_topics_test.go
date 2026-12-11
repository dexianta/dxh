package tui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

// topicsServer is an OpenAI-compatible endpoint that records each Topics prompt and answers
// with whatever reply() returns for it.
type topicsServer struct {
	mu      sync.Mutex
	prompts []string
	efforts []string
	reply   func(prompt string) (int, string)
}

func (ts *topicsServer) calls() []string {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return append([]string(nil), ts.prompts...)
}

func newTopicsTestModel(t *testing.T, reply func(prompt string) (int, string)) (*Model, *topicsServer) {
	t.Helper()
	m := newSearchTestModel(t)
	m.width, m.height = 110, 40
	m.catalogLoading = false // the session scan has finished
	t.Cleanup(m.Close)
	ts := &topicsServer{reply: reply}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Effort   string `json:"reasoning_effort"`
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || len(payload.Messages) != 1 {
			w.WriteHeader(400)
			return
		}
		ts.mu.Lock()
		ts.prompts = append(ts.prompts, payload.Messages[0].Content)
		ts.efforts = append(ts.efforts, payload.Effort)
		ts.mu.Unlock()
		status, content := ts.reply(payload.Messages[0].Content)
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": content}}}})
	}))
	t.Cleanup(server.Close)
	t.Setenv("DXH_TOPICS_TEST_KEY", "test-key")
	config := fmt.Sprintf(`[{"name":"DeepSeek","base_url":%q,"model":"local","api_key_env":"DXH_TOPICS_TEST_KEY","reasoning_effort":"none"}]`, server.URL+"/v1")
	t.Setenv("DXH_CATALOG_CONNECTIONS", writeCatalogFixture(t, "connections.json", config))
	if err := m.mgr.SaveSetting(catalogConnectionSetting+"_choice", `{"connection":"DeepSeek"}`); err != nil {
		t.Fatal(err)
	}
	return m, ts
}

// runTopicsCmd runs what the program loop would: the command, and what its result returns.
func runTopicsCmd(m *Model, cmd tea.Cmd) {
	for cmd != nil {
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, c := range batch {
				runTopicsCmd(m, c)
			}
			return
		}
		_, cmd = m.Update(msg)
	}
}

// openTopics goes back to chat and opens the Topics tab again, returning what opening it does.
func openTopics(m *Model) tea.Cmd {
	m.mode = modeChat
	m.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
	m.mode = modeCatalog
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}, Alt: true})
	return cmd
}

func topicsSession(t *testing.T, id, title, status, user, reply string, at time.Time) discover.Session {
	t.Helper()
	return discover.Session{
		Harness: core.HarnessAgy, SessionID: id, Title: title, Cwd: "/work/" + id, Status: status, UpdatedAt: at,
		Transcript: writeCatalogFixture(t, id+".jsonl", fmt.Sprintf("{\"type\":\"USER_INPUT\",\"content\":%q}\n{\"type\":\"PLANNER_RESPONSE\",\"content\":%q}\n", user, reply)),
	}
}

// sourceNumber is the number a prompt gives the session with this title (0 if it has none).
func sourceNumber(prompt, title string) int {
	for _, line := range strings.Split(prompt, "\n") {
		var n int
		if _, err := fmt.Sscanf(line, "Source %d:", &n); err == nil && strings.Contains(line, ": "+title+" (") {
			return n
		}
	}
	return 0
}

func rewriteTranscript(t *testing.T, s *discover.Session, user, reply string) {
	t.Helper()
	if err := os.WriteFile(s.Transcript, []byte(fmt.Sprintf("{\"type\":\"USER_INPUT\",\"content\":%q}\n{\"type\":\"PLANNER_RESPONSE\",\"content\":%q}\n", user, reply)), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Opening Topics brings it up to date: the first time from scratch, after that by folding in
// only the sessions with something new, and not at all when nothing has changed (a turn that's
// merely streaming doesn't count). Topics the new activity doesn't touch stay as they were.
func TestTopicsUpdateWhenOpenedWithOnlyTheNewActivity(t *testing.T) {
	m, ts := newTopicsTestModel(t, func(prompt string) (int, string) {
		export, deploy := sourceNumber(prompt, "Build export"), sourceNumber(prompt, "Deploy export")
		switch {
		case strings.Contains(prompt, "Update a running list") && strings.Contains(prompt, "Deployed it."):
			return 200, fmt.Sprintf(`{"items":[{"topic":"Deploy","status":"Shipped","text":"Deployed.","sources":[%d]}]}`, deploy)
		case strings.Contains(prompt, "Update a running list"):
			// Only what the new activity changes; Deploy isn't mentioned.
			return 200, fmt.Sprintf(`{"items":[{"topic":"export","status":"Shipped","text":"The export shipped.","sources":[%d]}]}`, export)
		}
		return 200, fmt.Sprintf(`{"items":[{"topic":"Export","status":"Implemented","text":"The export is done.","sources":[%d]},{"topic":"Deploy","status":"Awaiting approval","text":"Waiting for your go-ahead to deploy.","sources":[%d]}]}`, export, deploy)
	})
	now := time.Now()
	m.discoverRes.Sessions = []discover.Session{
		topicsSession(t, "export", "Build export", "idle", "Add the export", "Implemented the export.", now.Add(-time.Hour)),
		topicsSession(t, "deploy", "Deploy export", "needs_input", "Deploy the export", "Should I deploy the export?", now.Add(-time.Hour)),
		topicsSession(t, "stream", "Streaming work", "running", "Keep going", "", now.Add(-time.Hour)),
	}

	runTopicsCmd(m, openTopics(m))
	calls := ts.calls()
	if len(calls) != 1 || !strings.Contains(calls[0], "Group up to") {
		t.Fatalf("opening Topics the first time should build it once, got %d calls", len(calls))
	}
	if ts.efforts[0] != "none" {
		t.Fatalf("the connection's reasoning_effort should be sent, got %q", ts.efforts[0])
	}
	if view := stripANSI(m.View()); !strings.Contains(view, "[Implemented] Export") || !strings.Contains(view, "updates when you open Topics") {
		t.Fatalf("Topics after the first build:\n%s", view)
	}

	m.discoverRes.Sessions[2].UpdatedAt = now // the running turn streams on
	if cmd := openTopics(m); cmd != nil {
		runTopicsCmd(m, cmd)
	}
	if n := len(ts.calls()); n != 1 {
		t.Fatalf("with nothing new, opening Topics should not call the model (%d calls)", n)
	}

	export := &m.discoverRes.Sessions[0]
	export.UpdatedAt = now
	rewriteTranscript(t, export, "Release it", "Shipped the export in v2.")
	runTopicsCmd(m, openTopics(m))
	calls = ts.calls()
	if len(calls) != 2 {
		t.Fatalf("one session with new activity should mean one update, got %d calls", len(calls))
	}
	update := calls[1]
	newActivity := update[strings.Index(update, "New activity:"):]
	if !strings.Contains(update, "Update a running list") || !strings.Contains(newActivity, "Shipped the export in v2.") ||
		strings.Contains(newActivity, "Should I deploy the export?") || !strings.Contains(update, "[Implemented] Export: The export is done.") {
		t.Fatalf("the update should carry the current topics and only the new activity:\n%s", update)
	}
	view := stripANSI(m.View())
	if !strings.Contains(view, "[Shipped] Export") || !strings.Contains(view, "↳ Build export") || strings.Contains(view, "[Implemented] Export") {
		t.Fatalf("the updated topic should replace the old one, with its source:\n%s", view)
	}
	deploy := view[strings.Index(view, "[Awaiting approval] Deploy"):]
	deploy = deploy[:strings.Index(deploy, "[Shipped]")]
	if !strings.Contains(deploy, "Waiting for your go-ahead to deploy.") || !strings.Contains(deploy, "↳ Deploy export") || strings.Contains(deploy, "Build export") {
		t.Fatalf("a topic the update didn't touch should stay exactly as it was, citing its own session:\n%s", view)
	}

	// Now the other session moves on: the session numbers shift, and Export must still cite its own.
	deploySession := &m.discoverRes.Sessions[1]
	deploySession.Status, deploySession.UpdatedAt = "idle", now.Add(time.Second)
	rewriteTranscript(t, deploySession, "Yes, deploy", "Deployed it.")
	runTopicsCmd(m, openTopics(m))
	view = stripANSI(m.View())
	exportTopic := view[strings.Index(view, "Export"):]
	exportTopic = exportTopic[:strings.Index(exportTopic, "Updated ")]
	if !strings.Contains(view, "Deployed.") || !strings.Contains(exportTopic, "↳ Build export") || strings.Contains(exportTopic, "Deploy export") {
		t.Fatalf("after the next update, the untouched Export topic should still cite its own session:\n%s", view)
	}
}

// A failed or empty update keeps the topics there were, and the same activity is tried again
// the next time Topics is opened. r rebuilds from scratch.
func TestTopicsKeepWhatTheyHadWhenAnUpdateFails(t *testing.T) {
	answers := []struct {
		status  int
		content string
	}{
		{200, `{"items":[{"topic":"Export","status":"Implemented","text":"The export is done.","sources":[1]}]}`},
		{500, ``},
		{200, `not a topic list`},
		{200, `{"items":[{"topic":"Export","status":"Shipped","text":"The export shipped.","sources":[1]}]}`},
		{200, `{"items":[{"topic":"Export","status":"Shipped","text":"Rebuilt.","sources":[1]}]}`},
	}
	var n int
	m, ts := newTopicsTestModel(t, func(string) (int, string) {
		a := answers[min(n, len(answers)-1)]
		n++
		return a.status, a.content
	})
	now := time.Now()
	m.discoverRes.Sessions = []discover.Session{topicsSession(t, "export", "Build export", "idle", "Add the export", "Implemented the export.", now.Add(-time.Hour))}
	runTopicsCmd(m, openTopics(m))
	m.discoverRes.Sessions[0].UpdatedAt = now
	rewriteTranscript(t, &m.discoverRes.Sessions[0], "Release it", "Shipped the export.")

	for _, want := range []string{"HTTP 500", "unreadable"} {
		runTopicsCmd(m, openTopics(m))
		view := stripANSI(m.View())
		if !strings.Contains(view, "[Implemented] Export") || !strings.Contains(view, "Couldn't update") || !strings.Contains(view, want) {
			t.Fatalf("a failed update (%s) should keep the topics and say so:\n%s", want, view)
		}
	}
	runTopicsCmd(m, openTopics(m))
	if view := stripANSI(m.View()); !strings.Contains(view, "[Shipped] Export") || strings.Contains(view, "Couldn't update") {
		t.Fatalf("the next open should try the same activity again:\n%s", view)
	}
	if calls := ts.calls(); len(calls) != 4 {
		t.Fatalf("expected a build, two failed updates and one retry, got %d calls", len(calls))
	}
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	runTopicsCmd(m, cmd)
	if calls := ts.calls(); len(calls) != 5 || !strings.Contains(calls[4], "Group up to") || !strings.Contains(stripANSI(m.View()), "Rebuilt.") {
		t.Fatal("r should rebuild Topics from scratch even with nothing new")
	}
}

// r wins over an update already under way: the update's late answer is dropped.
func TestTopicsRebuildOverridesAnUpdateInFlight(t *testing.T) {
	m, _ := newTopicsTestModel(t, func(prompt string) (int, string) {
		if strings.Contains(prompt, "Update a running list") {
			return 200, `{"items":[{"topic":"Stale","status":"Discussed","text":"From the update.","sources":[1]}]}`
		}
		return 200, `{"items":[{"topic":"Export","status":"Implemented","text":"From a build.","sources":[1]}]}`
	})
	now := time.Now()
	m.discoverRes.Sessions = []discover.Session{topicsSession(t, "export", "Build export", "idle", "Add the export", "Implemented the export.", now.Add(-time.Hour))}
	runTopicsCmd(m, openTopics(m))
	m.discoverRes.Sessions[0].UpdatedAt = now
	update := openTopics(m)
	if update == nil || !m.catalogTopics.loading {
		t.Fatal("opening Topics with new activity should start an update")
	}
	_, rebuild := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	if rebuild == nil {
		t.Fatal("r should start a rebuild while an update is under way")
	}
	runTopicsCmd(m, update)
	runTopicsCmd(m, rebuild)
	if view := stripANSI(m.View()); strings.Contains(view, "Stale") || !strings.Contains(view, "From a build.") {
		t.Fatalf("the rebuild should win over the update:\n%s", view)
	}
}

// A session's summary and prompt preview fill in after the fact (Peek, a rescan) without
// anything having happened in it; opening Topics then doesn't call the model.
func TestTopicsIgnoreDetailsThatFillInLater(t *testing.T) {
	m, ts := newTopicsTestModel(t, func(string) (int, string) {
		return 200, `{"items":[{"topic":"Export","status":"Implemented","text":"Done.","sources":[1]}]}`
	})
	m.discoverRes.Sessions = []discover.Session{topicsSession(t, "export", "Build export", "idle", "Add the export", "Implemented the export.", time.Now().Add(-time.Hour))}
	runTopicsCmd(m, openTopics(m))
	s := &m.discoverRes.Sessions[0]
	s.Summary, s.PromptPreview = "Export work, summarized once peeked", "Add the export"
	m.peekCache = map[string]discover.PeekData{"agy:export": {Summary: "From Peek", LastUser: "Add the export (peeked)", UpdatedAt: s.UpdatedAt}}
	if cmd := openTopics(m); cmd != nil {
		runTopicsCmd(m, cmd)
	}
	if n := len(ts.calls()); n != 1 {
		t.Fatalf("details filling in shouldn't count as new activity (%d calls)", n)
	}
}

// Opened while the session scan is still running, Topics waits for it, then updates from
// the full list.
func TestTopicsOpenedDuringAScanWaitForIt(t *testing.T) {
	m, ts := newTopicsTestModel(t, func(string) (int, string) {
		return 200, `{"items":[{"topic":"Export","status":"Implemented","text":"Done.","sources":[1]}]}`
	})
	m.discoverRes.Sessions = []discover.Session{topicsSession(t, "export", "Build export", "idle", "Add the export", "Implemented the export.", time.Now().Add(-time.Hour))}
	m.catalogLoading = true
	if cmd := openTopics(m); cmd != nil || len(ts.calls()) != 0 {
		t.Fatal("Topics shouldn't build from a partial list while the scan runs")
	}
	m.catalogLoading = false
	_, cmd := m.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
	runTopicsCmd(m, cmd)
	if n := len(ts.calls()); n != 1 || !strings.Contains(stripANSI(m.View()), "[Implemented] Export") {
		t.Fatalf("once the scan ends, Topics should update (%d calls)", n)
	}
}

// The topics survive a restart (an /update or /reload): the next dxh shows them straight
// away, folds in only what's new since, and opens a cited session from its saved key.
func TestTopicsSurviveARestart(t *testing.T) {
	m, ts := newTopicsTestModel(t, func(prompt string) (int, string) {
		if strings.Contains(prompt, "Update a running list") {
			return 200, fmt.Sprintf(`{"items":[{"topic":"Export","status":"Shipped","text":"Shipped.","sources":[%d]}]}`, sourceNumber(prompt, "Build export"))
		}
		return 200, fmt.Sprintf(`{"items":[{"topic":"Export","status":"Implemented","text":"Done.","sources":[%d]},{"topic":"Deploy","status":"Awaiting approval","text":"Waiting.","sources":[%d]}]}`,
			sourceNumber(prompt, "Build export"), sourceNumber(prompt, "Deploy export"))
	})
	now := time.Now()
	sessions := []discover.Session{
		topicsSession(t, "export", "Build export", "idle", "Add the export", "Implemented the export.", now.Add(-time.Hour)),
		topicsSession(t, "deploy", "Deploy export", "needs_input", "Deploy the export", "Should I deploy the export?", now.Add(-time.Hour)),
	}
	m.discoverRes.Sessions = sessions
	runTopicsCmd(m, openTopics(m))

	next := NewModel(m.mgr) // dxh restarted
	next.width, next.height, next.mode, next.catalogLoading = m.width, m.height, modeCatalog, false
	next.discoverRes.Sessions = append([]discover.Session(nil), sessions...)
	if len(next.catalogTopics.result.items) != 2 || next.topicsSeen.seen == nil {
		t.Fatalf("the topics should come back after a restart: %+v", next.catalogTopics.result.items)
	}
	if cmd := openTopics(next); cmd != nil {
		runTopicsCmd(next, cmd)
	}
	if n := len(ts.calls()); n != 1 {
		t.Fatalf("with nothing new since, the restarted dxh shouldn't call the model (%d calls)", n)
	}
	next.discoverRes.Sessions[0].UpdatedAt = now
	runTopicsCmd(next, openTopics(next))
	calls := ts.calls()
	if len(calls) != 2 || !strings.Contains(calls[1], "Update a running list") || !strings.Contains(stripANSI(next.View()), "[Shipped] Export") {
		t.Fatalf("new activity after a restart should be folded in, not rebuilt (%d calls)", len(calls))
	}
	src := next.catalogTopics.result.sources[0]
	if live := next.liveCatalogEntry(catalogEntry{SessionKey: src.entry.SessionKey}); live.Discovered == nil {
		t.Fatal("a saved source should open as the live session")
	}
}

func TestTopicsRebuildWithoutExpiredScratchSessions(t *testing.T) {
	m, provider := newTopicsTestModel(t, func(prompt string) (int, string) {
		items := []catalogInsightItem{{Topic: "Export", Status: "Implemented", Text: "Export is ready.", Sources: []int{sourceNumber(prompt, "Build export")}}}
		if source := sourceNumber(prompt, "Build fixture"); source != 0 {
			items = append(items, catalogInsightItem{Topic: "Stand-in build", Status: "Implemented", Text: "Placeholder passed.", Sources: []int{source}})
		}
		data, err := json.Marshal(map[string][]catalogInsightItem{"items": items})
		if err != nil {
			t.Error(err)
			return 500, ""
		}
		return 200, string(data)
	})
	scratchDir := filepath.Join(t.TempDir(), "001")
	if err := os.Mkdir(scratchDir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	sessions := []discover.Session{
		topicsSession(t, "export", "Build export", "idle", "Add export", "Implemented export.", now),
		topicsSession(t, "fixture", "Build fixture", "idle", "Run the stub", "Placeholder passed.", now),
	}
	sessions[1].Cwd = scratchDir
	m.discoverRes.Sessions = sessions
	runTopicsCmd(m, openTopics(m))
	if len(m.catalogTopics.result.items) != 2 {
		t.Fatal("an existing scratch directory should still be eligible")
	}
	if _, err := m.mgr.CreateTask("Managed scratch session", core.HarnessAgy, scratchDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(scratchDir); err != nil {
		t.Fatal(err)
	}

	next := NewModel(m.mgr)
	t.Cleanup(next.Close)
	next.mode, next.catalogLoading = modeCatalog, false
	next.discoverRes.Sessions = sessions
	items := next.catalogTopics.result.items
	if len(items) != 1 || items[0].Topic != "Export" {
		t.Fatalf("the saved fixture topic should disappear while the export stays visible: %+v", items)
	}
	for _, entry := range next.catalogEntries() {
		if entry.Cwd == scratchDir {
			t.Fatalf("expired scratch session should not make a Catalog tab: %s", entry.Title)
		}
	}
	next.catalogFolder = scratchDir
	runTopicsCmd(next, openTopics(next))
	calls := provider.calls()
	if next.topicsScope() != "" || len(calls) != 2 || !strings.Contains(calls[1], "Group up to") || strings.Contains(calls[1], "Build fixture") {
		t.Fatalf("opening the old scope should rebuild with clean evidence from all folders; scope=%q, prompts=%q", next.topicsScope(), calls)
	}
}

// Opened from a project tab, Topics shows that folder's topics; from All, every folder's; a
// switches between the two.
func TestTopicsShowTheFolderTheyWereOpenedFrom(t *testing.T) {
	m, _ := newTopicsTestModel(t, func(prompt string) (int, string) {
		return 200, fmt.Sprintf(`{"items":[{"topic":"Export","status":"Implemented","text":"Done.","sources":[%d]},{"topic":"Deploy","status":"Awaiting approval","text":"Waiting.","sources":[%d]}]}`,
			sourceNumber(prompt, "Build export"), sourceNumber(prompt, "Deploy export"))
	})
	now := time.Now()
	m.discoverRes.Sessions = []discover.Session{
		topicsSession(t, "alpha", "Build export", "idle", "Add the export", "Implemented the export.", now.Add(-time.Hour)),
		topicsSession(t, "beta", "Deploy export", "needs_input", "Deploy the export", "Should I deploy the export?", now.Add(-time.Hour)),
	}
	alpha := projectRootForTab("/work/alpha")
	show := func() string { return stripANSI(m.View()) }
	altT := func() tea.Cmd {
		_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}, Alt: true})
		return cmd
	}

	m.catalogFolder = alpha
	runTopicsCmd(m, altT())
	if v := show(); !strings.Contains(v, "Topics · alpha") || !strings.Contains(v, "Export") || strings.Contains(v, "[Awaiting approval] Deploy") {
		t.Fatalf("opened from alpha's tab, Topics should show alpha's topics only:\n%s", v)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if v := show(); !strings.Contains(v, "Topics · All folders") || !strings.Contains(v, "[Awaiting approval] Deploy") || !strings.Contains(v, "a alpha only") {
		t.Fatalf("a should widen to every folder:\n%s", v)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if v := show(); !strings.Contains(v, "Topics · alpha") {
		t.Fatalf("a again should go back to alpha:\n%s", v)
	}

	m.catalogFolder = ""
	altT()
	if v := show(); !strings.Contains(v, "Topics · All folders") || strings.Contains(v, "· a ") {
		t.Fatalf("opened from All, Topics should show every folder, with nothing to widen:\n%s", v)
	}

	// Clicking the Topics tab from a project tab scopes it too.
	m.catalogFolder = projectRootForTab("/work/beta")
	m.View()
	for _, hit := range m.folderTabHits {
		if hit.cwd == catalogTabTopics {
			m.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: hit.xStart, Y: 1})
		}
	}
	if v := show(); !strings.Contains(v, "Topics · beta") || strings.Contains(v, "[Implemented] Export") {
		t.Fatalf("clicked from beta's tab, Topics should show beta's topics only:\n%s", v)
	}
}

// A session's preview shows the topics it's part of, and says when it has moved on since.
func TestSessionPreviewShowsItsTopics(t *testing.T) {
	m := newSearchTestModel(t)
	m.width, m.height = 160, 40
	t.Cleanup(m.Close)
	now := time.Now()
	m.discoverRes.Sessions = []discover.Session{
		topicsSession(t, "beta", "Deploy export", "needs_input", "Deploy the export", "Should I deploy the export?", now.Add(-time.Hour)),
	}
	entry := m.catalogEntries()[0]
	m.catalogTopics.result = catalogAssistantMsg{topics: true, at: now, sources: []catalogInsightSource{{entry: entry}},
		items: []catalogInsightItem{{Topic: "Deploy the export", Status: "Awaiting approval", Text: "Waiting.", Sources: []int{1}}}}
	m.topicsSeen.seen = map[string][32]byte{entry.SessionKey: topicFingerprint(entry)}
	pane := stripANSI(strings.Join(m.renderPeekPane(&entry, 70, 30, ""), "\n"))
	if !strings.Contains(pane, "TOPICS") || !strings.Contains(pane, "[Awaiting approval] Deploy the export") || strings.Contains(pane, "moved on") {
		t.Fatalf("the preview should list the session's topics:\n%s", pane)
	}
	m.discoverRes.Sessions[0].UpdatedAt = now
	entry = m.catalogEntries()[0]
	if pane := stripANSI(strings.Join(m.renderPeekPane(&entry, 70, 30, ""), "\n")); !strings.Contains(pane, "moved on since") {
		t.Fatalf("a session with new activity should say its topics may be behind:\n%s", pane)
	}
}

// The chat footer names the session's topic when there's room, dimming the status once the
// session has moved on since Topics last updated.
func TestChatFooterNamesTheSessionsTopic(t *testing.T) {
	m := replyChatModel(t, 200, 30)
	snap, _ := m.mgr.Snapshot(m.activeTaskID)
	key := sessionKeyFor(snap.Task.ActiveHarness, snap.NativeID, snap.Task.ID)
	entry := catalogEntry{SessionKey: key, TaskID: snap.Task.ID, LastUser: snap.LastUser, LastAssistant: snap.LastAssistant}
	m.catalogTopics.result = catalogAssistantMsg{topics: true, at: time.Now(), sources: []catalogInsightSource{{entry: entry}},
		items: []catalogInsightItem{{Topic: "Relay retries", Status: "Implemented", Text: "Done.", Sources: []int{1}}}}
	m.topicsSeen.seen = map[string][32]byte{key: topicFingerprint(entry)}
	footer := m.renderChatFooter(snap, 200, "")
	if !strings.Contains(stripANSI(footer), "Relay retries (implemented)") || !strings.Contains(footer, topicBadge("Implemented").Render("(implemented)")) {
		t.Fatalf("the footer should name the topic and its status: %q", stripANSI(footer))
	}
	if narrow := m.renderChatFooter(snap, 70, ""); strings.Contains(stripANSI(narrow), "Relay retries") {
		t.Fatalf("on a narrow screen the footer keeps its room for the session: %q", stripANSI(narrow))
	}
	m.topicsSeen.seen[key] = [32]byte{1} // the session has moved on since
	if footer := m.renderChatFooter(snap, 200, ""); !strings.Contains(footer, styleDim.Render("(implemented)")) {
		t.Fatalf("a status that may no longer hold should be dim: %q", footer)
	}
}
