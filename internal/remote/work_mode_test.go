package remote

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
	"github.com/dexianta/dxh/internal/work"
)

func setupWorkTestStack(t *testing.T, llmHandler http.HandlerFunc, edit ...func(*WorkModeView)) (*Agent, work.Config, *manager.Manager, string) {
	t.Helper()
	tmp := t.TempDir()

	// Create a stub markfile CLI so the integration probes as Ready and executes cleanly.
	binDir := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	markfilePath := filepath.Join(binDir, "markfile")
	markfileScript := "#!/bin/sh\n" +
		"if [ \"$1\" = \"search\" ]; then\n" +
		"  echo 'REC-42 | Acme Q2 Renewal | $48,000 | Active'\n" +
		"  exit 0\n" +
		"fi\n" +
		"if [ \"$1\" = \"delete\" ]; then\n" +
		"  echo \"DELETED:$2\"\n" +
		"  exit 0\n" +
		"fi\n" +
		"echo \"unknown:$*\" >&2; exit 2\n"
	if err := os.WriteFile(markfilePath, []byte(markfileScript), 0o755); err != nil {
		t.Fatal(err)
	}

	// Server-wide skills directory: one attached to markfile + one standalone SOP skill.
	skillsDir := filepath.Join(tmp, "skills")
	if err := os.MkdirAll(filepath.Join(skillsDir, "markfile"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(skillsDir, "weekly-report"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillsDir, "markfile", "SKILL.md"), []byte(
		"---\nname: markfile\ndescription: Query and export company Markfile records.\n---\n# Markfile\nUse `search <query>` to find records and `delete <id>` with confirmation.\n",
	), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillsDir, "weekly-report", "SKILL.md"), []byte(
		"---\nname: weekly-report\ndescription: Format concise executive weekly briefs with action tables.\n---\n# Weekly Report\nInclude Highlights, Risks, and Next Actions.\n",
	), 0o644); err != nil {
		t.Fatal(err)
	}

	if llmHandler == nil {
		llmHandler = func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "Ready to help."}}},
			})
		}
	}
	llmSrv := httptest.NewServer(llmHandler)
	t.Cleanup(llmSrv.Close)

	cfg := work.Config{
		Title:           "Acme Work",
		Listen:          "127.0.0.1:0",
		DataDir:         filepath.Join(tmp, "data"),
		DefaultProjects: []string{"General", "Q2-Ops"},
		SkillsDirs:      []string{skillsDir},
		LLM: work.LLMConfig{
			BaseURL: llmSrv.URL + "/v1",
			Model:   "company-llm-v3",
		},
		Models: []work.ModelSpec{
			{ID: "company-llm-v3", Label: "DeepSeek V4.1 Flash"},
			{ID: "company-reasoner", Label: "GLM 5.4"},
			{ID: "kimi", Label: "Kimi K3.1 Pro"},
			{ID: "office-flash", Label: "DeepSeek V4.1 Flash (Fast) · local"},
			{ID: "office-qwen", Label: "Qwen 3.6 35B · local"},
		},
		Integrations: []work.IntegrationConfig{
			{
				Name:               "markfile",
				Label:              "Markfile",
				Description:        "Search and manage company Markfile records",
				Type:               "cli",
				Command:            markfilePath,
				Skill:              filepath.Join(skillsDir, "markfile", "SKILL.md"),
				AllowSubcommands:   []string{"search", "export"},
				ConfirmSubcommands: []string{"delete"},
			},
		},
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("cfg.Validate: %v", err)
	}
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatalf("EnsureProjects: %v", err)
	}
	reg := work.NewRegistry(cfg)
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	t.Cleanup(mgr.Close)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		if h != core.HarnessWork {
			return nil, fmt.Errorf("unexpected harness %q", h)
		}
		return work.NewAgent(cfg, reg, st), nil
	})
	mgr.SetTopicMonitorRunner(func(ctx context.Context, _ core.Harness, prompt string) (string, string, error) {
		return work.RunBackgroundPrompt(ctx, cfg, prompt)
	})
	mgr.StartCron()

	models := make([]discover.ModelOption, 0, len(cfg.SelectableModels()))
	for i, m := range cfg.SelectableModels() {
		models = append(models, discover.ModelOption{ID: m.ID, Label: m.Label, IsDefault: i == 0})
	}
	ag, err := StartAgent(mgr, AgentConfig{
		LocalListenAddr:  "127.0.0.1:0",
		DefaultCwd:       projects[0],
		WorkProjectsRoot: cfg.ProjectsRoot(),
		WorkListProjects: cfg.ListProjects,
		WorkCreateProject: func(name string) (string, error) {
			return work.EnsureProjectPath(cfg.ProjectsRoot(), name)
		},
		WorkGetMemory: func(_ context.Context) (string, error) {
			return reg.ReadMemory()
		},
		WorkSaveMemory: func(_ context.Context, content string) error {
			return reg.SaveMemory(content)
		},
		WorkListTodos: func(_ context.Context) ([]core.WorkTodo, error) {
			return st.ListWorkTodos(true, 100)
		},
		WorkCreateTodo: func(_ context.Context, title, detail, priority, dueAt string) (core.WorkTodo, error) {
			td, _, err := st.UpsertWorkTodo(core.WorkTodo{
				Title:    title,
				Detail:   detail,
				Priority: priority,
				DueAt:    dueAt,
				Source:   "manual",
				Status:   core.TodoStatusOpen,
			})
			return td, err
		},
		WorkUpdateTodo: func(_ context.Context, id, status, taskID string) (core.WorkTodo, error) {
			return st.UpdateWorkTodoStatus(id, status, taskID)
		},
		WorkScanTodos: func(_ context.Context) (string, error) {
			_, _, _ = st.UpsertWorkTodo(core.WorkTodo{
				Title:           "Approve Babs leave request",
				Source:          "vaca",
				SourceKey:       "vaca:req:42",
				Detail:          "Dec 28 - Jan 3 (5 days)",
				SuggestedPrompt: "Review and approve Babs leave request #42 in Vaca",
				Priority:        core.TodoPriorityHigh,
				Status:          core.TodoStatusProposed,
			})
			return "", nil
		},
		WorkDoTodo: func(_ context.Context, id, cwd string) (string, core.WorkTodo, error) {
			td, ok, err := st.GetWorkTodo(id)
			if err != nil || !ok {
				return "", core.WorkTodo{}, fmt.Errorf("todo %q not found", id)
			}
			if cwd == "" {
				cwd = projects[0]
			}
			task, err := mgr.CreateTask(td.Title, core.HarnessWork, cwd)
			if err != nil {
				return "", core.WorkTodo{}, err
			}
			_ = mgr.SendPrompt(task.ID, td.Title)
			updated, _ := st.UpdateWorkTodoStatus(td.ID, core.TodoStatusOpen, task.ID)
			return task.ID, updated, nil
		},
		WorkModels: models,
		WorkMode: func() *WorkModeView {
			statuses := reg.Statuses()
			igs := make([]WorkIntegrationView, 0, len(statuses))
			for _, s := range statuses {
				igs = append(igs, WorkIntegrationView{
					Name:        s.Name,
					Label:       s.Label,
					Description: s.Description,
					Type:        s.Type,
					Ready:       s.Ready,
					StatusNote:  s.StatusNote,
					Subcommands: s.Subcommands,
					HasSkill:    s.HasSkill,
				})
			}
			sks := reg.Skills().Summaries()
			skills := make([]WorkSkillView, 0, len(sks))
			for _, sk := range sks {
				skills = append(skills, WorkSkillView{
					Name:        sk.Name,
					Description: sk.Description,
					Integration: sk.Integration,
				})
			}
			todos, _ := st.ListWorkTodos(true, 100)
			var visTodos []core.WorkTodo
			for _, td := range todos {
				if td.Status != core.TodoStatusDismissed {
					visTodos = append(visTodos, td)
				}
			}
			view := &WorkModeView{
				Enabled:        true,
				Title:          cfg.Title,
				ProjectsRoot:   cfg.ProjectsRoot(),
				DefaultProject: projects[0],
				DefaultModel:   cfg.LLM.Model,
				Integrations:   igs,
				Skills:         skills,
				Todos:          visTodos,
				TodoScanPrompt: work.BuildTodoScanPrompt(reg),
			}
			for _, f := range edit {
				f(view)
			}
			return view
		},
	})
	if err != nil {
		t.Fatalf("StartAgent: %v", err)
	}
	t.Cleanup(ag.Stop)
	waitForCondition(t, 5*time.Second, "work agent ready", func() bool {
		return ag.Status().Connected && ag.Status().ShareURL != ""
	})
	return ag, cfg, mgr, ag.Status().ShareURL
}

func TestWorkModeRemoteProtocol(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stub requires POSIX /bin/sh")
	}
	ag, cfg, mgr, _ := setupWorkTestStack(t, nil)

	// Verify state_sync advertises WorkMode with integrations, skills, and project folders.
	wm := ag.workModeView()
	if wm == nil || !wm.Enabled || wm.Title != "Acme Work" {
		t.Fatalf("unexpected workModeView: %+v", wm)
	}
	if len(wm.Integrations) != 1 || !wm.Integrations[0].Ready || wm.Integrations[0].Name != "markfile" {
		t.Fatalf("unexpected integrations: %+v", wm.Integrations)
	}
	if len(wm.Skills) < 2 {
		t.Fatalf("expected >=2 skills, got %+v", wm.Skills)
	}

	// Verify Work Mode models list returns only configured Work models.
	models := ag.buildRemoteModelsList()
	if len(models) != 1 || models[0].Harness != core.HarnessWork || len(models[0].Models) != 5 {
		t.Fatalf("unexpected work models: %+v", models)
	}

	// Verify Work Mode WS allowlist blocks coding/preview/usage endpoints while allowing hq (Work LLM Tasks/Notes/Schedules).
	for _, blocked := range []string{"diff", "get_usage", "sub", "review", "compact", "switch_harness", "open_discovered", "preview_open", "update_host", "restart_server"} {
		if isAllowedWorkWSAction(blocked) {
			t.Errorf("expected WS action %q to be blocked in Work Mode", blocked)
		}
	}
	for _, allowed := range []string{"hq", "create_project", "create_task", "send_prompt", "read_file", "upload_file", "cron_create"} {
		if !isAllowedWorkWSAction(allowed) {
			t.Errorf("expected WS action %q to be allowed in Work Mode", allowed)
		}
	}

	// Verify symlinked project dir inside ProjectsRoot is rejected.
	outside := t.TempDir()
	symlinkProj := filepath.Join(cfg.ProjectsRoot(), "EvilLink")
	if err := os.Symlink(outside, symlinkProj); err == nil {
		if _, _, err := ag.resolveWorkProjectCwd(symlinkProj, false); err == nil {
			t.Fatalf("expected symlinked project directory to be rejected")
		}
		if _, _, err := ag.resolveWorkProjectCwd("EvilLink", true); err == nil {
			t.Fatalf("expected create over symlinked project directory to be rejected")
		}
	}

	// Verify path jail blocks creating tasks outside WorkProjectsRoot.
	if _, _, err := ag.resolveWorkProjectCwd(outside, false); err == nil {
		t.Fatalf("expected error resolving path outside WorkProjectsRoot")
	}
	// Verify creating a sanitized project inside WorkProjectsRoot succeeds.
	dir, created, err := ag.resolveWorkProjectCwd("Finance 2026", true)
	if err != nil || !created || filepath.Dir(dir) != cfg.ProjectsRoot() {
		t.Fatalf("resolveWorkProjectCwd create failed: dir=%q created=%v err=%v", dir, created, err)
	}

	// Verify cron_create defaults harness to core.HarnessWork and accepts project cwd.
	raw, _ := json.Marshal(map[string]any{
		"type":     "cron_create",
		"req_id":   "req-cron-1",
		"name":     "Daily digest",
		"schedule": "0 9 * * *",
		"prompt":   "Summarize Markfile updates",
		"cwd":      dir,
	})
	reply, err := ag.cronAction(ClientEnvelope{Type: "cron_create", ReqID: "req-cron-1"}, raw)
	if err != nil {
		t.Fatalf("cronAction failed: %v", err)
	}
	if reply.CronJob == nil || reply.CronJob.Harness != core.HarnessWork {
		t.Fatalf("expected HarnessWork on cron job, got %+v", reply.CronJob)
	}
	if got := mgr.CronList(""); len(got) != 1 {
		t.Fatalf("expected 1 cron job, got %d", len(got))
	}

	// Verify cron_update with ProjectRoot-only outside workspace is rejected.
	badUpdate, _ := json.Marshal(map[string]any{
		"type":         "cron_update",
		"req_id":       "req-cron-bad",
		"job_id":       reply.CronJob.ID,
		"project_root": outside,
	})
	if _, err := ag.cronAction(ClientEnvelope{Type: "cron_update", ReqID: "req-cron-bad", JobID: reply.CronJob.ID}, badUpdate); err == nil {
		t.Fatalf("expected cron_update with outside project_root to fail")
	}

	// Verify cron reuse rejects a task from a different project.
	otherProj := ""
	for _, p := range cfg.ListProjects() {
		if filepath.Clean(p) != filepath.Clean(dir) {
			otherProj = p
			break
		}
	}
	otherTask, err := mgr.CreateTask("Other proj task", core.HarnessWork, otherProj)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	badReuse, _ := json.Marshal(map[string]any{
		"type":          "cron_create",
		"req_id":        "req-cron-reuse-bad",
		"name":          "Cross-project reuse",
		"schedule":      "0 9 * * *",
		"prompt":        "Should fail",
		"cwd":           dir,
		"reuse_task_id": otherTask.ID,
	})
	if _, err := ag.cronAction(ClientEnvelope{Type: "cron_create", ReqID: "req-cron-reuse-bad"}, badReuse); err == nil {
		t.Fatalf("expected cross-project cron reuse to fail")
	}
}

// DXH_DEVICE_BROWSER=1 go test -race -v -run TestWorkModeBrowser ./internal/remote
func TestWorkModeBrowser(t *testing.T) {
	if os.Getenv("DXH_DEVICE_BROWSER") != "1" {
		t.Skip("requires Playwright Chromium")
	}
	if runtime.GOOS == "windows" {
		t.Skip("shell stub requires POSIX /bin/sh")
	}

	var step atomic.Int32
	llmHandler := func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []map[string]any `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		n := step.Add(1)

		writeSSE := func(chunks []map[string]any) {
			w.Header().Set("Content-Type", "text/event-stream")
			fl, _ := w.(http.Flusher)
			for _, ch := range chunks {
				b, _ := json.Marshal(ch)
				fmt.Fprintf(w, "data: %s\n\n", b)
				if fl != nil {
					fl.Flush()
				}
			}
			fmt.Fprint(w, "data: [DONE]\n\n")
			if fl != nil {
				fl.Flush()
			}
		}

		// Inspect last user message to distinguish turn 1 (report) vs turn 2 (delete requiring approval).
		lastUser := ""
		hasToolResult := false
		for i := len(body.Messages) - 1; i >= 0; i-- {
			role, _ := body.Messages[i]["role"].(string)
			if role == "tool" {
				hasToolResult = true
			}
			if role == "user" {
				lastUser, _ = body.Messages[i]["content"].(string)
				break
			}
		}

		if strings.Contains(strings.ToLower(lastUser), "quick note") {
			writeSSE([]map[string]any{
				{"choices": []map[string]any{{"delta": map[string]any{"content": "Quick check complete."}}}},
			})
			return
		}

		if strings.Contains(strings.ToLower(lastUser), "delete") {
			if !hasToolResult {
				writeSSE([]map[string]any{
					{"choices": []map[string]any{{"delta": map[string]any{
						"tool_calls": []map[string]any{{
							"index": 0, "id": "call_del_1", "type": "function",
							"function": map[string]any{"name": "run_cli", "arguments": `{"integration":"markfile","args":["delete","REC-42"]}`},
						}},
					}}}},
				})
				return
			}
			writeSSE([]map[string]any{
				{"choices": []map[string]any{{"delta": map[string]any{"content": "Done — **REC-42** was deleted after your confirmation."}}}},
			})
			return
		}

		// Turn 1 sequence for Acme report: read_skill -> run_cli search -> write_file -> final Markdown answer.
		// Track Acme-specific step count so Quick task turns don't shift the sequence.
		switch n {
		case 2:
			writeSSE([]map[string]any{
				{"choices": []map[string]any{{"delta": map[string]any{"reasoning_content": "Let me read the Markfile skill instructions first."}}}},
				{"choices": []map[string]any{{"delta": map[string]any{
					"tool_calls": []map[string]any{{
						"index": 0, "id": "call_skill_1", "type": "function",
						"function": map[string]any{"name": "read_skill", "arguments": `{"name":"markfile"}`},
					}},
				}}}},
			})
		case 3:
			writeSSE([]map[string]any{
				{"choices": []map[string]any{{"delta": map[string]any{
					"tool_calls": []map[string]any{{
						"index": 0, "id": "call_cli_1", "type": "function",
						"function": map[string]any{"name": "run_cli", "arguments": `{"integration":"markfile","args":["search","acme"]}`},
					}},
				}}}},
			})
		case 4:
			writeSSE([]map[string]any{
				{"choices": []map[string]any{{"delta": map[string]any{
					"tool_calls": []map[string]any{{
						"index": 0, "id": "call_write_1", "type": "function",
						"function": map[string]any{
							"name":      "write_file",
							"arguments": `{"path":"acme-report.md","content":"# Acme Q2 Summary\n\n- Record: **REC-42**\n- Value: $48,000\n- Status: Active\n"}`,
						},
					}},
				}}}},
			})
		default:
			writeSSE([]map[string]any{
				{"choices": []map[string]any{{"delta": map[string]any{
					"content": "I checked **Markfile** and saved the renewal brief to [acme-report.md](acme-report.md).\n\n- **REC-42**: Acme Q2 Renewal — **$48,000** (Active)",
				}}}},
			})
		}
	}

	_, _, _, link := setupWorkTestStack(t, llmHandler)
	shotDir := os.Getenv("DXH_WORK_SHOT_DIR")
	if shotDir == "" {
		shotDir = "/tmp/dxh-work-review"
	}
	_ = os.MkdirAll(shotDir, 0o755)

	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/work-mode.cjs")
	cmd.Env = append(os.Environ(), "DXH_TEST_LINK="+link, "DXH_WORK_SHOT_DIR="+shotDir)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatal(err)
	}
}
