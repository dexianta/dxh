package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/host"
	"github.com/dexianta/dxh/internal/store"
	"github.com/dexianta/dxh/internal/tui"
)

// `dxh server` (docs/server.md) owns the database and every harness connection, and serves
// dxh windows on <db dir>/server.sock. A window that finds none starts one (server_spawn.go);
// `dxh .` attaches to the same server and filters to its folder. `dxh _server` is the same
// server under the name windows and restarts use.

// serverSocketPath is where the server for dbPath listens: next to the database, so a window on
// a test database (--db) never reaches the real server (§8.1).
func serverSocketPath(dbPath string) string {
	return serverFile(dbPath, ".sock")
}

// serverFile names a file a server keeps next to its database. A database named dxh.db (the
// default, and what tests use) keeps the plain name, server<ext>; any other gets one of its own,
// server-<hash of its name><ext>, so two databases in one folder never share a server's socket
// or log. The hash keeps the socket path short (macOS allows 104 bytes).
func serverFile(dbPath, ext string) string {
	dir, base := filepath.Split(dbPath)
	if base == "dxh.db" {
		return filepath.Join(dir, "server"+ext)
	}
	sum := sha256.Sum256([]byte(base))
	return filepath.Join(dir, "server-"+hex.EncodeToString(sum[:4])+ext)
}

// sameDB reports whether a and b name the same database file: equal paths, or (through a
// symlinked folder, /tmp on macOS) the same file.
func sameDB(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	fa, errA := os.Stat(a)
	fb, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(fa, fb)
}

// serverScrubbedEnv are variables the server must not keep from whatever started it: the tmux
// pane of a window (an old dxh would switch into it, reading the lock record), a dxh session's
// identity and bridge (the server's harnesses get their own), and what a /reload hands the
// window it execs (which session to reopen, the toast): the window takes those only after it
// has dialed, and a dxh started in a harness's shell would jump into that session.
var serverScrubbedEnv = []string{"TMUX", "TMUX_PANE", "DXH_TASK_ID", "DXH_SESSION_NAME", "DXH_TASK_TOKEN", "DXH_BRIDGE_SOCK",
	tui.EnvReloadTaskID, tui.EnvReloadNote, tui.EnvReloadAltScreen}

// scopedRecheck is how often the server looks whether an older `dxh .` window that held its
// database at the start has quit.
const scopedRecheck = 30 * time.Second

// peerReplyGrace is how long a server a peer updated waits before it may restart: time for the
// answer to reach the peer and the reload to reach its windows.
const peerReplyGrace = 2 * time.Second

// defaultServerIdle is how long a server with no window and nothing going on waits before it
// exits (docs/server.md §8.2). Nothing is lost when it does: sessions revive by id. Scheduled jobs
// that are on count as something going on (Host.BusyReason), as they only run in a server.
const defaultServerIdle = 10 * time.Minute

// envServerIdle overrides defaultServerIdle with a duration ("30m"), or "0" to stay up for good
// (always-on machines). `_server --idle` overrides both.
const envServerIdle = "DXH_SERVER_IDLE"

// idleOwner is what idleExit asks of the sessions' owner (host.Host).
type idleOwner interface {
	BusyReason() string
	DrainIfIdle() string
}

// idleExit returns a channel closed once srv has had no window and owner nothing going on for
// idleAfter. Before closing it, it closes srv with the owner drained, so no window attaches and
// no turn starts on the way out. With idleAfter <= 0 it never closes.
func idleExit(srv *backend.Server, owner idleOwner, idleAfter time.Duration, stop <-chan struct{}) <-chan struct{} {
	done := make(chan struct{})
	if idleAfter <= 0 {
		return done
	}
	every := min(max(idleAfter/10, 10*time.Millisecond), 30*time.Second)
	go func() {
		quietSince := time.Now()
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
			}
			if srv.Windows() > 0 || owner.BusyReason() != "" {
				quietSince = time.Now()
				continue
			}
			if time.Since(quietSince) < idleAfter {
				continue
			}
			if srv.CloseIfIdle(func() bool { return owner.DrainIfIdle() == "" }) {
				close(done)
				return
			}
			quietSince = time.Now() // something came up at the last moment
		}
	}()
	return done
}

// serverIdleFrom reads envServerIdle, falling back to defaultServerIdle.
func serverIdleFrom(env string) (time.Duration, error) {
	if strings.TrimSpace(env) == "" {
		return defaultServerIdle, nil
	}
	return parseIdle(env)
}

func parseIdle(v string) (time.Duration, error) {
	v = strings.TrimSpace(v)
	if v == "0" {
		return 0, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("bad idle time %q (a duration like 30m, or 0 to stay up)", v)
	}
	return d, nil
}

func runSessionServer(args []string, stderr io.Writer) error {
	dbFlag, idleFlag := "", ""
	spawned := false
	idleAfter, err := serverIdleFrom(os.Getenv(envServerIdle))
	if err != nil {
		return fmt.Errorf("%s: %w", envServerIdle, err)
	}
	var ready *os.File // told once the server serves (server_spawn.go)
	defer func() {
		if ready != nil {
			_ = ready.Close()
		}
	}()
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; {
		case arg == "--spawned":
			spawned = true // started by a window, detached, writing to server.log
		case arg == "--ready-fd":
			if i+1 >= len(args) {
				return fmt.Errorf("flag %s requires a file descriptor", arg)
			}
			i++
			fd, err := strconv.Atoi(args[i])
			if err != nil || fd < 3 {
				return fmt.Errorf("flag --ready-fd: bad file descriptor %q", args[i])
			}
			// Not for the harnesses this server starts: one holding it open would hide this
			// server exiting from the window that started it.
			syscall.CloseOnExec(fd)
			ready = os.NewFile(uintptr(fd), "ready")
		case arg == "--db" || arg == "-db":
			if i+1 >= len(args) {
				return fmt.Errorf("flag %s requires a path", arg)
			}
			i++
			dbFlag = args[i]
		case strings.HasPrefix(arg, "--db="):
			dbFlag = strings.TrimPrefix(arg, "--db=")
		case arg == "--idle" || strings.HasPrefix(arg, "--idle="):
			v, ok := strings.CutPrefix(arg, "--idle=")
			if !ok {
				if i+1 >= len(args) {
					return fmt.Errorf("flag --idle requires a duration")
				}
				i++
				v = args[i]
			}
			if idleAfter, err = parseIdle(v); err != nil {
				return fmt.Errorf("flag --idle: %w", err)
			}
			idleFlag = v
		default:
			return fmt.Errorf("unknown argument %q (usage: dxh _server [--db path] [--idle 10m])", arg)
		}
	}
	dbPath, isolated, err := resolveDBPath(dbFlag)
	if err != nil {
		return err
	}
	for _, k := range serverScrubbedEnv {
		_ = os.Unsetenv(k)
	}
	logger := log.New(stderr, "dxh server: ", log.LstdFlags)

	lockRelease, sole, confirmed, owner := acquireServerLock(dbPath)
	if !sole {
		if spawned {
			holder := "another server"
			if !owner.Server && owner.PID > 0 {
				holder = fmt.Sprintf("an older dxh (pid %d)", owner.PID)
			}
			logger.Printf("%s owns %s; leaving it to that one", holder, shortHomeDir(dbPath))
		}
		return fmt.Errorf("%w: %s", errServerRunning, formatAlreadyRunningMessage(dbPath, owner))
	}
	var releaseOnce sync.Once
	releaseLock := func() { releaseOnce.Do(lockRelease) }
	defer releaseLock()

	// Older `dxh .` windows' databases come over before the manager reads the main one. They
	// belonged to the default database only (a `--db` window never had any), so another one
	// mustn't take them.
	waiting := &scopedWaiting{}
	if !isolated {
		waiting.busy = importScopedDBs(dbPath, confirmed, logger.Printf)
	}

	// A peer or phone update replaces the binary on disk: run it once the work in flight is
	// done, and not before the caller has its answer (an idle server would otherwise close the
	// link the answer goes out on). A phone can also force an immediate restart when busy.
	var controlPtr atomic.Pointer[serverControl]
	update := func(ctx context.Context, checkOnly bool, version string) (host.UpdateOutcome, error) {
		out, err := hostUpdate(ctx, checkOnly, version)
		if err == nil && out.Updated {
			if c := controlPtr.Load(); c != nil {
				time.AfterFunc(peerReplyGrace, func() { c.whenIdle(leaveRestart, "dxh "+out.LatestVersion) })
			}
		}
		return out, err
	}
	restartServer := func(now bool) error {
		c := controlPtr.Load()
		if c == nil {
			return fmt.Errorf("server control not ready")
		}
		if now {
			time.AfterFunc(peerReplyGrace, func() { c.restartNow() })
		} else {
			time.AfterFunc(peerReplyGrace, func() { c.whenIdle(leaveRestart, "the dxh on disk") })
		}
		return nil
	}
	h, err := host.Open(host.Options{
		DBPath:        dbPath,
		Isolated:      isolated,
		OwnsLock:      confirmed,
		Update:        update,
		RestartServer: restartServer,
	})
	if err != nil {
		return err
	}
	defer h.Close()
	if h.BridgeNotice != "" {
		logger.Print(h.BridgeNotice)
	}

	sock := serverSocketPath(dbPath)
	ln, err := backend.ListenUnix(sock)
	if err != nil {
		return err
	}
	control := newServerControl(h, nil, dbPath, idleAfter, logger.Printf)
	bringOver := func(name string) {
		logger.Printf("%s is free now: restarting once idle to bring it over", name)
		control.whenIdle(leaveRestart, "dxh "+core.Version+" to bring over "+name)
	}
	srv := backend.NewServer(backend.ServerOptions{
		DxhVersion: core.Version,
		Control:    control.handle,
		Draining:   func() bool { return h.Draining() != "" },
		PeerWindow: h.ProxyPeerWindow,
		Open: func(hello backend.Hello) (backend.Backend, func(), error) {
			if hello.DB != "" && !sameDB(hello.DB, dbPath) {
				return nil, nil, fmt.Errorf("this dxh server serves %s, not %s", shortHomeDir(dbPath), shortHomeDir(hello.DB))
			}
			// The window's environment is what its harnesses run with (§8.5), less what names
			// that window's own tmux pane or dxh session. Never logged.
			c := h.ConnectRemote(scrubbedEnv(hello.Env))
			logger.Printf("window attached (dxh %s%s)", hello.DxhVersion, scopeNote(hello.Scope))
			if name, free := waiting.check(); free {
				bringOver(name)
			}
			return c, func() {
				c.Close()
				logger.Print("window detached")
			}, nil
		},
		Logf: logger.Printf,
	})
	control.srv = srv
	controlPtr.Store(control)

	// Start owner/network goroutines only after control and control.srv are published so
	// remote update/restart callbacks can never race with serverControl initialization.
	h.StartOwnerWork()
	if h.StartNetwork() {
		logger.Print("phone link resumed")
	}
	h.ResumePausedWork(func(resumed, waiting int, err error) {
		line := fmt.Sprintf("picked back up paused work in %s", countNoun(resumed, "session"))
		if waiting > 0 {
			line += fmt.Sprintf(" (%d still waiting)", waiting)
		}
		if err != nil {
			line += ": " + err.Error()
		}
		logger.Print(line)
	})
	go waiting.watch(scopedRecheck, control.quit, bringOver)
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	how := ""
	if spawned {
		how = ", started by a window"
	}
	if idleAfter > 0 {
		how += fmt.Sprintf(", leaving after %v idle", idleAfter)
	}
	logger.Printf("serving %s on %s (pid %d, dxh %s%s)", shortHomeDir(dbPath), shortHomeDir(sock), os.Getpid(), core.Version, how)
	if ready != nil {
		_, _ = ready.Write([]byte{1})
		_ = ready.Close()
		ready = nil
	}

	stopIdle := make(chan struct{})
	defer close(stopIdle)
	defer close(control.quit)
	idle := idleExit(srv, h, idleAfter, stopIdle)

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	var leaving leaveKind
	select {
	case <-idle:
		logger.Printf("no window and nothing going on for %v: stopping", idleAfter)
	case leaving = <-control.leave:
	case sig := <-sigs:
		logger.Printf("%v: stopping", sig)
		// Like a TUI killed mid-turn: what this stops is picked back up on the next start.
		h.Mgr.MarkUncleanExit()
	case err := <-served:
		if err != nil {
			logger.Printf("serving stopped: %v", err)
			break
		}
		// Serving ends cleanly only once the server is closed, which only leaving when idle
		// does before here; it closes idle just after.
		select {
		case <-idle:
			logger.Printf("no window and nothing going on for %v: stopping", idleAfter)
		case <-time.After(time.Second):
			logger.Print("serving stopped")
		}
	}
	switch leaving {
	case 0:
		_ = srv.Close()
		return nil
	case leaveStop:
		logger.Print("the work in flight is done: stopping")
		_ = srv.Shutdown(backend.ByeStopped)
		return nil
	case leaveStopNow:
		// A deliberate quit: what this interrupts is recorded as stopped, for /reload.
		logger.Print("stopping now")
		_ = srv.Shutdown(backend.ByeStopped)
		return nil
	}

	// After a rollback or an older --version, the dxh on disk may predate the server and exit
	// at once: windows would keep starting it. Stop instead; its windows open the database
	// themselves. That goes for an upgrade a window asked for before the rollback too.
	exe, exeErr := defaultExecutablePath()
	if exeErr == nil {
		if v, err := serverBinaryVersion(exe); err != nil || !canServe(v) {
			what := "dxh " + v
			if err != nil {
				what = fmt.Sprintf("a dxh that didn't say its version (%v)", err)
			}
			logger.Printf("the binary on disk is %s, which doesn't run a server: stopping instead of restarting", what)
			_ = srv.Shutdown(backend.ByeStopped)
			return nil
		}
	}
	if leaving == leaveUpgrade {
		if srv.Windows() > 0 {
			// The window that asked starts its newer dxh; the others reconnect to it.
			logger.Print("leaving for a newer dxh, which its windows start")
			_ = srv.Shutdown(backend.ByeUpgrading)
			return nil
		}
		// No window to start it: run the binary on disk again, so a phone keeps its server.
		logger.Print("leaving for a newer dxh with no window to start it: running the binary on disk")
	}

	// Restarting: tell windows to wait for it, close everything (Exec skips deferred calls),
	// and run the binary on disk in this process's place.
	if leaving == leaveRestartNow {
		h.Mgr.SetResumeAfterRestart(true) // the next server picks the interrupted work back up
	}
	logger.Printf("restarting%s", map[bool]string{true: " now", false: ""}[leaving == leaveRestartNow])
	_ = srv.Shutdown(backend.ByeRestarting)
	signal.Stop(sigs)
	h.Close()
	releaseLock()
	if exeErr != nil {
		return fmt.Errorf("restarting: %w", exeErr) // its windows start the next server
	}
	db := ""
	if dbFlag != "" {
		db = dbPath // absolute: a manual server's working directory may be anywhere
	}
	if err := execServer(exe, serverArgs(spawned, db, idleFlag)); err != nil {
		return fmt.Errorf("restarting %s: %w", exe, err)
	}
	return nil
}

// firstServerVersion is the first dxh release whose binary runs a server.
const firstServerVersion = "0.3.0"

// canServe reports whether a dxh binary of version v runs a server: this version, or any
// from firstServerVersion on.
func canServe(v string) bool {
	if v == core.Version {
		return true
	}
	c, ok := core.CompareVersions(v, firstServerVersion)
	return ok && c >= 0
}

// serverBinaryVersion asks the dxh binary at exe for its version. Tests replace it: the test
// binary isn't dxh.
var serverBinaryVersion = func(exe string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, exe, "version").Output()
	if err != nil {
		return "", err
	}
	v := strings.TrimSpace(string(out))
	v = strings.TrimPrefix(strings.TrimPrefix(v, "dxh "), "v")
	if v == "" || strings.ContainsAny(v, " \n") {
		return "", fmt.Errorf("unexpected version output %q", strings.TrimSpace(string(out)))
	}
	return v, nil
}

// resolveDBPath turns a --db flag into the database path, and reports whether it is a database
// other than the default one.
func resolveDBPath(flag string) (path string, isolated bool, err error) {
	def, err := store.DefaultDBPath()
	if err != nil {
		return "", false, err
	}
	if flag == "" {
		return def, false, nil
	}
	path, err = filepath.Abs(flag)
	if err != nil {
		return "", false, err
	}
	return path, filepath.Clean(path) != filepath.Clean(def), nil
}

// dialServer attaches a window to the server for dbPath, starting one if none answers.
func dialServer(dbPath, scope string) (*backend.Client, error) {
	sock := serverSocketPath(dbPath)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	spawner := &serverSpawner{dbPath: dbPath}
	c, _, err := backend.DialSpawning(ctx, sock, backend.Hello{DxhVersion: core.Version, Scope: scope, Env: os.Environ(), DB: dbPath}, spawner.Spawn)
	if err != nil {
		return nil, fmt.Errorf("attaching to the dxh server on %s: %w", shortHomeDir(sock), err)
	}
	return c, nil
}

func scopeNote(scope string) string {
	if scope == "" {
		return ""
	}
	return ", folder " + shortHomeDir(scope)
}

// countNoun is "1 session" or "2 sessions".
func countNoun(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
