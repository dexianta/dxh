package discover

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

func writeMock(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte("#!/usr/bin/env python3\n"+body), 0o755); err != nil {
		t.Fatalf("write mock: %v", err)
	}
	return p
}

func TestDiscoverAllProvidersAndOrganize(t *testing.T) {
	// Mock agy acp session/list
	mockAgy := writeMock(t, "mock-agy", `
import sys, json
for line in sys.stdin:
    msg = json.loads(line)
    if msg.get("method") == "initialize":
        print(json.dumps({"jsonrpc":"2.0","id":msg["id"],"result":{"protocolVersion":1}}), flush=True)
    elif msg.get("method") == "session/list":
        print(json.dumps({"jsonrpc":"2.0","id":msg["id"],"result":{"sessions":[
            {"sessionId":"agy-1","title":"Refactor auth","cwd":"/repo/api","runState":"RUN_STATE_RUNNING","updatedAt":"2026-11-28T20:00:00Z"}
        ]}}), flush=True)
`)

	// Mock codex app-server thread/list
	mockCodex := writeMock(t, "mock-codex", `
import sys, json
for line in sys.stdin:
    msg = json.loads(line)
    if msg.get("method") == "initialize":
        print(json.dumps({"jsonrpc":"2.0","id":msg["id"],"result":{"userAgent":"mock"}}), flush=True)
    elif msg.get("method") == "thread/list":
        print(json.dumps({"jsonrpc":"2.0","id":msg["id"],"result":{"data":[
            {"id":"codex-1","name":"Fix tests","cwd":"/repo/api","status":{"type":"idle"},"updatedAt":1795890000}
        ]}}), flush=True)
`)

	// Mock ~/.claude/projects/<proj>/<id>.jsonl
	claudeRoot := t.TempDir()
	proj := filepath.Join(claudeRoot, "-repo-web")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	jsonl := `{"type":"user","sessionId":"claude-1","cwd":"/repo/web","message":{"role":"user","content":"Build landing page"}}` + "\n" +
		`{"type":"assistant","sessionId":"claude-1","cwd":"/repo/web","message":{"role":"assistant","content":[{"type":"text","text":"Working on it"}]}}` + "\n" +
		`{"type":"user","sessionId":"claude-1","cwd":"/repo/web","message":{"role":"user","content":"Can we test it on mobile?"}}` + "\n"
	if err := os.WriteFile(filepath.Join(proj, "claude-1.jsonl"), []byte(jsonl), 0o644); err != nil {
		t.Fatalf("write jsonl: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	res := All(ctx, Options{
		AgyBinary:     mockAgy,
		CodexBinary:   mockCodex,
		ClaudeRootDir: claudeRoot,
	})
	if len(res.Errors) > 0 {
		t.Fatalf("unexpected errors: %+v", res.Errors)
	}
	if len(res.Sessions) != 3 {
		t.Fatalf("expected 3 discovered sessions, got %d: %+v", len(res.Sessions), res.Sessions)
	}

	byProv := Organize(res.Sessions, GroupByProvider)
	if len(byProv) != 3 || byProv[0].Label != "agy" || byProv[1].Label != "codex" || byProv[2].Label != "claude" {
		t.Fatalf("unexpected provider groups: %+v", byProv)
	}

	byStatus := Organize(res.Sessions, GroupByStatus)
	if len(byStatus) != 2 || byStatus[0].Label != "running" || byStatus[1].Label != "idle" {
		t.Fatalf("unexpected status groups: %+v", byStatus)
	}

	byFolder := Organize(res.Sessions, GroupByFolder)
	if len(byFolder) != 2 {
		t.Fatalf("expected 2 folder groups (/repo/api and /repo/web), got %d", len(byFolder))
	}

	// Verify Claude history hydration
	var claudeSess Session
	for _, s := range res.Sessions {
		if s.Harness == core.HarnessClaude {
			if s.PromptPreview != "Can we test it on mobile?" {
				t.Fatalf("expected latest Claude prompt, got %q", s.PromptPreview)
			}
			claudeSess = s
		}
	}
	hist := HydrateHistory(ctx, claudeSess, 10)
	if len(hist) != 3 || hist[0].Role != "user" || hist[1].Text != "Working on it" || hist[2].Role != "user" {
		t.Fatalf("unexpected hydrated claude history: %+v", hist)
	}

	// Verify Agy transcript hydration (USER_INPUT + update_steps checklist + PLANNER_RESPONSE with tool_calls & content)
	agyPath := filepath.Join(t.TempDir(), "transcript.jsonl")
	agyJSONL := `{"type":"USER_INPUT","source":"USER_EXPLICIT","content":"Fix the bug","created_at":"2026-11-28T12:00:00Z"}` + "\n" +
		`{"type":"PLANNER_RESPONSE","source":"MODEL","thinking":"Checking auth module","tool_calls":[{"name":"update_steps","args":{"steps":"[{\"status\":\"done\",\"title\":\"Inspect code\"},{\"status\":\"in_progress\",\"title\":\"Run tests\"}]"}},{"name":"run_command","args":{"CommandLine":"go test ./..."}}],"created_at":"2026-11-28T12:00:02Z"}` + "\n" +
		`{"type":"PLANNER_RESPONSE","source":"MODEL","content":"All tests pass now.","created_at":"2026-11-28T12:00:05Z"}` + "\n"
	if err := os.WriteFile(agyPath, []byte(agyJSONL), 0o644); err != nil {
		t.Fatalf("write agy transcript: %v", err)
	}
	agyHist := HydrateHistory(ctx, Session{Harness: core.HarnessAgy, SessionID: "agy-1", Transcript: agyPath}, 10)
	var sawPlan, sawTool, sawAssistant bool
	for _, h := range agyHist {
		if h.Role == "plan" && len(h.Steps) == 2 && h.Steps[0].Status == "done" && h.Steps[1].Status == "in_progress" {
			sawPlan = true
		}
		if h.Role == "tool" && h.ToolName == "run_command" {
			sawTool = true
		}
		if h.Role == "assistant" && h.Text == "All tests pass now." {
			sawAssistant = true
		}
	}
	if !sawPlan || !sawTool || !sawAssistant {
		t.Fatalf("unexpected hydrated agy history (plan=%v tool=%v asst=%v): %+v", sawPlan, sawTool, sawAssistant, agyHist)
	}
}

func TestCleanUserPrompt(t *testing.T) {
	wrapped := "<USER_REQUEST>\nok\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nThe current local time is: 2026-12-01T11:03:37+01:00.\n</ADDITIONAL_METADATA>"
	if got := CleanUserPrompt(wrapped); got != "ok" {
		t.Fatalf("expected 'ok', got %q", got)
	}

	withContext := "<CONTEXT_SUMMARY>old summary</CONTEXT_SUMMARY>\n<USER_REQUEST>\nfix bug\n</USER_REQUEST>\n<ADDITIONAL_METADATA>time</ADDITIONAL_METADATA>"
	if got := CleanUserPrompt(withContext); got != "fix bug" {
		t.Fatalf("expected 'fix bug', got %q", got)
	}

	imgOnly := "<USER_REQUEST>\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nThe user has uploaded 1 image(s):\n- /tmp/a.png\n</ADDITIONAL_METADATA>"
	if got := CleanUserPrompt(imgOnly); got != "▸ 📎 1 image(s)" {
		t.Fatalf("expected '▸ 📎 1 image(s)', got %q", got)
	}

	imgAndText := "<USER_REQUEST>\nmerge into one row\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nThe user has uploaded 1 image(s):\n- /tmp/a.png\n</ADDITIONAL_METADATA>"
	if got := CleanUserPrompt(imgAndText); got != "▸ 📎 1 image(s)\nmerge into one row" {
		t.Fatalf("expected image badge on top of text, got %q", got)
	}

	plain := "regular prompt"
	if got := CleanUserPrompt(plain); got != "regular prompt" {
		t.Fatalf("expected 'regular prompt', got %q", got)
	}
}

func TestStripUserImageBadgeAndNativeUserImageExtraction(t *testing.T) {
	if got := StripUserImageBadge("▸ 📎 1 image(s) (63 KB)\ncheck this"); got != "check this" {
		t.Fatalf("StripUserImageBadge with text = %q", got)
	}
	if got := StripUserImageBadge("▸ 📎 2 image(s)"); got != "" {
		t.Fatalf("StripUserImageBadge image-only = %q", got)
	}
	if got := StripUserImageBadge("regular text"); got != "regular text" {
		t.Fatalf("StripUserImageBadge plain = %q", got)
	}

	// AGY USER_INPUT metadata paths.
	agyLine := `{"type":"USER_INPUT","created_at":"2026-12-28T15:55:40Z","content":"<USER_REQUEST>\nsee screenshot\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nThe user has uploaded 2 image(s):\n- /tmp/a.jpg\n- /tmp/b.png\nYou can embed this image.\n</ADDITIONAL_METADATA>"}`
	agyMsgs := agyHistoryItems([]byte(agyLine))
	if len(agyMsgs) != 1 || len(agyMsgs[0].Images) != 2 || agyMsgs[0].Images[0].Path != "/tmp/a.jpg" || agyMsgs[0].Images[1].Path != "/tmp/b.png" {
		t.Fatalf("unexpected agy user images: %+v", agyMsgs)
	}

	// Claude inline base64 image (image-only prompt must not be dropped!).
	claudeImgOnly := `{"type":"user","timestamp":"2026-12-28T15:55:40Z","message":{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}]}}`
	claudeMsgs := claudeHistoryItems([]byte(claudeImgOnly))
	if len(claudeMsgs) != 1 || claudeMsgs[0].Text != "▸ 📎 1 image(s)" || len(claudeMsgs[0].Images) != 1 || claudeMsgs[0].Images[0].MimeType != "image/png" {
		t.Fatalf("unexpected claude image-only item: %+v", claudeMsgs)
	}

	// Codex localImage + data URI image.
	codexRaw := []byte(`[{"type":"localImage","path":"/tmp/shot.png"},{"type":"image","url":"data:image/jpeg;base64,/9j/4AAQ"},{"type":"text","text":"look here"}]`)
	cTxt, cImgs := extractCodexUserContent(codexRaw)
	if cTxt != "look here" || len(cImgs) != 2 || cImgs[0].Path != "/tmp/shot.png" || cImgs[1].MimeType != "image/jpeg" || len(cImgs[1].Data) == 0 {
		t.Fatalf("unexpected codex user content: txt=%q imgs=%+v", cTxt, cImgs)
	}
}

func TestDiscoverAndProbeAgySubagents(t *testing.T) {
	dir := t.TempDir()
	child1Path := filepath.Join(dir, "child1.jsonl")
	child2Path := filepath.Join(dir, "child2.jsonl")
	child3Path := filepath.Join(dir, "child3.jsonl")

	// Child 1: actively running an edit_file tool call
	child1 := `{"type":"USER_INPUT","content":"Build feature"}` + "\n" +
		`{"type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"edit_file","args":{"Path":"\"/repo/src/agentMessages.ts\""}}]}` + "\n"
	if err := os.WriteFile(child1Path, []byte(child1), 0o644); err != nil {
		t.Fatalf("write child1: %v", err)
	}

	// Child 2: finished with completion content
	child2 := `{"type":"USER_INPUT","content":"Clean up UNFPA"}` + "\n" +
		`{"type":"PLANNER_RESPONSE","status":"DONE","content":"UNFPA cleanup complete with all tests green."}` + "\n"
	if err := os.WriteFile(child2Path, []byte(child2), 0o644); err != nil {
		t.Fatalf("write child2: %v", err)
	}

	// Child 3: spawned then killed via manage_subagents
	if err := os.WriteFile(child3Path, []byte(`{"type":"USER_INPUT","content":"Temp"}`+"\n"), 0o644); err != nil {
		t.Fatalf("write child3: %v", err)
	}

	parentPath := filepath.Join(dir, "parent.jsonl")
	parent := `{"type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"#4 Phase A\"","TypeName":"\"self\""}},{"name":"invoke_subagent","args":{"Role":"\"#5a UNFPA cleanup\"","TypeName":"\"self\""}},{"name":"invoke_subagent","args":{"Role":"\"Temp Worker\"","TypeName":"\"research\""}}]}` + "\n" +
		`{"type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"sub-1\",\"logAbsoluteUri\":\"file://` + child1Path + `\"}"}` + "\n" +
		`{"type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"sub-2\",\"logAbsoluteUri\":\"file://` + child2Path + `\"}"}` + "\n" +
		`{"type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"sub-3\",\"logAbsoluteUri\":\"file://` + child3Path + `\"}"}` + "\n" +
		`{"type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"manage_subagents","args":{"Action":"\"kill\"","ConversationIds":"[\"sub-3\"]"}}]}` + "\n" +
		`{"type":"PLANNER_RESPONSE","status":"DONE","content":"Waiting for #4 and #5a to finish."}` + "\n"
	if err := os.WriteFile(parentPath, []byte(parent), 0o644); err != nil {
		t.Fatalf("write parent: %v", err)
	}

	subs := DiscoverAgySubagents(parentPath)
	if len(subs) != 2 {
		t.Fatalf("expected 2 non-killed subagents, got %d: %+v", len(subs), subs)
	}
	if subs[0].ID != "sub-1" || subs[0].Role != "#4 Phase A" || subs[0].Status != "running" {
		t.Fatalf("unexpected sub[0]: %+v", subs[0])
	}
	if subs[0].Activity != "edit_file agentMessages.ts" {
		t.Fatalf("expected sub[0] activity 'edit_file agentMessages.ts', got %q", subs[0].Activity)
	}
	if subs[1].ID != "sub-2" || subs[1].Role != "#5a UNFPA cleanup" || subs[1].Status != "done" {
		t.Fatalf("unexpected sub[1]: %+v", subs[1])
	}
	if subs[1].Activity == "" {
		t.Fatalf("expected non-empty completion snippet for sub[1]")
	}
}

func TestProbeSessionModelAndSplitEffort(t *testing.T) {
	bm, ef := SplitModelEffort("gemini-4-neon-high", "")
	if bm != "gemini-4-neon" || ef != "high" {
		t.Fatalf("unexpected split: %q / %q", bm, ef)
	}
	bm, ef = SplitModelEffort("gpt-5.4", "xhigh")
	if bm != "gpt-5.4" || ef != "xhigh" {
		t.Fatalf("unexpected split: %q / %q", bm, ef)
	}
	bm, ef = SplitModelEffort("gemini-4-neon-high", "high")
	if bm != "gemini-4-neon" || ef != "high" {
		t.Fatalf("expected no duplicated effort tier, got %q / %q", bm, ef)
	}

	dir := t.TempDir()
	agyTr := filepath.Join(dir, "agy.jsonl")
	if err := os.WriteFile(agyTr, []byte(`{"type":"PLANNER_RESPONSE","model":"gemini-4-neon-high","content":"hi"}`+"\n"), 0o644); err != nil {
		t.Fatalf("write agy: %v", err)
	}
	if m, _ := ProbeSessionModelEffort(core.HarnessAgy, agyTr); m != "gemini-4-neon-high" {
		t.Fatalf("expected gemini-4-neon-high, got %q", m)
	}

	claudeTr := filepath.Join(dir, "claude.jsonl")
	if err := os.WriteFile(claudeTr, []byte(`{"type":"assistant","message":{"model":"claude-opus-4-6","content":[{"type":"text","text":"ok"}]}}`+"\n"), 0o644); err != nil {
		t.Fatalf("write claude: %v", err)
	}
	if m, _ := ProbeSessionModelEffort(core.HarnessClaude, claudeTr); m != "claude-opus-4-6" {
		t.Fatalf("expected claude-opus-4-6, got %q", m)
	}
}

func TestRefreshSessionsFromDiskDetectsCompletionAndQuestion(t *testing.T) {
	dir := t.TempDir()
	tr := filepath.Join(dir, "transcript.jsonl")

	// Start with an active turn (USER_INPUT at tail).
	if err := os.WriteFile(tr, []byte(`{"type":"USER_INPUT","content":"<USER_REQUEST>check save mode</USER_REQUEST>","created_at":"2026-12-02T10:00:00Z"}`+"\n"), 0o644); err != nil {
		t.Fatalf("write initial transcript: %v", err)
	}

	sessions := []Session{{
		Harness:    core.HarnessAgy,
		SessionID:  "agy-live-1",
		Title:      "UI fixes",
		Cwd:        "/repo/webapp",
		Status:     "running",
		Transcript: tr,
		UpdatedAt:  time.Now().Add(-5 * time.Second),
	}}

	// Append a finished assistant reply ending with a question for the user.
	f, err := os.OpenFile(tr, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("open transcript: %v", err)
	}
	_, _ = f.WriteString(`{"type":"PLANNER_RESPONSE","status":"DONE","model":"gemini-4-neon-high","content":"Ready to implement. Should we toggle in Page settings or per Supertable?","created_at":"` + time.Now().UTC().Format(time.RFC3339) + `"}` + "\n")
	_ = f.Close()

	updated, changed := RefreshSessionsFromDisk(sessions)
	if !changed || len(updated) != 1 {
		t.Fatalf("expected RefreshSessionsFromDisk to detect transition, changed=%v updated=%+v", changed, updated)
	}
	if updated[0].Status != "idle" || !updated[0].NeedsReply {
		t.Fatalf("expected status=idle + NeedsReply=true, got status=%q needsReply=%v", updated[0].Status, updated[0].NeedsReply)
	}
	if !strings.Contains(updated[0].Summary, "Page settings or per Supertable?") {
		t.Fatalf("expected trailing question in summary, got %q", updated[0].Summary)
	}
	if updated[0].PromptPreview != "check save mode" {
		t.Fatalf("expected refreshed Agy prompt preview, got %q", updated[0].PromptPreview)
	}
}

func TestParseAgyModelsOutputAndResolveEffort(t *testing.T) {
	raw := `Fetching available models...
gemini-4-neon-high	Gemini 4 Neon (High)
gemini-4-neon-xhigh	Gemini 4 Neon (XHigh)
gemini-4-neon-medium	Gemini 4 Neon (Medium)
gemini-4-neon-low	Gemini 4 Neon (Low)
gemini-4-carbon-medium	Gemini 4 Carbon (Medium)
gemini-4-carbon-high	Gemini 4 Carbon (High)
gemini-pro-orchestrator	Orchestrator (Carbon)
`
	models, ok := ParseAgyModelsOutput(raw)
	if !ok {
		t.Fatalf("expected ParseAgyModelsOutput to succeed")
	}
	if len(models) != 3 {
		t.Fatalf("expected 3 grouped model families (neon, carbon, orchestrator), got %d: %+v", len(models), models)
	}

	neon := models[0]
	if neon.ID != "gemini-4-neon" || neon.Label != "Gemini 4 Neon" || !neon.CombineEffort || neon.DefaultEffort != "high" {
		t.Fatalf("unexpected neon option: %+v", neon)
	}
	if got := strings.Join(neon.Efforts, ","); got != "low,medium,high,xhigh" {
		t.Fatalf("expected exact sorted neon efforts, got %q", got)
	}
	if rm, re := neon.ResolveModelEffort("xhigh"); rm != "gemini-4-neon-xhigh" || re != "" {
		t.Fatalf("expected combined agy model ID, got (%q, %q)", rm, re)
	}

	carbon := models[1]
	if carbon.ID != "gemini-4-carbon" || carbon.DefaultEffort != "medium" || strings.Join(carbon.Efforts, ",") != "medium,high" {
		t.Fatalf("unexpected carbon option: %+v", carbon)
	}

	orch := models[2]
	if orch.ID != "gemini-pro-orchestrator" || orch.CombineEffort || len(orch.Efforts) != 0 {
		t.Fatalf("expected effort-free orchestrator option, got %+v", orch)
	}
	if rm, re := orch.ResolveModelEffort("high"); rm != "gemini-pro-orchestrator" || re != "" {
		t.Fatalf("expected orchestrator to drop effort, got (%q, %q)", rm, re)
	}
}

func TestQuickTailPeekDoesNotPairNewPromptWithPreviousAnswer(t *testing.T) {
	dir := t.TempDir()
	tr := filepath.Join(dir, "transcript.jsonl")
	doc := strings.Join([]string{
		`{"type":"USER_INPUT","content":"<USER_REQUEST>check commit author</USER_REQUEST>"}`,
		`{"type":"PLANNER_RESPONSE","status":"DONE","content":"Confirmed no private email. Want anything else?"}`,
		`{"type":"USER_INPUT","content":"<USER_REQUEST>can we add a /update command?</USER_REQUEST>"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(tr, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}

	peek := QuickTailPeek(core.HarnessAgy, tr)
	if peek.LastUser != "can we add a /update command?" {
		t.Fatalf("expected latest user prompt, got %q", peek.LastUser)
	}
	if peek.LastAssistant != "" {
		t.Fatalf("expected LastAssistant cleared for unanswered new user prompt, got %q", peek.LastAssistant)
	}
	if peek.NeedsReply {
		t.Fatalf("expected NeedsReply=false once user has already sent a new prompt")
	}
}

func TestQuickTailPeekCodexUserPrompt(t *testing.T) {
	tr := filepath.Join(t.TempDir(), "rollout.jsonl")
	doc := strings.Join([]string{
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Previous prompt"}]}}`,
		`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Previous answer"}]}}`,
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Latest question?"}]}}`,
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>metadata</environment_context>"}]}}`,
	}, "\n")
	if err := os.WriteFile(tr, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	peek := QuickTailPeek(core.HarnessCodex, tr)
	if peek.LastUser != "Latest question?" || peek.LastAssistant != "" {
		t.Fatalf("expected latest user question without the prior answer, got %+v", peek)
	}
}
