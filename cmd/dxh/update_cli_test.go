package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/core"
)

func buildTestTarGz(t *testing.T, binName string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	if err := tw.WriteHeader(&tar.Header{
		Name:     binName,
		Mode:     0o755,
		Size:     int64(len(content)),
		Typeflag: tar.TypeReg,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b   string
		want   int
		wantOK bool
	}{
		{"0.1.0", "0.2.0", -1, true},
		{"v0.1.0", "0.1.0", 0, true},
		{"0.10.0", "0.2.0", 1, true},
		{"1.0.0-rc1", "1.0.0", -1, true},
		{"1.0.0", "1.0.0-rc1", 1, true},
		{"0.2.0+build1", "0.2.0", 0, true},
		{"dev", "0.1.0", 0, false},
		{"0.1.x", "0.1.0", 0, false},
	}
	for _, tc := range cases {
		got, ok := core.CompareVersions(tc.a, tc.b)
		if ok != tc.wantOK || got != tc.want {
			t.Fatalf("core.CompareVersions(%q, %q) = (%d, %v), want (%d, %v)", tc.a, tc.b, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestValidateUpdateURL(t *testing.T) {
	if err := validateUpdateURL("https://api.github.com/repos/dexianta/dxh/releases/latest"); err != nil {
		t.Fatalf("expected https allowed, got %v", err)
	}
	if err := validateUpdateURL("http://127.0.0.1:8080/releases"); err != nil {
		t.Fatalf("expected localhost http allowed, got %v", err)
	}
	if err := validateUpdateURL("http://example.com/dxh.tar.gz"); err == nil {
		t.Fatalf("expected non-localhost http URL to be rejected")
	}
}

func TestAutomaticUpdateRequiresChecksums(t *testing.T) {
	binPath := filepath.Join(t.TempDir(), "dxh")
	if err := os.WriteFile(binPath, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/dexianta/dxh/releases/latest" {
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(ghRelease{
			TagName: "v0.2.0",
			Assets: []ghAsset{{
				Name: "dxh_0.2.0_darwin_arm64.tar.gz", BrowserDownloadURL: "http://" + r.Host + "/archive",
			}},
		})
	}))
	defer srv.Close()

	cfg := updateConfig{
		CurrentVersion: "0.1.0", APIBase: srv.URL, GOOS: "darwin", GOARCH: "arm64",
		ExecutablePath: binPath, HTTPClient: srv.Client(), Automatic: true,
	}
	if res, err := executeUpdateResult(context.Background(), cfg); err == nil || res.Updated || !strings.Contains(err.Error(), "missing checksums.txt") {
		t.Fatalf("expected automatic install to reject a release without checksums, got %+v, %v", res, err)
	}
	// Manual updates must ALSO require checksums.txt.
	cfg.Automatic = false
	if res, err := executeUpdateResult(context.Background(), cfg); err == nil || res.Updated || !strings.Contains(err.Error(), "missing checksums.txt") {
		t.Fatalf("expected manual install to reject a release without checksums, got %+v, %v", res, err)
	}
	if bin, err := os.ReadFile(binPath); err != nil || string(bin) != "old binary" {
		t.Fatalf("expected to keep original binary, got %q, %v", bin, err)
	}
}

func TestUpdateSmokeTestAndRollback(t *testing.T) {
	badBin := []byte("#!/bin/sh\nexit 1\n")
	badArchive := buildTestTarGz(t, "dxh", badBin)
	badSum := sha256.Sum256(badArchive)

	goodBin := []byte("#!/bin/sh\necho dxh v0.2.0\n")
	goodArchive := buildTestTarGz(t, "dxh", goodBin)
	goodSum := sha256.Sum256(goodArchive)

	serveGood := false
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assetName := "dxh_0.2.0_darwin_arm64.tar.gz"
		switch r.URL.Path {
		case "/repos/dexianta/dxh/releases/latest":
			_ = json.NewEncoder(w).Encode(ghRelease{
				TagName: "v0.2.0",
				Assets: []ghAsset{
					{Name: assetName, BrowserDownloadURL: srv.URL + "/archive"},
					{Name: "checksums.txt", BrowserDownloadURL: srv.URL + "/checksums.txt"},
				},
			})
		case "/archive":
			if serveGood {
				_, _ = w.Write(goodArchive)
			} else {
				_, _ = w.Write(badArchive)
			}
		case "/checksums.txt":
			sum := badSum
			if serveGood {
				sum = goodSum
			}
			fmt.Fprintf(w, "%s  %s\n", hex.EncodeToString(sum[:]), assetName)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	binDir := t.TempDir()
	homeDir := t.TempDir()
	binPath := filepath.Join(binDir, "dxh")
	origBin := []byte("#!/bin/sh\necho dxh v0.1.0\n")
	if err := os.WriteFile(binPath, origBin, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Failing smoke test aborts before replacing the binary.
	cfg := updateConfig{
		CurrentVersion: "0.1.0", APIBase: srv.URL, GOOS: "darwin", GOARCH: "arm64",
		ExecutablePath: binPath, HomeDir: homeDir, HTTPClient: srv.Client(),
	}
	if _, err := executeUpdateResult(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), "smoke test") {
		t.Fatalf("expected smoke test failure, got %v", err)
	}
	if got, _ := os.ReadFile(binPath); !bytes.Equal(got, origBin) {
		t.Fatalf("failed smoke test must leave original binary untouched, got %q", string(got))
	}

	// 2. Valid update saves ~/.dxh/dxh.prev and --rollback restores the original binary.
	serveGood = true
	if res, err := executeUpdateResult(context.Background(), cfg); err != nil || !res.Updated {
		t.Fatalf("expected valid update to succeed, got %+v, %v", res, err)
	}
	if got, _ := os.ReadFile(binPath); !bytes.Equal(got, goodBin) {
		t.Fatalf("expected updated binary, got %q", string(got))
	}
	var rbOut bytes.Buffer
	if err := rollbackExecutable(binPath, homeDir, &rbOut); err != nil {
		t.Fatalf("rollbackExecutable failed: %v", err)
	}
	if got, _ := os.ReadFile(binPath); !bytes.Equal(got, origBin) {
		t.Fatalf("rollback did not restore original binary, got %q", string(got))
	}
}

func TestExecuteUpdateEndToEnd(t *testing.T) {
	newBinContent := []byte("#!/bin/sh\necho dxh v0.2.0\n")
	archiveBytes := buildTestTarGz(t, "dxh", newBinContent)
	sum := sha256.Sum256(archiveBytes)
	validChecksum := hex.EncodeToString(sum[:])

	assetName := "dxh_0.2.0_darwin_arm64.tar.gz"
	serveBadChecksum := false
	var requestedPaths []string

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedPaths = append(requestedPaths, r.URL.Path)
		switch r.URL.Path {
		case "/repos/dexianta/dxh/releases/latest", "/repos/dexianta/dxh/releases/tags/v0.2.0":
			rel := ghRelease{
				TagName: "v0.2.0",
				HTMLURL: "https://github.com/dexianta/dxh/releases/tag/v0.2.0",
				Assets: []ghAsset{
					{Name: assetName, BrowserDownloadURL: srv.URL + "/download/" + assetName},
					{Name: "checksums.txt", BrowserDownloadURL: srv.URL + "/download/checksums.txt"},
				},
			}
			_ = json.NewEncoder(w).Encode(rel)
		case "/download/" + assetName:
			_, _ = w.Write(archiveBytes)
		case "/download/checksums.txt":
			cs := validChecksum
			if serveBadChecksum {
				cs = strings.Repeat("0", 64)
			}
			fmt.Fprintf(w, "%s  %s\n", cs, assetName)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	binDir := t.TempDir()
	binPath := filepath.Join(binDir, "dxh")
	oldBinContent := []byte("#!/bin/sh\necho dxh v0.1.0\n")
	if err := os.WriteFile(binPath, oldBinContent, 0o755); err != nil {
		t.Fatal(err)
	}

	homeDir := t.TempDir()
	// Installed regular skill dir for claude -> should be refreshed.
	claudeSkillDir := filepath.Join(homeDir, ".claude", "skills", "dxh")
	if err := os.MkdirAll(claudeSkillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claudeSkillDir, "SKILL.md"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Symlinked skill dir for agents -> should NOT be overwritten/refreshed.
	repoSkill := t.TempDir()
	if err := os.MkdirAll(filepath.Join(homeDir, ".agents", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(repoSkill, filepath.Join(homeDir, ".agents", "skills", "dxh")); err != nil {
		t.Fatal(err)
	}

	// 1. --check reports update available without touching binary.
	var out bytes.Buffer
	err := executeUpdate(context.Background(), updateConfig{
		CurrentVersion: "0.1.0",
		Repo:           "dexianta/dxh",
		APIBase:        srv.URL,
		GOOS:           "darwin",
		GOARCH:         "arm64",
		CheckOnly:      true,
		ExecutablePath: binPath,
		HomeDir:        homeDir,
		HTTPClient:     srv.Client(),
		Stdout:         &out,
	})
	if err != nil {
		t.Fatalf("--check failed: %v", err)
	}
	if !strings.Contains(out.String(), "Update available: v0.1.0 -> v0.2.0") {
		t.Fatalf("unexpected --check output: %q", out.String())
	}
	gotBin, _ := os.ReadFile(binPath)
	if !bytes.Equal(gotBin, oldBinContent) {
		t.Fatalf("--check must not modify binary")
	}

	// 2. Bad checksum aborts before modifying binary.
	serveBadChecksum = true
	out.Reset()
	err = executeUpdate(context.Background(), updateConfig{
		CurrentVersion: "0.1.0",
		Repo:           "dexianta/dxh",
		APIBase:        srv.URL,
		GOOS:           "darwin",
		GOARCH:         "arm64",
		ExecutablePath: binPath,
		HomeDir:        homeDir,
		HTTPClient:     srv.Client(),
		Stdout:         &out,
	})
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected checksum mismatch error, got %v", err)
	}
	gotBin, _ = os.ReadFile(binPath)
	if !bytes.Equal(gotBin, oldBinContent) {
		t.Fatalf("checksum failure must leave original binary untouched")
	}

	// 3. A verified automatic update replaces the binary and refreshes the installed skill.
	serveBadChecksum = false
	out.Reset()
	var syncedTargets []string
	err = executeUpdate(context.Background(), updateConfig{
		CurrentVersion: "0.1.0",
		Repo:           "dexianta/dxh",
		APIBase:        srv.URL,
		GOOS:           "darwin",
		GOARCH:         "arm64",
		Automatic:      true,
		RefreshSkill:   true,
		ExecutablePath: binPath,
		HomeDir:        homeDir,
		HTTPClient:     srv.Client(),
		Stdout:         &out,
		RunSkillSync: func(_ context.Context, gotPath, targetName string) error {
			if gotPath != binPath {
				t.Errorf("expected skill sync to run new binary %q, got %q", binPath, gotPath)
			}
			syncedTargets = append(syncedTargets, targetName)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("valid update failed: %v", err)
	}
	gotBin, err = os.ReadFile(binPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotBin, newBinContent) {
		t.Fatalf("binary was not updated: got %q", string(gotBin))
	}
	if fi, err := os.Stat(binPath); err != nil || fi.Mode().Perm()&0o111 == 0 {
		t.Fatalf("updated binary should be executable, err=%v mode=%v", err, fi.Mode())
	}
	entries, _ := os.ReadDir(binDir)
	if len(entries) != 1 || entries[0].Name() != "dxh" {
		t.Fatalf("expected clean binDir with only dxh, got %+v", entries)
	}
	if len(syncedTargets) != 1 || syncedTargets[0] != "claude" {
		t.Fatalf("expected only installed non-symlink skill target 'claude' refreshed, got %+v", syncedTargets)
	}
	if !strings.Contains(out.String(), "Updated dxh: v0.1.0 -> v0.2.0") || !strings.Contains(out.String(), "Refreshed bundled dxh skill (claude)") {
		t.Fatalf("unexpected update output:\n%s", out.String())
	}

	// 4. Already up-to-date skips download when --force is not set.
	out.Reset()
	beforeReqs := len(requestedPaths)
	err = executeUpdate(context.Background(), updateConfig{
		CurrentVersion: "0.2.0",
		Repo:           "dexianta/dxh",
		APIBase:        srv.URL,
		GOOS:           "darwin",
		GOARCH:         "arm64",
		ExecutablePath: binPath,
		HomeDir:        homeDir,
		HTTPClient:     srv.Client(),
		Stdout:         &out,
	})
	if err != nil {
		t.Fatalf("up-to-date check failed: %v", err)
	}
	if !strings.Contains(out.String(), "already up to date") {
		t.Fatalf("expected already up to date message, got %q", out.String())
	}
	if len(requestedPaths)-beforeReqs != 1 {
		t.Fatalf("expected only release metadata request when up to date, got %v", requestedPaths[beforeReqs:])
	}

	// 5. Pinned --version hits /releases/tags/v0.2.0 even with bare "0.2.0".
	out.Reset()
	err = executeUpdate(context.Background(), updateConfig{
		CurrentVersion: "0.1.0",
		TargetVersion:  "0.2.0",
		Repo:           "dexianta/dxh",
		APIBase:        srv.URL,
		GOOS:           "darwin",
		GOARCH:         "arm64",
		CheckOnly:      true,
		ExecutablePath: binPath,
		HomeDir:        homeDir,
		HTTPClient:     srv.Client(),
		Stdout:         &out,
	})
	if err != nil {
		t.Fatalf("pinned --version failed: %v", err)
	}
	lastReq := requestedPaths[len(requestedPaths)-1]
	if lastReq != "/repos/dexianta/dxh/releases/tags/v0.2.0" {
		t.Fatalf("expected tag endpoint, got %q", lastReq)
	}
}

func TestEnvWithReloadReplacesAndSetsVars(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"DXH_RELOAD_TASK_ID=old-task",
		"DXH_RELOAD_NOTE=old-note",
		"HOME=/tmp/home",
	}
	got := envWithReloadAlt(base, "task-42", "✓ Updated dxh v0.1.0 → v0.2.0", false)

	found := map[string]int{}
	values := map[string]string{}
	for _, kv := range got {
		k, v, ok := strings.Cut(kv, "=")
		if ok {
			found[k]++
			values[k] = v
		}
	}
	if found["DXH_RELOAD_TASK_ID"] != 1 || values["DXH_RELOAD_TASK_ID"] != "task-42" {
		t.Fatalf("expected single DXH_RELOAD_TASK_ID=task-42, got count=%d val=%q", found["DXH_RELOAD_TASK_ID"], values["DXH_RELOAD_TASK_ID"])
	}
	if found["DXH_RELOAD_NOTE"] != 1 || values["DXH_RELOAD_NOTE"] != "✓ Updated dxh v0.1.0 → v0.2.0" {
		t.Fatalf("expected single DXH_RELOAD_NOTE, got count=%d val=%q", found["DXH_RELOAD_NOTE"], values["DXH_RELOAD_NOTE"])
	}
	if values["PATH"] != "/usr/bin" || values["HOME"] != "/tmp/home" {
		t.Fatalf("expected unrelated env vars preserved, got %+v", values)
	}
}

func TestSafeUpdateHTTPClientRejectsInsecureRedirectAndStripsAuth(t *testing.T) {
	c := safeUpdateHTTPClient(&http.Client{})

	// HTTPS -> plain HTTP non-loopback redirect must be rejected.
	originReq, _ := http.NewRequest(http.MethodGet, "https://github.com/dexianta/dxh/releases/latest", nil)
	originReq.Header.Set("Authorization", "Bearer secret-token")
	badHop, _ := http.NewRequest(http.MethodGet, "http://evil.example.com/dxh.tar.gz", nil)
	if err := c.CheckRedirect(badHop, []*http.Request{originReq}); err == nil {
		t.Fatal("expected CheckRedirect to reject non-loopback http:// downgrade")
	}

	// Cross-host HTTPS redirect is allowed, and Authorization must be stripped.
	goodHop, _ := http.NewRequest(http.MethodGet, "https://objects.githubusercontent.com/dxh.tar.gz", nil)
	goodHop.Header.Set("Authorization", "Bearer secret-token")
	if err := c.CheckRedirect(goodHop, []*http.Request{originReq}); err != nil {
		t.Fatalf("expected HTTPS cross-host redirect allowed, got %v", err)
	}
	if got := goodHop.Header.Get("Authorization"); got != "" {
		t.Fatalf("Authorization header leaked across hosts: %q", got)
	}
}
