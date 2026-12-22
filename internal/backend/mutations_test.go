package backend

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
)

type submittingStub struct {
	sockStub
	send func() error
}

func (s submittingStub) SendPrompt(taskID, text string) error { return s.send() }

func TestRecoverMutationReplyAfterDisconnect(t *testing.T) {
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	b := submittingStub{sockStub: sockStub{q: NewUpdateQueue()}, send: func() error {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		return manager.ErrQueueChanged
	}}
	path, _, _ := serve(t, b)
	c := dial(t, path)
	w, _ := c.Welcome()
	if !w.Features.Receipts || !w.Features.QueueIDs {
		t.Fatal("missing capabilities")
	}
	done := make(chan error, 1)
	go func() { done <- c.SendPrompt("t", "prompt") }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("no submission")
	}
	tr := c.t.(*socketTransport)
	tr.mu.Lock()
	old := tr.cur
	tr.mu.Unlock()
	tr.drop(old, errors.New("lost reply"))
	close(release)
	select {
	case err := <-done:
		if !errors.Is(err, manager.ErrQueueChanged) || calls.Load() != 1 {
			t.Fatalf("got %v after %d submissions", err, calls.Load())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stuck waiting for receipt")
	}
}

func TestMissingMutationNeverDispatches(t *testing.T) {
	s := NewServer(ServerOptions{})
	ref := &MutationRef{ServerID: s.ID(), ID: "12345678901234567890123456789012"}
	r := s.dispatch(t.Context(), nil, Call{ID: 5, Method: lookupMutation}, ref, t.Logf)
	if r.ID != 5 || !errors.Is(fromWireError(r.Err), ErrUnknownOutcome) {
		t.Fatalf("missing receipt: %+v", r)
	}
	ref.ServerID = "previous"
	r = s.dispatch(t.Context(), nil, Call{ID: 6, Method: "SendPrompt"}, ref, t.Logf)
	if !errors.Is(fromWireError(r.Err), ErrUnknownOutcome) {
		t.Fatalf("new server accepted old submission: %+v", r)
	}
}

func TestOverloadedWindowStillCancels(t *testing.T) {
	b := sockStub{q: NewUpdateQueue(), stub: stub{
		discover: func(ctx context.Context, _ core.Harness, _ discover.Options) ([]discover.Session, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
		cancelTurn: func(string) error { return nil },
	}}
	path, s, _ := serve(t, b)
	c, other := dial(t, path), dial(t, path)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	for range maxWindowCalls {
		go func() { _, _ = c.DiscoverProvider(ctx, core.HarnessClaude, discover.Options{}) }()
	}
	waitFor(t, func() bool { active, _ := s.CallStats(); return active == maxWindowCalls })
	if err := c.CancelTurn("a"); !errors.Is(err, ErrOverloaded) {
		t.Fatalf("over limit: %v", err)
	}
	if err := other.CancelTurn("b"); err != nil {
		t.Fatalf("unrelated window blocked: %v", err)
	}
	cancel()
	waitFor(t, func() bool { active, rejected := s.CallStats(); return active == 0 && rejected == 1 })
	if err := c.CancelTurn("a"); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyWindowWithoutCapabilities(t *testing.T) {
	b := sockStub{q: NewUpdateQueue(), stub: stub{cancelTurn: func(string) error { return manager.ErrTurnRunning }}}
	path, _, _ := serve(t, b)
	ws := rawDial(t, path)
	if err := writeFrame(ws, frame{Type: frameHello, Protocol: 1}); err != nil {
		t.Fatal(err)
	}
	welcome, err := readFrame(t.Context(), ws)
	if err != nil || welcome.Type != frameWelcome || welcome.Refused != "" || (welcome.Features != nil && *welcome.Features != (Capabilities{})) {
		t.Fatalf("legacy welcome: %+v, %v", welcome, err)
	}
	if err := writeFrame(ws, frame{Type: frameCall, Method: "CancelTurn", ID: 42}); err != nil {
		t.Fatal(err)
	}
	f, err := readFrame(t.Context(), ws)
	if err != nil || f.ID != 42 || !errors.Is(fromWireError(f.Err), manager.ErrTurnRunning) {
		t.Fatalf("legacy result: %+v, %v", f, err)
	}
}

func TestServerCallLimitAcrossWindows(t *testing.T) {
	b := sockStub{q: NewUpdateQueue(), stub: stub{
		discover: func(ctx context.Context, _ core.Harness, _ discover.Options) ([]discover.Session, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
		cancelTurn: func(string) error { return nil },
	}}
	path, s, _ := serve(t, b)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	for n := 0; n < maxServerCalls; n += maxWindowCalls {
		c := dial(t, path)
		for range min(maxWindowCalls, maxServerCalls-n) {
			go func() { _, _ = c.DiscoverProvider(ctx, core.HarnessClaude, discover.Options{}) }()
		}
	}
	waitFor(t, func() bool { active, _ := s.CallStats(); return active == maxServerCalls })
	other := dial(t, path)
	if err := other.CancelTurn("a"); !errors.Is(err, ErrOverloaded) {
		t.Fatalf("global limit: %v", err)
	}
	cancel()
	waitFor(t, func() bool { active, rejected := s.CallStats(); return active == 0 && rejected == 1 })
	if err := other.CancelTurn("a"); err != nil {
		t.Fatal(err)
	}
}
