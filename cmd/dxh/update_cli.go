package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/host"
	"github.com/dexianta/dxh/internal/tui"
)

const (
	defaultUpdateRepo    = "dexianta/dxh"
	defaultUpdateAPIBase = "https://api.github.com"
	maxReleaseArchiveLen = 128 << 20 // 128 MiB safety cap
)

type ghRelease struct {
	TagName string    `json:"tag_name"`
	HTMLURL string    `json:"html_url"`
	Assets  []ghAsset `json:"assets"`
}

type ghAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type updateConfig struct {
	CurrentVersion string
	Repo           string
	APIBase        string
	TargetVersion  string
	GOOS           string
	GOARCH         string
	CheckOnly      bool
	Force          bool
	Automatic      bool
	RefreshSkill   bool
	ExecutablePath string
	HomeDir        string
	HTTPClient     *http.Client
	AuthToken      string
	Stdout         io.Writer
	RunSkillSync   func(ctx context.Context, binPath, targetName string) error
	SmokeTest      func(ctx context.Context, stagedPath string) error
}

func runUpdate(args []string, stdout io.Writer) error {
	for _, a := range args {
		if a == "-h" || a == "--help" || a == "help" {
			printUpdateUsage(stdout)
			return nil
		}
	}

	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	checkOnly := fs.Bool("check", false, "Check whether a newer release is available without installing")
	version := fs.String("version", "", "Install a specific release version (e.g. v0.2.0 or 0.2.0)")
	force := fs.Bool("force", false, "Reinstall even if already on the target version")
	repo := fs.String("repo", defaultUpdateRepo, "GitHub repository in owner/name format")
	noSkill := fs.Bool("no-skill", false, "Skip refreshing already-installed dxh agent skill copies")
	rollback := fs.Bool("rollback", false, "Restore the previous dxh binary saved before the last update")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q (use --version <tag> to pin a release)", fs.Arg(0))
	}

	exePath, err := defaultExecutablePath()
	if err != nil {
		return err
	}
	homeDir, _ := os.UserHomeDir()
	if *rollback {
		if err := rollbackExecutable(exePath, homeDir, stdout); err != nil {
			return err
		}
		tellServerAboutInstall(stdout, exePath)
		return nil
	}

	apiBase := strings.TrimSpace(os.Getenv("DXH_UPDATE_API_BASE"))
	if apiBase == "" {
		apiBase = defaultUpdateAPIBase
	}
	token := strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
	if token == "" {
		token = strings.TrimSpace(os.Getenv("GH_TOKEN"))
	}

	cfg := updateConfig{
		CurrentVersion: core.Version,
		Repo:           strings.TrimSpace(*repo),
		APIBase:        apiBase,
		TargetVersion:  strings.TrimSpace(*version),
		GOOS:           runtime.GOOS,
		GOARCH:         runtime.GOARCH,
		CheckOnly:      *checkOnly,
		Force:          *force,
		RefreshSkill:   !*noSkill,
		ExecutablePath: exePath,
		HomeDir:        homeDir,
		HTTPClient:     &http.Client{Timeout: 90 * time.Second},
		AuthToken:      token,
		Stdout:         stdout,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	res, err := executeUpdateResult(ctx, cfg)
	if err == nil && res.Updated {
		tellServerAboutInstall(stdout, exePath)
	}
	return err
}

// tellServerAboutInstall asks the dxh server running on the default database, if any, to run
// the dxh now at exe once its work in flight is done (docs/server.md §8.4). A dxh that predates
// the server can't: the server stops then instead (see canServe), and that dxh's windows open
// the database themselves.
func tellServerAboutInstall(stdout io.Writer, exe string) {
	dbPath, _, err := resolveDBPath("")
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req := backend.ControlRequest{Command: backend.ControlRestart, WhenIdle: true}
	if _, err := backend.Control(ctx, serverSocketPath(dbPath), req, nil); err != nil {
		return // none running, or one that can't be asked
	}
	v, verr := serverBinaryVersion(exe)
	switch {
	case verr != nil || !canServe(v):
		fmt.Fprintf(stdout, "The running dxh server stops once its current work is done: dxh %s doesn't run one, and its windows open the database themselves.\n", v)
	default:
		fmt.Fprintf(stdout, "The running dxh server restarts as dxh %s once its current work is done.\n", v)
	}
}

func printUpdateUsage(w io.Writer) {
	fmt.Fprintln(w, `Usage:
  dxh update [flags]

Flags:
  --check             Check whether a newer release is available without installing
  --version <tag>     Install a specific release version (e.g. v0.2.0 or 0.2.0)
  --force             Reinstall even if already on the latest/target version
  --repo <owner/repo> GitHub repository to fetch releases from (default: dexianta/dxh)
  --no-skill          Skip refreshing already-installed dxh agent skill copies
  --rollback          Restore the previous dxh binary saved before the last update`)
}

type updateResult struct {
	CurrentVersion string
	LatestVersion  string
	Updated        bool
	UpToDate       bool
	ExecutablePath string
	ReleaseURL     string
}

func executeUpdate(ctx context.Context, cfg updateConfig) error {
	_, err := executeUpdateResult(ctx, cfg)
	return err
}

func defaultExecutablePath() (string, error) {
	exePath, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("locate current executable: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil && resolved != "" {
		exePath = resolved
	}
	return exePath, nil
}

// hostUpdate installs a new dxh when a peer asks (/peer update run on the other machine).
func hostUpdate(ctx context.Context, checkOnly bool, targetVersion string) (host.UpdateOutcome, error) {
	// The server running this restarts itself once the peer has its answer (runSessionServer):
	// asking its own socket now would let an idle one leave before the reply is out.
	res, err := installUpdate(ctx, tui.UpdateOptions{Automatic: true, CheckOnly: checkOnly, TargetVersion: targetVersion})
	return host.UpdateOutcome{
		CurrentVersion: res.CurrentVersion,
		LatestVersion:  res.LatestVersion,
		ExecutablePath: res.ExecutablePath,
		Updated:        res.Updated,
		UpToDate:       res.UpToDate,
	}, err
}

// runTUIUpdate is a window's /update: it installs, and the server follows once its work is done.
func runTUIUpdate(ctx context.Context, opts tui.UpdateOptions) (tui.UpdateResult, error) {
	res, err := installUpdate(ctx, opts)
	if err == nil && res.Updated {
		tellServerAboutInstall(io.Discard, res.ExecutablePath) // the window says /reload; the server follows when idle
	}
	return res, err
}

// installUpdate checks for (and unless opts.CheckOnly, installs) a newer dxh.
func installUpdate(ctx context.Context, opts tui.UpdateOptions) (tui.UpdateResult, error) {
	apiBase := defaultUpdateAPIBase
	if !opts.Automatic {
		if custom := strings.TrimSpace(os.Getenv("DXH_UPDATE_API_BASE")); custom != "" {
			apiBase = custom
		}
	}
	token := strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
	if token == "" {
		token = strings.TrimSpace(os.Getenv("GH_TOKEN"))
	}
	exePath, err := defaultExecutablePath()
	if err != nil {
		return tui.UpdateResult{}, err
	}
	homeDir, _ := os.UserHomeDir()
	cfg := updateConfig{
		CurrentVersion: core.Version,
		Repo:           defaultUpdateRepo,
		APIBase:        apiBase,
		TargetVersion:  strings.TrimSpace(opts.TargetVersion),
		GOOS:           runtime.GOOS,
		GOARCH:         runtime.GOARCH,
		CheckOnly:      opts.CheckOnly,
		Force:          opts.Force,
		Automatic:      opts.Automatic,
		RefreshSkill:   true,
		ExecutablePath: exePath,
		HomeDir:        homeDir,
		HTTPClient:     &http.Client{Timeout: 90 * time.Second},
		AuthToken:      token,
		Stdout:         io.Discard,
	}
	// Automatic checks reuse a recent answer, so restarts and reloads don't each ask GitHub.
	cachePath := ""
	if homeDir != "" && apiBase == defaultUpdateAPIBase && cfg.TargetVersion == "" {
		cachePath = filepath.Join(homeDir, ".dxh", "update-check.json")
	}
	if cachePath != "" && opts.Automatic && opts.CheckOnly {
		if latest, ok := readUpdateCheckCache(cachePath, time.Now()); ok {
			cur := strings.TrimPrefix(strings.TrimSpace(core.Version), "v")
			cmp, comparable := core.CompareVersions(cur, latest)
			return tui.UpdateResult{CurrentVersion: cur, LatestVersion: latest, UpToDate: !comparable || cmp >= 0, ExecutablePath: exePath}, nil
		}
	}
	res, err := executeUpdateResult(ctx, cfg)
	if err == nil && cachePath != "" && res.LatestVersion != "" {
		writeUpdateCheckCache(cachePath, res.LatestVersion, time.Now())
	}
	return tui.UpdateResult{
		CurrentVersion: res.CurrentVersion,
		LatestVersion:  res.LatestVersion,
		Updated:        res.Updated,
		UpToDate:       res.UpToDate,
		ExecutablePath: res.ExecutablePath,
		ReleaseURL:     res.ReleaseURL,
	}, err
}

// updateCheckCacheMaxAge is how long an automatic check trusts the last answer from GitHub.
const updateCheckCacheMaxAge = 30 * time.Minute

// updateCheckCache (~/.dxh/update-check.json) holds the newest release the last check saw.
type updateCheckCache struct {
	Latest    string    `json:"latest"`
	CheckedAt time.Time `json:"checkedAt"`
}

func readUpdateCheckCache(path string, now time.Time) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	var c updateCheckCache
	if json.Unmarshal(data, &c) != nil || c.Latest == "" {
		return "", false
	}
	if age := now.Sub(c.CheckedAt); age < 0 || age >= updateCheckCacheMaxAge {
		return "", false
	}
	return c.Latest, true
}

func writeUpdateCheckCache(path, latest string, now time.Time) {
	if data, err := json.Marshal(updateCheckCache{Latest: latest, CheckedAt: now}); err == nil {
		_ = discover.WriteFileAtomic(path, data)
	}
}

func envWithReloadAlt(base []string, taskID, note string, keepAltScreen bool) []string {
	prefixTask := tui.EnvReloadTaskID + "="
	prefixNote := tui.EnvReloadNote + "="
	prefixAlt := tui.EnvReloadAltScreen + "="
	out := make([]string, 0, len(base)+3)
	for _, kv := range base {
		if strings.HasPrefix(kv, prefixTask) || strings.HasPrefix(kv, prefixNote) || strings.HasPrefix(kv, prefixAlt) {
			continue
		}
		out = append(out, kv)
	}
	if taskID = strings.TrimSpace(taskID); taskID != "" {
		out = append(out, prefixTask+taskID)
	}
	if note = strings.TrimSpace(note); note != "" {
		out = append(out, prefixNote+note)
	}
	if keepAltScreen {
		out = append(out, prefixAlt+"1")
	}
	return out
}

func execReload(req *tui.ReloadRequest, keepAltScreen bool, dbFlag string) error {
	exePath := strings.TrimSpace(req.ExecutablePath)
	if exePath == "" {
		var err error
		exePath, err = defaultExecutablePath()
		if err != nil {
			return err
		}
	}
	if err := waitForServerToLeave(dbFlag, exePath, os.Stderr); err != nil {
		return err
	}
	if req.RestartServerNow {
		restartServerForReload(dbFlag, true)
	} else if req.RestartServerWhenIdle {
		restartServerForReload(dbFlag, false)
	}
	argv := os.Args
	if len(argv) == 0 {
		argv = []string{exePath}
	}
	env := envWithReloadAlt(os.Environ(), req.TaskID, req.Note, keepAltScreen)
	return syscall.Exec(exePath, argv, env)
}

// queryServerStatus asks the running dxh server for dbFlag whether it has work in flight.
func queryServerStatus(ctx context.Context, dbFlag string) (tui.ServerStatusSnapshot, error) {
	dbPath, _, err := resolveDBPath(dbFlag)
	if err != nil {
		return tui.ServerStatusSnapshot{}, err
	}
	ev, err := backend.Control(ctx, serverSocketPath(dbPath), backend.ControlRequest{Command: backend.ControlStatus}, nil)
	if err != nil || ev.Status == nil {
		return tui.ServerStatusSnapshot{}, err
	}
	return tui.ServerStatusSnapshot{
		Version: ev.Status.DxhVersion,
		Work:    ev.Status.Work,
		Leaving: ev.Status.Leaving,
	}, nil
}

// requestServerRestart asks the dxh server for dbFlag to restart (now=true interrupts and
// auto-resumes work in flight; now=false queues a restart once work in flight finishes).
func requestServerRestart(ctx context.Context, dbFlag string, now bool) error {
	dbPath, _, err := resolveDBPath(dbFlag)
	if err != nil {
		return err
	}
	sock := serverSocketPath(dbPath)
	req := backend.ControlRequest{Command: backend.ControlRestart, Now: now, WhenIdle: !now}
	_, err = backend.Control(ctx, sock, req, nil)
	if backend.NobodyListening(err) {
		return nil
	}
	return err
}

// restartServerForReload forwards a confirmed server restart before syscall.Exec launches
// the reloaded window. For an immediate restart (now=true), it briefly waits for the old
// server to hand off to the replacement so the re-exec'd window attaches cleanly.
func restartServerForReload(dbFlag string, now bool) {
	dbPath, _, err := resolveDBPath(dbFlag)
	if err != nil {
		return
	}
	sock := serverSocketPath(dbPath)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req := backend.ControlRequest{Command: backend.ControlRestart, Now: now, WhenIdle: !now}
	ev, err := backend.Control(ctx, sock, req, nil)
	if err != nil || !now {
		return
	}
	oldID := ""
	if ev.Status != nil {
		oldID = ev.Status.ServerID
	}
	waitDeadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(waitDeadline) {
		qctx, qcancel := context.WithTimeout(ctx, 500*time.Millisecond)
		st, sErr := backend.Control(qctx, sock, backend.ControlRequest{Command: backend.ControlStatus}, nil)
		qcancel()
		if backend.NobodyListening(sErr) {
			// Server exited and hasn't rebound yet; the re-exec'd window will dial/start it.
			return
		}
		if sErr == nil && st.Status != nil && (oldID == "" || st.Status.ServerID != oldID) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// waitForServerToLeave readies a reload into the dxh at exe. One from before 0.3.0 opens the
// database in the window's own process and gives up at once while a server holds it (after
// /update to an older version, say): ask the window's server to stop once its work is done (an
// install told only the default one), and wait until it has and its lock is free.
func waitForServerToLeave(dbFlag, exe string, out io.Writer) error {
	// Only a dxh known to predate the server: one whose version doesn't read (a dev build) dials
	// a server like this one does.
	v, err := serverBinaryVersion(exe)
	if err != nil {
		return nil
	}
	if c, ok := core.CompareVersions(v, firstServerVersion); !ok || c >= 0 {
		return nil
	}
	dbPath, _, err := resolveDBPath(dbFlag)
	if err != nil {
		return nil
	}
	sock := serverSocketPath(dbPath)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ask := func(req backend.ControlRequest) error {
		qctx, cancel := context.WithTimeout(ctx, statusTimeout)
		defer cancel()
		_, err := backend.Control(qctx, sock, req, nil)
		return err
	}
	if err := ask(backend.ControlRequest{Command: backend.ControlRestart, WhenIdle: true}); backend.NobodyListening(err) {
		return nil
	}
	fmt.Fprintf(out, "dxh: dxh %s opens the database itself, so it waits for the dxh server to finish its work and stop… (Ctrl-C leaves it running)\n", v)
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("left before the dxh server stopped; run dxh once it has (`dxh server status` shows what it waits for)")
		case <-time.After(200 * time.Millisecond):
		}
		if backend.NobodyListening(ask(backend.ControlRequest{Command: backend.ControlStatus})) && lockFree(dbPath+".lock") {
			return nil
		}
	}
}

func executeUpdateResult(ctx context.Context, cfg updateConfig) (updateResult, error) {
	if cfg.Stdout == nil {
		cfg.Stdout = io.Discard
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 90 * time.Second}
	}
	if cfg.Repo == "" {
		cfg.Repo = defaultUpdateRepo
	}
	if cfg.APIBase == "" {
		cfg.APIBase = defaultUpdateAPIBase
	}
	if err := validateUpdateURL(cfg.APIBase); err != nil {
		return updateResult{}, err
	}

	rel, err := fetchGitHubRelease(ctx, cfg)
	if err != nil {
		return updateResult{}, err
	}

	curVer := strings.TrimPrefix(strings.TrimSpace(cfg.CurrentVersion), "v")
	latestVer := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	if latestVer == "" {
		return updateResult{}, errors.New("release metadata returned empty tag_name")
	}

	cmp, comparable := core.CompareVersions(curVer, latestVer)
	upToDate := false
	if cfg.Automatic {
		upToDate = !comparable || cmp >= 0
	} else if cfg.TargetVersion == "" {
		upToDate = (comparable && cmp >= 0) || (!comparable && curVer == latestVer)
	} else {
		upToDate = curVer == latestVer
	}

	res := updateResult{
		CurrentVersion: curVer,
		LatestVersion:  latestVer,
		UpToDate:       upToDate,
		ExecutablePath: cfg.ExecutablePath,
		ReleaseURL:     rel.HTMLURL,
	}

	if cfg.CheckOnly {
		if upToDate {
			fmt.Fprintf(cfg.Stdout, "dxh v%s is up to date.\n", curVer)
			return res, nil
		}
		if rel.HTMLURL != "" {
			fmt.Fprintf(cfg.Stdout, "Update available: v%s -> v%s (%s)\n", curVer, latestVer, rel.HTMLURL)
		} else {
			fmt.Fprintf(cfg.Stdout, "Update available: v%s -> v%s\n", curVer, latestVer)
		}
		fmt.Fprintln(cfg.Stdout, "Run `dxh update` to install.")
		return res, nil
	}

	if upToDate && !cfg.Force {
		fmt.Fprintf(cfg.Stdout, "dxh v%s is already up to date.\n", curVer)
		return res, nil
	}

	assetName := fmt.Sprintf("dxh_%s_%s_%s.tar.gz", latestVer, cfg.GOOS, cfg.GOARCH)
	archiveURL := findAssetURL(rel.Assets, assetName)
	if archiveURL == "" {
		return res, fmt.Errorf("release v%s has no prebuilt archive %q for %s/%s", latestVer, assetName, cfg.GOOS, cfg.GOARCH)
	}
	if err := validateUpdateURL(archiveURL); err != nil {
		return res, err
	}
	checksumURL := findAssetURL(rel.Assets, "checksums.txt")
	if checksumURL == "" {
		return res, fmt.Errorf("release v%s is missing checksums.txt", latestVer)
	}

	fmt.Fprintf(cfg.Stdout, "Downloading dxh v%s (%s/%s)...\n", latestVer, cfg.GOOS, cfg.GOARCH)
	archiveBytes, err := downloadBytes(ctx, cfg.HTTPClient, archiveURL, "", maxReleaseArchiveLen)
	if err != nil {
		return res, fmt.Errorf("download %s: %w", assetName, err)
	}

	if err := validateUpdateURL(checksumURL); err != nil {
		return res, err
	}
	checksumBytes, err := downloadBytes(ctx, cfg.HTTPClient, checksumURL, "", 1<<20)
	if err != nil {
		return res, fmt.Errorf("download checksums.txt: %w", err)
	}
	expectedHex, ok := parseChecksumFile(checksumBytes, assetName)
	if !ok {
		return res, fmt.Errorf("checksums.txt does not list %s", assetName)
	}
	sum := sha256.Sum256(archiveBytes)
	actualHex := hex.EncodeToString(sum[:])
	if !strings.EqualFold(actualHex, expectedHex) {
		return res, fmt.Errorf("checksum mismatch for %s: got %s, want %s", assetName, actualHex, expectedHex)
	}

	binBytes, err := extractBinaryFromTarGz(archiveBytes, "dxh")
	if err != nil {
		return res, fmt.Errorf("extract %s: %w", assetName, err)
	}

	smokeFn := cfg.SmokeTest
	if smokeFn == nil {
		smokeFn = defaultUpdateSmokeTest
	}
	if err := replaceExecutableAtomically(ctx, cfg.ExecutablePath, cfg.HomeDir, binBytes, smokeFn); err != nil {
		return res, err
	}
	res.Updated = true

	fmt.Fprintf(cfg.Stdout, "Updated dxh: v%s -> v%s (%s)\n", curVer, latestVer, cfg.ExecutablePath)

	if cfg.RefreshSkill && cfg.HomeDir != "" {
		refreshInstalledSkills(ctx, cfg)
	}
	return res, nil
}

func fetchGitHubRelease(ctx context.Context, cfg updateConfig) (ghRelease, error) {
	base := strings.TrimRight(cfg.APIBase, "/")
	var endpoint string
	if cfg.TargetVersion != "" {
		tag := cfg.TargetVersion
		if !strings.HasPrefix(tag, "v") {
			tag = "v" + tag
		}
		endpoint = fmt.Sprintf("%s/repos/%s/releases/tags/%s", base, cfg.Repo, url.PathEscape(tag))
	} else {
		endpoint = fmt.Sprintf("%s/repos/%s/releases/latest", base, cfg.Repo)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ghRelease{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "dxh/"+strings.TrimPrefix(cfg.CurrentVersion, "v"))
	if cfg.AuthToken != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.AuthToken)
	}

	resp, err := safeUpdateHTTPClient(cfg.HTTPClient).Do(req)
	if err != nil {
		return ghRelease{}, fmt.Errorf("fetch release metadata: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return ghRelease{}, fmt.Errorf("read release metadata: %w", err)
	}

	switch resp.StatusCode {
	case http.StatusOK:
		var rel ghRelease
		if err := json.Unmarshal(body, &rel); err != nil {
			return ghRelease{}, fmt.Errorf("parse release metadata: %w", err)
		}
		return rel, nil
	case http.StatusNotFound:
		if cfg.TargetVersion != "" {
			return ghRelease{}, fmt.Errorf("release %q not found in %s", cfg.TargetVersion, cfg.Repo)
		}
		return ghRelease{}, fmt.Errorf("no published GitHub releases found for %s", cfg.Repo)
	case http.StatusForbidden, http.StatusTooManyRequests:
		return ghRelease{}, fmt.Errorf("GitHub API rate limit exceeded (status %d; set GITHUB_TOKEN to increase limits)", resp.StatusCode)
	default:
		return ghRelease{}, fmt.Errorf("GitHub API returned status %d", resp.StatusCode)
	}
}

func validateUpdateURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("invalid update URL %q: %w", raw, err)
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" {
		host := strings.ToLower(u.Hostname())
		if host == "127.0.0.1" || host == "localhost" || host == "::1" {
			return nil
		}
	}
	return fmt.Errorf("refusing insecure update URL scheme %q (https required)", u.Scheme)
}

func findAssetURL(assets []ghAsset, name string) string {
	for _, a := range assets {
		if a.Name == name {
			return a.BrowserDownloadURL
		}
	}
	return ""
}

// safeUpdateHTTPClient returns a shallow copy of client that validates every redirect hop
// with validateUpdateURL (preventing HTTPS -> HTTP downgrades) and drops Authorization across
// different hosts.
func safeUpdateHTTPClient(base *http.Client) *http.Client {
	cp := *base
	prevCheck := base.CheckRedirect
	cp.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := validateUpdateURL(req.URL.String()); err != nil {
			return err
		}
		if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
			req.Header.Del("Authorization")
		}
		if prevCheck != nil {
			return prevCheck(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &cp
}

func downloadBytes(ctx context.Context, client *http.Client, rawURL, authToken string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "dxh/"+strings.TrimPrefix(core.Version, "v"))
	if authToken != "" {
		req.Header.Set("Authorization", "Bearer "+authToken)
	}

	resp, err := safeUpdateHTTPClient(client).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("download exceeded safety cap of %d bytes", maxBytes)
	}
	return data, nil
}

func parseChecksumFile(data []byte, assetName string) (string, bool) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		fields := strings.Fields(strings.TrimSpace(sc.Text()))
		if len(fields) < 2 {
			continue
		}
		hash := fields[0]
		name := strings.TrimPrefix(fields[1], "*")
		name = strings.TrimPrefix(name, "./")
		if name == assetName || filepath.Base(name) == assetName {
			return hash, true
		}
	}
	return "", false
}

func extractBinaryFromTarGz(archive []byte, wantBase string) ([]byte, error) {
	gzr, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if filepath.Base(hdr.Name) != wantBase {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(tr, maxReleaseArchiveLen+1))
		if err != nil {
			return nil, err
		}
		if int64(len(data)) > maxReleaseArchiveLen {
			return nil, errors.New("extracted binary exceeds safety cap")
		}
		if len(data) == 0 {
			return nil, errors.New("extracted binary is empty")
		}
		return data, nil
	}
	return nil, fmt.Errorf("binary %q not found in archive", wantBase)
}

func defaultUpdateSmokeTest(ctx context.Context, stagedPath string) error {
	sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(sctx, stagedPath, "version").CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("staged binary failed smoke test: %w (%s)", err, msg)
		}
		return fmt.Errorf("staged binary failed smoke test: %w", err)
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return errors.New("staged binary failed smoke test: empty version output")
	}
	return nil
}

func updateBackupPath(homeDir string) string {
	homeDir = strings.TrimSpace(homeDir)
	if homeDir == "" {
		return ""
	}
	return filepath.Join(homeDir, ".dxh", "dxh.prev")
}

func savePreviousExecutable(targetPath, homeDir string) {
	backupPath := updateBackupPath(homeDir)
	if backupPath == "" {
		return
	}
	oldBytes, err := os.ReadFile(targetPath)
	if err != nil || len(oldBytes) == 0 {
		return
	}
	if err := os.MkdirAll(filepath.Dir(backupPath), 0o700); err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(backupPath), ".dxh-prev-*")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(oldBytes); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return
	}
	_ = tmp.Chmod(0o755)
	_ = tmp.Sync()
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	if err := os.Rename(tmpPath, backupPath); err != nil {
		_ = os.Remove(tmpPath)
	}
}

func rollbackExecutable(targetPath, homeDir string, stdout io.Writer) error {
	if stdout == nil {
		stdout = io.Discard
	}
	backupPath := updateBackupPath(homeDir)
	if backupPath == "" {
		return errors.New("cannot locate backup binary: home directory unavailable")
	}
	prevBytes, err := os.ReadFile(backupPath)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("no previous dxh backup found at %s", backupPath)
		}
		return fmt.Errorf("read backup binary %s: %w", backupPath, err)
	}
	if len(prevBytes) == 0 {
		return fmt.Errorf("backup binary %s is empty", backupPath)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := replaceExecutableAtomically(ctx, targetPath, "", prevBytes, defaultUpdateSmokeTest); err != nil {
		return fmt.Errorf("rollback failed: %w", err)
	}
	fmt.Fprintf(stdout, "Rolled back dxh binary (%s) from %s\n", targetPath, backupPath)
	return nil
}

func replaceExecutableAtomically(ctx context.Context, targetPath, homeDir string, binBytes []byte, smokeTest func(context.Context, string) error) error {
	dir := filepath.Dir(targetPath)
	tmp, err := os.CreateTemp(dir, ".dxh-update-*")
	if err != nil {
		if os.IsPermission(err) {
			return fmt.Errorf("cannot write to %s (permission denied; check ownership or run with appropriate privileges): %w", dir, err)
		}
		return fmt.Errorf("create staging binary in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(binBytes); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write staging binary: %w", err)
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod staging binary: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync staging binary: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close staging binary: %w", err)
	}
	if smokeTest != nil {
		if err := smokeTest(ctx, tmpPath); err != nil {
			return err
		}
	}
	savePreviousExecutable(targetPath, homeDir)
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return fmt.Errorf("replace %s: %w", targetPath, err)
	}
	cleanup = false
	return nil
}

// refreshInstalledSkills updates any existing non-symlink dxh skill copies using the newly
// installed binary so the embedded SKILL.md and guide stay in sync with the binary.
func refreshInstalledSkills(ctx context.Context, cfg updateConfig) {
	syncFn := cfg.RunSkillSync
	if syncFn == nil {
		syncFn = func(ctx context.Context, binPath, targetName string) error {
			cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(cctx, binPath, "skill", "install", "--target", targetName)
			out, err := cmd.CombinedOutput()
			if err != nil {
				msg := strings.TrimSpace(string(out))
				if msg != "" {
					return fmt.Errorf("%w: %s", err, msg)
				}
				return err
			}
			return nil
		}
	}

	var refreshed []string
	for _, t := range defaultSkillTargets(cfg.HomeDir) {
		fi, err := os.Lstat(t.dir)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(t.dir, "SKILL.md")); err != nil {
			continue
		}
		if err := syncFn(ctx, cfg.ExecutablePath, t.name); err != nil {
			fmt.Fprintf(cfg.Stdout, "warning: could not refresh %s skill (run `dxh skill install`): %v\n", t.name, err)
			continue
		}
		refreshed = append(refreshed, t.name)
	}
	if len(refreshed) > 0 {
		fmt.Fprintf(cfg.Stdout, "Refreshed bundled dxh skill (%s)\n", strings.Join(refreshed, ", "))
	}
}

// compareSemver compares two strict numeric semver strings (with optional leading "v").
// Returns (-1, true) if a < b, (0, true) if a == b, (1, true) if a > b, or (0, false) if malformed.
