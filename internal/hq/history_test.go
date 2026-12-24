package hq

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

type memoryStore map[string]string

func (m memoryStore) Setting(key string) string { return m[key] }
func (m memoryStore) SettingKeysWithPrefix(prefix string) []string {
	var keys []string
	for key := range m {
		if strings.HasPrefix(key, prefix) {
			keys = append(keys, key)
		}
	}
	return keys
}
func (m memoryStore) SaveSetting(key, value string) error {
	if m == nil {
		return errors.New("disk full")
	}
	m[key] = value
	return nil
}

func TestHQHistoryWindowBoundaries(t *testing.T) {
	store := memoryStore{}
	at := time.Now().UTC().Add(-time.Hour)
	root := manager.TaskSnapshot{Task: core.Task{ID: "r", State: core.StateIdle}, Timeline: []manager.TimelineItem{
		{Kind: "user", Text: Instructions + "Review", Timestamp: at},
		{Kind: "assistant", Text: "In progress", Timestamp: at.Add(time.Second)},
		{Kind: "assistant", Text: "Shipped", Timestamp: at.Add(2 * time.Second)},
	}}
	// An incoming message can arrive between taking the snapshot and persisting it.
	cut, err := Clear(store, root, nil, nil)
	if err != nil || !cut["r"].Equal(root.Timeline[2].Timestamp) {
		t.Fatal("cutoff must match the captured work", cut, err)
	}
	root.Timeline = append(root.Timeline, manager.TimelineItem{Kind: "user", Text: "Qué tal", Timestamp: at.Add(3 * time.Second)})
	if _, err := Clear(store, root, nil, cut); err != nil {
		t.Fatal(err)
	}
	// Another window cleared its entire view independently.
	if _, err := Clear(store, root, nil, nil); err != nil {
		t.Fatal(err)
	}
	hits, err := History(store, "r")
	if err != nil || len(hits) != 2 || hits[1].Request != "Review" || hits[1].Result != "Shipped" || len(Search(hits, "QUÉ")) != 1 {
		t.Fatal(hits, err)
	}
	if hits, err := History(store, "other"); err != nil || len(hits) != 0 {
		t.Fatal("leaked another project's history")
	}
	if cut, err := Clear(memoryStore(nil), root, nil, nil); err == nil || cut != nil {
		t.Fatal("hid work despite storage failure")
	}
	store[recordPrefix("r")+"bad"] = "invalid"
	if _, err := History(store, "r"); err == nil {
		t.Fatal("corrupt history failed silently")
	}
}

func TestHQClearKeepsActiveAndPendingWork(t *testing.T) {
	for name, change := range map[string]func(*manager.TaskSnapshot){
		"question":     func(s *manager.TaskSnapshot) { s.NeedsReply = true },
		"pending":      func(s *manager.TaskSnapshot) { s.PendingInput = &core.InputRequest{} },
		"running":      func(s *manager.TaskSnapshot) { s.Task.State = core.StateRunning },
		"failed":       func(s *manager.TaskSnapshot) { s.Task.State = core.StateError },
		"queued":       func(s *manager.TaskSnapshot) { s.QueuedPrompts = []string{"follow up"} },
		"background":   func(s *manager.TaskSnapshot) { s.BgTasks = []core.BgTaskInfo{{}} },
		"native agent": func(s *manager.TaskSnapshot) { s.Subagents = []core.SubagentInfo{{Status: "running"}} },
	} {
		t.Run(name, func(t *testing.T) {
			snap := manager.TaskSnapshot{Task: core.Task{ID: "busy", State: core.StateIdle}, Timeline: []manager.TimelineItem{{Kind: "user", Text: "unfinished", Timestamp: time.Now()}}}
			change(&snap)
			done := manager.TaskSnapshot{Task: core.Task{ID: "done", State: core.StateIdle}}
			hidden, err := Clear(memoryStore{}, snap, []manager.TaskSnapshot{done}, nil)
			if err != nil || len(hidden) != 1 || CanClear(snap) {
				t.Fatalf("expected to hide only done, got %v, %v", hidden, err)
			}
		})
	}
}
