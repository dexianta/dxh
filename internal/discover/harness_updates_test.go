package discover

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

type fakeUpdates struct {
	now       time.Time
	installed map[core.Harness]string
	method    map[core.Harness]string
	latest    map[string]string
	fetches   []string
	offline   bool
}

func (f *fakeUpdates) checker(cachePath string) *UpdateChecker {
	return &UpdateChecker{
		CachePath: cachePath,
		Harnesses: []core.Harness{core.HarnessCodex, core.HarnessClaude},
		Probe: func(_ context.Context, h core.Harness) HarnessProbe {
			v, ok := f.installed[h]
			if !ok {
				return HarnessProbe{Harness: h}
			}
			m := f.method[h]
			return HarnessProbe{Harness: h, Installed: true, Path: "/bin/" + string(h), Method: m,
				Version: v, UpdateCmd: updateCommand(h, m)}
		},
		Fetch: func(_ context.Context, url string) (string, error) {
			f.fetches = append(f.fetches, url)
			if f.offline {
				return "", errors.New("offline")
			}
			return f.latest[url], nil
		},
		Now:             func() time.Time { return f.now },
		LatestMaxAge:    6 * time.Hour,
		SelfUpdateGrace: 48 * time.Hour,
	}
}

func available(vs []HarnessVersion) map[core.Harness]HarnessVersion {
	out := map[core.Harness]HarnessVersion{}
	for _, v := range vs {
		if v.Available {
			out[v.Harness] = v
		}
	}
	return out
}

const (
	codexNPM  = "https://registry.npmjs.org/@openai/codex/latest"
	claudeNPM = "https://registry.npmjs.org/@anthropic-ai/claude-code/latest"
	codexCask = "https://formulae.brew.sh/api/cask/codex.json"
)

func TestUpdateCheckerFindsAnOutdatedCodexAndCachesTheLatest(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "harness-updates.json")
	f := &fakeUpdates{
		now:       time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC),
		installed: map[core.Harness]string{core.HarnessCodex: "0.172.0", core.HarnessClaude: "2.1.337"},
		method:    map[core.Harness]string{core.HarnessCodex: MethodNPM, core.HarnessClaude: MethodBinary},
		latest:    map[string]string{codexNPM: "0.175.0", claudeNPM: "2.1.337"},
	}
	got := f.checker(cache).Check(context.Background())
	if len(got) != 2 {
		t.Fatalf("want both harnesses reported, got %+v", got)
	}
	codex, ok := available(got)[core.HarnessCodex]
	if !ok || codex.Installed != "0.172.0" || codex.Latest != "0.175.0" || codex.UpdateCmd != "npm install -g @openai/codex@latest" {
		t.Fatalf("codex should be outdated with its npm update command, got %+v", got)
	}
	if _, ok := available(got)[core.HarnessClaude]; ok {
		t.Fatalf("claude is current, got %+v", got)
	}

	// A restart within six hours reuses the cached latest versions: no network.
	f.fetches = nil
	f.now = f.now.Add(5 * time.Hour)
	got = f.checker(cache).Check(context.Background())
	if len(f.fetches) != 0 {
		t.Fatalf("a fresh cache should not refetch, fetched %v", f.fetches)
	}
	if _, ok := available(got)[core.HarnessCodex]; !ok {
		t.Fatalf("codex should still be outdated from the cache, got %+v", got)
	}

	// Once updated, it's current again — the cache holds the latest, never a verdict.
	f.installed[core.HarnessCodex] = "0.175.0"
	if got := available(f.checker(cache).Check(context.Background())); len(got) != 0 {
		t.Fatalf("nothing should be outdated after the update, got %+v", got)
	}

	// Stale after six hours: fetched again.
	f.now = f.now.Add(2 * time.Hour)
	f.checker(cache).Check(context.Background())
	if len(f.fetches) != 2 {
		t.Fatalf("a stale cache should refetch both sources, fetched %v", f.fetches)
	}
}

func TestUpdateCheckerUsesTheBrewCaskForBrewInstalls(t *testing.T) {
	f := &fakeUpdates{
		now:       time.Now(),
		installed: map[core.Harness]string{core.HarnessCodex: "0.172.0"},
		method:    map[core.Harness]string{core.HarnessCodex: MethodHomebrew},
		latest:    map[string]string{codexCask: "0.174.0"},
	}
	got := available(f.checker("").Check(context.Background()))
	if c := got[core.HarnessCodex]; c.Latest != "0.174.0" || c.UpdateCmd != "brew upgrade codex" {
		t.Fatalf("want codex from the cask with brew upgrade, got %+v (fetched %v)", got, f.fetches)
	}
}

func TestUpdateCheckerSkipsWhatItCannotUpdate(t *testing.T) {
	f := &fakeUpdates{
		now:       time.Now(),
		installed: map[core.Harness]string{core.HarnessCodex: "0.172.0"},
		method:    map[core.Harness]string{core.HarnessCodex: MethodBinary}, // a hand-installed binary: no command to offer
		latest:    map[string]string{codexNPM: "0.175.0"},
	}
	if got := f.checker("").Check(context.Background()); len(got) != 0 || len(f.fetches) != 0 {
		t.Fatalf("a codex dxh can't update shouldn't be checked, got %+v fetched %v", got, f.fetches)
	}
}

func TestUpdateCheckerGivesSelfUpdatingClaudeTime(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "harness-updates.json")
	f := &fakeUpdates{
		now:       time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC),
		installed: map[core.Harness]string{core.HarnessClaude: "2.1.333"},
		method:    map[core.Harness]string{core.HarnessClaude: MethodBinary},
		latest:    map[string]string{claudeNPM: "2.1.337"},
	}
	if got := available(f.checker(cache).Check(context.Background())); len(got) != 0 {
		t.Fatalf("claude just fell behind: let it update itself first, got %+v", got)
	}
	// New releases keep coming; what counts is how long this install has been behind.
	f.now = f.now.Add(30 * time.Hour)
	f.latest[claudeNPM] = "2.1.340"
	f.now = f.now.Add(19 * time.Hour)
	got := available(f.checker(cache).Check(context.Background()))
	if c, ok := got[core.HarnessClaude]; !ok || c.UpdateCmd != "claude update" || c.Latest != "2.1.340" {
		t.Fatalf("claude behind for two days should be reported, got %+v", got)
	}
	// It updated itself, but still not to the newest: the clock starts over.
	f.installed[core.HarnessClaude] = "2.1.338"
	if got := available(f.checker(cache).Check(context.Background())); len(got) != 0 {
		t.Fatalf("a claude that just updated itself gets a fresh grace period, got %+v", got)
	}
}

func TestUpdateCheckerDismissHoldsUntilAVersionMoves(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "harness-updates.json")
	f := &fakeUpdates{
		now:       time.Now(),
		installed: map[core.Harness]string{core.HarnessCodex: "0.172.0"},
		method:    map[core.Harness]string{core.HarnessCodex: MethodNPM},
		latest:    map[string]string{codexNPM: "0.175.0"},
	}
	f.checker(cache).Dismiss(core.HarnessCodex, "0.172.0", "0.175.0")
	got := f.checker(cache).Check(context.Background())
	if len(got) != 1 || got[0].Available || got[0].Latest != "0.175.0" {
		t.Fatalf("a dismissed pair stays quiet (but is still reported), got %+v", got)
	}
	// A newer release: worth mentioning again.
	f.latest[codexNPM] = "0.176.0"
	f.now = f.now.Add(7 * time.Hour)
	if got := available(f.checker(cache).Check(context.Background())); got[core.HarnessCodex].Latest != "0.176.0" {
		t.Fatalf("a new release lifts the dismissal, got %+v", got)
	}
	if again := available(f.checker(cache).Check(context.Background())); len(again) != 1 {
		t.Fatalf("the lifted dismissal is gone for good, got %+v", again)
	}
}

func TestUpdateCheckerOfflineKeepsQuiet(t *testing.T) {
	f := &fakeUpdates{
		now:       time.Now(),
		installed: map[core.Harness]string{core.HarnessCodex: "0.172.0"},
		method:    map[core.Harness]string{core.HarnessCodex: MethodNPM},
		offline:   true,
	}
	if got := available(f.checker("").Check(context.Background())); len(got) != 0 {
		t.Fatalf("offline with no cache: nothing to report, got %+v", got)
	}
}

func TestFetchLatestVersion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/npm":
			w.Write([]byte(`{"name":"@openai/codex","version":"0.175.0","bin":{"codex":"bin/codex.js"}}`))
		case "/cask":
			w.Write([]byte(`{"token":"thing","version":"1.4.2,8812"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	if v, err := FetchLatestVersion(ctx, srv.Client(), srv.URL+"/npm"); err != nil || v != "0.175.0" {
		t.Fatalf("npm: got %q, %v", v, err)
	}
	if v, err := FetchLatestVersion(ctx, srv.Client(), srv.URL+"/cask"); err != nil || v != "1.4.2" {
		t.Fatalf("cask: got %q, %v", v, err)
	}
	if _, err := FetchLatestVersion(ctx, srv.Client(), srv.URL+"/missing"); err == nil {
		t.Fatal("a 404 should be an error")
	}
}
