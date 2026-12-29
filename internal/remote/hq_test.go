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
	id      string
	staging chan<- *hqAdapter
}

const releaseHQReply = "I'll review the release checklist and have the agents verify staging and update the release notes."
const stagingReply = "Staging verification finished after the fresh thread."

func (a *hqAdapter) Start(_ context.Context, _ adapter.StartOptions) (string, error) {
	a.events <- core.Event{Type: core.EventSessionReady, SessionID: a.id, Timestamp: time.Now()}
	return a.id, nil
}

func (a *hqAdapter) Prompt(ctx context.Context, text string) error {
	clean := core.StripTopicsPromptPrefix(text)
	switch {
	case strings.Contains(text, "wait for staging") && a.staging != nil:
		a.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning, Timestamp: time.Now()}
		a.staging <- a
		return nil
	case clean == "A short question" && strings.Count(text, "<ADDITIONAL_METADATA>") == 1:
		a.events <- core.Event{Type: core.EventTextDelta, Text: "Short answer.", Timestamp: time.Now()}
		a.events <- core.Event{Type: core.EventTurnDone, Timestamp: time.Now()}
		return nil
	case clean == "Review the release checklist" || clean == "Finish native review":
		status, activity, reply := "running", "Reviewing deployment paths", releaseHQReply
		if clean == "Finish native review" {
			status, activity, reply = "done", "Deployment paths reviewed", "Native review finished."
		}
		a.events <- core.Event{Type: core.EventBackground, Timestamp: time.Now(), Subagents: []core.SubagentInfo{{
			ID: "reviewer", Role: "Native reviewer", Status: status, Activity: activity, UpdatedAt: time.Now(),
		}}}
		a.events <- core.Event{Type: core.EventTextDelta, Text: reply, Timestamp: time.Now()}
		a.events <- core.Event{Type: core.EventTurnDone, Timestamp: time.Now()}
		return nil
	default:
		return a.mockAdapter.Prompt(ctx, text)
	}
}

func hqFixture(t *testing.T, staging chan<- *hqAdapter) (*manager.Manager, string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	old := discover.HarnessInstalledFn()
	discover.SetHarnessInstalledFn(func(h core.Harness) bool { return h == core.HarnessCodex })
	t.Cleanup(func() { discover.SetHarnessInstalledFn(old) })
	m := newTestManagerForRelay(t)
	t.Cleanup(func() { m.Close() })
	var n atomic.Int32
	m.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &hqAdapter{mockAdapter: newMockAdapter(h), id: fmt.Sprintf("sim-%d", n.Add(1)), staging: staging}, nil
	})
	dir := filepath.Join(t.TempDir(), "atlas")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	return m, dir
}

func hqTestThread(t *testing.T, m *manager.Manager, dir, name string) string {
	t.Helper()
	task, err := m.SpawnSession(manager.SpawnRequest{Name: name, Harness: core.HarnessCodex, Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	return task.ID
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
	m, dir := hqFixture(t, nil)
	a := &Agent{mgr: m}
	plain := hqTestThread(t, m, dir, "Q&A")
	legacy := hqTestThread(t, m, dir, "Old chat")
	if err := m.SaveSetting(core.HQRootPrefix+legacy, "1"); err != nil {
		t.Fatal(err)
	}
	root := hqTestThread(t, m, dir, "Project chat")
	child := hqAgent(t, m, root, "Review", "inspect docs", false)
	nested := hqAgent(t, m, child, "Check", "need-approval", true)
	other := hqTestThread(t, m, dir, "Planning")
	otherChild := hqAgent(t, m, other, "Plan", "draft milestones", false)

	sessions, _ := a.buildSessionList()
	want := map[string]string{plain: "", legacy: "", root: root, child: root, nested: root, other: other, otherChild: other}
	for _, s := range sessions {
		owner, ok := want[s.TaskID]
		if !ok || s.HQRoot != owner {
			t.Fatalf("session %s has root %q, want %q", s.Name, s.HQRoot, owner)
		}
		if s.TaskID == nested && (!s.NeedsInput || s.HQClearable) {
			t.Fatal("lost the nested worker's approval")
		}
		delete(want, s.TaskID)
	}
	if len(want) != 0 {
		t.Fatalf("missing sessions: %v", want)
	}
	for _, action := range []string{"clear", "clear_fresh"} {
		if _, err := a.hqAction(ClientEnvelope{Action: action, TaskID: child}); err == nil || !strings.Contains(err.Error(), "top-level") {
			t.Fatalf("%s on a child: %v", action, err)
		}
	}
	for _, action := range []string{"open", "create", "promote"} {
		if _, err := a.hqAction(ClientEnvelope{Action: action, TaskID: plain}); err == nil {
			t.Fatalf("accepted removed action %s", action)
		}
	}
	result, err := a.hqAction(ClientEnvelope{Action: "clear", TaskID: root})
	if err != nil || result.HQCleared[child].IsZero() || !result.HQCleared[nested].IsZero() || !result.HQCleared[otherChild].IsZero() {
		t.Fatalf("clear should only hide the completed worker: %+v, %v", result, err)
	}
	again, err := a.hqAction(ClientEnvelope{Action: "clear", TaskID: root, HQCleared: result.HQCleared})
	if err != nil || len(again.HQCleared) != 0 {
		t.Fatalf("repeated clear should be empty: %+v, %v", again, err)
	}
	found, err := a.hqAction(ClientEnvelope{Action: "history", TaskID: nested, Text: "DOCS"})
	if err != nil || len(found.HQHistory) != 1 || found.HQHistory[0].ID != child {
		t.Fatalf("child could not access thread history: %+v, %v", found, err)
	}

	if err := m.SendPrompt(plain, "Ordinary question"); err != nil {
		t.Fatal(err)
	}
	waitForCondition(t, 4*time.Second, "ordinary answer", func() bool {
		s, _ := m.Snapshot(plain)
		return s.Task.State == core.StateIdle && s.LastAssistant != ""
	})
	cleared, err := a.hqAction(ClientEnvelope{Action: "clear", TaskID: plain})
	if err != nil || len(cleared.HQCleared) != 1 || cleared.HQCleared[plain].IsZero() {
		t.Fatalf("ordinary clear: %+v, %v", cleared, err)
	}
	before, _ := m.Snapshot(plain)
	if len(before.Timeline) < 2 {
		t.Fatal("clear changed the transcript used by Restore")
	}
	fresh, err := a.hqAction(ClientEnvelope{Action: "clear", Text: "--fresh", TaskID: plain, HQCleared: cleared.HQCleared})
	if err != nil || fresh.TaskID == plain || !fresh.HQHasHistory || m.Setting(core.HQRootPrefix+fresh.TaskID) != "" {
		t.Fatalf("ordinary fresh thread: %+v, %v", fresh, err)
	}
	if after, ok := m.Snapshot(fresh.TaskID); !ok || !after.IsEmpty() || after.Task.Name != "Q&A" {
		t.Fatalf("fresh transcript or name: %+v", after)
	}
}

func TestHQRemoteSyncAndActions(t *testing.T) {
	m, dir := hqFixture(t, nil)
	root := hqTestThread(t, m, dir, "Project chat")
	ordinary := hqTestThread(t, m, dir, "Planning")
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
	if got := syncTask(root); got.HQRoot != root || !checkTopic(got, core.HQTopicActive) || got.Task.Name != "Project chat" {
		t.Fatalf("initial HQ topics: %+v", got.HQTopics)
	}
	send(ClientEnvelope{Type: "select_task", TaskID: agent})
	if got := syncTask(agent); got.HQRoot != root || !checkTopic(got, core.HQTopicActive) {
		t.Fatalf("agent HQ topics: %+v", got.HQTopics)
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
		TaskID: ordinary, TopicSlug: "Release", TopicStatus: "PARKED"}, "hq_result")
	if statusResult.TaskID != ordinary || !checkTopic(statusResult, core.HQTopicParked) {
		t.Fatalf("updated topics: %+v", statusResult.HQTopics)
	}
	fresh := reply(ClientEnvelope{Type: "hq", Action: "clear_fresh", ReqID: "fresh", TaskID: root}, "hq_result")
	if fresh.TaskID == "" || fresh.TaskID == root || !checkTopic(fresh, core.HQTopicParked) ||
		fresh.Message != "Fresh thread ready" {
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

	send(ClientEnvelope{Type: "select_task", TaskID: ordinary})
	if got := syncTask(ordinary); got.HQRoot != ordinary || !checkTopic(got, core.HQTopicParked) {
		t.Fatalf("ordinary session missing project topics: %+v", got)
	}
	added := reply(ClientEnvelope{Type: "hq", Action: "topic_add", ReqID: "add", TaskID: ordinary,
		TopicSlug: "Road Map", Title: "Milestone planning"}, "hq_result")
	if added.TaskID != ordinary || len(added.HQTopics) != 2 {
		t.Fatalf("ordinary topic add: %+v", added)
	}
	indexed := reply(ClientEnvelope{Type: "hq", Action: "history", ReqID: "search", TaskID: ordinary, Text: "milest plan"}, "hq_result")
	if len(indexed.HQHits) != 1 {
		t.Fatalf("expected one FTS hit: %+v", indexed)
	}
	linked := indexed.HQHits[0].Topic
	if linked.Slug != "road-map" || linked.Status != core.HQTopicActive || len(linked.TaskIDs) != 1 || linked.TaskIDs[0] != ordinary {
		t.Fatalf("indexed topic was not active and linked: %+v", linked)
	}
	if _, err := m.AddHQEntry(core.HQTopicEntry{ProjectRoot: dir, Summary: "General update"}); err != nil {
		t.Fatal(err)
	}
	waitForClientType(t, conn, "task_update", func(e ClientEnvelope) bool {
		return e.TaskID == ordinary && e.HQRoot == ordinary && e.HQHasHistory && len(e.HQTopics) == 2
	})
	newDir := t.TempDir()
	otherID := hqTestThread(t, m, newDir, "Different project")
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
	send(ClientEnvelope{Type: "select_task", TaskID: otherID})
	other := syncTask(otherID)
	if len(other.HQTopics) != 0 || len(other.ArchivedFolders) != 1 || other.ArchivedFolders[0] != dir {
		t.Fatalf("HQ state leaked topics or lost archived folders: %+v", other)
	}

}

func TestHQRemoteTopicHistory(t *testing.T) {
	m, dir := hqFixture(t, nil)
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
	root := hqTestThread(t, m, dir, "Release")
	old := []hq.Record{{ID: root, Name: "HQ", Request: "Earlier readiness notes", At: time.Now().UTC()}}
	raw, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SaveSetting("hq.history."+root+".1", string(raw)); err != nil {
		t.Fatal(err)
	}
	recent, err := a.hqAction(ClientEnvelope{Action: "history", TaskID: root})
	if err != nil || len(recent.HQHits) != 2 || len(recent.HQHits[0].Entries) != 1 || len(recent.HQHits[1].Entries) != 1 ||
		recent.HQHits[0].Topic.Slug != "release" || recent.HQHits[1].Entries[0].TopicSlug != "" || recent.HQHits[1].Entries[0].Actor != "Main" || len(recent.HQHistory) != 1 {
		t.Fatalf("expected topic, general ledger, and legacy history: %+v, %v", recent, err)
	}
	search, err := a.hqAction(ClientEnvelope{Action: "history", TaskID: root, Text: "check stag"})
	if err != nil || len(search.HQHits) != 1 || len(search.HQHits[0].Entries) != 1 ||
		search.HQHits[0].Entries[0].Kind != "decision" || len(search.HQHistory) != 0 {
		t.Fatalf("expected a prefix search hit from the indexed ledger: %+v, %v", search, err)
	}
	legacy, err := a.hqAction(ClientEnvelope{Action: "history", TaskID: root, Text: "earlier readiness"})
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
	staging := make(chan *hqAdapter, 1)
	m, dir := hqFixture(t, staging)
	root := hqTestThread(t, m, dir, "Project chat")
	hqTestThread(t, m, dir, "Planning chat")
	if _, err := m.SaveNote("", "General note"); err != nil {
		t.Fatal(err)
	}
	done := core.HQTopicDone
	for _, patch := range []core.HQTopicPatch{
		{ProjectRoot: dir, Slug: "office"},
		{ProjectRoot: dir, Slug: "handoff", Status: &done},
	} {
		if _, err := m.UpsertHQTopic(patch); err != nil {
			t.Fatal(err)
		}
	}
	srv := NewServer(ServerConfig{HostToken: "tok", ServePWA: true})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	a, err := StartAgent(m, AgentConfig{ServerURL: ts.URL, HostToken: "tok", DefaultTaskID: root})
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
	browserExited := make(chan struct{})
	var browserErr error
	go func() {
		browserErr = cmd.Wait()
		close(browserExited)
	}()
	defer func() {
		cancel()
		<-browserExited
		t.Log(out.String())
	}()
	waitForBrowserCondition := func(desc string, ready func() bool) {
		t.Helper()
		waitForCondition(t, 35*time.Second, desc, func() bool {
			select {
			case <-browserExited:
				t.Fatalf("browser exited while waiting for %s: %v", desc, browserErr)
			default:
			}
			return ready()
		})
	}
	// The PWA links the topic after checking that the native worker alone opens the panel.
	waitForBrowserCondition("topic linked in the PWA", func() bool {
		_, slug, ok := m.HQTopicForTask(root)
		return ok && slug == "release"
	})
	hqAgent(t, m, root, "Docs <strong>QA</strong>", "check release notes", false)
	build := hqAgent(t, m, root, "Build", "need-approval", true)
	summary, next := "Track release verification", "Run staging checks"
	if _, err := m.UpsertHQTopic(core.HQTopicPatch{
		ProjectRoot: dir, Slug: "release", Summary: &summary, NextStep: &next, LinkTaskIDs: []string{build},
		AddDecisions: []string{"Use the staging environment"}, AddRefs: []string{"docs/release.md"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddHQEntry(core.HQTopicEntry{
		ProjectRoot: dir, TopicSlug: "release", Kind: "milestone", Summary: "Smoke tests passed across the staging environment",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SaveNote(root, "Release note\nCheck the staging dashboard."); err != nil {
		t.Fatal(err)
	}
	if _, err := m.QuickPark(root, "Follow up on staging"); err != nil {
		t.Fatal(err)
	}
	watch, err := m.SpawnSession(manager.SpawnRequest{ParentTaskID: root, Name: "Watch staging", Harness: core.HarnessCodex})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.SendAgentMessageWithSender(ctx, root, "", watch.ID, "wait for staging", false); err != nil {
		t.Fatal(err)
	}
	var worker *hqAdapter
	select {
	case worker = <-staging:
	case <-ctx.Done():
		t.Fatal("worker did not receive the staging request")
	}
	var fresh string
	waitForBrowserCondition("fresh thread with migrated workers", func() bool {
		snap, ok := m.Snapshot(watch.ID)
		_, oldExists := m.Snapshot(root)
		if !ok || oldExists || snap.Task.ParentTaskID == root || snap.Task.ParentTaskID == "" {
			return false
		}
		fresh = snap.Task.ParentTaskID
		return true
	})
	if snap, ok := m.Snapshot(build); !ok || snap.Task.ParentTaskID != fresh || snap.PendingInput == nil {
		t.Fatal("fresh thread lost the worker waiting for approval")
	}
	worker.events <- core.Event{Type: core.EventTextDelta, Text: stagingReply, Timestamp: time.Now()}
	worker.events <- core.Event{Type: core.EventTurnDone, Timestamp: time.Now()}
	<-browserExited
	if browserErr != nil {
		t.Error(browserErr)
	}
}

func TestHQHistorySearchBeyondFirstPage(t *testing.T) {
	m, dir := hqFixture(t, nil)
	a := &Agent{mgr: m}
	root := hqTestThread(t, m, dir, "History")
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
