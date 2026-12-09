package discover

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// HarnessProbe is the cheap, local half of a version check: where a harness CLI lives, how it
// was installed and which version it reports. No network, no session listing.
type HarnessProbe struct {
	Harness     core.Harness
	Installed   bool
	Path        string // the command dxh runs
	RealPath    string // after following symlinks
	Method      string // MethodNPM, MethodHomebrew or MethodBinary
	VersionLine string // first line of `--version`, as printed
	Version     string // the x.y.z in it ("" if none)
	UpdateCmd   string // how to update it, for this install method ("" when dxh doesn't know)
}

// locateHarness finds harness h's CLI and how it was installed, without running it.
func locateHarness(h core.Harness) HarnessProbe {
	p := HarnessProbe{Harness: h}
	bin := resolveBin(string(h))
	if bin == string(h) {
		return p
	}
	p.Installed, p.Path, p.RealPath = true, bin, bin
	if real, err := filepath.EvalSymlinks(bin); err == nil {
		p.RealPath = real
	}
	p.Method = installMethod(p.RealPath)
	p.UpdateCmd = updateCommand(h, p.Method)
	return p
}

// ProbeHarness locates harness h's CLI and asks its version (one short `--version` run).
func ProbeHarness(ctx context.Context, h core.Harness) HarnessProbe {
	p := locateHarness(h)
	if !p.Installed {
		return p
	}
	vctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if out, err := harnessCmd(vctx, p.Path, "--version").Output(); err == nil {
		p.VersionLine = firstLine(string(out))
		p.Version = core.ExtractVersion(p.VersionLine)
	}
	return p
}

// HarnessUpdateCommand is the shell command that updates harness h as it is installed here
// ("" when dxh doesn't know how; installed is false when there is no such CLI). It runs nothing.
func HarnessUpdateCommand(h core.Harness) (cmd string, installed bool) {
	p := locateHarness(h)
	return p.UpdateCmd, p.Installed
}

// latestVersionURL is where the newest release of harness h, installed by method, is published:
// Homebrew's cask API for brew installs, otherwise the npm registry (Claude's own installer
// ships the npm package's versions). "" when dxh can't offer an update command anyway.
func latestVersionURL(h core.Harness, method string) string {
	const npm = "https://registry.npmjs.org/%s/latest"
	const cask = "https://formulae.brew.sh/api/cask/%s.json"
	switch h {
	case core.HarnessCodex:
		switch method {
		case MethodNPM:
			return fmt.Sprintf(npm, "@openai/codex")
		case MethodHomebrew:
			return fmt.Sprintf(cask, "codex")
		}
	case core.HarnessClaude:
		if method == MethodHomebrew {
			return fmt.Sprintf(cask, "claude-code")
		}
		return fmt.Sprintf(npm, "@anthropic-ai/claude-code")
	}
	return ""
}

// FetchLatestVersion reads the "version" of a package document (npm's …/latest, a Homebrew
// cask's JSON). The request names the package and nothing else.
func FetchLatestVersion(ctx context.Context, client *http.Client, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "dxh")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: %s", url, resp.Status)
	}
	var doc struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&doc); err != nil {
		return "", fmt.Errorf("%s: %w", url, err)
	}
	v := core.ExtractVersion(doc.Version) // casks may read "1.2.3,build"
	if v == "" {
		return "", fmt.Errorf("%s: no version in %q", url, doc.Version)
	}
	return v, nil
}

// HarnessVersion is one installed harness CLI's version against its newest release.
type HarnessVersion struct {
	Harness   core.Harness `json:"harness"`
	Path      string       `json:"path"`
	Installed string       `json:"installed"`
	Latest    string       `json:"latest,omitempty"` // "" if unknown
	UpdateCmd string       `json:"updateCmd"`
	// Available: a newer release is out (for a harness that updates itself, only once it has
	// stayed behind for a while).
	Available bool `json:"available"`
}

// UpdateChecker compares installed harness CLIs with their newest release. Installed versions
// are probed live on every check; the newest release per source is fetched at most every
// LatestMaxAge and cached on disk, so restarts and reloads don't re-ask.
type UpdateChecker struct {
	CachePath    string // "" keeps nothing between checks
	Harnesses    []core.Harness
	Probe        func(ctx context.Context, h core.Harness) HarnessProbe
	Fetch        func(ctx context.Context, url string) (string, error)
	Now          func() time.Time
	LatestMaxAge time.Duration
	// SelfUpdateGrace: claude updates itself, so it only counts as behind after this long.
	SelfUpdateGrace time.Duration

	mu sync.Mutex
}

// NewUpdateChecker checks codex and claude (agy has no public release feed), caching at cachePath.
func NewUpdateChecker(cachePath string) *UpdateChecker {
	client := &http.Client{Timeout: 15 * time.Second}
	return &UpdateChecker{
		CachePath: cachePath,
		Harnesses: []core.Harness{core.HarnessCodex, core.HarnessClaude},
		Probe:     ProbeHarness,
		Fetch: func(ctx context.Context, url string) (string, error) {
			return FetchLatestVersion(ctx, client, url)
		},
		Now:             time.Now,
		LatestMaxAge:    6 * time.Hour,
		SelfUpdateGrace: 48 * time.Hour,
	}
}

type updateCache struct {
	Latest map[string]cachedLatest `json:"latest"`      // by source URL
	Behind map[string]behindSince  `json:"behindSince"` // by harness
	// Dismissed: an update ran fine yet left the version as it was (another install on PATH,
	// a release channel behind the registry); quiet until either version moves.
	Dismissed map[string]versionPair `json:"dismissed,omitempty"` // by harness
}

type versionPair struct {
	Installed string `json:"installed"`
	Latest    string `json:"latest"`
}

type cachedLatest struct {
	Version   string    `json:"version"`
	FetchedAt time.Time `json:"fetchedAt"`
}

// behindSince remembers when an installed version was first seen behind the newest release.
type behindSince struct {
	Installed string    `json:"installed"`
	Since     time.Time `json:"since"`
}

// Check reports every installed harness CLI whose version and update command dxh knows.
func (c *UpdateChecker) Check(ctx context.Context) []HarnessVersion {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.Now()
	cache := c.load()
	dirty := false
	forget := func(h core.Harness) {
		if _, ok := cache.Behind[string(h)]; ok {
			delete(cache.Behind, string(h))
			dirty = true
		}
	}
	var out []HarnessVersion
	for _, h := range c.Harnesses {
		p := c.Probe(ctx, h)
		url := latestVersionURL(h, p.Method)
		if !p.Installed || p.Version == "" || p.UpdateCmd == "" || url == "" {
			forget(h)
			continue
		}
		latest, ok := cache.Latest[url]
		if !ok || now.Sub(latest.FetchedAt) >= c.LatestMaxAge || latest.FetchedAt.After(now) {
			if v, err := c.Fetch(ctx, url); err == nil {
				latest = cachedLatest{Version: v, FetchedAt: now}
				cache.Latest[url] = latest
				dirty = true
			} // offline: keep using what was fetched before, if anything
		}
		hv := HarnessVersion{Harness: h, Path: p.Path, Installed: p.Version, Latest: latest.Version, UpdateCmd: p.UpdateCmd}
		if d, ok := cache.Dismissed[string(h)]; ok && d != (versionPair{p.Version, latest.Version}) {
			delete(cache.Dismissed, string(h))
			dirty = true
		}
		if cmp, ok := core.CompareVersions(p.Version, latest.Version); !ok || cmp >= 0 {
			forget(h)
		} else {
			b, seen := cache.Behind[string(h)]
			if !seen || b.Installed != p.Version {
				b = behindSince{Installed: p.Version, Since: now}
				cache.Behind[string(h)] = b
				dirty = true
			}
			_, dismissed := cache.Dismissed[string(h)]
			hv.Available = !dismissed && (h != core.HarnessClaude || now.Sub(b.Since) >= c.SelfUpdateGrace)
		}
		out = append(out, hv)
	}
	if dirty {
		_ = c.save(cache)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Harness < out[j].Harness })
	return out
}

// Dismiss quiets harness h's update notice while it stays at installed and the newest release
// stays latest: an update that ran fine yet changed nothing would otherwise nag forever.
func (c *UpdateChecker) Dismiss(h core.Harness, installed, latest string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cache := c.load()
	cache.Dismissed[string(h)] = versionPair{installed, latest}
	_ = c.save(cache)
}

func (c *UpdateChecker) load() updateCache {
	cache := updateCache{}
	if c.CachePath != "" {
		if data, err := os.ReadFile(c.CachePath); err == nil {
			_ = json.Unmarshal(data, &cache)
		}
	}
	if cache.Latest == nil {
		cache.Latest = map[string]cachedLatest{}
	}
	if cache.Behind == nil {
		cache.Behind = map[string]behindSince{}
	}
	if cache.Dismissed == nil {
		cache.Dismissed = map[string]versionPair{}
	}
	return cache
}

// save writes the cache atomically: two dxh TUIs may share it.
func (c *UpdateChecker) save(cache updateCache) error {
	if c.CachePath == "" {
		return errors.New("no cache path")
	}
	data, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(c.CachePath, data)
}

// WriteFileAtomic replaces path with data via a temp file and a rename, so readers never see a
// half-written file.
func WriteFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), path)
	}
	if werr != nil {
		_ = os.Remove(tmp.Name())
	}
	return werr
}
