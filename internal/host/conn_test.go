package host

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
)

// TestConnUpdatesAreNeverDropped: a window that doesn't read for a while still hears about every
// session and kind that changed, coalesced, however many changes there were.
func TestConnUpdatesAreNeverDropped(t *testing.T) {
	mgr := newTestManager(t)
	l := Wrap(mgr, WrapOptions{})
	c := l.Connect()
	defer c.Close()
	ch := c.Updates()

	want := map[manager.Update]bool{}
	for i := 0; i < 20000; i++ {
		u := manager.Update{TaskID: fmt.Sprintf("task-%d", i%700), Kind: []string{"event", "state", "tasks"}[i%3]}
		want[u] = true
		mgr.Notify(u.TaskID, u.Kind)
	}
	got := map[manager.Update]bool{}
	for len(got) < len(want) {
		select {
		case u := <-ch:
			got[u] = true
		case <-time.After(2 * time.Second):
			t.Fatalf("got %d of %d distinct updates", len(got), len(want))
		}
	}
	for u := range want {
		if !got[u] {
			t.Fatalf("missing %+v", u)
		}
	}
}

// TestConnCloseReleasesItsState: a closed window stops getting updates and gives up its open
// session; another window's state is untouched.
func TestConnCloseReleasesItsState(t *testing.T) {
	mgr := newTestManager(t)
	l := Wrap(mgr, WrapOptions{})
	a, b := l.Connect(), l.Connect()
	defer b.Close()

	_ = a.Updates()
	a.SetOpenTask("task-a")
	b.SetOpenTask("task-b")
	a.Close()
	mgr.Notify("x", "event")
	select {
	case u := <-a.Updates():
		t.Fatalf("a closed window got %+v", u)
	case <-time.After(100 * time.Millisecond):
	}
}

// TestPeerReloadReachesEveryWindowOnce: after a peer updates this host, every window open at the
// time takes the reload once; a window opened afterwards doesn't act on it.
func TestPeerReloadReachesEveryWindowOnce(t *testing.T) {
	mgr := newTestManager(t)
	l := Wrap(mgr, WrapOptions{OwnsLock: true, Update: func(context.Context, bool, string) (UpdateOutcome, error) {
		return UpdateOutcome{CurrentVersion: "0.3.0", LatestVersion: "0.3.1", ExecutablePath: "/bin/dxh", Updated: true}, nil
	}})
	a, b := l.Connect(), l.Connect()
	defer a.Close()
	defer b.Close()
	resp, err := l.network.handleInboundUpdate(context.Background(), peer.UpdatePeerRequest{})
	if err != nil || !resp.Reloading {
		t.Fatalf("update: %+v %v", resp, err)
	}
	if _, ok := a.TakeReloadRequest(); ok {
		t.Fatal("the reload waits a moment, so the peer gets its answer first")
	}
	var reqA backend.ReloadRequest
	var gotA bool
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if reqA, gotA = a.TakeReloadRequest(); gotA {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !gotA || reqA.Version != "0.3.1" || reqA.ExecPath != "/bin/dxh" {
		t.Fatalf("window A: %+v %v", reqA, gotA)
	}
	if _, ok := a.TakeReloadRequest(); ok {
		t.Fatal("window A took the reload twice")
	}
	late := l.Connect()
	defer late.Close()
	if reqB, ok := b.TakeReloadRequest(); !ok || reqB.Version != "0.3.1" || reqB.ExecPath != "/bin/dxh" {
		t.Fatalf("window B: %+v %v", reqB, ok)
	}
	if _, ok := b.TakeReloadRequest(); ok {
		t.Fatal("window B took the reload twice")
	}
	if _, ok := late.TakeReloadRequest(); ok {
		t.Fatal("a window opened after the update must not reload for it")
	}
}

// TestRemoteWindowLeavesTheJournalAlone: a window attached over the socket restarts on its own,
// so it must not claim the owner's restart journal or pick paused work up itself.
func TestRemoteWindowLeavesTheJournalAlone(t *testing.T) {
	mgr := newTestManager(t)
	mgr.RecoverInFlightWork() // this process owns the journal, as the server does
	l := Wrap(mgr, WrapOptions{OwnsLock: true})
	local, remote := l.Connect(), l.ConnectRemote(nil)
	defer local.Close()
	defer remote.Close()
	if !local.OwnsJournal() {
		t.Fatal("an in-process window should own the journal")
	}
	if remote.OwnsJournal() {
		t.Fatal("a remote window must not own the journal")
	}
	remote.SetResumeAfterRestart(true) // a remote /reload: must be a no-op
	if n, w, err := remote.ResumeAfterReload(); n != 0 || w != 0 || err != nil {
		t.Fatalf("remote ResumeAfterReload = %d %d %v", n, w, err)
	}
}

// TestCallsAfterCloseLeaveNothingBehind: a window's call can still be running when its
// connection closes (a socket that dropped). What it does afterwards must not record an open
// session or a hold for a window that is gone.
func TestCallsAfterCloseLeaveNothingBehind(t *testing.T) {
	mgr := newTestManager(t)
	l := Wrap(mgr, WrapOptions{})
	c := l.Connect()
	c.Close()
	c.SetOpenTask("task-late")
	l.network.mu.Lock()
	phone := l.network.openTask
	l.network.mu.Unlock()
	if phone == "task-late" {
		t.Fatal("a closed window set the phone's session")
	}
	if _, _, err := c.LoadOlderHistory(context.Background(), "task-late"); !errors.Is(err, errConnClosed) {
		t.Fatalf("LoadOlderHistory after close: %v", err)
	}
	l.connMu.Lock()
	held := len(l.holds["task-late"])
	l.connMu.Unlock()
	if held != 0 {
		t.Fatal("a closed window holds older turns")
	}
}

// TestRemoteReloadBlocksOnNothing: a remote window's /reload doesn't pause anything, so
// nothing counts as blocking it.
func TestRemoteReloadBlocksOnNothing(t *testing.T) {
	mgr := newTestManager(t)
	l := Wrap(mgr, WrapOptions{})
	r := l.ConnectRemote(nil)
	defer r.Close()
	if r.ReloadBlockingSessions() != 0 || len(r.ReloadBlockingSessionNames()) != 0 {
		t.Fatal("a remote window's /reload pauses nothing")
	}
}
