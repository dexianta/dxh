package work

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestPersonalMemoryCRUDAndIsolation(t *testing.T) {
	base := Config{DataDir: t.TempDir()}
	base.ApplyDefaults()
	u1Cfg, err := base.ForUser("u_alice")
	if err != nil {
		t.Fatalf("ForUser alice: %v", err)
	}
	u2Cfg, err := base.ForUser("u_bob")
	if err != nil {
		t.Fatalf("ForUser bob: %v", err)
	}

	r1 := NewRegistry(u1Cfg)
	defer r1.Close()
	r2 := NewRegistry(u2Cfg)
	defer r2.Close()

	// Empty initially.
	if got, err := r1.ReadMemory(); err != nil || got != "" {
		t.Fatalf("initial ReadMemory: got (%q, %v), want empty", got, err)
	}
	if sec := r1.MemoryPromptSection(); sec != "" {
		t.Fatalf("expected empty prompt section when no memory exists, got %q", sec)
	}

	// Append entries for Alice.
	if _, err := r1.UpdateMemory("append", "- Default Microset project: RSSB"); err != nil {
		t.Fatalf("UpdateMemory append 1: %v", err)
	}
	if _, err := r1.UpdateMemory("append", "- Keep summaries under 5 bullets"); err != nil {
		t.Fatalf("UpdateMemory append 2: %v", err)
	}
	got, err := r1.ReadMemory()
	if err != nil {
		t.Fatalf("ReadMemory: %v", err)
	}
	if !strings.Contains(got, "RSSB") || !strings.Contains(got, "5 bullets") {
		t.Fatalf("unexpected memory content: %q", got)
	}

	// File permissions must be 0600 and Bob must not see Alice's memory.
	fi, err := os.Stat(u1Cfg.UserMemoryPath())
	if err != nil {
		t.Fatalf("stat MEMORY.md: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 perms, got %o", fi.Mode().Perm())
	}
	if bobMem, err := r2.ReadMemory(); err != nil || bobMem != "" {
		t.Fatalf("bob should not see alice memory: got (%q, %v)", bobMem, err)
	}

	// Prompt section injects personal memory cleanly without exposing internal filenames.
	if sec := r1.MemoryPromptSection(); !strings.Contains(sec, "## Personal Memory") || strings.Contains(sec, "MEMORY.md") || !strings.Contains(sec, "RSSB") {
		t.Fatalf("unexpected MemoryPromptSection: %q", sec)
	}

	// Size cap enforced.
	tooBig := strings.Repeat("x", MaxMemoryBytes+10)
	if err := r1.SaveMemory(tooBig); err == nil {
		t.Fatal("expected SaveMemory > MaxMemoryBytes to fail")
	}

	// Blank save clears the file.
	if err := r1.SaveMemory("   \n"); err != nil {
		t.Fatalf("clear SaveMemory: %v", err)
	}
	if _, err := os.Stat(u1Cfg.UserMemoryPath()); !os.IsNotExist(err) {
		t.Fatalf("expected MEMORY.md to be removed when cleared")
	}

	// Symlink escape refused.
	outside := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.WriteFile(outside, []byte("secret"), 0o600)
	_ = os.MkdirAll(u2Cfg.DataDir, 0o700)
	if err := os.Symlink(outside, u2Cfg.UserMemoryPath()); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := r2.ReadMemory(); err == nil {
		t.Fatal("expected symlink MEMORY.md read to fail")
	}
	if err := r2.SaveMemory("hi"); err == nil {
		t.Fatal("expected symlink MEMORY.md write to fail")
	}

	// Concurrent updates must be race-free.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = r1.UpdateMemory("append", "- concurrent note")
			_, _ = r1.ReadMemory()
		}()
	}
	wg.Wait()
}
