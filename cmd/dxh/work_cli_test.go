package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/work"
)

func TestWorkCLIInitAndCheck(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "work.json")

	var out bytes.Buffer
	if err := runWorkCLI([]string{"init", "--out", cfgPath}, &out); err != nil {
		t.Fatalf("work init failed: %v", err)
	}
	if !strings.Contains(out.String(), cfgPath) {
		t.Fatalf("expected output path in init output, got %q", out.String())
	}
	if _, err := os.Stat(cfgPath); err != nil {
		t.Fatalf("config file not created: %v", err)
	}

	// Second init without --force must fail cleanly.
	out.Reset()
	if err := runWorkCLI([]string{"init", "--out", cfgPath}, &out); err == nil {
		t.Fatal("expected error when overwriting existing config without --force")
	}

	// Validate generated config via `work check`.
	out.Reset()
	if err := runWorkCLI([]string{"check", "--config", cfgPath, "--data-dir", filepath.Join(dir, "data")}, &out); err != nil {
		t.Fatalf("work check failed: %v", err)
	}
	got := out.String()
	for _, want := range []string{"DXH Work", "configuration OK", "deepseek-chat", "Markfile"} {
		if !strings.Contains(got, want) {
			t.Errorf("work check output missing %q:\n%s", want, got)
		}
	}
}

func TestWorkRuntimeBootsAndServesProjects(t *testing.T) {
	dir := t.TempDir()
	cfg := work.Config{
		Title:           "Acme Work",
		Listen:          "127.0.0.1:0",
		DataDir:         filepath.Join(dir, "data"),
		DefaultProjects: []string{"General", "Q2 Ops"},
		LLM: work.LLMConfig{
			BaseURL: "http://127.0.0.1:18080/v1",
			Model:   "company-llm",
		},
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	rt, err := startWorkRuntime(cfg, nil)
	if err != nil {
		t.Fatalf("startWorkRuntime: %v", err)
	}
	defer rt.Close()

	projects := cfg.ListProjects()
	if len(projects) != 2 {
		t.Fatalf("expected 2 default projects, got %v", projects)
	}
	st := rt.agent.Status()
	if !st.Active || !st.LocalMode || st.ServerURL == "" {
		t.Fatalf("unexpected agent status: %+v", st)
	}
}
