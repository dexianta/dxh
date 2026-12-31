package store

import (
	"testing"

	"github.com/dexianta/dxh/internal/core"
)

func TestWorkTodosUpsertDedupeAndStatus(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	// Insert first todo with source_key.
	td1, created, err := st.UpsertWorkTodo(core.WorkTodo{
		Title:           "Approve Babs vacation request",
		Source:          "vaca",
		SourceKey:       "vaca:req:101",
		Detail:          "Dec 28 - Jan 3 (5 days)",
		SuggestedPrompt: "Review and approve Babs vacation request #101 in Vaca",
		Priority:        core.TodoPriorityHigh,
	})
	if err != nil || !created || td1.ID == "" || td1.Status != core.TodoStatusProposed {
		t.Fatalf("Upsert 1: td=%+v created=%v err=%v", td1, created, err)
	}

	// Re-upserting the same source_key while proposed updates in place without duplicating.
	td1b, created, err := st.UpsertWorkTodo(core.WorkTodo{
		Title:     "Approve Babs leave request (urgent)",
		Source:    "vaca",
		SourceKey: "vaca:req:101",
		Priority:  core.TodoPriorityHigh,
	})
	if err != nil || created || td1b.ID != td1.ID || td1b.Title != "Approve Babs leave request (urgent)" {
		t.Fatalf("Upsert dedupe update: td=%+v created=%v err=%v", td1b, created, err)
	}

	// Dismissing prevents future scans from resurrecting the same source_key!
	td1c, err := st.UpdateWorkTodoStatus(td1.ID, core.TodoStatusDismissed, "")
	if err != nil || td1c.Status != core.TodoStatusDismissed {
		t.Fatalf("UpdateWorkTodoStatus dismiss: td=%+v err=%v", td1c, err)
	}
	td1d, created, err := st.UpsertWorkTodo(core.WorkTodo{
		Title:     "Should not resurrect",
		Source:    "vaca",
		SourceKey: "vaca:req:101",
	})
	if err != nil || created || td1d.Status != core.TodoStatusDismissed {
		t.Fatalf("expected dismissed todo to stay dismissed, got td=%+v created=%v err=%v", td1d, created, err)
	}

	// Active list excludes dismissed; includeClosed includes it.
	active, err := st.ListWorkTodos(false, 50)
	if err != nil || len(active) != 0 {
		t.Fatalf("ListWorkTodos(active): got %d, err=%v", len(active), err)
	}
	all, err := st.ListWorkTodos(true, 50)
	if err != nil || len(all) != 1 {
		t.Fatalf("ListWorkTodos(all): got %d, err=%v", len(all), err)
	}

	// Add manual todo without source_key and attach task_id when opened.
	td2, created, err := st.UpsertWorkTodo(core.WorkTodo{
		Title:  "Draft Q1 review notes",
		Status: core.TodoStatusOpen,
	})
	if err != nil || !created {
		t.Fatalf("manual todo: td=%+v created=%v err=%v", td2, created, err)
	}
	td2Open, err := st.UpdateWorkTodoStatus(td2.ID, core.TodoStatusOpen, "task_abc")
	if err != nil || td2Open.TaskID != "task_abc" {
		t.Fatalf("attach task_id: td=%+v err=%v", td2Open, err)
	}
}
