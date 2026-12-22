package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/host"
	"github.com/dexianta/dxh/internal/store"
)

// While `dxh server` is being built (docs/server.md §11), it sits behind DXH_SERVER=1:
//   - `dxh _server [--db path]` runs the server: it owns the database and every harness
//     connection, and serves windows on <db dir>/server.sock.
//   - a window started with DXH_SERVER=1 attaches to that server instead of opening the
//     database itself. `dxh .` attaches to the same server and filters to the folder.
//
// `dxh server` still means the phone relay until 0.3.0 renames it `dxh relay`.

const envServer = "DXH_SERVER"

func serverModeEnabled() bool { return os.Getenv(envServer) == "1" }

// serverSocketPath is where the server for dbPath listens: next to the database, so a window on
// a test database (--db) never reaches the real server (§8.1).
func serverSocketPath(dbPath string) string {
	return filepath.Join(filepath.Dir(dbPath), "server.sock")
}

// serverScrubbedEnv are variables the server must not keep from whatever started it: the tmux
// pane of a window (an old dxh would switch into it, reading the lock record), and a dxh
// session's identity and bridge (the server's harnesses get their own).
var serverScrubbedEnv = []string{"TMUX", "TMUX_PANE", "DXH_TASK_ID", "DXH_SESSION_NAME", "DXH_TASK_TOKEN", "DXH_BRIDGE_SOCK"}

func runSessionServer(args []string, stderr io.Writer) error {
	dbFlag := ""
	spawned := false
	var ready *os.File // told once the server serves (server_spawn.go)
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
		default:
			return fmt.Errorf("unknown argument %q (usage: dxh _server [--db path])", arg)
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

	releaseLock, sole, confirmed, owner := acquireServerLock(dbPath)
	if !sole {
		if spawned {
			logger.Printf("another server owns %s; leaving it to that one", shortHomeDir(dbPath))
		}
		return fmt.Errorf("%w: %s", errServerRunning, formatAlreadyRunningMessage(dbPath, owner))
	}
	defer releaseLock()

	h, err := host.Open(host.Options{
		DBPath:   dbPath,
		Isolated: isolated,
		OwnsLock: confirmed,
		Update:   hostUpdate,
	})
	if err != nil {
		return err
	}
	defer h.Close()
	if h.BridgeNotice != "" {
		logger.Print(h.BridgeNotice)
	}
	h.StartOwnerWork()
	if h.StartNetwork() {
		logger.Print("phone link resumed")
	}
	h.ResumePausedWork(func(resumed, waiting int, err error) {
		logger.Printf("picked back up paused work in %d sessions (%d still waiting) %v", resumed, waiting, errOrEmpty(err))
	})

	sock := serverSocketPath(dbPath)
	ln, err := backend.ListenUnix(sock)
	if err != nil {
		return err
	}
	srv := backend.NewServer(backend.ServerOptions{
		DxhVersion: core.Version,
		Open: func(hello backend.Hello) (backend.Backend, func(), error) {
			c := h.ConnectRemote()
			logger.Printf("window attached (dxh %s%s)", hello.DxhVersion, scopeNote(hello.Scope))
			return c, func() {
				c.Close()
				logger.Print("window detached")
			}, nil
		},
		Logf: logger.Printf,
	})
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	how := ""
	if spawned {
		how = ", started by a window"
	}
	logger.Printf("serving %s on %s (pid %d, dxh %s%s)", shortHomeDir(dbPath), shortHomeDir(sock), os.Getpid(), core.Version, how)
	if ready != nil {
		_, _ = ready.Write([]byte{1})
		_ = ready.Close()
	}

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	select {
	case sig := <-sigs:
		logger.Printf("%v: stopping", sig)
		// Like a TUI killed mid-turn: what this stops is picked back up on the next start.
		h.Mgr.MarkUncleanExit()
	case err := <-served:
		if err != nil {
			logger.Printf("serving stopped: %v", err)
		}
	}
	_ = srv.Close()
	return nil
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
	c, _, err := backend.DialSpawning(ctx, sock, backend.Hello{DxhVersion: core.Version, Scope: scope}, spawner.Spawn)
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

func errOrEmpty(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
