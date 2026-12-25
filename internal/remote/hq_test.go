package remote

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/hq"
	"github.com/dexianta/dxh/internal/manager"
)

type hqAdapter struct {
	*mockAdapter
	id string
}

const releaseHQReply = "I'll review the release checklist and have the agents verify staging and update the release notes."

func (a *hqAdapter) Start(_ context.Context, _ adapter.StartOptions) (string, error) {
	a.events <- core.Event{Type: core.EventSessionReady, SessionID: a.id, Timestamp: time.Now()}
	return a.id, nil
}

func (a *hqAdapter) Prompt(ctx context.Context, text string) error {
	switch text {
	case "wait for staging":
		a.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning, Timestamp: time.Now()}
		return nil
	case core.HQPromptPrefix("HQ Topic Index\nNo topics yet.") + "Review the release checklist":
		a.events <- core.Event{Type: core.EventTextDelta, Text: releaseHQReply, Timestamp: time.Now()}
		a.events <- core.Event{Type: core.EventTurnDone, Timestamp: time.Now()}
		return nil
	default:
		return a.mockAdapter.Prompt(ctx, text)
	}
}

func hqFixture(t *testing.T) (*manager.Manager, string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	old := discover.HarnessInstalledFn
	discover.HarnessInstalledFn = func(h core.Harness) bool { return h == core.HarnessCodex }
	t.Cleanup(func() { discover.HarnessInstalledFn = old })
	m := newTestManagerForRelay(t)
	t.Cleanup(func() { m.Close() })
	var n atomic.Int32
	m.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &hqAdapter{newMockAdapter(h), fmt.Sprintf("sim-%d", n.Add(1))}, nil
	})
	dir := filepath.Join(t.TempDir(), "atlas")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	return m, dir
}

func hqAgent(t *testing.T, m *manager.Manager, parent, name, prompt string, approval bool) string {
	t.Helper()
	task, err := m.SpawnSession(manager.SpawnRequest{ParentTaskID: parent, Name: name, Harness: core.HarnessCodex})
	if err != nil {
		t.Fatal(err)
	}
	if approval {
		if err := m.SetPermissionMode(task.ID, core.PermAsk); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.SendPrompt(task.ID, prompt); err != nil {
		t.Fatal(err)
	}
	waitForCondition(t, 4*time.Second, name, func() bool {
		s, _ := m.Snapshot(task.ID)
		if approval {
			return s.PendingInput != nil
		}
		return s.Task.State == core.StateIdle && s.LastAssistant != ""
	})
	return task.ID
}

func TestHQRemoteActions(t *testing.T) {
	m, dir := hqFixture(t)
	a := &Agent{mgr: m}
	regular, err := m.CreateTask("HQ · atlas", core.HarnessCodex, dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, req := range []ClientEnvelope{{Action: "open", Cwd: "relative", Create: true}, {Action: "open", Cwd: dir + "/missing"}, {Action: "history", TaskID: regular.ID}, {Action: "clear", TaskID: regular.ID}} {
		if _, err := a.hqAction(req); err == nil {
			t.Fatalf("invalid request accepted: %v", req.Action)
		}
	}
	var wg sync.WaitGroup
	ids := make([]string, 8)
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := a.hqAction(ClientEnvelope{Action: "open", Cwd: dir})
			if err != nil {
				t.Error(err)
			}
			ids[i] = r.TaskID
		}()
	}
	wg.Wait()
	root := ids[0]
	for _, id := range ids {
		if id == "" || id != root || id == regular.ID {
			t.Fatalf("expected one new HQ: %v", ids)
		}
	}
	if s, _ := m.Snapshot(root); !s.IsEmpty() || s.Task.Name != "HQ · atlas" {
		t.Fatal("opening HQ started a turn or lost its name")
	}
	child := hqAgent(t, m, root, "review", "inspect docs", false)
	nested := hqAgent(t, m, child, "check", "need-approval", true)
	sessions, _ := a.buildSessionList()
	for _, s := range sessions {
		if s.TaskID == regular.ID && (s.HQRoot != "" || s.Name != regular.Name) {
			t.Fatal("changed an ordinary session with a similar name")
		}
		if s.TaskID == root && s.Name != "Main · atlas" {
			t.Fatalf("generated thread title is %q", s.Name)
		}
		if s.TaskID != regular.ID && s.HQRoot != root {
			t.Fatal("missing nested agent")
		}
		if s.TaskID == nested && (!s.NeedsInput || s.HQClearable) {
			t.Fatal("lost approval")
		}
	}
	if _, err := a.hqAction(ClientEnvelope{Action: "clear", TaskID: child}); err == nil {
		t.Fatal("agent cleared HQ")
	}
	result, err := a.hqAction(ClientEnvelope{Action: "clear", TaskID: root})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := result.HQCleared[nested]; ok {
		t.Fatal("hid pending approval")
	}
	if _, ok := result.HQCleared[child]; !ok {
		t.Fatal("idle agent missing")
	}
	again, err := a.hqAction(ClientEnvelope{Action: "clear", TaskID: root, HQCleared: result.HQCleared})
	if err != nil || len(again.HQCleared) != 0 {
		t.Fatal("repeated clear should be empty")
	}
	if _, err := a.hqAction(ClientEnvelope{Action: "promote", TaskID: nested}); err == nil {
		t.Fatal("promoted an HQ agent")
	}
	promoted, err := a.hqAction(ClientEnvelope{Action: "promote", TaskID: regular.ID})
	if err != nil || promoted.TaskID != regular.ID || promoted.HQRoot != regular.ID || promoted.Cwd != dir ||
		promoted.Message != "Topics & sub-agents enabled" || !hq.IsRoot(m, regular.ID) {
		t.Fatalf("promotion failed: %+v, %v", promoted, err)
	}
	created, err := a.hqAction(ClientEnvelope{Action: "create", Cwd: dir, Text: "Planning thread"})
	if err != nil || created.TaskID == "" || created.TaskID == root || created.TaskID == regular.ID || created.Cwd != dir {
		t.Fatalf("could not create another HQ in the project: %+v, %v", created, err)
	}
	snap, ok := m.Snapshot(created.TaskID)
	if !ok || !snap.IsEmpty() || snap.Task.Name != "Planning thread" {
		t.Fatal("new HQ should start with the supplied name and an empty transcript")
	}
	other := hqAgent(t, m, created.TaskID, "Plan", "draft milestones", false)
	sessions, _ = a.buildSessionList()
	want := map[string]string{
		root: root, regular.ID: regular.ID, created.TaskID: created.TaskID,
		nested: root, other: created.TaskID,
	}
	for _, s := range sessions {
		if owner, ok := want[s.TaskID]; ok {
			if s.HQRoot != owner {
				t.Fatalf("session %s has HQ %q, want %q", s.TaskID, s.HQRoot, owner)
			}
			delete(want, s.TaskID)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing HQ sessions: %v", want)
	}
	reopened, err := a.hqAction(ClientEnvelope{Action: "open", TaskID: root})
	if err != nil || reopened.TaskID != root {
		t.Fatalf("could not reopen the selected HQ: %+v, %v", reopened, err)
	}
	separate, err := a.hqAction(ClientEnvelope{Action: "clear", TaskID: created.TaskID})
	if err != nil || separate.HQCleared[other].IsZero() || !separate.HQCleared[child].IsZero() {
		t.Fatalf("clear did not stay within the selected HQ: %+v, %v", separate, err)
	}
	fresh, err := a.hqAction(ClientEnvelope{Action: "clear_fresh", TaskID: created.TaskID})
	if err != nil || fresh.TaskID == created.TaskID || !fresh.HQHasHistory || !hq.IsRoot(m, root) || !hq.IsRoot(m, regular.ID) {
		t.Fatalf("fresh HQ did not preserve the other HQs: %+v, %v", fresh, err)
	}
	if err := m.KillTask(child); err != nil {
		t.Fatal(err)
	}
	found, err := a.hqAction(ClientEnvelope{Action: "history", TaskID: root, Text: "DOCS"})
	if err != nil || len(found.HQHistory) != 1 || found.HQHistory[0].ID != child {
		t.Fatal("lost archived work", err)
	}
}

func TestHQRemoteSyncAndActions(t *testing.T) {
	m, dir := hqFixture(t)
	setup := &Agent{mgr: m}
	opened, err := setup.hqAction(ClientEnvelope{Action: "open", Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	root := opened.TaskID
	ordinary, err := m.CreateTask("Planning", core.HarnessCodex, dir)
	if err != nil {
		t.Fatal(err)
	}
	agent := hqAgent(t, m, root, "Build", "need-approval", true)
	topic := core.HQTopicPatch{ProjectRoot: dir, Slug: "release", LinkTaskIDs: []string{agent}}
	if _, err := m.UpsertHQTopic(topic); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{HostToken: "tok"})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	a, err := StartAgent(m, AgentConfig{ServerURL: ts.URL, HostToken: "tok", DefaultTaskID: root})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Stop()
	waitForCondition(t, 5*time.Second, "registration", func() bool { return a.Status().Connected })
	id, secret := parseShareURL(t, a.Status().ShareURL)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws/client?tunnel="+id, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	send := func(req ClientEnvelope) {
		t.Helper()
		if err := writeWSJSON(ctx, conn, req); err != nil {
			t.Fatal(err)
		}
	}
	reply := func(req ClientEnvelope, kind string) ClientEnvelope {
		t.Helper()
		send(req)
		result := waitForClientType(t, conn, kind, func(e ClientEnvelope) bool { return e.ReqID == req.ReqID })
		if !result.OK {
			t.Fatalf("%s %s: %s", req.Type, req.Action, result.Error)
		}
		return result
	}
	syncTask := func(id string) ClientEnvelope {
		t.Helper()
		return waitForClientType(t, conn, "state_sync", func(e ClientEnvelope) bool { return e.Task != nil && e.Task.ID == id })
	}
	checkTopic := func(msg ClientEnvelope, status core.HQTopicStatus) bool {
		return len(msg.HQTopics) == 1 && msg.HQTopics[0].ProjectRoot == dir && msg.HQTopics[0].Slug == topic.Slug &&
			msg.HQTopics[0].Status == status && len(msg.HQTopics[0].TaskIDs) == 1 && msg.HQTopics[0].TaskIDs[0] == agent
	}
	send(ClientEnvelope{Type: "auth", Token: DeriveRelayAuthToken(secret)})
	if got := syncTask(root); got.HQRoot != root || !checkTopic(got, core.HQTopicActive) || got.Task.Name != "Main · atlas" {
		t.Fatalf("initial HQ topics: %+v", got.HQTopics)
	}
	send(ClientEnvelope{Type: "select_task", TaskID: agent})
	if got := syncTask(agent); got.HQRoot != root || !checkTopic(got, core.HQTopicActive) {
		t.Fatalf("agent HQ topics: %+v", got.HQTopics)
	}
	send(ClientEnvelope{Type: "hq", Action: "promote", ReqID: "promote-agent", TaskID: agent})
	if got := waitForClientType(t, conn, "hq_result", func(e ClientEnvelope) bool { return e.ReqID == "promote-agent" }); got.OK ||
		got.Error != "This session is already a sub-agent. Enable Topics & sub-agents from a main thread." {
		t.Fatalf("unexpected promotion error: %+v", got)
	}
	send(ClientEnvelope{Type: "hq", Action: "history", ReqID: "history-ordinary", TaskID: ordinary.ID})
	if got := waitForClientType(t, conn, "hq_result", func(e ClientEnvelope) bool { return e.ReqID == "history-ordinary" }); got.OK ||
		got.Error != "Open a thread with Topics & sub-agents enabled first" {
		t.Fatalf("unexpected history error: %+v", got)
	}
	blocked := core.HQTopicBlocked
	topic.Status = &blocked
	if _, err := m.UpsertHQTopic(topic); err != nil {
		t.Fatal(err)
	}
	waitForClientType(t, conn, "task_update", func(e ClientEnvelope) bool {
		return e.TaskID == agent && e.HQRoot == root && checkTopic(e, blocked)
	})
	statusResult := reply(ClientEnvelope{Type: "hq", Action: "topic_status", ReqID: "status",
		TaskID: root, TopicSlug: "Release", TopicStatus: "PARKED"}, "hq_result")
	if !checkTopic(statusResult, core.HQTopicParked) {
		t.Fatalf("updated topics: %+v", statusResult.HQTopics)
	}
	fresh := reply(ClientEnvelope{Type: "hq", Action: "clear_fresh", ReqID: "fresh", TaskID: root}, "hq_result")
	if fresh.TaskID == "" || fresh.TaskID == root || !checkTopic(fresh, core.HQTopicParked) ||
		fresh.Message != "Fresh thread ready · Topic index loaded" {
		t.Fatalf("unexpected fresh HQ: %+v", fresh)
	}
	send(ClientEnvelope{Type: "select_task", TaskID: fresh.TaskID})
	got := syncTask(fresh.TaskID)
	if len(got.Task.Timeline) != 0 || !checkTopic(got, core.HQTopicParked) {
		t.Fatalf("unexpected fresh state: %+v", got)
	}
	snap, ok := m.Snapshot(agent)
	if !ok || snap.Task.ParentTaskID != fresh.TaskID || snap.PendingInput == nil {
		t.Fatal("fresh HQ lost the pending agent")
	}

	send(ClientEnvelope{Type: "select_task", TaskID: ordinary.ID})
	if got := syncTask(ordinary.ID); got.HQRoot != "" || len(got.HQTopics) != 0 || got.HQHasHistory {
		t.Fatalf("ordinary session received HQ state: %+v", got)
	}
	if _, err := m.AddHQEntry(core.HQTopicEntry{ProjectRoot: dir, Summary: "General update"}); err != nil {
		t.Fatal(err)
	}
	promoted := reply(ClientEnvelope{Type: "hq", Action: "promote", ReqID: "promote", TaskID: ordinary.ID}, "hq_result")
	if promoted.TaskID != ordinary.ID || promoted.HQRoot != ordinary.ID || !promoted.HQHasHistory || !checkTopic(promoted, core.HQTopicParked) {
		t.Fatalf("unexpected promotion: %+v", promoted)
	}
	waitForClientType(t, conn, "task_update", func(e ClientEnvelope) bool {
		return e.TaskID == ordinary.ID && e.HQRoot == ordinary.ID && e.HQHasHistory && checkTopic(e, core.HQTopicParked)
	})
	send(ClientEnvelope{Type: "select_task", TaskID: ordinary.ID})
	if got := syncTask(ordinary.ID); got.HQRoot != ordinary.ID || !got.HQHasHistory || !checkTopic(got, core.HQTopicParked) {
		t.Fatalf("could not sync promoted HQ: %+v", got)
	}

	newDir := filepath.Join(filepath.Dir(dir), "new", "project")
	created := reply(ClientEnvelope{Type: "hq", Action: "open", ReqID: "create", Cwd: newDir, Create: true}, "hq_result")
	if st, err := os.Stat(newDir); err != nil || !st.IsDir() || created.TaskID == "" || created.Cwd != newDir {
		t.Fatalf("HQ folder was not created: %+v, stat: %v", created, err)
	}
	if !m.ToggleFolderPin(dir) {
		t.Fatal("pinning the original folder failed")
	}
	archive := reply(ClientEnvelope{Type: "toggle_folder_archive", ReqID: "archive", Cwd: filepath.Join(dir, ".claude", "worktrees", "one")}, "action_result")
	if archive.Message != "Archived atlas" {
		t.Fatal(archive.Message)
	}
	waitForClientType(t, conn, "task_update", func(e ClientEnvelope) bool {
		return len(e.ArchivedFolders) == 1 && e.ArchivedFolders[0] == dir && len(e.PinnedFolders) == 0
	})
	send(ClientEnvelope{Type: "select_task", TaskID: created.TaskID})
	other := syncTask(created.TaskID)
	if len(other.HQTopics) != 0 || len(other.ArchivedFolders) != 1 || other.ArchivedFolders[0] != dir {
		t.Fatalf("HQ state leaked topics or lost archived folders: %+v", other)
	}
	reopened := reply(ClientEnvelope{Type: "hq", Action: "open", ReqID: "reopen", TaskID: fresh.TaskID}, "hq_result")
	if reopened.TaskID != fresh.TaskID || !checkTopic(reopened, core.HQTopicParked) {
		t.Fatalf("restored wrong HQ: %+v", reopened)
	}
	waitForClientType(t, conn, "task_update", func(e ClientEnvelope) bool {
		return len(e.ArchivedFolders) == 0 && len(e.PinnedFolders) == 1 && e.PinnedFolders[0] == dir
	})
}

func TestHQRemoteTopicHistory(t *testing.T) {
	m, dir := hqFixture(t)
	a := &Agent{mgr: m}
	summary := "Launch planning, staging checks, and operational readiness"
	if _, err := m.UpsertHQTopic(core.HQTopicPatch{ProjectRoot: dir, Slug: "release", Summary: &summary}); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []core.HQTopicEntry{
		{ProjectRoot: dir, TopicSlug: "release", Kind: "decision", Summary: "Checklist verified against all staging routes"},
		{ProjectRoot: dir, Kind: "clear", Actor: "HQ", Summary: "General update"},
	} {
		if _, err := m.AddHQEntry(entry); err != nil {
			t.Fatal(err)
		}
	}
	root, err := a.hqAction(ClientEnvelope{Action: "open", Cwd: dir})
	if err != nil || len(root.HQTopics) != 1 {
		t.Fatalf("open did not include topics: %+v, %v", root, err)
	}
	old := []hq.Record{{ID: root.TaskID, Name: "HQ", Request: "Earlier readiness notes", At: time.Now().UTC()}}
	raw, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SaveSetting("hq.history."+root.TaskID+".1", string(raw)); err != nil {
		t.Fatal(err)
	}
	recent, err := a.hqAction(ClientEnvelope{Action: "history", TaskID: root.TaskID})
	if err != nil || len(recent.HQHits) != 2 || len(recent.HQHits[0].Entries) != 1 || len(recent.HQHits[1].Entries) != 1 ||
		recent.HQHits[0].Topic.Slug != "release" || recent.HQHits[1].Entries[0].TopicSlug != "" || recent.HQHits[1].Entries[0].Actor != "Main" || len(recent.HQHistory) != 1 {
		t.Fatalf("expected topic, general ledger, and legacy history: %+v, %v", recent, err)
	}
	search, err := a.hqAction(ClientEnvelope{Action: "history", TaskID: root.TaskID, Text: "check stag"})
	if err != nil || len(search.HQHits) != 1 || len(search.HQHits[0].Entries) != 1 ||
		search.HQHits[0].Entries[0].Kind != "decision" || len(search.HQHistory) != 0 {
		t.Fatalf("expected a prefix search hit from the indexed ledger: %+v, %v", search, err)
	}
	legacy, err := a.hqAction(ClientEnvelope{Action: "history", TaskID: root.TaskID, Text: "earlier readiness"})
	if err != nil || len(legacy.HQHits) != 0 || len(legacy.HQHistory) != 1 || legacy.HQHistory[0].Name != "Main" {
		t.Fatalf("expected a legacy-only match: %+v, %v", legacy, err)
	}
}

func TestHQHistoryFitsRemoteFrame(t *testing.T) {
	reply := ClientEnvelope{
		Type: "hq_result", Action: "history", OK: true,
		HQHistory: []hq.Record{{Name: "Main", Request: "Earlier notes"}},
		HQHits: []core.HQSearchHit{{
			Topic: core.HQTopic{Slug: "release"},
			Entries: []core.HQTopicEntry{
				{Summary: "Release checklist"},
				{Summary: "Large result", Details: strings.Repeat("x", 8192)},
			},
		}},
	}
	raw, ok := fitClientPayload(reply, 4096)
	var got ClientEnvelope
	if !ok || json.Unmarshal(raw, &got) != nil || len(got.HQHistory) != 1 || len(got.HQHits) != 1 ||
		len(got.HQHits[0].Entries) != 1 || got.HQHits[0].Entries[0].Summary != "Release checklist" || got.Message == "" {
		t.Fatalf("unexpected fitted history: %+v", got)
	}
	if len(reply.HQHits[0].Entries) != 2 {
		t.Fatal("fitting history changed the source payload")
	}
}

func TestHQBrowser(t *testing.T) {
	if os.Getenv("DXH_DEVICE_BROWSER") != "1" {
		t.Skip("requires Playwright")
	}
	m, dir := hqFixture(t)
	regular, err := m.CreateTask("Project chat", core.HarnessCodex, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.CreateTask("Planning chat", core.HarnessCodex, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SaveNote(regular.ID, "Release note\nCheck the staging dashboard."); err != nil {
		t.Fatal(err)
	}
	if _, err := m.QuickPark(regular.ID, "Follow up on staging"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SaveNote("", "General note"); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{HostToken: "tok", ServePWA: true})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	a, err := StartAgent(m, AgentConfig{ServerURL: ts.URL, HostToken: "tok", DefaultTaskID: regular.ID})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Stop()
	waitForCondition(t, 5*time.Second, "registration", func() bool { return a.Status().Connected })
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/hq.cjs")
	cmd.Env = append(os.Environ(), "DXH_TEST_LINK="+a.Status().ShareURL)
	var out strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cancel()
			_ = cmd.Wait()
		}
		t.Log(out.String())
	}()
	// Simulate HQ spawning agents after receiving its first assignment.
	root := regular.ID
	waitForCondition(t, 14*time.Second, "first HQ turn", func() bool {
		s, _ := m.Snapshot(root)
		return hq.IsRoot(m, root) && s.Task.State == core.StateIdle && strings.Contains(s.LastAssistant, "release checklist")
	})
	s, _ := m.Snapshot(root)
	if s.LastAssistant != releaseHQReply {
		t.Error("HQ missed its instructions")
	}
	hqAgent(t, m, root, "Docs <strong>QA</strong>", "check release notes", false)
	build := hqAgent(t, m, root, "Build", "need-approval", true)
	title, summary, next := "Release readiness", "Track release verification", "Run staging checks"
	if _, err := m.UpsertHQTopic(core.HQTopicPatch{
		ProjectRoot: dir, Slug: "release", Title: &title, Summary: &summary, NextStep: &next, LinkTaskIDs: []string{build},
		AddDecisions: []string{"Use the staging environment"}, AddRefs: []string{"docs/release.md"},
	}); err != nil {
		t.Fatal(err)
	}
	done := core.HQTopicDone
	if _, err := m.UpsertHQTopic(core.HQTopicPatch{ProjectRoot: dir, Slug: "handoff", Status: &done}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddHQEntry(core.HQTopicEntry{
		ProjectRoot: dir, TopicSlug: "release", Kind: "milestone", Summary: "Smoke tests passed across the staging environment",
	}); err != nil {
		t.Fatal(err)
	}
	var releaseHQ string
	waitForCondition(t, 20*time.Second, "second HQ in atlas", func() bool {
		for _, thread := range hq.ProjectHQs(m, dir) {
			if thread.Task.Name == "Release thread" {
				releaseHQ = thread.Task.ID
				return true
			}
		}
		return false
	})
	verify := hqAgent(t, m, releaseHQ, "Verify", "need-approval", true)
	if _, err := m.UpsertHQTopic(core.HQTopicPatch{ProjectRoot: dir, Slug: "release", LinkTaskIDs: []string{verify}}); err != nil {
		t.Fatal(err)
	}
	watch, err := m.SpawnSession(manager.SpawnRequest{ParentTaskID: releaseHQ, Name: "Watch staging", Harness: core.HarnessCodex})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SendPrompt(watch.ID, "wait for staging"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Error(err)
	}
}

func TestHQHistorySearchBeyondFirstPage(t *testing.T) {
	m, dir := hqFixture(t)
	a := &Agent{mgr: m}
	result, err := a.hqAction(ClientEnvelope{Action: "open", Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	root := result.TaskID
	s, _ := m.Snapshot(root)
	at := time.Now().UTC().Add(-time.Hour)
	for i := range 501 {
		s.Timeline = append(s.Timeline, manager.TimelineItem{Kind: "user", Text: fmt.Sprintf("request %03d", i), Timestamp: at.Add(time.Duration(i) * time.Second)})
	}
	if _, err := hq.Clear(m, s, nil, nil); err != nil {
		t.Fatal(err)
	}
	recent, err := a.hqAction(ClientEnvelope{Action: "history", TaskID: root})
	if err != nil || len(recent.HQHistory) != 100 || recent.HQHistory[0].Request != "request 500" || recent.Message == "" {
		t.Fatal("expected 100 newest records and a limit notice", err)
	}
	old, err := a.hqAction(ClientEnvelope{Action: "history", TaskID: root, Text: "Request 000"})
	if err != nil || len(old.HQHistory) != 1 || old.HQHistory[0].Request != "request 000" {
		t.Fatal("oldest entry not searchable", err)
	}
}
