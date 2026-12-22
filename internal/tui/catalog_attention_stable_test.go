package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

// writeIdleQuestionTranscript writes a finished Claude session in root whose last answer asks
// a question, then the timestamp-less rows Claude appends on a later resume, and dates the
// file to that resume. Returns the answer's time.
func writeIdleQuestionTranscript(t *testing.T, root, id, cwd string) time.Time {
	t.Helper()
	dir := filepath.Join(root, "-proj")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	asked := time.Now().Add(-3 * time.Hour).UTC().Truncate(time.Second)
	rows := []map[string]any{
		{"type": "user", "sessionId": id, "cwd": cwd, "timestamp": asked.Add(-time.Minute).Format(time.RFC3339),
			"message": map[string]any{"role": "user", "content": "tidy the release notes"}},
		{"type": "assistant", "sessionId": id, "timestamp": asked.Format(time.RFC3339),
			"message": map[string]any{"role": "assistant", "model": "claude-test", "content": []any{map[string]any{"type": "text", "text": "Tidied. Should I also shorten the changelog?"}}}},
		{"type": "last-prompt", "lastPrompt": "tidy the release notes", "sessionId": id},
		{"type": "session-owner", "via": "cli"},
		{"type": "cost-state", "totalCostUSD": 0.25},
	}
	var body []byte
	for _, r := range rows {
		b, _ := json.Marshal(r)
		body = append(append(body, b...), '\n')
	}
	path := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	resumed := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, resumed, resumed); err != nil {
		t.Fatal(err)
	}
	return asked
}

// TestIdleQuestionAttentionIsStableAcrossRefreshes: the Catalog alternates full provider
// scans with 5 s disk refreshes. For an idle session both must put it in the same group.
// Dismissing a question (space) records the time shown for it; when the refresh showed a
// different time than the scan, the dismissed question jumped back into NEEDS YOU on every
// refresh and out again on every scan.
func TestIdleQuestionAttentionIsStableAcrossRefreshes(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	m := newTestModel(mgr)

	root, cwd := t.TempDir(), t.TempDir()
	writeIdleQuestionTranscript(t, root, "imported", cwd)
	writeIdleQuestionTranscript(t, root, "native", cwd)
	scan := func() []discover.Session {
		list, err := mgr.DiscoverProvider(context.Background(), core.HarnessClaude, discover.Options{ClaudeRootDir: root})
		if err != nil || len(list) != 2 {
			t.Fatalf("scan: %v, %d sessions", err, len(list))
		}
		return list
	}
	sessions := scan()
	for _, s := range sessions {
		if s.SessionID == "imported" {
			if _, err := mgr.ImportSession(context.Background(), s, ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	entry := func(key string) catalogEntry {
		for _, e := range m.catalogEntries() {
			if e.SessionKey == key {
				return e
			}
		}
		t.Fatalf("no catalog entry %s", key)
		return catalogEntry{}
	}

	// A finished session asking something is your turn, after a scan and after a refresh.
	m.discoverRes.Sessions = sessions
	for _, key := range []string{"claude:imported", "claude:native"} {
		if e := entry(key); !e.YourTurn || entryAttention(e) != attnQuestion {
			t.Fatalf("%s after a scan: yourTurn=%v attention=%v, want a question in NEEDS YOU", key, e.YourTurn, entryAttention(e))
		}
	}
	m.discoverRes.Sessions, _ = discover.RefreshSessionsFromDisk(sessions)
	for _, key := range []string{"claude:imported", "claude:native"} {
		if e := entry(key); !e.YourTurn {
			t.Fatalf("%s after a refresh should still be in NEEDS YOU", key)
		}
	}

	// Dismiss both questions right after a scan, as the space key does.
	m.discoverRes.Sessions = scan()
	for _, key := range []string{"claude:imported", "claude:native"} {
		e := entry(key)
		mgr.DismissSessionQuestion(e.SessionKey, e.UpdatedAt)
	}
	for round := range 3 {
		m.discoverRes.Sessions = scan()
		for _, key := range []string{"claude:imported", "claude:native"} {
			if e := entry(key); e.YourTurn {
				t.Fatalf("round %d, %s after a scan: a dismissed question is back in NEEDS YOU", round, key)
			}
		}
		m.discoverRes.Sessions, _ = discover.RefreshSessionsFromDisk(m.discoverRes.Sessions)
		for _, key := range []string{"claude:imported", "claude:native"} {
			if e := entry(key); e.YourTurn {
				t.Fatalf("round %d, %s after a refresh: a dismissed question is back in NEEDS YOU (updated %v)", round, key, e.UpdatedAt)
			}
		}
	}
}

// TestListedApprovalStaysInNeedsYouAcrossRefresh: a native session its harness lists as
// waiting on an approval is your turn, and a disk refresh of its (idle-looking) transcript
// leaves it there.
func TestListedApprovalStaysInNeedsYouAcrossRefresh(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	m := newTestModel(mgr)

	tr := filepath.Join(t.TempDir(), "transcript.jsonl")
	body := `{"type":"USER_INPUT","status":"DONE","content":"deploy it"}` + "\n" +
		`{"type":"PLANNER_RESPONSE","status":"DONE","content":"Waiting for your approval to deploy."}` + "\n"
	if err := os.WriteFile(tr, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	touched := time.Now().Add(-time.Hour)
	_ = os.Chtimes(tr, touched, touched)
	listed := discover.Session{Harness: core.HarnessAgy, SessionID: "wait1", Title: "Deploy", Cwd: t.TempDir(),
		Status: "needs_input", Transcript: tr, UpdatedAt: touched.Add(-time.Hour)}

	for _, sessions := range [][]discover.Session{{listed}, nil} {
		if sessions == nil {
			sessions, _ = discover.RefreshSessionsFromDisk([]discover.Session{listed})
		}
		m.discoverRes.Sessions = sessions
		var found bool
		for _, e := range m.catalogEntries() {
			if e.SessionKey == "agy:wait1" {
				found = true
				if !e.YourTurn || entryAttention(e) != attnApproval {
					t.Fatalf("status %s: yourTurn=%v attention=%v, want an approval in NEEDS YOU", sessions[0].Status, e.YourTurn, entryAttention(e))
				}
			}
		}
		if !found {
			t.Fatal("no catalog entry for the waiting session")
		}
	}
}
