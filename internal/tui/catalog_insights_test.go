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

func TestCatalogBriefScopesAndCachesSelectedConnection(t *testing.T) {
	m := newSearchTestModel(t)
	m.width, m.height = 100, 30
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
				"content": `{"items":[{"text":"Export landed.","sources":[1,99]}]}`,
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
	key := func(key string) tea.Cmd {
		t.Helper()
		_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
		return cmd
	}
	if err := m.mgr.SaveSetting(catalogConnectionSetting, "Local"); err != nil {
		t.Fatal(err)
	}
	if cmd := key("F"); cmd == nil {
		t.Fatal("folder brief did not schedule synthesis")
	} else {
		m.Update(cmd())
	}
	if prompt := <-requests; !strings.Contains(prompt, "Implemented the export.") || strings.Contains(prompt, "Other project") {
		t.Fatalf("folder prompt used the wrong evidence: %q", prompt)
	}
	view := stripANSI(m.View())
	for _, want := range []string{"Folder Brief · alpha", "Needs you (2)", "Deployment approval", "? Export", "Export landed.", "Summarized with Local"} {
		if !strings.Contains(view, want) {
			t.Errorf("expected %q in:\n%s", want, view)
		}
	}
	brief := m.catalogAssistant.result
	if got := brief.items[0].Sources; len(got) != 1 || got[0] != 1 {
		t.Fatalf("unexpected source IDs %v", got)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if cmd := key("F"); cmd != nil {
		t.Fatal("unchanged brief should use the cached result")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if cmd := key("B"); cmd == nil {
		t.Fatal("global brief did not schedule synthesis")
	} else {
		m.Update(cmd())
	}
	<-requests
	if view := stripANSI(m.View()); !strings.Contains(view, "Other project") {
		t.Fatalf("global brief should include work outside the selected folder:\n%s", view)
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
