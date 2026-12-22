package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func newHeaderTestModel(t *testing.T) (*Model, *manager.Manager) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	t.Cleanup(mgr.Close)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		// Turn starts and never finishes: a session stays "running".
		return &stubAdapter{h: h, events: make(chan core.Event, 8), onSend: func(s *stubAdapter, text string) {
			s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
		}}, nil
	})
	m := newTestModel(mgr)
	m.mode = modeCatalog
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	return m, mgr
}

// An automatic (unattended) update never reloads mid-work: it installs, waits for idle, and
// the header shows the pending version meanwhile. (A manual /update reloads right away and
// picks paused work back up — see TestReloadNeverRefusesAndPicksPausedWorkBackUp.)
func TestAutoUpdateInstalledWhileRunningShowsPendingVersionInHeader(t *testing.T) {
	m, mgr := newHeaderTestModel(t)
	task, err := mgr.CreateTask("busy", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "work"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, running, _ := mgr.Counts(); running > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("session never started running")
		}
	}

	m.handleSelfUpdateDone(selfUpdateDoneMsg{opts: UpdateOptions{Automatic: true}, res: UpdateResult{
		CurrentVersion: core.Version, LatestVersion: "v0.1.99", Updated: true, ExecutablePath: "/tmp/dxh",
	}})
	if m.reloadReq != nil {
		t.Fatalf("must not reload while a session is running")
	}
	head := stripANSI(strings.Split(m.View(), "\n")[0])
	if !strings.Contains(head, "→ v0.1.99 · reloads when idle") {
		t.Fatalf("expected pending version in header, got %q", head)
	}
}

func TestWatchExecutableFlagsReplacedBinary(t *testing.T) {
	m, _ := newHeaderTestModel(t)
	exe := filepath.Join(t.TempDir(), "dxh")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatalf("write exe: %v", err)
	}
	m.WatchExecutable(exe)
	m.selfExeVersion = func(string) string { return "9.9.9" }

	runCheck := func() {
		m.selfExeTicks = selfExeCheckTicks - 1
		cmd := m.maybeCheckSelfExe()
		if cmd == nil {
			t.Fatalf("expected a self-exe check after %d ticks", selfExeCheckTicks)
		}
		m.Update(cmd())
	}

	// Unchanged binary: nothing pending.
	runCheck()
	if m.pendingReloadVer != "" || strings.Contains(stripANSI(m.brandTitle()), "/reload") {
		t.Fatalf("unchanged binary must not flag a reload, got %q", m.pendingReloadVer)
	}

	// Binary replaced on disk (e.g. `dxh update` from another terminal).
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(exe, later, later); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	runCheck()
	if m.pendingReloadVer != "9.9.9" || m.pendingReloadPath != exe {
		t.Fatalf("expected pending v9.9.9 at %s, got %q at %q", exe, m.pendingReloadVer, m.pendingReloadPath)
	}
	if !strings.Contains(stripANSI(m.brandTitle()), "→ v9.9.9 · /reload") {
		t.Fatalf("unexpected brand title %q", stripANSI(m.brandTitle()))
	}
	if !strings.Contains(m.toast, "v9.9.9 installed on disk") {
		t.Fatalf("expected a one-time toast, got %q", m.toast)
	}

	// Same-version rebuild reads as "new build".
	m.pendingReloadVer = ""
	m.selfExeVersion = func(string) string { return core.Version }
	even := later.Add(time.Minute)
	_ = os.Chtimes(exe, even, even)
	runCheck()
	if !strings.Contains(stripANSI(m.brandTitle()), "new build · /reload") {
		t.Fatalf("expected 'new build' label, got %q", stripANSI(m.brandTitle()))
	}
}

func TestReadBinaryVersion(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "fake-dxh")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\necho 'dxh v9.8.7'\n"), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}
	if got := readBinaryVersion(exe); got != "9.8.7" {
		t.Fatalf("readBinaryVersion = %q, want 9.8.7", got)
	}
	if got := readBinaryVersion(filepath.Join(t.TempDir(), "missing")); got != "" {
		t.Fatalf("expected empty version for a missing binary, got %q", got)
	}
}

// A background check that finds a newer release while dxh can't update right away (e.g.
// remote control on) shows it in the header until installed — not just a silent flag.
func TestHeaderShowsAvailableUpdate(t *testing.T) {
	m, _ := newHeaderTestModel(t)
	m.handleSelfUpdateDone(selfUpdateDoneMsg{
		opts: UpdateOptions{Automatic: true, CheckOnly: true},
		res:  UpdateResult{CurrentVersion: "0.2.32", LatestVersion: "v0.2.36"},
	})
	if got := stripANSI(m.brandTitle()); !strings.Contains(got, "↑ v0.2.36 available · /update") {
		t.Fatalf("header should announce the newer release, got %q", got)
	}
	if head := stripANSI(strings.Split(m.View(), "\n")[0]); !strings.Contains(head, "v0.2.36 available") {
		t.Fatalf("header line should show it, got %q", head)
	}
	// Up to date again (or installed): the badge goes away.
	m.handleSelfUpdateDone(selfUpdateDoneMsg{
		opts: UpdateOptions{Automatic: true, CheckOnly: true},
		res:  UpdateResult{CurrentVersion: "0.2.36", LatestVersion: "v0.2.36", UpToDate: true},
	})
	if got := stripANSI(m.brandTitle()); strings.Contains(got, "available") {
		t.Fatalf("badge should clear once up to date, got %q", got)
	}
}
