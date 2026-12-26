package remote

import (
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/manager"
)

func TestListFiles(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	for _, name := range []string{"src/reader.py", "README.md", ".ssh/key", ".npmrc", ".codex/auth.json",
		".git/x", ".dxh/x", "node_modules/x", ".next/x", "dist/x", "build/x", "vendor/x", ".venv/x",
		"src/__pycache__/x", ".cache/x", "target/x"} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("hello"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	list := func(path string) (*FileListView, error) {
		return listFilesForRemote(t.Context(), path, root, []string{root})
	}
	got, err := list("")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".codex", "src", "README.md", "src/reader.py"}
	if got.RelRoot != "." || got.Truncated || len(got.Entries) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i, entry := range got.Entries {
		if entry.RelPath != want[i] || entry.Path != filepath.Join(got.Root, want[i]) || entry.IsDir != (i < 2) || (!entry.IsDir && entry.Size != 5) {
			t.Fatalf("%+v", entry)
		}
	}
	sub, err := list("src")
	if err != nil || sub.RelRoot != "src" || len(sub.Entries) != 1 || sub.Entries[0].RelPath != "reader.py" {
		t.Fatalf("%+v %v", sub, err)
	}
	for _, path := range []string{outside, "..", "escape", ".ssh", "README.md"} {
		if _, err := list(path); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
}

func TestListFilesBounded(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	for i := 0; i <= maxFileListEntries; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("file-%04d", i)), nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := listFilesForRemote(t.Context(), "", root, []string{root})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Truncated || len(got.Entries) == 0 || len(got.Entries) > maxFileListEntries {
		t.Fatalf("truncated=%v count=%d", got.Truncated, len(got.Entries))
	}
}

func TestFilePreviewPolicies(t *testing.T) {
	s := NewServer(ServerConfig{ServePWA: true})
	defer s.Close()
	csp := s.pageCSP(httptest.NewRequest("GET", "/", nil))
	if !strings.Contains(csp, "frame-src 'self' blob:;") {
		t.Fatal(csp)
	}
}

func fileReaderRelay(t *testing.T, m *manager.Manager, taskID string) (string, string) {
	t.Helper()
	srv := NewServer(ServerConfig{HostToken: "tok", ServePWA: true})
	t.Cleanup(srv.Close)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	a, err := StartAgent(m, AgentConfig{ServerURL: ts.URL, HostToken: "tok", DefaultTaskID: taskID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Stop)
	waitForCondition(t, 5*time.Second, "registration", func() bool { return a.Status().Connected })
	return ts.URL, a.Status().ShareURL
}

func TestListFilesWS(t *testing.T) {
	m, dir := hqFixture(t, nil)
	task := hqTestThread(t, m, dir, "Files")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main"), 0644); err != nil {
		t.Fatal(err)
	}
	url, link := fileReaderRelay(t, m, task)
	client := dialTestPhoneClient(t, url, link)
	for _, path := range []string{"", t.TempDir()} {
		if err := writeWSJSON(t.Context(), client, ClientEnvelope{Type: "list_files", ReqID: "list", Path: path}); err != nil {
			t.Fatal(err)
		}
		res := waitForClientType(t, client, "file_list", nil)
		if res.ReqID != "list" || res.OK != (path == "") || (res.OK && (res.FileListView == nil || len(res.Entries) != 1 || res.Entries[0].RelPath != "main.go")) {
			t.Fatalf("unexpected reply %+v", res)
		}
	}
}
