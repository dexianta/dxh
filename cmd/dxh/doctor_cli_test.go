package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

func TestDoctorPrintsEachHarness(t *testing.T) {
	orig := doctorCheck
	defer func() { doctorCheck = orig }()
	doctorCheck = func(_ context.Context, h core.Harness) discover.HarnessCheck {
		switch h {
		case core.HarnessCodex:
			return discover.HarnessCheck{Harness: h, Installed: true, Path: "/usr/local/bin/codex",
				RealPath: "/usr/local/lib/node_modules/@openai/codex/bin/codex.js", Method: discover.MethodNPM,
				Version: "codex-cli 0.64.0", UpdateCmd: "npm install -g @openai/codex@latest",
				ListMS: 12000, ListErr: "codex didn't answer in time: context deadline exceeded"}
		case core.HarnessClaude:
			return discover.HarnessCheck{Harness: h, Installed: true, Path: "/u/.local/bin/claude", Method: discover.MethodBinary,
				Version: "2.1.0 (Claude Code)", UpdateCmd: "claude update", ListOK: true, ListMS: 40, Sessions: 3}
		}
		return discover.HarnessCheck{Harness: h}
	}
	var out bytes.Buffer
	if err := runDoctor(nil, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"codex   ✓ codex-cli 0.64.0 · npm (a Node launcher that runs the real binary) · /usr/local/bin/codex",
		"→ /usr/local/lib/node_modules/@openai/codex/bin/codex.js",
		"✗ session listing failed after 12.0 s: codex didn't answer in time",
		"· update: npm install -g @openai/codex@latest",
		"claude  ✓ 2.1.0 (Claude Code) · binary",
		"✓ session listing answered in 0.0 s (3 recent)",
		"agy     ✗ not installed (no `agy` command found)",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}

	out.Reset()
	if err := runDoctor([]string{"--json"}, &out); err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Harnesses []discover.HarnessCheck `json:"harnesses"`
	}
	if err := json.Unmarshal(out.Bytes(), &parsed); err != nil || len(parsed.Harnesses) != 3 || parsed.Harnesses[0].Method != discover.MethodNPM {
		t.Fatalf("bad --json output (%v):\n%s", err, out.String())
	}
	if err := runDoctor([]string{"--bogus"}, &out); err == nil {
		t.Fatalf("expected an unknown flag to be an error")
	}
}
