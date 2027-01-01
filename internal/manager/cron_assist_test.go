package manager

import (
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

func TestCronAssistWirePrompt(t *testing.T) {
	w := newCronWorld(t)

	// Seed an existing job in the project so the assistant context lists it.
	in := w.input("0 9 * * *")
	in.Name = ptr("Existing CI")
	in.Timezone = ptr("UTC")
	w.create(in)

	task, err := w.mgr.CreateTask("microset", core.HarnessClaude, w.dir)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := w.mgr.SetPermissionMode(task.ID, core.PermAsk); err != nil {
		t.Fatalf("SetPermissionMode: %v", err)
	}

	// Turn 1: /cron <sentence> gets Topics + Cron Assist metadata; wire prompt does NOT start with "/cron".
	line1 := "/cron check each day at 6pm Barcelona time, of that days agent activity on Microset, and check if there's something to improve"
	if err := w.mgr.SendPrompt(task.ID, line1); err != nil {
		t.Fatalf("SendPrompt turn 1: %v", err)
	}
	w.prompted(1).emit(core.Event{Type: core.EventTextDelta, Text: "Proposed cron job — confirm?"}, core.Event{Type: core.EventTurnDone})
	waitCond(t, 3*time.Second, func() bool {
		snap, ok := w.mgr.Snapshot(task.ID)
		return ok && snap.Task.State == core.StateIdle && snap.LastUser == line1
	}, "turn 1 idle")

	w.mu.Lock()
	wire1 := w.got[0]
	w.mu.Unlock()

	if !strings.HasPrefix(wire1, "<ADDITIONAL_METADATA>\n") {
		t.Fatalf("wire prompt must start with <ADDITIONAL_METADATA>, not /cron: %q", wire1[:min(len(wire1), 80)])
	}
	for _, want := range []string{
		"DXH /cron assistant",
		"Look around read-only first",
		"Do NOT create or modify the cron job yet",
		"dxh_cron_add",
		"0 18 * * *",
		"Europe/Madrid",
		`permission="ask"`,
		"Existing CI",
	} {
		if !strings.Contains(wire1, want) {
			t.Fatalf("wire1 missing %q:\n%s", want, wire1)
		}
	}
	if got := core.StripTopicsPromptPrefix(wire1); got != line1 {
		t.Fatalf("StripTopicsPromptPrefix(wire1) = %q, want %q", got, line1)
	}

	// Turn 2: /schedule <sentence> gets Cron Assist metadata (without re-injecting Topics).
	line2 := "/schedule every morning check open PRs"
	if err := w.mgr.SendPrompt(task.ID, line2); err != nil {
		t.Fatalf("SendPrompt turn 2: %v", err)
	}
	w.prompted(2).emit(core.Event{Type: core.EventTextDelta, Text: "Proposed PR check — confirm?"}, core.Event{Type: core.EventTurnDone})
	waitCond(t, 3*time.Second, func() bool {
		snap, ok := w.mgr.Snapshot(task.ID)
		return ok && snap.Task.State == core.StateIdle && snap.LastUser == line2
	}, "turn 2 idle")

	w.mu.Lock()
	wire2 := w.got[1]
	w.mu.Unlock()
	if !strings.HasPrefix(wire2, "<ADDITIONAL_METADATA>\nDXH /cron assistant:") {
		t.Fatalf("turn 2 wire prompt should start with Cron Assist metadata: %q", wire2[:min(len(wire2), 100)])
	}
	if strings.Contains(wire2, "DXH monitors and summarizes project Topics") {
		t.Fatalf("turn 2 should not re-inject first-turn Topics instructions")
	}
	if got := core.StripTopicsPromptPrefix(wire2); got != line2 {
		t.Fatalf("StripTopicsPromptPrefix(wire2) = %q, want %q", got, line2)
	}

	// Turn 3: Ordinary prompt mentioning /cron mid-sentence is NOT wrapped.
	line3 := "Can you explain how /cron works?"
	if err := w.mgr.SendPrompt(task.ID, line3); err != nil {
		t.Fatalf("SendPrompt turn 3: %v", err)
	}
	w.prompted(3).emit(core.Event{Type: core.EventTextDelta, Text: "Sure!"}, core.Event{Type: core.EventTurnDone})
	waitCond(t, 3*time.Second, func() bool {
		snap, ok := w.mgr.Snapshot(task.ID)
		return ok && snap.Task.State == core.StateIdle && snap.LastUser == line3
	}, "turn 3 idle")

	w.mu.Lock()
	wire3 := w.got[2]
	w.mu.Unlock()
	if wire3 != line3 {
		t.Fatalf("ordinary prompt should pass through unchanged, got %q", wire3)
	}
}

func TestQueuedCronAssistUsesWirePromptForFallback(t *testing.T) {
	w := newCronWorld(t)
	task, err := w.mgr.CreateTask("queued", core.HarnessClaude, w.dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.mgr.SendPrompt(task.ID, "first"); err != nil {
		t.Fatal(err)
	}
	ad := w.prompted(1)
	line := "/cron check open PRs every morning"
	if err := w.mgr.SendPrompt(task.ID, line); err != nil {
		t.Fatal(err)
	}
	w.mgr.mu.Lock()
	mt := w.mgr.tasks[task.ID]
	mt.modelFallbackTried = true
	mt.pendingHandoff = "brief"
	mt.task.PendingHandoff = "brief"
	w.mgr.mu.Unlock()
	ad.emit(core.Event{Type: core.EventTurnDone})
	w.prompted(2)
	w.mu.Lock()
	wire := w.got[1]
	w.mu.Unlock()
	snap, _ := w.mgr.Snapshot(task.ID)
	if snap.LastUser != line || !strings.HasPrefix(wire, "brief") || !strings.Contains(wire, "DXH /cron assistant") {
		t.Fatalf("display %q, wire %q", snap.LastUser, wire)
	}
	w.mgr.mu.RLock()
	defer w.mgr.mu.RUnlock()
	if mt.lastSentPrompt.text != wire || mt.modelFallbackTried || mt.pendingHandoff != "" || mt.task.PendingHandoff != "" {
		t.Fatal("queued dispatch did not reset fallback and consume handoff")
	}
}
