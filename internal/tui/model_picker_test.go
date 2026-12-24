package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestModelPickersAreExplicit(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8)}, nil
	})

	m := newTestModel(mgr)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	// Codex and agy confirmed their model lists for this account (live model/list).
	for _, h := range []core.Harness{core.HarnessCodex, core.HarnessAgy} {
		pm := discover.DefaultProviderModels(h)
		pm.Live = true
		m.providerModels[h] = pm
	}

	// New Session: every harness preselects an explicit model and its default effort.
	m.openNewTaskModal(false, "", t.TempDir())
	for i, h := range allHarnesses {
		m.newHarnessIdx = i
		m.resetNewModelSelection()
		plain := stripANSI(strings.Join(m.renderInlineNewTaskPanel(100), "\n"))
		if strings.Contains(strings.ToLower(plain), "default") {
			t.Fatalf("%s: New Session panel must not show implicit default:\n%s", h, plain)
		}
		mod := m.currentSelectedModel()
		if mod.ID == "" {
			t.Fatalf("%s: expected explicit preselected model, got %+v", h, mod)
		}
		if len(mod.Efforts) > 0 && mod.Efforts[m.newEffortIdx] != mod.DefaultEffort {
			t.Fatalf("%s: expected preselected effort %q, got %q", h, mod.DefaultEffort, mod.Efforts[m.newEffortIdx])
		}
	}

	// /model on a legacy Claude session with no stored model pins an explicit model.
	task, err := mgr.CreateTask("c", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	m.mode = modeChat
	m.setActiveTask(task.ID)
	snap, _ := mgr.Snapshot(task.ID)
	m.openModelModal(snap.Task)
	plain := stripANSI(strings.Join(m.renderInlineModelPanel(100), "\n"))
	if strings.Contains(strings.ToLower(plain), "default") || !strings.Contains(plain, "xhigh") || !strings.Contains(plain, "Opus") {
		t.Fatalf("expected explicit Claude model panel with xhigh:\n%s", plain)
	}
	m.mode = modeChat
	m.executeSlashCommand(snap, "model", "xhigh")
	snap, _ = mgr.Snapshot(task.ID)
	if snap.Task.Model == "" || snap.Task.Effort != "xhigh" {
		t.Fatalf("expected /model xhigh to pin an explicit model, got model=%q effort=%q", snap.Task.Model, snap.Task.Effort)
	}

	// /fork codex opens a new session, pinned to the other harness's confirmed explicit model.
	_, cmd := m.executeSlashCommand(snap, "fork", "codex --shared")
	if cmd == nil {
		t.Fatalf("/fork codex started nothing, toast %q", m.toast)
	}
	m.Update(cmd())
	snap, _ = mgr.Snapshot(m.activeTaskID)
	if snap.Task.ActiveHarness != core.HarnessCodex || snap.Task.Model == "" || snap.Task.Effort == "" {
		t.Fatalf("expected explicit codex model after the fork, got harness=%s model=%q effort=%q", snap.Task.ActiveHarness, snap.Task.Model, snap.Task.Effort)
	}
}

// Claude's built-in list is pinnable but unversioned ("Opus (latest)"), so a failed first
// probe (e.g. an expired Claude login) must not stop the pickers from asking Claude Code again.
func TestClaudeFallbackModelListIsRefetched(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()
	m := newTestModel(mgr)

	m.providerModels[core.HarnessClaude] = discover.DefaultProviderModels(core.HarnessClaude)
	if !m.modelListLive(core.HarnessClaude) {
		t.Fatal("Claude's built-in list should stay pinnable without an account-choice row")
	}
	if m.refreshModelsCmd(core.HarnessClaude) == nil {
		t.Fatal("expected a refetch while Claude's list is the built-in fallback")
	}
	if m.refreshModelsCmd(core.HarnessClaude) != nil {
		t.Fatal("expected no second refetch while one is in flight")
	}

	m.modelsFetching[core.HarnessClaude] = false
	m.modelsFetchedAt = nil
	live := discover.ProviderModels{Harness: core.HarnessClaude, Live: true,
		Models: []discover.ModelOption{{ID: "claude-opus-5-5", Label: "Opus 5.5", IsDefault: true}}}
	m.providerModels[core.HarnessClaude] = live
	if m.refreshModelsCmd(core.HarnessClaude) != nil {
		t.Fatal("expected no refetch once Claude Code reported its list")
	}
}
