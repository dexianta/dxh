package manager

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// TestPumpPanicCrashesLoudly: a bug that panics inside the pump while it holds the manager's
// lock must crash dxh (logged, with the panic on stderr), not hang it: the pump's own cleanup
// takes the lock, so a panic that kept it would deadlock the pump and then every caller.
func TestPumpPanicCrashesLoudly(t *testing.T) {
	if os.Getenv("DXH_PUMP_PANIC_CHILD") == "1" {
		pumpEventHook = func(ev core.Event) {
			if ev.Text == "boom" {
				panic("boom in the pump")
			}
		}
		r := newPendingRig(t, core.PermAsk)
		r.ad().events <- core.Event{Type: core.EventTextDelta, Text: "boom"}
		time.Sleep(3 * time.Second)
		r.mgr.Snapshot(r.taskID) // blocks forever if the lock was left held
		t.Fatal("the pump's panic was swallowed")
	}
	if testing.Short() {
		t.Skip("runs a child process")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestPumpPanicCrashesLoudly$", "-test.v")
	cmd.Env = append(os.Environ(), "DXH_PUMP_PANIC_CHILD=1", "HOME="+t.TempDir())
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("dxh hung after a panic in the pump instead of crashing:\n%s", out)
	}
	if err == nil || !strings.Contains(string(out), "panic: boom in the pump") {
		t.Fatalf("expected a loud crash with the pump's panic, got err=%v:\n%s", err, out)
	}
}

// TestCrashOnPanicLogsAndCarriesOn: CrashOnPanic lets the panic go on after logging it.
func TestCrashOnPanicLogsAndCarriesOn(t *testing.T) {
	defer func() {
		if r := recover(); r != "kept" {
			t.Fatalf("the panic should carry on past CrashOnPanic, got %v", r)
		}
	}()
	func() {
		defer core.CrashOnPanic("test")
		panic("kept")
	}()
}
