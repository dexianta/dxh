package remote

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestSentPromptsRunOnce(t *testing.T) {
	var s sentPrompts
	var runs atomic.Int32
	release := make(chan struct{})
	var wg sync.WaitGroup
	for range 8 { // the phone sends again while the first is still being handled
		wg.Add(1)
		go func() {
			defer wg.Done()
			msg, err := s.once("m1", func() (string, error) {
				runs.Add(1)
				<-release
				return "done", nil
			})
			if msg != "done" || err != nil {
				t.Errorf("once = %q, %v", msg, err)
			}
		}()
	}
	close(release)
	wg.Wait()
	if n := runs.Load(); n != 1 {
		t.Fatalf("ran %d times, want once", n)
	}

	fail := errors.New("busy")
	if _, err := s.once("m2", func() (string, error) { return "", fail }); err != fail {
		t.Fatalf("err = %v, want %v", err, fail)
	}
	if msg, err := s.once("m2", func() (string, error) { return "second", nil }); msg != "second" || err != nil {
		t.Fatalf("a failed prompt must run again on retry, got %q, %v", msg, err)
	}

	for range 2 { // an older phone app sends no id
		s.once("", func() (string, error) { runs.Add(1); return "", nil })
	}
	if n := runs.Load(); n != 3 {
		t.Fatalf("prompts without an id ran %d times, want 2", n-1)
	}

	func() {
		defer func() { recover() }()
		s.once("m3", func() (string, error) { panic("boom") })
	}()
	if msg, _ := s.once("m3", func() (string, error) { return "after", nil }); msg != "after" {
		t.Fatalf("a repeat after a panic got %q", msg)
	}
}

func TestSentPromptsForgetOldest(t *testing.T) {
	var s sentPrompts
	ok := func() (string, error) { return "", nil }
	s.once("first", ok)
	for range maxSentPrompts {
		id, _ := core.RandomToken(9)
		s.once(id, ok)
	}
	if len(s.seen) != maxSentPrompts || len(s.order) != maxSentPrompts {
		t.Fatalf("remembers %d ids (%d in order), want %d", len(s.seen), len(s.order), maxSentPrompts)
	}
	if s.seen["first"] != nil {
		t.Fatal("the oldest id should be forgotten first")
	}
}

func TestQueuePushUrgentPassesSnapshots(t *testing.T) {
	q := newBoundedQueue(16, 1<<20)
	q.Push([]byte("sync"), "")
	q.Push([]byte("update-a"), "tu:a")
	q.Push([]byte("update-b"), "tu:b")
	q.PushUrgent([]byte("ack-1"))
	q.PushUrgent([]byte("ack-2"))
	var got []string
	for {
		b, ok := q.Pop()
		if !ok {
			break
		}
		got = append(got, string(b))
	}
	if s := strings.Join(got, " "); s != "sync ack-1 ack-2 update-a update-b" {
		t.Fatalf("order = %q", s)
	}
}

// A phone that lost its connection before the answer sends the same message on the next one.
func TestResentPromptRunsOnceAcrossConnections(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	var mu sync.Mutex
	var ad *mockAdapter
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		mu.Lock()
		defer mu.Unlock()
		ad = newMockAdapter(h)
		return ad, nil
	})
	cwd := t.TempDir()
	task, err := mgr.CreateTask("resend", core.HarnessAgy, cwd)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{HostToken: "tok"})
	defer srv.Close()
	hs := httptest.NewServer(srv.Handler())
	defer hs.Close()
	agent, err := StartAgent(mgr, AgentConfig{ServerURL: hs.URL, HostToken: "tok", DefaultTaskID: task.ID, DefaultCwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Stop()
	for deadline := time.Now().Add(20 * time.Second); agent.Status().ShareURL == "" || !agent.Status().Connected; {
		if time.Now().After(deadline) {
			t.Fatal("agent did not register")
		}
		time.Sleep(10 * time.Millisecond)
	}
	tunnel, secret := parseShareURL(t, agent.Status().ShareURL)

	var boot string
	for i := range 2 {
		phone, _, err := websocket.Dial(context.Background(), strings.Replace(hs.URL, "http", "ws", 1)+"/ws/client?tunnel="+tunnel, nil)
		if err != nil {
			t.Fatal(err)
		}
		writeWSJSON(context.Background(), phone, ClientEnvelope{Type: "auth", Token: DeriveRelayAuthToken(secret)})
		sync := waitForClientType(t, phone, "state_sync", nil)
		if sync.BootID == "" || (i > 0 && sync.BootID != boot) {
			t.Fatalf("connection %d: boot_id %q, before %q", i, sync.BootID, boot)
		}
		boot = sync.BootID
		req := []string{"r1", "r2"}[i]
		writeWSJSON(context.Background(), phone, ClientEnvelope{Type: "send_prompt", ReqID: req, MsgID: "m1", TaskID: task.ID, Text: "only once"})
		ack := waitForClientType(t, phone, "action_result", func(e ClientEnvelope) bool { return e.ReqID == req })
		if !ack.OK {
			t.Fatalf("connection %d: refused: %s", i, ack.Error)
		}
		phone.CloseNow()
	}
	snap, _ := mgr.Snapshot(task.ID)
	n := len(snap.QueuedPrompts)
	for _, it := range snap.Timeline {
		if it.Kind == "user" && it.Text == "only once" {
			n++
		}
	}
	mu.Lock()
	defer mu.Unlock()
	ad.mu.Lock()
	defer ad.mu.Unlock()
	if len(ad.prompts) > 1 || n != 1 {
		t.Fatalf("harness got %v; %d copies in the conversation, want 1", ad.prompts, n)
	}
}

// The phone page itself against a real relay and host.
func TestPhoneSendBrowser(t *testing.T) {
	if os.Getenv("DXH_DEVICE_BROWSER") != "1" {
		t.Skip("requires Playwright with Chromium")
	}
	t.Setenv("HOME", t.TempDir()) // uploads and transcripts
	mgr := newTestManagerForRelay(t)
	t.Cleanup(func() { mgr.Close() })
	var mu sync.Mutex
	var adapters []*mockAdapter
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		mu.Lock()
		defer mu.Unlock()
		a := newMockAdapter(h)
		adapters = append(adapters, a)
		return a, nil
	})
	task, err := mgr.CreateTask("phone-send", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetPermissionMode(task.ID, core.PermAsk); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{HostToken: "tok", ServePWA: true})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	a, err := StartAgent(mgr, AgentConfig{ServerURL: ts.URL, HostToken: "tok", DefaultTaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Stop()
	waitForCondition(t, 5*time.Second, "registration", func() bool { return a.Status().Connected })

	cmd := exec.Command("node", "testdata/phone-send.cjs")
	cmd.Env = append(os.Environ(), "DXH_TEST_LINK="+a.Status().ShareURL, "DXH_TEST_TASK="+task.ID)
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("browser test: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	got := map[string]int{}
	decisions := 0
	for _, ad := range adapters {
		ad.mu.Lock()
		decisions += len(ad.decisions)
		for _, p := range ad.prompts {
			if _, asked, ok := strings.Cut(p, "User request:\n"); ok {
				p = asked // what comes before quotes the recent conversation
			}
			for _, want := range []string{"plain words", "about the picture", "long one", "answer lost", "look around", "need-approval", "stale yes"} {
				if strings.Contains(p, want) {
					got[want]++
				}
			}
		}
		ad.mu.Unlock()
	}
	for _, want := range []string{"plain words", "about the picture", "long one", "answer lost", "look around", "need-approval"} {
		if got[want] != 1 {
			t.Errorf("%q ran %d times, want once", want, got[want])
		}
	}
	if got["stale yes"] != 0 || decisions != 1 {
		t.Errorf("stale message ran %d times, %d answers given; want 0 and 1", got["stale yes"], decisions)
	}
}
