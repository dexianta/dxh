package tui

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
)

func TestAddConnectionFromBtwAndUseIt(t *testing.T) {
	m := newSearchTestModel(t)
	m.mode, m.width, m.height = modeChat, 100, 30
	t.Setenv("DXH_CATALOG_CONNECTIONS", filepath.Join(t.TempDir(), "connections.json"))
	t.Setenv("DXH_BTW_TEST_TOKEN", "test-token")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("unexpected completion request %s", r.URL.Path)
		}
		fmt.Fprintln(w, `{"choices":[{"message":{"content":"The side answer."}}]}`)
	}))
	defer srv.Close()
	snap := manager.TaskSnapshot{Task: core.Task{ID: "side-task", ActiveHarness: core.HarnessCodex}}
	m.activeTaskID = snap.Task.ID

	m.executeSlashCommand(snap, "btw", "connection")
	if m.mode != modeConnectionPicker {
		t.Fatal("expected /btw connection to open the picker")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	for i, value := range []string{"Local Side", srv.URL + "/v1", "small-model", "$DXH_BTW_TEST_TOKEN"} {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(value), Paste: true})
		if i < 3 {
			m.Update(tea.KeyMsg{Type: tea.KeyTab})
		}
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	btw, err := m.llmProviderChoice(btwConnectionSetting)
	catalog, catalogErr := m.llmProviderChoice(catalogConnectionSetting)
	if m.mode != modeChat || err != nil || btw.Connection != "Local Side" || catalogErr != nil || catalog != (llmProviderChoice{}) {
		t.Fatal("expected the new connection to be selected only for side questions")
	}
	_, cmd := m.executeSlashCommand(snap, "btw", "Which relay?")
	if cmd == nil {
		t.Fatal("expected side question to schedule a completion")
	}
	m.Update(cmd())
	if st := m.activeBtw(); st == nil || !strings.Contains(st.Answer, "The side answer.") || st.Connection != "Local Side" {
		t.Fatalf("unexpected side question result: %+v", st)
	}
}

func TestNamedHarnessProviderKeepsCatalogAndBtwSeparate(t *testing.T) {
	m := newSearchTestModel(t)
	m.width, m.height = 100, 30
	m.mode = modeChat
	t.Setenv("DXH_CATALOG_CONNECTIONS", filepath.Join(t.TempDir(), "connections.json"))
	original := discover.HarnessInstalledFn()
	discover.SetHarnessInstalledFn(func(h core.Harness) bool { return h == core.HarnessCodex || h == core.HarnessClaude })
	t.Cleanup(func() { discover.SetHarnessInstalledFn(original) })
	snap := manager.TaskSnapshot{Task: core.Task{ID: "side-task", ActiveHarness: core.HarnessAgy, Model: "agy-model"}}
	m.activeTaskID = snap.Task.ID
	m.executeSlashCommand(snap, "btw", "connection")
	if view := stripANSI(m.View()); !strings.Contains(view, "codex · installed harness") || !strings.Contains(view, "claude · installed harness") || strings.Contains(view, "antigravity · installed harness") {
		t.Fatalf("expected available harness choices:\n%s", view)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.btwRunner = func(_ context.Context, opts adapter.BtwOptions, _ string) (string, error) {
		if opts.Harness != core.HarnessCodex || !opts.TextOnly || opts.Cwd == "" || opts.Model != "" {
			t.Fatalf("expected a private side call using Codex, got %+v", opts)
		}
		return "From Codex.", nil
	}
	m.Update(m.startBtwCmd(snap, "Which relay?")())
	if st := m.activeBtw(); st.Harness != core.HarnessCodex || st.Answer != "From Codex." {
		t.Fatalf("unexpected side response: %+v", st)
	}
	if choice, err := m.llmProviderChoice(catalogConnectionSetting); err != nil || choice != (llmProviderChoice{}) {
		t.Fatalf("selecting a side provider changed Catalog: %+v, %v", choice, err)
	}
}

func TestAskCatalogCanReopenAndFollowUpUsingThePriorSources(t *testing.T) {
	m := newSearchTestModel(t)
	t.Setenv("DXH_CATALOG_CONNECTIONS", filepath.Join(t.TempDir(), "connections.json"))
	if err := m.mgr.SaveSetting(catalogConnectionSetting+"_choice", `{"harness":"codex"}`); err != nil {
		t.Fatal(err)
	}
	original := discover.HarnessInstalledFn()
	discover.SetHarnessInstalledFn(func(h core.Harness) bool { return h == core.HarnessCodex })
	t.Cleanup(func() { discover.SetHarnessInstalledFn(original) })
	m.discoverRes.Sessions = []discover.Session{{
		Harness: core.HarnessAgy, SessionID: "relay", Title: "Relay export", Cwd: "/work/alpha", UpdatedAt: time.Now(),
		Transcript: writeCatalogFixture(t, "relay.jsonl", "{\"type\":\"USER_INPUT\",\"content\":\"Which relay?\"}\n{\"type\":\"PLANNER_RESPONSE\",\"content\":\"The export uses a shared relay.\"}\n"),
	}}
	scanTime := time.Now()
	m.catalogAsk.askIndex = catalogAskIndex{scannedAt: scanTime}
	var prompts []string
	m.btwRunner = func(_ context.Context, opts adapter.BtwOptions, prompt string) (string, error) {
		if opts.Harness != core.HarnessCodex || !opts.TextOnly {
			t.Fatalf("expected the selected private Catalog provider, got %+v", opts)
		}
		prompts = append(prompts, prompt)
		return `{"items":[{"text":"The export uses a shared relay.","sources":[1]}]}`, nil
	}
	m.openCatalogAsk()
	cmd := m.startCatalogAssistant("Which relay did we choose?")
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeCatalog || !m.catalogAsk.loading {
		t.Fatal("leaving the panel should let the private question finish")
	}
	brief := m.openBriefPane()
	m.Update(cmd())
	if m.catalogAsk.loading || !m.catalogAssistant.loading {
		t.Fatal("Ask and Brief should finish independently")
	}
	m.Update(brief())
	m.openCatalogAsk()
	if m.catalogAsk.editing || len(m.catalogAsk.result.items) != 1 {
		t.Fatal("reopening should show the completed answer")
	}
	m.discoverRes.Sessions = []discover.Session{{
		Harness: core.HarnessClaude, SessionID: "rollout", Title: "Relay rollout", Cwd: "/work/beta", UpdatedAt: time.Now(),
		Transcript: writeCatalogFixture(t, "rollout.jsonl", "{\"type\":\"user\",\"message\":{\"content\":\"Did we deploy the relay?\"}}\n{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"The rollout is awaiting approval.\"}]}}\n"),
	}}
	m.openCatalogAsk()
	m.Update(m.startCatalogAssistant("Did it ship?")())
	m.openCatalogAsk()
	m.Update(m.startCatalogAssistant("What remains before it ships?")())
	if len(prompts) != 4 {
		t.Fatalf("expected four provider requests, got %d", len(prompts))
	}
	for _, excerpt := range []string{
		"Previous question: \"Which relay did we choose?\"", "Previous question: \"Did it ship?\"",
		"Relay export (/work/alpha, agy, earlier cited turn, current status unknown)",
		"The rollout is awaiting approval.",
	} {
		if !strings.Contains(prompts[3], excerpt) {
			t.Errorf("missing %q in the cross-session follow-up:\n%s", excerpt, prompts[3])
		}
	}
	if !m.catalogAsk.askIndex.scannedAt.Equal(scanTime) {
		t.Fatal("follow-up should reuse fresh Catalog discovery")
	}
}

func TestCatalogConnectionBlocksNonLoopbackHTTP(t *testing.T) {
	for _, okURL := range []string{"https://api.openai.com/v1", "http://127.0.0.1:11434/v1", "http://localhost:11434/v1", "http://[::1]:11434/v1"} {
		c := catalogConnection{Name: "ok", BaseURL: okURL, Model: "m"}
		if _, err := c.Endpoint(); err != nil {
			t.Errorf("expected %q allowed, got %v", okURL, err)
		}
	}
	for _, badURL := range []string{"http://api.example.com/v1", "http://192.168.1.50:8080/v1"} {
		c := catalogConnection{Name: "bad", BaseURL: badURL, Model: "m"}
		if _, err := c.Endpoint(); err == nil {
			t.Errorf("expected non-loopback plaintext HTTP %q rejected", badURL)
		}
	}
}
