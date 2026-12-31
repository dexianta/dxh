package work

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

func TestAutoReasoningStateMachineAndPolicies(t *testing.T) {
	if !autoReasoningRescueOnly("https://api.openai.com/v1/chat/completions") {
		t.Fatal("expected api.openai.com to be rescue-only")
	}
	if autoReasoningRescueOnly("https://api.tokenfactory.nebius.com/v1/chat/completions") {
		t.Fatal("expected Nebius to use adaptive auto reasoning")
	}
	if resolveSingleShotEffort("auto") != "low" {
		t.Fatalf("expected single-shot auto -> low, got %q", resolveSingleShotEffort("auto"))
	}

	// Adaptive starts low, escalates to medium on repeated call, then high after multi-round failures.
	ar := newAutoReasoning("https://api.tokenfactory.nebius.com/v1/chat/completions", false)
	if ar.current() != "low" {
		t.Fatalf("expected initial low, got %q", ar.current())
	}
	if ar.observeRound([]toolStepOutcome{{name: "python", args: `{"code":"print(1)"}`, failed: false}}) {
		t.Fatal("healthy first round should not escalate")
	}
	if !ar.observeRound([]toolStepOutcome{{name: "python", args: `{"code": "print(1)"}`, failed: false}}) || ar.current() != "medium" {
		t.Fatalf("identical repeat call should escalate to medium, got %q", ar.current())
	}
	// Single failure round in medium should not immediately jump to high.
	if ar.observeRound([]toolStepOutcome{
		{name: "python", args: `{"code":"a"}`, failed: true},
		{name: "python", args: `{"code":"b"}`, failed: true},
		{name: "python", args: `{"code":"c"}`, failed: true},
	}) {
		t.Fatal("medium->high requires at least 2 failure rounds")
	}
	if !ar.observeRound([]toolStepOutcome{{name: "python", args: `{"code":"d"}`, failed: true}}) || ar.current() != "high" {
		t.Fatalf("second failure round should escalate to high, got %q", ar.current())
	}

	// Attachments start at medium.
	att := newAutoReasoning("https://api.tokenfactory.nebius.com/v1/chat/completions", true)
	if att.current() != "medium" {
		t.Fatalf("attachments should start at medium, got %q", att.current())
	}

	// Paid rescue-only does NOT escalate on healthy step depth alone.
	paid := newAutoReasoning("https://api.openai.com/v1/chat/completions", false)
	for i := 0; i < 12; i++ {
		if paid.observeRound([]toolStepOutcome{{name: "python", args: fmt.Sprintf(`{"code":"print(%d)"}`, i), failed: false}}) {
			t.Fatalf("rescue-only escalated on healthy step %d", i)
		}
	}
	if paid.current() != "low" {
		t.Fatalf("expected rescue-only to stay low, got %q", paid.current())
	}
}

func TestAutoReasoningTurnEscalationAndWireFallback(t *testing.T) {
	var mu sync.Mutex
	var seenEfforts []string
	step := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ReasoningEffort string `json:"reasoning_effort"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		seenEfforts = append(seenEfforts, body.ReasoningEffort)
		cur := step
		step++
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch cur {
		case 0:
			// Trigger two failing tool calls in round 1 -> escalate low -> medium.
			fmt.Fprint(w, `{"choices":[{"message":{"tool_calls":[{"id":"c1","type":"function","function":{"name":"python","arguments":"{\"code\":\"dxh.read_file('nope1')\"}"}},{"id":"c2","type":"function","function":{"name":"python","arguments":"{\"code\":\"dxh.read_file('nope2')\"}"}}]}}]}`)
		default:
			fmt.Fprint(w, `{"choices":[{"message":{"content":"done"}}]}`)
		}
	}))
	defer srv.Close()

	cfg := Config{
		Title:   "Auto Test",
		DataDir: t.TempDir(),
		LLM: LLMConfig{
			BaseURL:         srv.URL + "/v1",
			Model:           "deepseek-flash",
			ReasoningEffort: "auto",
		},
		Models: []ModelSpec{
			{ID: "deepseek-flash", Label: "DeepSeek Flash"},
			{ID: "deepseek-local", Label: "DeepSeek Local", BaseURL: srv.URL + "/v1"},
		},
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	models := cfg.SelectableModels()
	if len(models) != 2 || models[0].ReasoningEffort != "auto" || !slices.Equal(models[0].Efforts, []string{"auto", "low", "medium", "high"}) {
		t.Fatalf("unexpected selectable models with auto effort: %+v", models)
	}

	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ag := NewAgent(cfg, NewRegistry(cfg), st)
	defer ag.Close()
	if _, err := ag.Start(t.Context(), adapter.StartOptions{Cwd: projects[0]}); err != nil {
		t.Fatal(err)
	}
	if errMsg := ag.runTurn(t.Context(), "test auto", nil); errMsg != "" {
		t.Fatalf("runTurn failed: %s", errMsg)
	}
	if !slices.Equal(seenEfforts, []string{"low", "medium"}) {
		t.Fatalf("expected wire efforts [low medium], got %v", seenEfforts)
	}

	// Attachment turn starts at medium.
	imgPath := filepath.Join(projects[0], "img.png")
	_ = os.WriteFile(imgPath, []byte("not-empty"), 0o600)
	mu.Lock()
	seenEfforts = nil
	step = 10
	mu.Unlock()
	if errMsg := ag.runTurn(t.Context(), "check image", []core.Attachment{{Path: imgPath, MimeType: "image/png"}}); errMsg != "" {
		t.Fatalf("attachment turn failed: %s", errMsg)
	}
	if !slices.Equal(seenEfforts, []string{"medium"}) {
		t.Fatalf("expected attachment turn to start at [medium], got %v", seenEfforts)
	}
}

func TestReasoningEffortRejectedFallback(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		_ = json.NewDecoder(r.Body).Decode(&raw)
		eff, _ := raw["reasoning_effort"].(string)
		seen = append(seen, eff)
		if eff != "" {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"unsupported parameter: reasoning_effort"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srv.Close()

	cfg := Config{
		DataDir: t.TempDir(),
		LLM: LLMConfig{
			BaseURL:         srv.URL + "/v1",
			Model:           "compat-model",
			ReasoningEffort: "auto",
		},
	}
	cfg.ApplyDefaults()
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ag := NewAgent(cfg, NewRegistry(cfg), st)
	defer ag.Close()
	if _, err := ag.Start(t.Context(), adapter.StartOptions{Cwd: projects[0]}); err != nil {
		t.Fatal(err)
	}
	if errMsg := ag.runTurn(t.Context(), "hello", nil); errMsg != "" {
		t.Fatalf("expected fallback retry to succeed, got %s", errMsg)
	}
	if !slices.Equal(seen, []string{"low", ""}) {
		t.Fatalf("expected [low \"\"], got %v", seen)
	}

	seen = nil
	text, _, err := RunBackgroundPrompt(t.Context(), cfg, "summarize")
	if err != nil || text != "ok" {
		t.Fatalf("background fallback failed: text=%q err=%v", text, err)
	}
	if !slices.Equal(seen, []string{"low", ""}) {
		t.Fatalf("expected background [low \"\"], got %v", seen)
	}
}
