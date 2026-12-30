package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
)

func TestSuperviseForm(t *testing.T) {
	installed := discover.HarnessInstalledFn()
	discover.SetHarnessInstalledFn(func(core.Harness) bool { return true })
	t.Cleanup(func() { discover.SetHarnessInstalledFn(installed) })
	f, _ := newCronFixture(t)
	m := f.m
	_ = m.View()
	m.mode = modeChat
	snap, _ := m.mgr.SnapshotMeta(f.regularID)
	run := func(cmd tea.Cmd) {
		t.Helper()
		if cmd == nil {
			t.Fatal("nothing was asked of the server")
		}
		m.Update(cmd())
	}

	m.handleSuperviseCommand(snap, "")
	if form := m.supervise; m.mode != modeSupervise || form.harnesses[form.harness] == snap.Task.ActiveHarness {
		t.Fatalf("mode %v, form %+v: another agent should be offered first", m.mode, form)
	}
	wantText(t, plainView(m), "Supervise this session", "your last request gets done", "Enter start")
	pressSpecial(m, tea.KeyEsc)
	if m.mode != modeChat || m.supervise != nil {
		t.Fatal("Esc should close the form")
	}

	m.handleSuperviseCommand(snap, "get all tests passing")
	for m.supervise.harnesses[m.supervise.harness] != core.HarnessAgy {
		pressSpecial(m, tea.KeyRight)
	}
	pressSpecial(m, tea.KeyDown)
	wantText(t, plainView(m), "“get all tests passing”", "‹ ")
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	run(cmd)
	snap, _ = m.mgr.SnapshotMeta(f.regularID)
	if s := snap.Supervision; !s.On() || s.Harness != core.HarnessAgy || s.Instruction != "get all tests passing" {
		t.Fatalf("supervision = %+v", s)
	}
	wantText(t, plainView(m), "supervised by agy", "of 10", "/supervise off")

	// Opened again, it starts from what is set.
	m.handleSuperviseCommand(snap, "")
	if form := m.supervise; form.harnesses[form.harness] != core.HarnessAgy || form.instruction != "get all tests passing" {
		t.Fatalf("form %+v", form)
	}
	wantText(t, plainView(m), "Change who supervises")
	pressSpecial(m, tea.KeyEsc)

	_, cmd = m.handleSuperviseCommand(snap, "off")
	run(cmd)
	snap, _ = m.mgr.SnapshotMeta(f.regularID)
	if snap.Supervision.On() || strings.Contains(plainView(m), "supervised by agy") {
		t.Fatal("still supervised")
	}
}

func TestSuperviseLine(t *testing.T) {
	m := &Model{}
	snap := manager.TaskSnapshot{Task: core.Task{ID: "t1"}, Supervision: &core.Supervision{
		Phase: core.SuperviseChecking, Harness: core.HarnessCodex, Model: "gpt-5.3-codex", Round: 2, MaxRounds: 5}}
	line := func(w int) string {
		t.Helper()
		out := m.renderSuperviseLine(snap, w, "")
		if len(out) != 1 {
			t.Fatalf("%d lines", len(out))
		}
		s := stripANSI(out[0])
		if got := len([]rune(s)); got > w {
			t.Fatalf("%d wide in %d: %q", got, w, s)
		}
		return s
	}
	if s := line(120); s != " ● supervised by codex · gpt-5.3-codex · round 2 of 5 · checking the work · /supervise off" {
		t.Errorf("%q", s)
	}
	for _, w := range []int{80, 60, 45, 30} {
		line(w)
	}
	snap.Supervision.Phase, snap.Supervision.Note = core.SuperviseNeedsYou, "publish v0.6.44?"
	if s := line(100); !strings.Contains(s, "needs you: publish v0.6.44?") {
		t.Errorf("%q", s)
	}
}

func TestSupervisorMessageRendersUnderItsName(t *testing.T) {
	msg := core.FormatSupervisorMessage(core.HarnessCodex, "round 1 of 5", "Not done yet.\n\n- An empty file crashes it.")
	out := stripANSI(strings.Join(renderTimeline(agentMsgSnap(msg), 100, false, false, ""), "\n"))
	wantText(t, out, "codex · supervisor · round 1 of 5", "An empty file crashes it")
	for _, bad := range []string{"[Message from", "dxh-meta", "→ codex", "─ You"} {
		if strings.Contains(out, bad) {
			t.Errorf("%q in:\n%s", bad, out)
		}
	}
}

// The list of models can arrive while the form is open: the choice stays the same model.
func TestSuperviseFormKeepsItsModel(t *testing.T) {
	installed := discover.HarnessInstalledFn()
	discover.SetHarnessInstalledFn(func(core.Harness) bool { return true })
	t.Cleanup(func() { discover.SetHarnessInstalledFn(installed) })
	f, _ := newCronFixture(t)
	m := f.m
	_ = m.View()
	m.mode = modeChat
	snap, _ := m.mgr.SnapshotMeta(f.regularID)
	models := func(ids ...string) discover.ProviderModels {
		pm := discover.ProviderModels{Harness: core.HarnessCodex}
		for _, id := range ids {
			pm.Models = append(pm.Models, discover.ModelOption{ID: id, Label: id})
		}
		return pm
	}
	m.providerModels[core.HarnessCodex] = models("one", "two", "three")
	m.handleSuperviseCommand(snap, "")
	for m.supervise.harnesses[m.supervise.harness] != core.HarnessCodex {
		pressSpecial(m, tea.KeyRight)
	}
	chosen := func() string { return m.modelOptionsForHarness(core.HarnessCodex)[m.supervise.model].ID }
	pressSpecial(m, tea.KeyDown)
	for chosen() != "two" {
		pressSpecial(m, tea.KeyRight)
	}
	live := models("new", "newer", "one", "two", "three")
	live.Live = true
	m.Update(providerModelsMsg{models: live, hostSeq: m.hostSwitchSeq})
	if chosen() != "two" {
		t.Fatalf("the choice changed to %q", chosen())
	}
}
