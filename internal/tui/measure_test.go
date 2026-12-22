package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/host"
	"github.com/dexianta/dxh/internal/manager"
)

// callSites wraps a window's backend and counts where its list and session reads come from.
type callSites struct {
	backend.Backend
	mu    sync.Mutex
	sites map[string]int
}

func (c *callSites) note(method string) {
	_, file, line, _ := runtime.Caller(2)
	c.mu.Lock()
	c.sites[fmt.Sprintf("%s %s:%d", method, filepath.Base(file), line)]++
	c.mu.Unlock()
}

func (c *callSites) Snapshot(id string) (manager.TaskSnapshot, bool) {
	c.note("Snapshot")
	return c.Backend.Snapshot(id)
}

func (c *callSites) SortedSnapshots() []manager.TaskSnapshot {
	c.note("SortedSnapshots")
	return c.Backend.SortedSnapshots()
}

func (c *callSites) SnapshotIfTimelineChanged(id string, rev uint64) (manager.TaskSnapshot, bool) {
	c.note("SnapshotIfTimelineChanged")
	return c.Backend.SnapshotIfTimelineChanged(id, rev)
}

// TestMeasureAttachedWindowTraffic measures what an attached window reads from the server at
// rest and while the open session streams, with a realistic number of sessions. It prints
// bytes per method; run with DXH_MEASURE=1 go test -run TestMeasureAttachedWindowTraffic -v.
func TestMeasureAttachedWindowTraffic(t *testing.T) {
	if os.Getenv("DXH_MEASURE") == "" {
		t.Skip("set DXH_MEASURE=1 to measure an attached window's traffic")
	}
	idle, stream := 10*time.Second, 20*time.Second
	if d, err := time.ParseDuration(os.Getenv("DXH_MEASURE_FOR")); err == nil {
		idle, stream = d/3, 2*d/3
	}
	mgr := twoWindowManager(t)
	var streaming atomic.Bool
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 256), onSend: func(s *stubAdapter, _ string) {
			go func() {
				tk := time.NewTicker(time.Second / 30)
				defer tk.Stop()
				for range tk.C {
					if !streaming.Load() {
						s.events <- core.Event{Harness: s.h, Type: core.EventTurnDone, Timestamp: time.Now()}
						return
					}
					s.events <- core.Event{Harness: s.h, Type: core.EventTextDelta, Text: measureDelta}
				}
			}()
		}}, nil
	})
	dir := t.TempDir()
	for i := 0; i < 200; i++ {
		if _, err := mgr.CreateTask(fmt.Sprintf("session %03d", i), core.HarnessClaude, dir); err != nil {
			t.Fatal(err)
		}
	}
	var sb strings.Builder
	for i := 0; i < 300; i++ {
		ts := fmt.Sprintf("2026-12-01T%02d:%02d:00Z", 10+(i/60), i%60)
		fmt.Fprintf(&sb, `{"type":"user","timestamp":%q,"message":{"role":"user","content":"question %d about the code"}}`+"\n", ts, i)
		fmt.Fprintf(&sb, `{"type":"assistant","timestamp":%q,"message":{"role":"assistant","content":[{"type":"text","text":"answer %d: %s"}]}}`+"\n", ts, i, strings.Repeat("some explanation ", 20))
	}
	tr := filepath.Join(dir, "long.jsonl")
	if err := os.WriteFile(tr, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	task, err := mgr.ImportSession(context.Background(), discover.Session{
		Harness: core.HarnessClaude, SessionID: "measure-long", Cwd: dir, Transcript: tr,
	}, "")
	if err != nil {
		t.Fatal(err)
	}

	l := host.Wrap(mgr, host.WrapOptions{OwnsLock: true})
	t.Cleanup(l.StopNetwork)
	conn := l.Connect()
	sockDir, _ := os.MkdirTemp("", "dxm")
	defer os.RemoveAll(sockDir)
	ln, err := backend.ListenUnix(filepath.Join(sockDir, "s.sock"))
	if err != nil {
		t.Fatal(err)
	}
	srv := backend.NewServer(backend.ServerOptions{DxhVersion: "test",
		Open: func(backend.Hello) (backend.Backend, func(), error) { return conn, func() {}, nil }})
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	c, _, err := backend.Dial(context.Background(), filepath.Join(sockDir, "s.sock"), backend.Hello{DxhVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var win backend.Backend = c
	if os.Getenv("DXH_MEASURE_DIRECT") != "" {
		win = conn // the in-process window, for comparison
	}
	sites := &callSites{Backend: win, sites: map[string]int{}}

	saved := wrapBackendForTest
	wrapBackendForTest = nil
	m := NewModel(sites)
	wrapBackendForTest = saved
	m.mode = modeChat
	m.setActiveTask(task.ID)
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 45})

	// Drive the window the way Bubble Tea does: a tick every 120ms, every update delivered, and
	// a render after each message.
	updates := make(chan managerUpdateMsg, 4096)
	go func() {
		ch := win.Updates()
		for u := range ch {
			updates <- managerUpdateMsg(u)
		}
	}()
	cpu := func() time.Duration {
		var ru syscall.Rusage
		_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
		return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
	}
	run := func(d time.Duration) {
		tk := time.NewTicker(120 * time.Millisecond)
		defer tk.Stop()
		end := time.After(d)
		for {
			select {
			case <-end:
				return
			case now := <-tk.C:
				m.Update(tickMsg(now))
			case u := <-updates:
				m.Update(u)
			}
			_ = m.View()
		}
	}
	diff := func(a, b map[string]backend.CallStats) map[string]backend.CallStats {
		out := map[string]backend.CallStats{}
		for k, v := range b {
			p := a[k]
			out[k] = backend.CallStats{Calls: v.Calls - p.Calls, Hits: v.Hits - p.Hits, Bytes: v.Bytes - p.Bytes}
		}
		return out
	}
	report := func(name string, st map[string]backend.CallStats, d time.Duration) {
		type row struct {
			k string
			v backend.CallStats
		}
		var rows []row
		var total int
		for k, v := range st {
			if v.Calls > 0 {
				rows = append(rows, row{k, v})
				total += v.Bytes
			}
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].v.Bytes > rows[j].v.Bytes })
		secs := d.Seconds()
		t.Logf("== %s (%.0fs): %.1f KB/s total", name, secs, float64(total)/1024/secs)
		for _, r := range rows {
			fetched := r.v.Calls - r.v.Hits
			per := 0
			if fetched > 0 {
				per = r.v.Bytes / fetched
			}
			t.Logf("  %-28s calls %6.1f/s  fetched %5.1f/s  %7.1f KB/s  %6d B/fetch",
				r.k, float64(r.v.Calls)/secs, float64(fetched)/secs, float64(r.v.Bytes)/1024/secs, per)
		}
	}

	run(time.Second) // settle
	s0 := c.Stats()
	sites.mu.Lock()
	sites.sites = map[string]int{}
	sites.mu.Unlock()
	c0 := cpu()
	run(idle)
	s1 := c.Stats()
	c1 := cpu()
	report("idle", diff(s0, s1), idle)
	t.Logf("  CPU (server and window together): %.1f%%", 100*float64(c1-c0)/float64(idle))

	streaming.Store(true)
	if err := win.SendPrompt(task.ID, "go"); err != nil {
		t.Fatal(err)
	}
	c1 = cpu()
	run(stream)
	s2 := c.Stats()
	c2 := cpu()
	report("streaming 30 deltas/s", diff(s1, s2), stream)
	t.Logf("  CPU (server and window together): %.1f%%", 100*float64(c2-c1)/float64(stream))
	streaming.Store(false)

	sites.mu.Lock()
	type site struct {
		k string
		n int
	}
	var ss []site
	for k, n := range sites.sites {
		ss = append(ss, site{k, n})
	}
	sites.mu.Unlock()
	sort.Slice(ss, func(i, j int) bool { return ss[i].n > ss[j].n })
	t.Logf("== read call sites over both phases")
	for i, s := range ss {
		if i == 15 {
			break
		}
		t.Logf("  %6d  %s", s.n, s.k)
	}
}

// measureDelta is one streamed text delta: about what a harness sends at a time.
var measureDelta = "the quick brown fox jumps over the dog. "
