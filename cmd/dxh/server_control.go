package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

// `dxh _server status | stop [--now] | restart [--now]` (docs/server.md §8.2): asked over the
// server's socket, never starting a server.
//
//   - stop refuses new prompts, waits for the work in flight (turns, queues, answers the user
//     owes, background work, bridge calls), then tells windows the server stopped, so they end
//     instead of starting another. Ctrl-C while it waits cancels the stop.
//   - stop --now stops at once. What it interrupts is recorded as stopped, for the user to pick
//     back up (/reload), as a deliberate quit of the old TUI did.
//   - restart waits as stop does, then the server tells windows it is restarting and runs
//     itself again from the binary on disk; windows reconnect.
//   - restart --now restarts at once, and the new server picks the interrupted work back up.

// leaveKind is how a control request asked the server to go.
type leaveKind int

const (
	leaveStop       leaveKind = iota + 1 // the work ran out: windows end
	leaveStopNow                         // interrupted, recorded for the user to resume
	leaveRestart                         // the work ran out: run again
	leaveRestartNow                      // interrupted, picked back up by the next server
	leaveUpgrade                         // idle, for a window's newer dxh: its windows start it
)

// controlOwner is what the controls need of the sessions' owner (host.Host, through hostControl).
type controlOwner interface {
	WorkReason() string
	BusyReason() string
	Drain(why string)
	Undrain()
	Draining() string
	DrainIfNoWork() string
}

// serverControl answers control requests for a running server.
type serverControl struct {
	owner     controlOwner
	srv       *backend.Server
	dbPath    string
	started   time.Time
	idleAfter time.Duration
	logf      func(format string, a ...any)
	leave     chan leaveKind // the first request to leave wins
	poll      time.Duration
	quit      chan struct{} // closed when the server goes: stop waiting for an idle moment

	mu      sync.Mutex
	pending leaveKind // what to do at the first moment with no work in flight
	pendFor string    // for the status: "dxh 0.3.0", say
	drains  int       // graceful requests waiting on the work, each refusing new prompts
	claimed bool      // a stop or restart request has the leave: a pending whenIdle steps aside
}

func newServerControl(owner controlOwner, srv *backend.Server, dbPath string, idleAfter time.Duration, logf func(string, ...any)) *serverControl {
	return &serverControl{owner: owner, srv: srv, dbPath: dbPath, started: time.Now(), idleAfter: idleAfter, logf: logf, leave: make(chan leaveKind, 1), poll: 250 * time.Millisecond, quit: make(chan struct{})}
}

// whenIdle arranges for the server to leave as k at its first moment with no work in flight,
// refusing nothing meanwhile. A second request while one waits changes nothing.
func (sc *serverControl) whenIdle(k leaveKind, forWhat string) { sc.arrangeWhenIdle(k, forWhat)() }

// arrangeWhenIdle is whenIdle in two steps: the status says so at once, and the server starts
// looking for the moment when the caller runs start. A control request runs it once its answer
// is out, as an idle server would otherwise be gone before answering.
func (sc *serverControl) arrangeWhenIdle(k leaveKind, forWhat string) (start func()) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.pending != 0 {
		return func() {}
	}
	sc.pending, sc.pendFor = k, forWhat
	return func() { go sc.leaveWhenIdle(k) }
}

func (sc *serverControl) leaveWhenIdle(k leaveKind) {
	tick := time.NewTicker(sc.poll)
	defer tick.Stop()
	for {
		// The drain gate closes with the last check, so no turn starts on the way out. A stop
		// or restart someone asked for leaves its own way: a restart pending here mustn't
		// turn `dxh server stop` into one.
		if !sc.requested() && sc.owner.DrainIfNoWork() == "" {
			sc.askToLeave(k)
			return
		}
		select {
		case <-sc.quit:
			return
		case <-tick.C:
		}
	}
}

// restartNow asks the server to restart immediately, pausing work in flight for automatic
// pickup on the new server (equivalent to `dxh server restart --now`).
func (sc *serverControl) restartNow() {
	sc.logf("asked to restart now")
	sc.mu.Lock()
	sc.claimed = true
	sc.mu.Unlock()
	sc.askToLeave(leaveRestartNow)
}

func (sc *serverControl) status() backend.ServerStatus {
	st := backend.ServerStatus{
		PID:        os.Getpid(),
		DxhVersion: core.Version,
		DBPath:     sc.dbPath,
		Started:    sc.started,
		IdleAfter:  sc.idleAfter,
		Work:       sc.owner.WorkReason(),
		Draining:   sc.owner.Draining(),
	}
	if sc.srv != nil {
		st.ServerID = sc.srv.ID()
		st.Windows = sc.srv.Windows()
		st.ActiveCalls, st.RejectedCalls = sc.srv.CallStats()
	}
	if st.Work == "" {
		st.StaysUp = sc.owner.BusyReason()
	}
	sc.mu.Lock()
	switch sc.pending {
	case leaveUpgrade:
		st.Leaving = "moves to " + sc.pendFor + " once its work is done"
	case leaveRestart:
		st.Leaving = "restarts as " + sc.pendFor + " once its work is done"
	}
	sc.mu.Unlock()
	return st
}

// drain refuses new prompts for one graceful request, and undrain lets them in again once no
// request waits any more: a stop and a restart may wait at once, and calling one off mustn't
// open the gate under the other.
func (sc *serverControl) drain(why string) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	sc.drains++
	if sc.drains == 1 {
		sc.owner.Drain(why)
	}
}

func (sc *serverControl) undrain() {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	sc.drains--
	if sc.drains == 0 {
		sc.owner.Undrain()
	}
}

// requested reports whether a stop or restart request waits on the work or has the leave.
func (sc *serverControl) requested() bool {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return sc.drains > 0 || sc.claimed
}

func (sc *serverControl) askToLeave(k leaveKind) {
	select {
	case sc.leave <- k:
	default: // already leaving
	}
}

// handle is the server's backend.ControlFunc.
func (sc *serverControl) handle(ctx context.Context, req backend.ControlRequest, progress func(backend.ControlEvent)) (backend.ControlEvent, func(), error) {
	var kind, now leaveKind
	var drain string
	switch req.Command {
	case backend.ControlStatus:
		st := sc.status()
		return backend.ControlEvent{Status: &st}, nil, nil
	case backend.ControlStop:
		kind, now, drain = leaveStop, leaveStopNow, manager.DrainStopping
	case backend.ControlRestart:
		kind, now, drain = leaveRestart, leaveRestartNow, manager.DrainRestarting
		if req.WhenIdle {
			sc.logf("asked to restart once its work is done")
			start := sc.arrangeWhenIdle(leaveRestart, "the dxh on disk")
			st := sc.status()
			return backend.ControlEvent{Status: &st}, start, nil
		}
	case backend.ControlUpgrade:
		// Never for an older dxh: the window that asks has already checked, so this guards
		// only against a confused one.
		if c, ok := core.CompareVersions(req.Version, core.Version); !ok || c <= 0 {
			return backend.ControlEvent{}, nil, fmt.Errorf("dxh %q isn't newer than this server's %s", req.Version, core.Version)
		}
		sc.logf("a window of dxh %s asked this server (%s) to leave for it once its work is done", req.Version, core.Version)
		start := sc.arrangeWhenIdle(leaveUpgrade, "dxh "+req.Version)
		st := sc.status()
		return backend.ControlEvent{Status: &st}, start, nil
	default:
		return backend.ControlEvent{}, nil, fmt.Errorf("unknown control command %q", req.Command)
	}
	if req.Now {
		sc.logf("asked to %s now", req.Command)
		sc.mu.Lock()
		sc.claimed = true
		sc.mu.Unlock()
		st := sc.status()
		return backend.ControlEvent{Status: &st}, func() { sc.askToLeave(now) }, nil
	}
	sc.drain(drain)
	sc.logf("asked to %s: refusing new prompts until the work in flight is done", req.Command)
	tick := time.NewTicker(sc.poll)
	defer tick.Stop()
	last := ""
	for {
		work := sc.owner.WorkReason()
		if work == "" {
			sc.mu.Lock()
			sc.drains-- // done waiting; prompts stay refused, as the server is on its way out
			sc.claimed = true
			sc.mu.Unlock()
			st := sc.status()
			return backend.ControlEvent{Status: &st}, func() { sc.askToLeave(kind) }, nil
		}
		if work != last {
			progress(backend.ControlEvent{Waiting: work})
			last = work
		}
		select {
		case <-ctx.Done():
			sc.undrain()
			sc.logf("%s called off", req.Command)
			return backend.ControlEvent{}, nil, ctx.Err()
		case <-tick.C:
		}
	}
}

// serverArgs are the arguments a server runs itself again with: as it was started, minus
// --ready-fd, whose file is gone by then.
func serverArgs(spawned bool, dbFlag, idleFlag string) []string {
	args := []string{"_server"}
	if spawned {
		args = append(args, "--spawned")
	}
	if dbFlag != "" {
		args = append(args, "--db", dbFlag)
	}
	if idleFlag != "" {
		args = append(args, "--idle", idleFlag)
	}
	return args
}

// execServer replaces this process with a server (restart); a variable so tests don't.
var execServer = func(exe string, args []string) error {
	return syscall.Exec(exe, append([]string{exe}, args...), os.Environ())
}

// statusTimeout is how long `dxh server status` (and the status checks around a stop or
// restart) waits for the server to answer: one that doesn't is stuck, and shouldn't hang the
// command. A var for tests.
var statusTimeout = 10 * time.Second

// runServerControl is `dxh server status|stop|restart`.
func runServerControl(cmd string, args []string, stdout, stderr io.Writer) error {
	dbFlag, now, drainFlag := "", false, false
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; {
		case arg == "--now" && cmd != backend.ControlStatus:
			now = true
		case arg == "--when-idle" && cmd == backend.ControlRestart:
			drainFlag = false
		case arg == "--drain" && cmd == backend.ControlRestart:
			drainFlag = true
		case arg == "--db" || arg == "-db":
			if i+1 >= len(args) {
				return fmt.Errorf("flag %s requires a path", arg)
			}
			i++
			dbFlag = args[i]
		case strings.HasPrefix(arg, "--db="):
			dbFlag = strings.TrimPrefix(arg, "--db=")
		default:
			return fmt.Errorf("unknown argument %q (usage: dxh server %s [--db path]%s)", arg, cmd, map[bool]string{true: "", false: " [--now]"}[cmd == backend.ControlStatus])
		}
	}
	dbPath, _, err := resolveDBPath(dbFlag)
	if err != nil {
		return err
	}
	sock := serverSocketPath(dbPath)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	notRunning := func(err error) error {
		if backend.NobodyListening(err) {
			return fmt.Errorf("no dxh server is running for %s (a window starts one)", shortHomeDir(dbPath))
		}
		if backend.IsServerBusy(err) {
			return fmt.Errorf("the dxh server for %s is on its way out", shortHomeDir(dbPath))
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("the dxh server for %s didn't answer in %s; it may be stuck (see %s)", shortHomeDir(dbPath), statusTimeout, shortHomeDir(serverLogPath(dbPath)))
		}
		return err
	}
	ask := func(req backend.ControlRequest, progress func(backend.ControlEvent)) (backend.ControlEvent, error) {
		limit := 24 * time.Hour // a graceful stop or draining restart waits for the work, however long
		if req.Command == backend.ControlStatus || req.WhenIdle {
			limit = statusTimeout
		}
		qctx, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		return backend.Control(qctx, sock, req, progress)
	}

	before, err := ask(backend.ControlRequest{Command: backend.ControlStatus}, nil)
	if err != nil {
		return notRunning(err)
	}
	if cmd == backend.ControlStatus {
		printServerStatus(stdout, *before.Status)
		return nil
	}

	// Default `dxh server restart` is non-blocking (WhenIdle) so active chats are never
	// blocked by a drain banner. Pass `--now` to restart immediately (pausing & auto-resuming
	// work in flight) or `--drain` to explicitly refuse new prompts while waiting.
	whenIdle := cmd == backend.ControlRestart && !now && !drainFlag
	verb := map[string]string{backend.ControlStop: "stop", backend.ControlRestart: "restart"}[cmd]
	ev, err := ask(backend.ControlRequest{Command: cmd, Now: now, WhenIdle: whenIdle}, func(ev backend.ControlEvent) {
		if ev.Waiting != "" {
			fmt.Fprintf(stdout, "Waiting for %s to finish… (Ctrl-C calls off the %s; --now doesn't wait)\n", ev.Waiting, verb)
		}
	})
	if err != nil {
		if ctx.Err() != nil {
			fmt.Fprintf(stdout, "Called off: the dxh server keeps running and takes new prompts again.\n")
			return nil
		}
		return notRunning(err)
	}
	if whenIdle {
		work := ""
		if ev.Status != nil && ev.Status.Work != "" {
			work = ev.Status.Work
		} else if before.Status != nil && before.Status.Work != "" {
			work = before.Status.Work
		}
		if work != "" {
			fmt.Fprintf(stdout, "Queued restart for the dxh server once %s finishes (new prompts stay unblocked; pass --now to restart immediately).\n", work)
			return nil
		}
	}
	pid := before.Status.PID
	if ev.Status != nil {
		pid = ev.Status.PID
	}
	wait, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if cmd == backend.ControlStop {
		// Done only once it has gone: the database lock is free, so `stop && dxh` works.
		for processAlive(pid) {
			select {
			case <-wait.Done():
				if ctx.Err() != nil {
					return fmt.Errorf("interrupted while waiting for the dxh server (pid %d) to stop", pid)
				}
				return fmt.Errorf("the dxh server (pid %d) said it would stop but is still running", pid)
			case <-time.After(50 * time.Millisecond):
			}
		}
		fmt.Fprintf(stdout, "Stopped the dxh server for %s.\n", shortHomeDir(dbPath))
		return nil
	}
	for {
		after, err := ask(backend.ControlRequest{Command: backend.ControlStatus}, nil)
		if err == nil && after.Status.ServerID != before.Status.ServerID {
			fmt.Fprintf(stdout, "Restarted the dxh server for %s (dxh %s, pid %d).\n", shortHomeDir(dbPath), after.Status.DxhVersion, after.Status.PID)
			return nil
		}
		select {
		case <-wait.Done():
			if ctx.Err() != nil {
				return fmt.Errorf("interrupted while waiting for the dxh server to come back")
			}
			return fmt.Errorf("the dxh server didn't come back after restarting; see %s (a window starts one)", shortHomeDir(serverLogPath(dbPath)))
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func printServerStatus(w io.Writer, st backend.ServerStatus) {
	fmt.Fprintf(w, "dxh server for %s\n", shortHomeDir(st.DBPath))
	fmt.Fprintf(w, "  pid %d, dxh %s, up %s\n", st.PID, st.DxhVersion, time.Since(st.Started).Round(time.Second))
	fmt.Fprintf(w, "  windows: %d\n", st.Windows)
	fmt.Fprintf(w, "  window calls: %d active, %d rejected since start\n", st.ActiveCalls, st.RejectedCalls)
	switch {
	case st.Leaving != "":
		fmt.Fprintf(w, "  %s\n", st.Leaving)
	case st.Draining != "":
		fmt.Fprintf(w, "  %s once the work in flight is done\n", st.Draining)
	case st.Work != "":
		fmt.Fprintf(w, "  working: %s\n", st.Work)
	case st.StaysUp != "":
		fmt.Fprintf(w, "  idle, staying up: %s\n", st.StaysUp)
	case st.Windows > 0:
		fmt.Fprintf(w, "  idle\n")
	case st.IdleAfter > 0:
		fmt.Fprintf(w, "  idle: leaves after %s with no window\n", st.IdleAfter)
	default:
		fmt.Fprintf(w, "  idle: stays up (idle time 0)\n")
	}
}
