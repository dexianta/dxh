package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

func writeCatalogFixture(t *testing.T, name, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCatalogTopicsTabGroupsSessionsAndKeepsSources(t *testing.T) {
	m := newSearchTestModel(t)
	m.width, m.height = 65, 24
	m.catalogLoading = false // the session scan has finished
	t.Cleanup(m.Close)
	installed := discover.HarnessInstalledFn()
	discover.SetHarnessInstalledFn(func(h core.Harness) bool { return h == core.HarnessCodex })
	t.Cleanup(func() { discover.SetHarnessInstalledFn(installed) })
	now := time.Now()
	m.discoverRes.Sessions = []discover.Session{
		{Harness: core.HarnessAgy, SessionID: "export", Title: "Build export", Cwd: "/work/alpha", UpdatedAt: now,
			Transcript: writeCatalogFixture(t, "export.jsonl", "{\"type\":\"USER_INPUT\",\"content\":\"Add the export\"}\n{\"type\":\"PLANNER_RESPONSE\",\"content\":\"Implemented the export.\"}\n")},
		{Harness: core.HarnessClaude, SessionID: "deploy", Title: "Deploy export", Cwd: "/work/beta", Status: "needs_input", UpdatedAt: now,
			Transcript: writeCatalogFixture(t, "deploy.jsonl", "{\"type\":\"user\",\"message\":{\"content\":\"Deploy the export\"}}\n{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"Should I deploy the export?\"}]}}\n")},
	}
	for i := range 12 {
		m.discoverRes.Sessions = append(m.discoverRes.Sessions, discover.Session{
			Harness: core.HarnessAgy, SessionID: fmt.Sprintf("other-%d", i), Title: "Other", Cwd: fmt.Sprintf("/work/another-project-%d", i), UpdatedAt: now.Add(-time.Hour),
		})
	}
	m.btwRunner = func(_ context.Context, opts adapter.BtwOptions, prompt string) (string, error) {
		if !opts.TextOnly || !strings.Contains(prompt, "Implemented the export.") || !strings.Contains(prompt, "Should I deploy the export?") {
			t.Fatalf("Topics did not receive both session excerpts for private synthesis:\n%s", prompt)
		}
		return `{"items":[{"topic":"Export","status":"Awaiting approval","text":"The export is ready to deploy.","sources":[1,2,99]},{"topic":"Fabricated","status":"other","text":"Invalid status.","sources":[1]}]}`, nil
	}
	m.View()
	var cmd tea.Cmd
	for _, hit := range m.folderTabHits {
		if hit.cwd == catalogTabTopics {
			_, cmd = m.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: hit.xStart, Y: 1})
			break
		}
	}
	if !m.catalogTopicsActive() {
		t.Fatal("Topics should be visible and clickable even when project tabs overflow")
	}
	if cmd == nil {
		t.Fatal("opening Topics should generate the topics")
	}
	m.Update(cmd())
	view := m.View()
	assertLayoutFits(t, "topics", view, m.width, m.height)
	for _, want := range []string{"[Awaiting approval] Export", "Deploy export", "Build export"} {
		if !strings.Contains(stripANSI(view), want) {
			t.Errorf("missing %q in Topics view:\n%s", want, view)
		}
	}
	if len(m.catalogTopics.sources) != 2 || strings.Contains(view, "Fabricated") {
		t.Fatal("Topics should retain only valid cited sources and statuses")
	}
}

func TestAskCatalogKeepsSessionListVisible(t *testing.T) {
	m := newSearchTestModel(t)
	m.discoverRes.Sessions = []discover.Session{{
		Harness: core.HarnessAgy, SessionID: "visible", Title: "Visible session", Cwd: "/work/alpha", UpdatedAt: time.Now(),
	}}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'A'}})
	for _, width := range []int{56, 120} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		view := m.View()
		if plain := stripANSI(view); !strings.Contains(plain, "Visible session") || !strings.Contains(plain, "Ask Catalog") || !strings.Contains(plain, "Topics") {
			t.Errorf("width %d should show the session list and Ask panel:\n%s", width, plain)
		}
		assertLayoutFits(t, "ask panel", view, width, 24)
	}
}

func TestCatalogBriefScopesAndCachesSelectedConnection(t *testing.T) {
	m := newSearchTestModel(t)
	m.width, m.height = 100, 44
	t.Cleanup(m.Close)
	requests := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected completion request %s", r.URL.Path)
		}
		var payload struct {
			Model    string `json:"model"`
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || len(payload.Messages) != 1 || payload.Model != "small-local" {
			t.Errorf("unexpected request: %v, %+v", err, payload)
			w.WriteHeader(400)
			return
		}
		requests <- payload.Messages[0].Content
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{
			map[string]any{"message": map[string]string{
				"content": `{"items":[{"kind":"done","text":"Export landed.","sources":[1,99]}]}`,
			}},
		}})
	}))
	defer server.Close()
	t.Setenv("DXH_CATALOG_TEST_KEY", "test-key")
	config := fmt.Sprintf(`[{"name":"Local","base_url":%q,"model":"small-local","api_key_env":"DXH_CATALOG_TEST_KEY"}]`, server.URL+"/v1")
	t.Setenv("DXH_CATALOG_CONNECTIONS", writeCatalogFixture(t, "connections.json", config))
	now := time.Now()
	m.discoverRes.Sessions = []discover.Session{
		{Harness: core.HarnessCodex, SessionID: "approval", Cwd: "/work/alpha", Title: "Deployment approval", Status: "needs_input", UpdatedAt: now},
		{Harness: core.HarnessAgy, SessionID: "done", Cwd: "/work/alpha", Title: "Export", Status: "idle", NeedsReply: true, UpdatedAt: now,
			Transcript: writeCatalogFixture(t, "done.jsonl", "{\"type\":\"USER_INPUT\",\"content\":\"Add the export\"}\n{\"type\":\"PLANNER_RESPONSE\",\"content\":\"Implemented the export. Should I push?\"}\n")},
		{Harness: core.HarnessAgy, SessionID: "elsewhere", Cwd: "/work/beta", Title: "Other project", Status: "running", UpdatedAt: now},
	}
	m.catalogFolder = "/work/alpha"
	m.View()
	key := func(key string) tea.Cmd {
		t.Helper()
		_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
		return cmd
	}
	if err := m.mgr.SaveSetting(catalogConnectionSetting, "Local"); err != nil {
		t.Fatal(err)
	}
	if cmd := key("B"); cmd == nil {
		t.Fatal("folder brief did not schedule synthesis")
	} else {
		m.Update(cmd())
	}
	if prompt := <-requests; !strings.Contains(prompt, "Implemented the export.") || strings.Contains(prompt, "Other project") {
		t.Fatalf("folder prompt used the wrong evidence: %q", prompt)
	}
	view := stripANSI(m.View())
	for _, want := range []string{"Folder Brief · alpha", "Doing (2)", "Deployment approval", "⣠⣄ Export", "Export landed.", "Summarized with Local"} {
		if !strings.Contains(view, want) {
			t.Errorf("expected %q in:\n%s", want, view)
		}
	}
	brief := m.catalogAssistant.result
	if got := brief.items[0].Sources; len(got) != 1 || got[0] != 1 {
		t.Fatalf("unexpected source IDs %v", got)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if !m.briefOpen || m.briefFocus {
		t.Fatal("Esc should hand the keys back to the list and leave the brief open")
	}
	// The pane follows the folder tab: All briefs every folder.
	runTopicsCmd(m, key("0"))
	<-requests
	if view := stripANSI(m.View()); !strings.Contains(view, "Catalog Brief · All folders") || !strings.Contains(view, "Other project") {
		t.Fatalf("global brief should include work outside the selected folder:\n%s", view)
	}
	// Back on alpha, the unchanged brief comes from the cache.
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyTab})
	runTopicsCmd(m, cmd)
	if m.catalogFolder != "/work/alpha" || m.catalogAssistant.folder != "/work/alpha" || m.catalogAssistant.loading || len(m.catalogAssistant.result.items) != 1 {
		t.Fatalf("expected alpha's cached brief, got folder %q loading=%v", m.catalogAssistant.folder, m.catalogAssistant.loading)
	}
	select {
	case prompt := <-requests:
		t.Fatalf("an unchanged brief asked the model again: %q", prompt)
	default:
	}
}

func TestAskCatalogRanksTurnFoundInsideAnotherSessionsHistory(t *testing.T) {
	m := newSearchTestModel(t)
	lines := []string{
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Can we move the relay?"}]}}`,
		`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"We kept the relay shared and scoped each pairing code."}]}}`,
	}
	for range 23 {
		lines = append(lines,
			`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Update the help text"}]}}`,
			`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Help text updated."}]}}`,
		)
	}
	path := writeCatalogFixture(t, "rollout.jsonl", strings.Join(lines, "\n"))
	e := discoveredCatalogEntry(&discover.Session{
		Harness: core.HarnessCodex, SessionID: "older", Title: "Past work", Cwd: "/work/beta", Transcript: path,
	})
	other := catalogEntry{Title: "Recent work", Cwd: "/work/alpha", UpdatedAt: time.Now(), LastAssistant: "Checked the tests."}
	sources, limited := rankCatalogSources(context.Background(), m.mgr, []catalogEntry{other, e}, "Where did we discuss the relay pairing code?")
	if limited || len(sources) != 2 || sources[0].entry.NativeID != "older" || sources[0].ask != "Can we move the relay?" {
		t.Fatalf("expected the matching old turn with its source, got %+v", sources)
	}
}

func TestAskCatalogReportsIncompleteNativeHistory(t *testing.T) {
	m := newSearchTestModel(t)
	e := discoveredCatalogEntry(&discover.Session{
		Harness: core.HarnessClaude, SessionID: "missing", Title: "Session with missing history", Transcript: filepath.Join(t.TempDir(), "missing.jsonl"),
	})
	if sources, limited := rankCatalogSources(context.Background(), m.mgr, []catalogEntry{e}, "What did we decide?"); len(sources) != 1 || !limited {
		t.Fatalf("expected partial search coverage with metadata retained, got %+v, limited=%v", sources, limited)
	}
}
