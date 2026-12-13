package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRotatingFileLogAndRecoverPanic(t *testing.T) {
	prev := globalLog.Load()
	defer globalLog.Store(prev)

	logPath := filepath.Join(t.TempDir(), "dxh.log")
	if err := initFileLogWithLimit(logPath, 512); err != nil {
		t.Fatalf("initFileLogWithLimit: %v", err)
	}

	// Verify panic recovery logs panic + stack without crashing.
	func() {
		defer RecoverPanic("test.sync")
		panic("boom-for-test")
	}()

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	text := string(data)
	if !strings.Contains(text, "goroutine panic recovered") || !strings.Contains(text, "boom-for-test") || !strings.Contains(text, "test.sync") {
		t.Fatalf("expected panic record in log, got:\n%s", text)
	}

	// Verify SafeGo also recovers panics asynchronously without crashing.
	SafeGo("test.async", func() {
		panic("async-boom")
	})
	deadline := time.Now().Add(2 * time.Second)
	for {
		data, _ = os.ReadFile(logPath)
		if strings.Contains(string(data), "async-boom") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for SafeGo panic log, got:\n%s", string(data))
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Verify rotation creates .1 backup when limit is exceeded.
	for i := 0; i < 20; i++ {
		LogWarn("rotation test entry", "seq", i, "payload", strings.Repeat("x", 40))
	}
	if _, err := os.Stat(logPath + ".1"); err != nil {
		t.Fatalf("expected rotated backup log %s.1: %v", logPath, err)
	}
}
