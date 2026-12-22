package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/tui"
)

func TestUpdateCheckCacheFreshness(t *testing.T) {
	path := filepath.Join(t.TempDir(), "update-check.json")
	now := time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC)
	if _, ok := readUpdateCheckCache(path, now); ok {
		t.Fatal("no cache file: nothing cached")
	}
	writeUpdateCheckCache(path, "0.2.43", now)
	if v, ok := readUpdateCheckCache(path, now.Add(29*time.Minute)); !ok || v != "0.2.43" {
		t.Fatalf("fresh cache: got %q, %v", v, ok)
	}
	if _, ok := readUpdateCheckCache(path, now.Add(updateCheckCacheMaxAge)); ok {
		t.Fatal("stale cache must be refetched")
	}
	if _, ok := readUpdateCheckCache(path, now.Add(-time.Minute)); ok {
		t.Fatal("a cache from the future (clock change) must be refetched")
	}
}

// An automatic check right after a restart answers from the cache, without asking GitHub.
func TestAutomaticCheckUsesTheCache(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	// Server goroutines may still read core.Version. Use a newer cached
	// version without mutating the process-wide version.
	const cachedVersion = "9999.0.0"
	currentVersion := strings.TrimPrefix(strings.TrimSpace(core.Version), "v")
	if err := os.MkdirAll(filepath.Join(home, ".dxh"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeUpdateCheckCache(filepath.Join(home, ".dxh", "update-check.json"), cachedVersion, time.Now())

	res, err := runTUIUpdate(context.Background(), tui.UpdateOptions{Automatic: true, CheckOnly: true, NoticeOnly: true})
	if err != nil || res.LatestVersion != cachedVersion || res.UpToDate || res.CurrentVersion != currentVersion {
		t.Fatalf("want cached %s as an update from %s, got %+v, %v", cachedVersion, currentVersion, res, err)
	}
}
