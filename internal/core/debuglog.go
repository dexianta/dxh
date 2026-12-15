package core

import (
	"flag"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"sync/atomic"
)

const defaultLogMaxBytes = 2 << 20 // 2 MiB per log file (+ 1 rotated backup = 4 MiB max)

var (
	globalLog      atomic.Pointer[slog.Logger]
	defaultLogOnce sync.Once
	discardLogger  = slog.New(slog.NewTextHandler(io.Discard, nil))
)

type rotatingFileWriter struct {
	mu       sync.Mutex
	path     string
	maxBytes int64
	f        *os.File
	size     int64
}

func newRotatingFileWriter(path string, maxBytes int64) (*rotatingFileWriter, error) {
	if maxBytes <= 0 {
		maxBytes = defaultLogMaxBytes
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if filepath.Base(dir) == ".dxh" {
		_ = os.Chmod(dir, 0o700)
	}
	w := &rotatingFileWriter{path: path, maxBytes: maxBytes}
	if err := w.openLocked(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *rotatingFileWriter) openLocked() error {
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_ = os.Chmod(w.path, 0o600)
	var size int64
	if info, err := f.Stat(); err == nil {
		size = info.Size()
	}
	w.f = f
	w.size = size
	return nil
}

func (w *rotatingFileWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		if err := w.openLocked(); err != nil {
			return 0, err
		}
	}
	if w.size+int64(len(p)) > w.maxBytes && w.size > 0 {
		_ = w.f.Close()
		w.f = nil
		_ = os.Rename(w.path, w.path+".1")
		if err := w.openLocked(); err != nil {
			return 0, err
		}
	}
	n, err := w.f.Write(p)
	w.size += int64(n)
	return n, err
}

// DefaultLogPath returns ~/.dxh/dxh.log.
func DefaultLogPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".dxh", "dxh.log"), nil
}

// InitFileLog configures the global structured logger to write to path with size rotation.
func InitFileLog(path string) error {
	return initFileLogWithLimit(path, defaultLogMaxBytes)
}

func initFileLogWithLimit(path string, maxBytes int64) error {
	w, err := newRotatingFileWriter(path, maxBytes)
	if err != nil {
		return err
	}
	h := slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelInfo})
	globalLog.Store(slog.New(h))
	return nil
}

// InitDefaultLog initializes ~/.dxh/dxh.log once for production processes.
// Under `go test`, it stays a no-op so unit tests never touch the user's home log.
func InitDefaultLog() {
	if flag.Lookup("test.v") != nil {
		return
	}
	defaultLogOnce.Do(func() {
		if globalLog.Load() != nil {
			return
		}
		path, err := DefaultLogPath()
		if err != nil {
			return
		}
		_ = InitFileLog(path)
	})
}

// SetLogger overrides the global logger (useful for tests or custom sinks).
func SetLogger(l *slog.Logger) {
	globalLog.Store(l)
}

// Log returns the active structured logger, lazily initializing ~/.dxh/dxh.log outside tests.
func Log() *slog.Logger {
	if l := globalLog.Load(); l != nil {
		return l
	}
	InitDefaultLog()
	if l := globalLog.Load(); l != nil {
		return l
	}
	return discardLogger
}

func LogInfo(msg string, args ...any)  { Log().Info(msg, args...) }
func LogWarn(msg string, args ...any)  { Log().Warn(msg, args...) }
func LogError(msg string, args ...any) { Log().Error(msg, args...) }

// RecoverPanic recovers a panic in a background goroutine and logs its stack trace
// instead of crashing the interactive TUI or background daemon.
func RecoverPanic(name string) {
	if r := recover(); r != nil {
		Log().Error("goroutine panic recovered",
			"goroutine", name,
			"panic", r,
			"stack", string(debug.Stack()),
		)
	}
}

// LogPanic records a panic value with the current stack in the debug log.
func LogPanic(name string, r any) {
	Log().Error("goroutine panic",
		"goroutine", name,
		"panic", r,
		"stack", string(debug.Stack()),
	)
}

// CrashOnPanic logs a panic with its stack and then lets it go on, so the process still
// crashes loudly. Use it where carrying on after a panic is unsafe: a goroutine that may
// hold a lock (with explicit unlocks) or that other code relies on to keep running.
// RecoverPanic is for work whose failure is self-contained.
func CrashOnPanic(name string) {
	if r := recover(); r != nil {
		LogPanic(name, r)
		panic(r)
	}
}

// SafeGo runs fn in a goroutine guarded by RecoverPanic.
func SafeGo(name string, fn func()) {
	go func() {
		defer RecoverPanic(name)
		fn()
	}()
}
