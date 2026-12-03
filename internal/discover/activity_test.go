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

func TestProbeTranscriptActivityAgyLLMWaitAndCompaction(t *testing.T) {
	dir := t.TempDir()

	// 1. SYSTEM_MESSAGE (status: DONE) at tail while waiting for LLM response -> MUST stay active!
	trSys := filepath.Join(dir, "sys.jsonl")
	content := strings.Join([]string{
		`{"type":"USER_INPUT","status":"DONE","content":"run checks"}`,
		`{"type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"run_command"}]}`,
		`{"type":"GENERIC","status":"DONE","content":"Command exited with code 0"}`,
		`{"type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>reminder</SYSTEM_MESSAGE>"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(trSys, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if active, note := ProbeTranscriptActivity(core.HarnessAgy, trSys); !active {
		t.Fatalf("expected SYSTEM_MESSAGE tail to stay active while waiting for LLM, got active=false note=%q", note)
	}

	// 2. CHECKPOINT (status: DONE) at tail during context compaction -> MUST stay active!
	trCkpt := filepath.Join(dir, "ckpt.jsonl")
	if err := os.WriteFile(trCkpt, []byte(`{"type":"CHECKPOINT","status":"DONE","content":"# Resuming from a compaction"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if active, note := ProbeTranscriptActivity(core.HarnessAgy, trCkpt); !active {
		t.Fatalf("expected CHECKPOINT tail to stay active while waiting for LLM, got active=false note=%q", note)
	}

	// 3. Long-running tool call (5m old, > old 3m cutoff) -> MUST still stay active!
	trLong := filepath.Join(dir, "long.jsonl")
	if err := os.WriteFile(trLong, []byte(`{"type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"run_command"}]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fiveMinAgo := time.Now().Add(-5 * time.Minute)
	if err := os.Chtimes(trLong, fiveMinAgo, fiveMinAgo); err != nil {
		t.Fatal(err)
	}
	if active, note := ProbeTranscriptActivity(core.HarnessAgy, trLong); !active || !strings.Contains(note, "run_command") {
		t.Fatalf("expected 5m-old tool_call to remain active, got active=%v note=%q", active, note)
	}

	// Same tool_call older than toolExecStaleAfter (16m) -> treated as idle/abandoned.
	sixteenMinAgo := time.Now().Add(-16 * time.Minute)
	if err := os.Chtimes(trLong, sixteenMinAgo, sixteenMinAgo); err != nil {
		t.Fatal(err)
	}
	if active, _ := ProbeTranscriptActivity(core.HarnessAgy, trLong); active {
		t.Fatalf("expected 16m-old untouched tool_call to time out to idle")
	}
}

func TestProbeTranscriptActivityAgyBackgroundTasks(t *testing.T) {
	dir := t.TempDir()

	// 1. Non-daemon background run_command + parent PLANNER_RESPONSE ("I'll report back") -> stays WORKING!
	trBg := filepath.Join(dir, "bg.jsonl")
	bgStart := strings.Join([]string{
		`{"type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"run_command","args":{"CommandLine":"go test -race ./...","IsDaemon":false}}]}`,
		`{"type":"GENERIC","status":"RUNNING","content":"Created At: 2026-12-02T18:00:00+01:00\nTool is running as a background task with task id: conv-1/task-6795\nTask Description: go test -race ./...\nTask logs are available at: file:///tmp/nonexistent.log"}`,
		`{"type":"PLANNER_RESPONSE","status":"DONE","content":"Running the full smoke suite (task-6795) — I'll report back when it finishes."}`,
	}, "\n") + "\n"
	if err := os.WriteFile(trBg, []byte(bgStart), 0o644); err != nil {
		t.Fatal(err)
	}
	if active, note := ProbeTranscriptActivity(core.HarnessAgy, trBg); !active || !strings.Contains(note, "Bg · go test -race") {
		t.Fatalf("expected pending background task to keep session WORKING, got active=%v note=%q", active, note)
	}
	bgTasks := DiscoverAgyBgTasks(trBg)
	if len(bgTasks) != 1 || bgTasks[0].Command != "go test -race ./..." {
		t.Fatalf("expected DiscoverAgyBgTasks to return 1 running task, got %+v", bgTasks)
	}

	// 1b. manage_task status reporting Status: RUNNING (even with "Command exited with code" in log output)
	//     must NOT falsely clear the pending background task!
	bgStatusRunning := bgStart + strings.Join([]string{
		`{"type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"manage_task","args":{"Action":"status","TaskId":"conv-1/task-6795"}}]}`,
		`{"type":"GENERIC","status":"DONE","content":"Task conv-1/task-6795 Status: RUNNING\nRecent output: sub-step command exited with code 0, continuing..."}`,
		`{"type":"PLANNER_RESPONSE","status":"DONE","content":"Still running full suite."}`,
	}, "\n") + "\n"
	if err := os.WriteFile(trBg, []byte(bgStatusRunning), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := DiscoverAgyBgTasks(trBg); len(got) != 1 {
		t.Fatalf("expected manage_task status RUNNING to keep bg task active, got %+v", got)
	}

	// 2. Once completion SYSTEM_MESSAGE + final PLANNER_RESPONSE arrive -> transitions cleanly to idle!
	bgDone := bgStart + strings.Join([]string{
		`{"type":"SYSTEM_MESSAGE","status":"DONE","content":"[Message] sender=conv-1/task-6795 content=Task id \"conv-1/task-6795\" finished with result:\nCommand exited with code 0."}`,
		`{"type":"PLANNER_RESPONSE","status":"DONE","content":"All smoke tests passed!"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(trBg, []byte(bgDone), 0o644); err != nil {
		t.Fatal(err)
	}
	if active, note := ProbeTranscriptActivity(core.HarnessAgy, trBg); active {
		t.Fatalf("expected completed background task + final reply to be idle, got active=true note=%q", note)
	}

	// 3. Killed background task via manage_task -> transitions cleanly to idle!
	trKill := filepath.Join(dir, "bg_kill.jsonl")
	bgKill := bgStart + strings.Join([]string{
		`{"type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"manage_task","args":{"Action":"kill","TaskId":"conv-1/task-6795"}}]}`,
		`{"type":"GENERIC","status":"DONE","content":"Killed task conv-1/task-6795"}`,
		`{"type":"PLANNER_RESPONSE","status":"DONE","content":"Stopped the smoke suite."}`,
	}, "\n") + "\n"
	if err := os.WriteFile(trKill, []byte(bgKill), 0o644); err != nil {
		t.Fatal(err)
	}
	if active, note := ProbeTranscriptActivity(core.HarnessAgy, trKill); active {
		t.Fatalf("expected killed background task to be idle, got active=true note=%q", note)
	}

	// 4. Daemon run_command (IsDaemon: true, e.g. dev server) -> must NOT pin session in WORKING forever!
	trDaemon := filepath.Join(dir, "daemon.jsonl")
	daemonDoc := strings.Join([]string{
		`{"type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"run_command","args":{"CommandLine":"npm run dev","IsDaemon":true}}]}`,
		`{"type":"GENERIC","status":"RUNNING","content":"Tool is running as a background task with task id: conv-1/task-99\nTask Description: npm run dev"}`,
		`{"type":"PLANNER_RESPONSE","status":"DONE","content":"Dev server is running on localhost:3000."}`,
	}, "\n") + "\n"
	if err := os.WriteFile(trDaemon, []byte(daemonDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	if active, note := ProbeTranscriptActivity(core.HarnessAgy, trDaemon); active {
		t.Fatalf("expected IsDaemon background server NOT to pin session in WORKING, got active=true note=%q", note)
	}

	// 5. Server restart notice clears all previously running background tasks immediately.
	trRestart := filepath.Join(dir, "bg_restart.jsonl")
	bgRestart := bgStart + strings.Join([]string{
		`{"type":"SYSTEM_MESSAGE","status":"DONE","content":"[Notice] All your subagents and background tasks have been stopped due to server restart."}`,
		`{"type":"PLANNER_RESPONSE","status":"DONE","content":"Everything is done and idle."}`,
	}, "\n") + "\n"
	if err := os.WriteFile(trRestart, []byte(bgRestart), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := DiscoverAgyBgTasks(trRestart); len(got) != 0 {
		t.Fatalf("expected server restart notice to clear pending bg tasks, got %+v", got)
	}
	if active, note := ProbeTranscriptActivity(core.HarnessAgy, trRestart); active {
		t.Fatalf("expected session idle after server restart + reply, got active=true note=%q", note)
	}

	// 6. Fired schedule timer (SYSTEM_MESSAGE with sender=<taskID> and prompt content, no "finished with result")
	//    clears the pending timer immediately!
	trTimer := filepath.Join(dir, "bg_timer.jsonl")
	timerDoc := strings.Join([]string{
		`{"type":"GENERIC","status":"RUNNING","content":"Tool is running as a background task with task id: conv-1/task-42\nTask Description: Timer: 4m, Prompt: Check RefCI run"}`,
		`{"type":"PLANNER_RESPONSE","status":"DONE","content":"Scheduled a 4m timer to check RefCI."}`,
		`{"type":"SYSTEM_MESSAGE","status":"DONE","content":"[Message] timestamp=2026-12-02T22:00:00Z sender=conv-1/task-42 priority=MESSAGE_PRIORITY_HIGH content=Check RefCI run"}`,
		`{"type":"PLANNER_RESPONSE","status":"DONE","content":"v0.146.1 is live and verified!"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(trTimer, []byte(timerDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := DiscoverAgyBgTasks(trTimer); len(got) != 0 {
		t.Fatalf("expected fired timer SYSTEM_MESSAGE (sender=conv-1/task-42) to clear pending timer, got %+v", got)
	}

	// 7. Long explicit timer (e.g. Timer: 1h) stays active even after 35 minutes of transcript silence
	//    (exceeding the default 20m shell-command cutoff), while expiring cleanly after 1h+5m.
	trLongTimer := filepath.Join(dir, "bg_long_timer.jsonl")
	longTimerDoc := strings.Join([]string{
		`{"type":"GENERIC","status":"RUNNING","content":"Tool is running as a background task with task id: conv-1/task-88\nTask Description: Timer: 1h, Prompt: Check nightly build"}`,
		`{"type":"PLANNER_RESPONSE","status":"DONE","content":"Scheduled a 1h timer to check the build."}`,
	}, "\n") + "\n"
	if err := os.WriteFile(trLongTimer, []byte(longTimerDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	thirtyFiveMinAgo := time.Now().Add(-35 * time.Minute)
	_ = os.Chtimes(trLongTimer, thirtyFiveMinAgo, thirtyFiveMinAgo)
	if got := DiscoverAgyBgTasks(trLongTimer); len(got) != 1 || !strings.Contains(got[0].Command, "Timer: 1h") {
		t.Fatalf("expected 1h timer untouched for 35m to remain active, got %+v", got)
	}
	if active, note := ProbeTranscriptActivity(core.HarnessAgy, trLongTimer); !active || !strings.Contains(note, "Timer: 1h") {
		t.Fatalf("expected ProbeTranscriptActivity to keep 1h timer active at 35m, got active=%v note=%q", active, note)
	}
	twoHoursAgo := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(trLongTimer, twoHoursAgo, twoHoursAgo)
	if got := DiscoverAgyBgTasks(trLongTimer); len(got) != 0 {
		t.Fatalf("expected 1h timer untouched for 2h to expire cleanly, got %+v", got)
	}

	// 8. Code inspection output (read_file / grep quoting the marker string in Go source/comments)
	//    must NEVER produce phantom background tasks like `"` or `...")`!
	trCode := filepath.Join(dir, "bg_code_quote.jsonl")
	codeDoc := strings.Join([]string{
		`{"type":"GENERIC","status":"DONE","content":"Showing lines 200-220 of 606\n207: // run_command tasks (\"Tool is running as a background task with task id: ...\")\n208: const marker = \"Tool is running as a background task with task id:\""}`,
		`{"type":"GENERIC","status":"DONE","content":"Command exited with code 0.\n\nCommand output:\nactivity.go:380: const marker = \"Tool is running as a background task with task id:\""}`,
	}, "\n") + "\n"
	if err := os.WriteFile(trCode, []byte(codeDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := DiscoverAgyBgTasks(trCode); len(got) != 0 {
		t.Fatalf("expected source-code quotes of marker to produce 0 bg tasks, got %+v", got)
	}

	// 9. Recurring cron job stays active after firing a tick, and clears cleanly when killed.
	trCron := filepath.Join(dir, "bg_cron.jsonl")
	cronDoc := strings.Join([]string{
		`{"type":"GENERIC","status":"RUNNING","content":"Tool is running as a background task with task id: conv-1/task-cron1\nTask Description: Cron: */5 * * * *, Prompt: Poll build"}`,
		`{"type":"PLANNER_RESPONSE","status":"DONE","content":"Scheduled recurring 5m cron."}`,
		`{"type":"SYSTEM_MESSAGE","status":"DONE","content":"[Message] sender=conv-1/task-cron1 content=Poll build"}`,
		`{"type":"PLANNER_RESPONSE","status":"DONE","content":"Tick 1 checked — still building."}`,
	}, "\n") + "\n"
	if err := os.WriteFile(trCron, []byte(cronDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := DiscoverAgyBgTasks(trCron); len(got) != 1 || !strings.Contains(got[0].Command, "Cron:") {
		t.Fatalf("expected recurring cron to stay active after firing tick 1, got %+v", got)
	}
	cronKilled := cronDoc + `{"type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"manage_task","args":{"Action":"kill","TaskId":"conv-1/task-cron1"}}]}` + "\n"
	if err := os.WriteFile(trCron, []byte(cronKilled), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := DiscoverAgyBgTasks(trCron); len(got) != 0 {
		t.Fatalf("expected killed cron to clear cleanly, got %+v", got)
	}

	// 10. Pending background task survives 85 intervening tool lines (past old 48-64 line cutoff).
	trDeep := filepath.Join(dir, "bg_deep.jsonl")
	var deepLines []string
	deepLines = append(deepLines, `{"type":"GENERIC","status":"RUNNING","content":"Tool is running as a background task with task id: conv-1/task-deep\nTask Description: Timer: 15m, Prompt: Check canary"}`)
	for i := 0; i < 85; i++ {
		deepLines = append(deepLines, `{"type":"GENERIC","status":"DONE","content":"read ok"}`)
	}
	deepLines = append(deepLines, `{"type":"PLANNER_RESPONSE","status":"DONE","content":"Done checking files, still waiting on canary timer."}`)
	if err := os.WriteFile(trDeep, []byte(strings.Join(deepLines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := DiscoverAgyBgTasks(trDeep); len(got) != 1 || got[0].ID != "conv-1/task-deep" {
		t.Fatalf("expected bg timer to remain visible after 85 intervening lines, got %+v", got)
	}
	if active, note := ProbeTranscriptActivity(core.HarnessAgy, trDeep); !active || !strings.Contains(note, "Timer: 15m") {
		t.Fatalf("expected ProbeTranscriptActivity to find bg timer after 85 intervening lines, got active=%v note=%q", active, note)
	}
}

func TestDiscoverAgySubagentRevivedBySendMessage(t *testing.T) {
	dir := t.TempDir()
	childTr := filepath.Join(dir, "child.jsonl")
	childDoc := `{"type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"run_command","args":{"CommandLine":"\"make test-mljob\""}}]}` + "\n"
	if err := os.WriteFile(childTr, []byte(childDoc), 0o644); err != nil {
		t.Fatal(err)
	}

	parentTr := filepath.Join(dir, "parent.jsonl")
	parentDoc := strings.Join([]string{
		`{"type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"ML Engineer\"","TypeName":"\"self\""}}]}`,
		`{"type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"sub-ml-1\",\"logAbsoluteUri\":\"file://` + childTr + `\"}"}`,
		`{"type":"SYSTEM_MESSAGE","status":"DONE","content":"[Notice] All your subagents and background tasks have been stopped due to user force cancellation. If you want a subagent to continue working, it needs to be revived by sending it a new message."}`,
		`{"type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"send_message","args":{"Recipient":"\"sub-ml-1\"","Message":"\"Continue right where you left off\""}}]}`,
	}, "\n") + "\n"
	if err := os.WriteFile(parentTr, []byte(parentDoc), 0o644); err != nil {
		t.Fatal(err)
	}

	subs := DiscoverAgySubagents(parentTr)
	if len(subs) != 1 || subs[0].ID != "sub-ml-1" || subs[0].Role != "ML Engineer" || subs[0].Status != "running" {
		t.Fatalf("expected revived subagent sub-ml-1 to be discovered and running, got %+v", subs)
	}
}

func TestProbeCodexTranscriptActivityAndMissingBinaries(t *testing.T) {
	dir := t.TempDir()

	// 1. Completed Codex rollout -> idle immediately (0s linger).
	doneFile := filepath.Join(dir, "codex_done.jsonl")
	doneDoc := strings.Join([]string{
		`{"type":"response_item","payload":{"type":"message","role":"user"}}`,
		`{"type":"response_item","payload":{"type":"message","role":"assistant"}}`,
		`{"type":"event_msg","payload":{"type":"token_count"}}`,
		`{"type":"event_msg","payload":{"type":"task_complete"}}`,
		`{"type":"event_msg","payload":{"type":"thread_settings_applied"}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(doneFile, []byte(doneDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	if active, note := ProbeTranscriptActivity(core.HarnessCodex, doneFile); active {
		t.Fatalf("expected completed Codex rollout to be idle immediately, got active=true note=%q", note)
	}

	// 2. Active Codex tool call -> stays WORKING with tool name even past 30s!
	toolFile := filepath.Join(dir, "codex_tool.jsonl")
	toolDoc := strings.Join([]string{
		`{"type":"response_item","payload":{"type":"reasoning"}}`,
		`{"type":"response_item","payload":{"type":"custom_tool_call","name":"exec"}}`,
		`{"type":"event_msg","payload":{"type":"token_count"}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(toolFile, []byte(toolDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	twoMinAgo := time.Now().Add(-2 * time.Minute)
	_ = os.Chtimes(toolFile, twoMinAgo, twoMinAgo)
	if active, note := ProbeTranscriptActivity(core.HarnessCodex, toolFile); !active || note != "External · exec" {
		t.Fatalf("expected 2m-old Codex exec tool call active, got active=%v note=%q", active, note)
	}

	// 3. Active Codex waiting on LLM after tool output -> WORKING (External · thinking…).
	waitFile := filepath.Join(dir, "codex_wait.jsonl")
	waitDoc := strings.Join([]string{
		`{"type":"response_item","payload":{"type":"custom_tool_call","name":"exec"}}`,
		`{"type":"response_item","payload":{"type":"custom_tool_call_output"}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(waitFile, []byte(waitDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	if active, note := ProbeTranscriptActivity(core.HarnessCodex, waitFile); !active || note != "External · thinking…" {
		t.Fatalf("expected Codex post-tool LLM wait active, got active=%v note=%q", active, note)
	}

	// 4. Missing binaries return (nil, nil) gracefully with zero error noise.
	ctx := context.Background()
	for _, h := range []core.Harness{core.HarnessAgy, core.HarnessCodex} {
		list, err := One(ctx, h, Options{
			AgyBinary:   filepath.Join(dir, "no-such-agy"),
			CodexBinary: filepath.Join(dir, "no-such-codex"),
		})
		if err != nil || len(list) != 0 {
			t.Fatalf("expected missing %s binary to return (nil, nil), got list=%d err=%v", h, len(list), err)
		}
	}

	// 5. MaxAge skips old Claude session files without loading them.
	claudeRoot := filepath.Join(dir, "claude_projects")
	projDir := filepath.Join(claudeRoot, "-repo-demo")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	freshClaude := filepath.Join(projDir, "fresh-id.jsonl")
	oldClaude := filepath.Join(projDir, "old-id.jsonl")
	sampleLine := `{"type":"user","cwd":"/repo/demo","message":{"role":"user","content":"hello"}}` + "\n"
	if err := os.WriteFile(freshClaude, []byte(sampleLine), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldClaude, []byte(sampleLine), 0o644); err != nil {
		t.Fatal(err)
	}
	fiveDaysAgo := time.Now().Add(-5 * 24 * time.Hour)
	_ = os.Chtimes(oldClaude, fiveDaysAgo, fiveDaysAgo)

	recentOnly, err := One(ctx, core.HarnessClaude, Options{ClaudeRootDir: claudeRoot, MaxAge: 72 * time.Hour})
	if err != nil || len(recentOnly) != 1 || recentOnly[0].SessionID != "fresh-id" {
		t.Fatalf("expected MaxAge=72h to load only fresh-id, got %+v err=%v", recentOnly, err)
	}
	allClaude, err := One(ctx, core.HarnessClaude, Options{ClaudeRootDir: claudeRoot})
	if err != nil || len(allClaude) != 2 {
		t.Fatalf("expected MaxAge=0 to load both sessions, got %+v err=%v", allClaude, err)
	}
}
