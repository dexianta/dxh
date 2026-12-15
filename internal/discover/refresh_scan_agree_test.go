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

// claudeBookkeeping is the shape of the rows Claude appends, without timestamps, when a
// session is resumed or its process exits: no message, but the file's mtime moves.
func claudeBookkeeping(t *testing.T) string {
	return claudeLine(t, map[string]any{"type": "last-prompt", "lastPrompt": "pick a colour", "sessionId": "idle1"}) +
		claudeLine(t, map[string]any{"type": "session-owner", "via": "cli"}) +
		claudeLine(t, map[string]any{"type": "api-request-route", "provider": "first-party"}) +
		claudeLine(t, map[string]any{"type": "mode", "mode": "default"}) +
		claudeLine(t, map[string]any{"type": "cost-state", "totalCostUSD": 0.5})
}

// writeIdleClaudeQuestion writes a finished session whose last answer asks the user
// something, followed by resumes' bookkeeping rows written later. It returns the root, the
// transcript path and the answer's time.
func writeIdleClaudeQuestion(t *testing.T, resumes int) (string, string, time.Time) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "-w-proj")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	asked := time.Now().Add(-3 * time.Hour).UTC().Truncate(time.Second)
	body := claudeLine(t, claudeUser("pick a colour for the logo", asked.Add(-time.Minute).Format(time.RFC3339), map[string]any{"cwd": "/w/proj", "sessionId": "idle1"})) +
		claudeLine(t, claudeAssistant("Blue or green would both work. Which one do you want?", asked.Format(time.RFC3339)))
	for range resumes {
		body += claudeBookkeeping(t)
	}
	path := filepath.Join(dir, "idle1.jsonl")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	// Resumed (or reopened) two hours after the answer, and idle since.
	touched := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, touched, touched); err != nil {
		t.Fatal(err)
	}
	return root, path, asked
}

func scanOneClaude(t *testing.T, root string) Session {
	t.Helper()
	list, err := One(context.Background(), core.HarnessClaude, Options{ClaudeRootDir: root})
	if err != nil || len(list) != 1 {
		t.Fatalf("discover: %v, %d sessions", err, len(list))
	}
	return list[0]
}

// TestDiskRefreshAgreesWithClaudeScan: the 5 s disk refresh must report an idle Claude
// session exactly as the catalog scan does. It used to take the file's mtime as UpdatedAt, so
// after every scan an idle session's time jumped from its last message to when Claude last
// touched the file. A question dismissed at one of those times then came back into NEEDS YOU
// at the other, and left it again on the next scan, forever.
func TestDiskRefreshAgreesWithClaudeScan(t *testing.T) {
	root, _, asked := writeIdleClaudeQuestion(t, 1)
	scanned := scanOneClaude(t, root)
	if !scanned.UpdatedAt.Equal(asked) || !scanned.NeedsReply || scanned.Status != "idle" {
		t.Fatalf("scan: updated=%v needsReply=%v status=%s, want the answer's time, a question, idle", scanned.UpdatedAt, scanned.NeedsReply, scanned.Status)
	}

	refreshed, changed := RefreshSessionsFromDisk([]Session{scanned})
	r := refreshed[0]
	if !r.UpdatedAt.Equal(asked) {
		t.Errorf("refresh moved UpdatedAt to %v, want the last message's time %v", r.UpdatedAt, asked)
	}
	if r.NeedsReply != scanned.NeedsReply || r.Status != scanned.Status || r.Summary != scanned.Summary {
		t.Errorf("refresh disagrees with the scan: needsReply %v/%v status %s/%s summary %q/%q",
			r.NeedsReply, scanned.NeedsReply, r.Status, scanned.Status, r.Summary, scanned.Summary)
	}
	if changed {
		t.Errorf("an untouched idle session must not count as changed")
	}

	// Scan, refresh, scan, refresh: the same answer every time.
	for i := range 3 {
		again, changed := RefreshSessionsFromDisk(refreshed)
		if changed || !again[0].UpdatedAt.Equal(asked) || !again[0].NeedsReply {
			t.Fatalf("refresh %d: changed=%v updated=%v needsReply=%v", i, changed, again[0].UpdatedAt, again[0].NeedsReply)
		}
		refreshed, _ = RefreshSessionsFromDisk([]Session{scanOneClaude(t, root)})
	}
}

// TestDiskRefreshFindsAnswerBehindManyResumes: each resume appends a handful of rows, so after
// a few the last answer falls out of the quick peek's 40-line window. The scan (which reads
// further back) still sees the question; the refresh must too, or the session leaves NEEDS
// YOU on every refresh and comes back on every scan.
func TestDiskRefreshFindsAnswerBehindManyResumes(t *testing.T) {
	root, path, _ := writeIdleClaudeQuestion(t, 10)
	if peek := QuickTailPeek(core.HarnessClaude, path); peek.LastAssistant != "" {
		t.Fatalf("fixture: the answer should be outside the quick peek's window, got %q", peek.LastAssistant)
	}
	scanned := scanOneClaude(t, root)
	if !scanned.NeedsReply {
		t.Fatal("scan should see the question")
	}
	refreshed, changed := RefreshSessionsFromDisk([]Session{scanned})
	if !refreshed[0].NeedsReply || refreshed[0].Summary != scanned.Summary || changed {
		t.Fatalf("refresh: needsReply=%v summary=%q changed=%v, want the scan's question %q", refreshed[0].NeedsReply, refreshed[0].Summary, changed, scanned.Summary)
	}
}

// TestDiskRefreshStillSeesNewTurns: agreeing with the scan mustn't freeze the refresh. A new
// prompt and answer appended later move UpdatedAt and replace the question.
func TestDiskRefreshStillSeesNewTurns(t *testing.T) {
	root, path, asked := writeIdleClaudeQuestion(t, 1)
	refreshed, _ := RefreshSessionsFromDisk([]Session{scanOneClaude(t, root)})

	answered := asked.Add(30 * time.Minute)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(claudeLine(t, claudeUser("green please", answered.Add(-time.Minute).Format(time.RFC3339), nil)) +
		claudeLine(t, claudeAssistant("Done: the logo is green now.", answered.Format(time.RFC3339))))
	_ = f.Close()
	later := time.Now().Add(-30 * time.Minute)
	_ = os.Chtimes(path, later, later)

	again, changed := RefreshSessionsFromDisk(refreshed)
	if !changed || !again[0].UpdatedAt.Equal(answered) || again[0].NeedsReply || !strings.Contains(again[0].Summary, "green") {
		t.Fatalf("new turn: changed=%v updated=%v needsReply=%v summary=%q", changed, again[0].UpdatedAt, again[0].NeedsReply, again[0].Summary)
	}
}

// TestDiskRefreshKeepsListedApprovalWait: only the harness's session list can say a session
// is waiting on an approval; its transcript reads as idle. The refresh mustn't overwrite that
// (it would drop out of NEEDS YOU until the next scan put it back), but a session that is
// visibly working again is running.
func TestDiskRefreshKeepsListedApprovalWait(t *testing.T) {
	dir := t.TempDir()
	tr := filepath.Join(dir, "transcript.jsonl")
	body := `{"type":"USER_INPUT","status":"DONE","content":"deploy it"}` + "\n" +
		`{"type":"PLANNER_RESPONSE","status":"DONE","content":"I need your approval to run the deploy."}` + "\n"
	if err := os.WriteFile(tr, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	touched := time.Now().Add(-time.Hour)
	_ = os.Chtimes(tr, touched, touched)
	s := Session{Harness: core.HarnessAgy, SessionID: "a1", Status: "needs_input", Transcript: tr, UpdatedAt: touched.Add(-time.Hour)}

	out, _ := RefreshSessionsFromDisk([]Session{s})
	if out[0].Status != "needs_input" {
		t.Fatalf("status = %q, want the listed needs_input kept", out[0].Status)
	}

	// The session resumes work: a tool call is now running.
	f, _ := os.OpenFile(tr, os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString(`{"type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"run_command"}]}` + "\n")
	_ = f.Close()
	out, _ = RefreshSessionsFromDisk(out)
	if out[0].Status != "running" {
		t.Fatalf("status = %q, want running once it works again", out[0].Status)
	}
}
