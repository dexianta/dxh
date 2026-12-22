package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
)

// A window that finds no server starts one (docs/server.md §8.1): `dxh _server --spawned`,
// detached in its own session, with its output in server.log next to the database. Two windows
// starting servers at once is fine: the server that loses the database lock exits with
// exitServerRunning and both windows reach the one that won.

// exitServerRunning is the exit status of a server that found another one owning the database.
const exitServerRunning = 3

// maxServerLog is how big server.log grows before the next server start moves it aside.
const maxServerLog = 4 << 20

// errServerRunning: another server owns the database.
var errServerRunning = errors.New("another dxh server owns the database")

// serverLogPath is where a spawned server writes: next to its database, so a server on a test
// database (--db) leaves nothing in ~/.dxh (named as serverFile names the socket).
func serverLogPath(dbPath string) string {
	return serverFile(dbPath, ".log")
}

// openServerLog opens the log a spawned server for dbPath writes to, starting a fresh one past
// maxServerLog. A --db in a folder that doesn't exist yet gets the folder: the server would
// create it, but its log goes there first.
func openServerLog(dbPath string) (*os.File, string, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, "", err
	}
	logPath := serverLogPath(dbPath)
	if fi, err := os.Stat(logPath); err == nil && fi.Size() > maxServerLog {
		_ = os.Rename(logPath, logPath+".1")
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, "", err
	}
	return f, logPath, nil
}

// serverSpawner starts servers for one database, one at a time.
type serverSpawner struct {
	dbPath string

	mu      sync.Mutex
	running bool  // a server it started hasn't exited
	failed  error // why the last one exited before serving, if not for losing the race
}

// Spawn is a backend.Spawner: it starts a server unless one it started is still coming up, and
// reports a server that exited for a reason other than another one owning the database.
func (s *serverSpawner) Spawn() error {
	if testing.Testing() {
		// The test binary isn't dxh: it would run the tests again as a "server". Tests serve
		// in-process instead (runSessionServer, backend.DialSpawning with a hook).
		return errors.New("not starting a dxh server from a test")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return nil
	}
	if err := s.failed; err != nil {
		s.failed = nil
		return err
	}
	exe, err := defaultExecutablePath() // the binary on disk now, as /reload runs it
	if err != nil {
		return err
	}
	logf, logPath, err := openServerLog(s.dbPath)
	if err != nil {
		return fmt.Errorf("starting the dxh server: %w", err)
	}
	defer logf.Close() // the child has its own copy
	// The server writes a byte to the pipe once it serves: one that dies after that crashed or
	// was killed, which says nothing about whether the next one will start.
	ready, readyW, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("starting the dxh server: %w", err)
	}
	defer readyW.Close() // the child has its own copy
	args := []string{"_server", "--spawned", "--ready-fd", "3"}
	if def, _, derr := resolveDBPath(""); derr != nil || filepath.Clean(def) != filepath.Clean(s.dbPath) {
		args = append(args, "--db", s.dbPath)
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(s.dbPath)
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.Env = scrubbedEnv(os.Environ())
	cmd.ExtraFiles = []*os.File{readyW}                  // fd 3
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // outlives the window and its terminal
	if err := cmd.Start(); err != nil {
		ready.Close()
		return fmt.Errorf("starting the dxh server: %w", err)
	}
	s.running = true
	go func() {
		var b [1]byte
		n, _ := ready.Read(b[:]) // a byte once it serves, or EOF when it exits first
		ready.Close()
		err := cmd.Wait() // reaps it, while this window lives
		s.mu.Lock()
		defer s.mu.Unlock()
		s.running = false
		s.failed = spawnFailure(s.dbPath, logPath, n > 0, err)
	}()
	return nil
}

// spawnFailure is why a server a window started won't serve, or nil when the window should
// just keep dialing: it served before it exited (crashed or killed; the next may be fine), or
// it lost the database to another server, which the window reaches. Losing it to an older dxh
// that opens the database itself is a failure: no server answers until that one quits.
func spawnFailure(dbPath, logPath string, served bool, exit error) error {
	var ee *exec.ExitError
	switch {
	case served || exit == nil:
		return nil
	case !(errors.As(exit, &ee) && ee.ExitCode() == exitServerRunning):
		return fmt.Errorf("the dxh server exited (%v). From %s:\n%s", exit, shortHomeDir(logPath), logTail(logPath, 12))
	}
	if o := readTUILockOwner(dbPath + ".lock"); o.PID > 0 && !o.Server && processAlive(o.PID) {
		return olderDxhHolds(dbPath, o)
	}
	return nil
}

// olderDxhHolds is the error for a database an older dxh (before 0.3.0, a window that opens the
// database itself) has open, which keeps any server from starting.
func olderDxhHolds(dbPath string, o tuiLockOwner) error {
	return errors.New(olderDxhText(dbPath, o) + ", then run dxh again")
}

// scrubbedEnv is env without what a server mustn't inherit from the window starting it.
func scrubbedEnv(env []string) []string {
	out := env[:0:0]
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		drop := false
		for _, s := range serverScrubbedEnv {
			if k == s {
				drop = true
				break
			}
		}
		if !drop {
			out = append(out, kv)
		}
	}
	return out
}

// logTail is the last n lines of the file at path.
func logTail(path string, n int) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "(no log)"
	}
	lines := bytes.Split(bytes.TrimRight(b, "\n"), []byte("\n"))
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return string(bytes.Join(lines, []byte("\n")))
}
