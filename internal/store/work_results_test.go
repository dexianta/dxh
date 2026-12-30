package store

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkResultLifetime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "work.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	add := func(chat, id, value string) error {
		_, err := s.AppendWorkMessage(WorkMessage{SessionID: chat, Role: "tool", ToolName: "python", Content: "preview", Result: &WorkResult{ID: id, Scope: "workspace", Label: "Summary", Value: []byte(value)}})
		return err
	}
	if err := add("other", "keep", `{"id":7}`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= MaxWorkResults; i++ {
		if err := add("mine", fmt.Sprint(i), `{"id":9007199254740993}`); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ id, value string }{{"bad", "{"}, {"1", "42"}, {"big", `"` + strings.Repeat("x", MaxWorkResultBytes) + `"`}} {
		if err := add("mine", tc.id, tc.value); err == nil {
			t.Errorf("accepted %q", tc.id)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	history, err := s.ListWorkMessages("mine")
	if err != nil || len(history) != MaxWorkResults+1 {
		t.Fatalf("bad append rollback: %v / %d", err, len(history))
	}
	items, err := s.ListWorkResults("mine", "workspace")
	if err != nil || len(items) != MaxWorkResults || items[0].ID != fmt.Sprint(MaxWorkResults) || items[0].Label != "Summary" {
		t.Fatalf("list %v / %+v", err, items)
	}
	for _, tc := range []struct{ chat, scope, id string }{{"mine", "workspace", "0"}, {"other", "workspace", "1"}, {"mine", "different", "1"}} {
		if _, err := s.WorkResultValue(tc.chat, tc.scope, tc.id); !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("unexpected access %+v / %v", tc, err)
		}
	}
	if got, err := s.WorkResultValue("mine", "workspace", "1"); err != nil || string(got) != `{"id":9007199254740993}` {
		t.Fatalf("reload: %s %v", got, err)
	}
	if err := s.ReplaceWorkMessages("mine", nil); err != nil {
		t.Fatal(err)
	}
	if rows, err := s.ListWorkResults("mine", "workspace"); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM work_python_results").Scan(&count); err != nil || count != 1 {
		t.Fatalf("result cleanup left %d: %v", count, err)
	}
	if got, err := s.WorkResultValue("other", "workspace", "keep"); err != nil || string(got) != `{"id":7}` {
		t.Fatalf("other chat: %s %v", got, err)
	}
}
