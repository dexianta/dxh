package remote

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/work"
)

// Files and Skills open beside the chat in Work mode (a full page on phones), never as pop-ups.
func TestWorkPaneBrowser(t *testing.T) {
	if os.Getenv("DXH_DEVICE_BROWSER") != "1" {
		t.Skip("set DXH_DEVICE_BROWSER=1 to run the browser test")
	}
	// "make …" writes new-report.md, then answers. Anything else just answers.
	llm := func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(raw, &req)
		delta := map[string]any{"content": "All done. See [report.md](report.md).\n\n" + strings.Repeat("A line of the answer.\n\n", 30)}
		if n := len(req.Messages); n > 0 && req.Messages[n-1].Role == "user" {
			if text, _ := json.Marshal(req.Messages[n-1].Content); strings.Contains(string(text), "make a report") {
				delta = map[string]any{"tool_calls": []map[string]any{{"index": 0, "id": "call_write", "type": "function",
					"function": map[string]any{"name": "write_file", "arguments": `{"path":"new-report.md","content":"# New"}`}}}}
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		out, _ := json.Marshal(map[string]any{"choices": []map[string]any{{"delta": delta}}})
		_, _ = io.WriteString(w, "data: "+string(out)+"\n\ndata: [DONE]\n\n")
	}
	ag, cfg, _, link := setupWorkTestStack(t, llm, func(v *WorkModeView) {
		v.IsAdmin = true
		v.AdminIntegrations = []work.AdminIntegrationRecord{{
			Managed: true,
			Config: work.IntegrationConfig{
				Name: "markfile", Label: "Markfile", Type: "cli", Command: "markfile",
				ReadOnlySubcommands: []string{"search"},
				ConfirmSubcommands:  []string{"create", "base row delete"},
			},
			SetupScript: "echo installed",
		}}
		v.Integrations[0].AuthSupported, v.Integrations[0].Connected, v.Integrations[0].Account = true, true, "someone@example.com"
	})
	ag.cfg.WorkAdminDetectSkill = func(_ context.Context, setupScript string) (json.RawMessage, string, string, string, error) {
		raw, _ := json.Marshal(work.IntegrationConfig{
			Name:                "vaca",
			Label:               "Vaca",
			Description:         "Request and review time off",
			Type:                "cli",
			Command:             "vaca",
			ReadOnlySubcommands: []string{"whoami", "requests list"},
			ConfirmSubcommands:  []string{"requests create", "requests approve"},
		})
		return raw, "llm", `Detected CLI "vaca" + SKILL.md (2 read-only, 2 confirm-gated actions) — review and publish.`, "installed vaca via " + strings.TrimSpace(setupScript), nil
	}
	png, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")
	general := filepath.Join(cfg.ProjectsRoot(), "General")
	for name, data := range map[string]string{
		"report.md":                                "# Quarterly report\n\nSee [the numbers](numbers.csv).\n\n| Supplier | Total |\n|---|---|\n| Northwind | $48,000 |\n",
		"numbers.csv":                              "supplier,total\nNorthwind,48000\n",
		"chart.png":                                string(png),
		"page.html":                                "<h1>Hello page</h1>",
		"notes/deep.txt":                           "deep",
		"uploads/file-1234567890-a-long-quote.pdf": "%PDF-1.4\n\x00\x01binary",
		"../Q2-Ops/ops.md":                         "# Ops",
	} {
		p := filepath.Join(general, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/work-pane.cjs")
	cmd.Env = append(os.Environ(), "DXH_TEST_LINK="+link)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatal(err)
	}
}
