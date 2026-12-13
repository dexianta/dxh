package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

func TestPeerCRUDAndTokenLookup(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	p := PeerRecord{
		ID:               "peer-1",
		Name:             "mac-mini",
		URL:              "http://100.84.2.1:8790",
		OutboundToken:    "out-secret",
		InboundTokenHash: "sha256-hash-1",
		MaxPermission:    core.PermAsk,
	}
	if err := st.CreatePeer(p); err != nil {
		t.Fatalf("CreatePeer: %v", err)
	}
	// Duplicate name returns ErrPeerExists.
	dup := p
	dup.ID = "peer-2"
	if err := st.CreatePeer(dup); !errors.Is(err, ErrPeerExists) {
		t.Fatalf("expected ErrPeerExists on duplicate name, got %v", err)
	}

	got, err := st.GetPeerByName("mac-mini")
	if err != nil || got.ID != "peer-1" || got.MaxPermission != core.PermAsk {
		t.Fatalf("GetPeerByName mismatch: got=%+v err=%v", got, err)
	}
	gotByID, err := st.GetPeerByID("peer-1")
	if err != nil || gotByID.Name != "mac-mini" {
		t.Fatalf("GetPeerByID mismatch: got=%+v err=%v", gotByID, err)
	}
	gotByHash, err := st.GetPeerByInboundTokenHash("sha256-hash-1")
	if err != nil || gotByHash.ID != "peer-1" {
		t.Fatalf("GetPeerByInboundTokenHash mismatch: got=%+v err=%v", gotByHash, err)
	}
	if _, err := st.GetPeerByInboundTokenHash("   "); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("empty hash should return sql.ErrNoRows, got %v", err)
	}

	seenAt := time.Now().Truncate(time.Microsecond)
	if err := st.TouchPeerLastSeen("peer-1", seenAt); err != nil {
		t.Fatalf("TouchPeerLastSeen: %v", err)
	}
	got, err = st.GetPeerByID("peer-1")
	if err != nil || !got.LastSeenAt.Equal(seenAt) {
		t.Fatalf("expected LastSeenAt=%v, got=%v (err=%v)", seenAt, got.LastSeenAt, err)
	}

	got.URL = "http://100.84.2.99:8790"
	got.MaxPermission = core.PermAuto
	if err := st.UpdatePeer(*got); err != nil {
		t.Fatalf("UpdatePeer: %v", err)
	}
	peers, err := st.ListPeers()
	if err != nil || len(peers) != 1 || peers[0].URL != "http://100.84.2.99:8790" || peers[0].MaxPermission != core.PermAuto {
		t.Fatalf("ListPeers mismatch: %+v err=%v", peers, err)
	}

	deleted, err := st.DeletePeerByName("mac-mini")
	if err != nil || !deleted {
		t.Fatalf("DeletePeerByName: deleted=%v err=%v", deleted, err)
	}
	deletedAgain, err := st.DeletePeerByName("mac-mini")
	if err != nil || deletedAgain {
		t.Fatalf("second DeletePeerByName should return false, got deleted=%v err=%v", deletedAgain, err)
	}
}

func TestForkRequestIdempotencyAndAtomicCreate(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	now := time.Now()
	task := core.Task{
		ID:            "task-fork-1",
		Name:          "forked feature",
		Cwd:           "/tmp/repo-wt",
		ActiveHarness: core.HarnessClaude,
		ActiveRunID:   "run-1",
		State:         core.StateIdle,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	run := core.Run{
		ID:        "run-1",
		TaskID:    task.ID,
		Harness:   core.HarnessClaude,
		Cwd:       task.Cwd,
		CreatedAt: now,
		UpdatedAt: now,
	}
	fr := ForkRequestRecord{
		PeerID:       "peer-a",
		ForkID:       "fork-xyz",
		Status:       "created",
		WorktreePath: "/tmp/repo-wt",
		Branch:       "feat/xyz",
		TaskID:       task.ID,
	}
	if err := st.CreateTaskRunAndForkRequest(task, run, fr); err != nil {
		t.Fatalf("CreateTaskRunAndForkRequest: %v", err)
	}
	gotFR, err := st.GetForkRequest("peer-a", "fork-xyz")
	if err != nil || gotFR.Status != "created" || gotFR.TaskID != task.ID {
		t.Fatalf("GetForkRequest: got=%+v err=%v", gotFR, err)
	}

	// Upsert transitions status idempotently.
	fr.Status = "dispatched"
	if err := st.UpsertForkRequest(fr); err != nil {
		t.Fatalf("UpsertForkRequest: %v", err)
	}
	gotFR, err = st.GetForkRequest("peer-a", "fork-xyz")
	if err != nil || gotFR.Status != "dispatched" {
		t.Fatalf("expected status=dispatched, got %+v err=%v", gotFR, err)
	}

	// ListKnownRepoCwds picks up task cwd + pinned folders without duplicates.
	if err := st.SetSetting("pinned_folders", `["/tmp/repo-wt","/tmp/other-repo"]`); err != nil {
		t.Fatal(err)
	}
	cwds, err := st.ListKnownRepoCwds()
	if err != nil || len(cwds) != 2 {
		t.Fatalf("ListKnownRepoCwds: got=%v err=%v", cwds, err)
	}
}

func TestLegacySchemaMigrationAddsMissingColumnsAndSetsUserVersion(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.db")
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate an early dxh database lacking later columns on tasks, parked_items, and session_meta.
	legacyStmts := []string{
		`CREATE TABLE tasks (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			cwd TEXT NOT NULL,
			active_harness TEXT NOT NULL,
			active_run_id TEXT NOT NULL DEFAULT '',
			state TEXT NOT NULL DEFAULT 'idle',
			attention_note TEXT NOT NULL DEFAULT '',
			archived INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE TABLE parked_items (
			id TEXT PRIMARY KEY,
			title TEXT NOT NULL,
			note TEXT NOT NULL DEFAULT '',
			cwd TEXT NOT NULL DEFAULT '',
			branch TEXT NOT NULL DEFAULT '',
			source_harness TEXT NOT NULL DEFAULT '',
			source_task_id TEXT NOT NULL DEFAULT '',
			source_native_id TEXT NOT NULL DEFAULT '',
			source_title TEXT NOT NULL DEFAULT '',
			file_path TEXT NOT NULL DEFAULT '',
			content TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE TABLE session_meta (
			session_key TEXT PRIMARY KEY,
			last_seen_at INTEGER NOT NULL DEFAULT 0,
			pinned INTEGER NOT NULL DEFAULT 0
		);`,
	}
	for _, s := range legacyStmts {
		if _, err := raw.Exec(s); err != nil {
			t.Fatalf("setup legacy schema: %v", err)
		}
	}
	_ = raw.Close()

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open on legacy DB failed: %v", err)
	}
	defer st.Close()

	var version int
	if err := st.db.QueryRow(`PRAGMA user_version;`).Scan(&version); err != nil {
		t.Fatalf("query user_version: %v", err)
	}
	if version < 1 {
		t.Fatalf("expected PRAGMA user_version >= 1, got %d", version)
	}

	// Verify newly added columns are usable.
	now := time.Now()
	if err := st.CreateTask(core.Task{
		ID:             "migrated-1",
		Name:           "migrated",
		Cwd:            "/tmp/x",
		ActiveHarness:  core.HarnessAgy,
		PermissionMode: core.PermAsk,
		Model:          "gemini",
		Effort:         "high",
		ForkedFrom:     &core.ForkedFrom{SourceTaskID: "parent-0", SourceBranch: "main"},
		PendingHandoff: "handoff",
		State:          core.StateIdle,
		CreatedAt:      now,
		UpdatedAt:      now,
	}); err != nil {
		t.Fatalf("CreateTask after legacy migration failed: %v", err)
	}
}
