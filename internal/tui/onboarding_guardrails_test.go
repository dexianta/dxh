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

func guardrailModel(t *testing.T) (*Model, *manager.Manager) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8)}, nil
	})
	m := newTestModel(mgr)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	return m, mgr
}

func onlyInstalled(t *testing.T, hs ...core.Harness) {
	t.Helper()
	orig := discover.HarnessInstalledFn()
	discover.SetHarnessInstalledFn(func(h core.Harness) bool {
		for _, x := range hs {
			if x == h {
				return true
			}
		}
		return false
	})
	t.Cleanup(func() { discover.SetHarnessInstalledFn(orig) })
}

// Without a model list confirmed by codex for this account, nothing is forced: the first
// choice is "chosen by codex for this account", and /fork codex doesn't pin a guessed model.
func TestUnconfirmedModelListDoesNotForceAModel(t *testing.T) {
	m, mgr := guardrailModel(t)
	m.openNewTaskModal(false, "", t.TempDir())
	m.newHarnessIdx = harnessIndex(core.HarnessCodex)
	m.resetNewModelSelection()
	if mod := m.currentSelectedModel(); mod.ID != "" || !strings.Contains(mod.Label, "chosen by codex") {
		t.Fatalf("first choice should leave the model to codex, got %+v", mod)
	}
	panel := stripANSI(strings.Join(m.renderInlineNewTaskPanel(120), "\n"))
	if strings.Contains(strings.ToLower(panel), "default") || !strings.Contains(panel, "chosen by codex for this account") {
		t.Fatalf("panel should say codex chooses, without 'default':\n%s", panel)
	}

	task, err := mgr.CreateTask("s", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m.mode = modeChat
	m.setActiveTask(task.ID)
	snap, _ := mgr.Snapshot(task.ID)
	_, cmd := m.executeSlashCommand(snap, "fork", "codex --shared")
	if cmd == nil {
		t.Fatalf("/fork codex started nothing, toast %q", m.toast)
	}
	m.Update(cmd())
	snap, _ = mgr.Snapshot(m.activeTaskID)
	if snap.Task.ActiveHarness != core.HarnessCodex || snap.Task.Model != "" {
		t.Fatalf("a fork with an unconfirmed list must not pin a model: harness=%s model=%q", snap.Task.ActiveHarness, snap.Task.Model)
	}
	if !strings.Contains(m.toast, "chosen by codex") {
		t.Fatalf("fork toast should say codex picks the model, got %q", m.toast)
	}
}

// A harness whose CLI isn't installed is labelled, never preselected, and refused with a
// message naming the harnesses that are installed.
func TestMissingHarnessIsLabelledAndRefused(t *testing.T) {
	onlyInstalled(t, core.HarnessCodex, core.HarnessClaude)
	m, mgr := guardrailModel(t)

	m.newHarnessIdx = harnessIndex(core.HarnessAgy)
	m.openNewTaskModal(false, "", t.TempDir())
	if allHarnesses[m.newHarnessIdx] == core.HarnessAgy {
		t.Fatalf("new session must not preselect a harness that isn't installed")
	}
	panel := stripANSI(strings.Join(m.renderInlineNewTaskPanel(140), "\n"))
	if !strings.Contains(panel, "agy (not installed)") {
		t.Fatalf("picker should mark agy as not installed:\n%s", panel)
	}
	m.newHarnessIdx = harnessIndex(core.HarnessAgy)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeNewTask || !m.toastErr || !strings.Contains(m.toast, "agy isn't installed") || !strings.Contains(m.toast, "codex or claude") {
		t.Fatalf("creating on a missing harness must be refused with a clear message: mode=%v toast=%q", m.mode, m.toast)
	}

	task, _ := mgr.CreateTask("s", core.HarnessCodex, t.TempDir())
	m.mode = modeChat
	m.setActiveTask(task.ID)
	snap, _ := mgr.Snapshot(task.ID)
	m.executeSlashCommand(snap, "fork", "agy")
	snap, _ = mgr.Snapshot(task.ID)
	if snap.Task.ActiveHarness != core.HarnessCodex || !strings.Contains(m.toast, "agy isn't installed") {
		t.Fatalf("/fork to a missing harness must be refused: harness=%s toast=%q", snap.Task.ActiveHarness, m.toast)
	}
}

// The startup model fetch may fail or arrive late: an open picker asks again, switches from
// "chosen by codex" to the confirmed default when the list lands, and a later failed fetch
// never downgrades a confirmed list.
func TestModelListRefreshUpdatesOpenPicker(t *testing.T) {
	m, _ := guardrailModel(t)
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}}) // New Session
	if m.mode != modeNewTask {
		t.Fatalf("expected New Session, mode=%v", m.mode)
	}
	m.newHarnessIdx = harnessIndex(core.HarnessCodex)
	m.resetNewModelSelection()
	m.Update(tea.KeyMsg{Type: tea.KeyDown}) // any key in the picker
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if !m.modelsFetching[core.HarnessCodex] {
		t.Fatalf("an open picker with an unconfirmed codex list should refetch it")
	}
	if m.currentSelectedModel().ID != "" {
		t.Fatalf("before the list arrives the choice is codex's own")
	}
	live := discover.ProviderModels{Harness: core.HarnessCodex, Live: true, Models: []discover.ModelOption{
		{ID: "gpt-5.2", Label: "gpt-5.2", DefaultEffort: "medium", Efforts: []string{"low", "medium", "high"}, IsDefault: true},
		{ID: "gpt-5.2-mini", Label: "gpt-5.2-mini", DefaultEffort: "low", Efforts: []string{"low"}},
	}}
	m.Update(providerModelsMsg{models: live})
	if sel := m.currentSelectedModel(); sel.ID != "gpt-5.2" {
		t.Fatalf("the confirmed default should be selected once the list lands, got %+v", sel)
	}
	m.Update(providerModelsMsg{models: discover.DefaultProviderModels(core.HarnessCodex)}) // failed refetch
	if !m.modelListLive(core.HarnessCodex) || m.currentSelectedModel().ID != "gpt-5.2" {
		t.Fatalf("a failed refetch must not downgrade the confirmed list")
	}
}
