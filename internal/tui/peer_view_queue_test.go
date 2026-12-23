package tui

import (
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/peer"
)

// TestPeerViewManagesTheHostQueue: messages queued behind a running turn on another host take
// the local chat's keys: Ctrl+X cancels the last, Backspace pulls it back into the composer
// and Enter on an empty composer sends the next one now.
func TestPeerViewManagesTheHostQueue(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := startPeerViewOnMini(t, miniOpts{})
	m := f.m
	f.remoteAgent.mu.Lock()
	f.remoteAgent.hold = true
	f.remoteAgent.mu.Unlock()

	queued := func(want ...string) func() bool {
		return func() bool { return m.peerViewTask != nil && slices.Equal(m.peerViewTask.QueuedPrompts, want) }
	}
	send := func(s string) {
		runPeerCmd(typePeer(m, s))
		runPeerCmd(pressPeer(m, tea.KeyEnter))
	}
	send("long turn")
	f.remoteAgent.waitPrompts(t, 1)
	pumpPeerUntil(t, m, "the running turn", func() bool { return m.peerViewTask.Task.State == core.StateRunning })
	send("send me")
	pumpPeerUntil(t, m, "one queued message", queued("send me"))
	send("edit me")
	pumpPeerUntil(t, m, "two queued messages", queued("send me", "edit me"))
	send("cancel me")
	pumpPeerUntil(t, m, "three queued messages", queued("send me", "edit me", "cancel me"))
	if view := stripANSI(m.View()); !strings.Contains(view, "Enter send") || !strings.Contains(view, "Ctrl+G sub-agent") {
		t.Fatalf("the queue hint should offer Enter send and Ctrl+G sub-agent when supported:\n%s", view)
	}

	runPeerCmd(pressPeer(m, tea.KeyCtrlX))
	pumpPeerUntil(t, m, "the last message cancelled", queued("send me", "edit me"))
	if !strings.Contains(m.toast, "Cancelled queued (cancel me)") {
		t.Fatalf("toast %q", m.toast)
	}

	cmd := pressPeer(m, tea.KeyBackspace)
	if string(m.inputRunes) != "edit me" {
		t.Fatalf("Backspace should pull the last message back, composer %q", string(m.inputRunes))
	}
	runPeerCmd(cmd)
	pumpPeerUntil(t, m, "the pulled-back message off the queue", func() bool { return m.peerQueueRemoval == nil && queued("send me")() })
	if string(m.inputRunes) != "edit me" {
		t.Fatalf("the composer should keep the message, got %q", string(m.inputRunes))
	}

	// The host sent or changed the message first: the copy here goes, so it isn't sent twice.
	m.inputRunes, m.inputPos = nil, 0
	stale := *m.peerViewTask
	stale.QueuedPromptIDs = []string{"q_gone"}
	m.peerViewTask = &stale
	runPeerCmd(pressPeer(m, tea.KeyBackspace))
	pumpPeerUntil(t, m, "the host refusing a stale message", func() bool { return m.peerQueueRemoval == nil })
	if len(m.inputRunes) != 0 || !strings.Contains(m.toast, "already sent or changed") {
		t.Fatalf("composer %q toast %q", string(m.inputRunes), m.toast)
	}
	if sn, _ := f.remoteMgr.Snapshot(f.remoteTask.ID); !slices.Equal(sn.QueuedPrompts, []string{"send me"}) {
		t.Fatalf("a stale removal changed the host's queue: %q", sn.QueuedPrompts)
	}

	runPeerCmd(pressPeer(m, tea.KeyEnter))
	if got := f.remoteAgent.waitPrompts(t, 2); !strings.HasSuffix(got[1].text, "send me") {
		t.Fatalf("Enter should send the queued message, agent got %+v", got)
	}
	pumpPeerUntil(t, m, "an empty queue", queued())
	if n := len(f.localAgent.prompts()); n != 0 {
		t.Fatalf("this computer's session got %d prompts", n)
	}
}

// TestPeerViewQueueOnAnOlderHost: a host that can't take queue actions gets an update note.
func TestPeerViewQueueOnAnOlderHost(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := startPeerViewOnMini(t, miniOpts{}).m
	task := *m.peerViewTask
	task.QueuedPrompts, task.QueuedPromptIDs = []string{"waiting"}, []string{"q1"}
	m.Update(peerStreamFrameMsg{seq: m.peerStreamSeq, frame: peer.StreamEnvelope{
		Type: "state", DXHVersion: "0.4.20", SelectedTaskID: m.peerViewTaskID, Sessions: m.peerViewSessions, Task: &task,
	}})
	if view := stripANSI(m.View()); strings.Contains(view, "Ctrl+G") {
		t.Fatalf("older host without subagents feature should not advertise Ctrl+G:\n%s", view)
	}
	for _, k := range []tea.KeyType{tea.KeyEnter, tea.KeyCtrlX, tea.KeyBackspace} {
		m.toast = ""
		if cmd := pressPeer(m, k); cmd != nil || !strings.Contains(m.toast, "runs dxh 0.4.20") || len(m.inputRunes) != 0 {
			t.Fatalf("key %v: expected only an update note, toast %q composer %q", k, m.toast, string(m.inputRunes))
		}
	}
}
