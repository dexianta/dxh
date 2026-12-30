package work

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
)

func TestThreadDiskCacheLargeJSONSliceAndCrossTurnReuse(t *testing.T) {
	// Build a realistic ~10 MiB JSON array of 500 chart-like specs (> 4 MiB RAM cache cap,
	// <= 16 MiB read limit) to verify:
	//  1. Python parses, counts, and slices it inside Monty WASM without OOM or timeout.
	//  2. Go does NOT hold the 10 MiB blob in turn.values RAM.
	//  3. It spills to <DataDir>/sessions/<session-id>/ (not projects/).
	//  4. A follow-up script AND a follow-up turn after Agent Resume reload it via dxh.result(id)
	//     with zero extra upstream requests.
	const itemCount = 750
	pad := strings.Repeat("v", 20000) // ~20 KB per chart spec -> ~15 MiB total JSON
	var payload strings.Builder
	payload.Grow(itemCount * (len(pad) + 128))
	payload.WriteByte('[')
	for i := 0; i < itemCount; i++ {
		if i > 0 {
			payload.WriteByte(',')
		}
		kind := "bar"
		if i%3 == 0 {
			kind = "table"
		}
		fmt.Fprintf(&payload, `{"id":%d,"title":"Chart %d","type":%q,"spec":%q}`, i+1, i+1, kind, pad)
	}
	payload.WriteByte(']')
	bigJSON := payload.String()
	if len(bigJSON) <= maxCachedResultBytes || len(bigJSON) > maxResultBytes {
		t.Fatalf("unexpected test payload size: %d bytes", len(bigJSON))
	}

	var hits atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/charts":
			hits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(bigJSON))
		case "/too-big":
			w.Header().Set("Content-Type", "application/json")
			// Write > 16 MiB to confirm hard fail closed.
			chunk := strings.Repeat("a", 1<<20)
			for range 17 {
				_, _ = w.Write([]byte(chunk))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	ig := IntegrationConfig{
		Name:    "microset",
		Type:    "http",
		BaseURL: api.URL,
		Endpoints: []HTTPEndpointConfig{
			{Name: "charts", Path: "/charts", Method: "GET"},
			{Name: "toobig", Path: "/too-big", Method: "GET"},
		},
	}
	a := nativeAgent(t, "http://127.0.0.1:8080", ig)

	// Script 1: fetch 10 MiB JSON, inspect count & first title.
	turn1 := new(turnResults)
	out1, err := runPython(t, a, turn1, `charts = dxh.call_http("microset", "charts")
print("count", len(charts), charts[0]["title"], charts[-1]["title"])`)
	if err != nil {
		t.Fatalf("large JSON read failed: %v", err)
	}
	if !strings.Contains(out1, "cached on thread disk") || !strings.Contains(out1, "returned_items=750") || !strings.Contains(out1, "count 750 Chart 1 Chart 750") {
		t.Fatalf("unexpected script 1 output: %.300s", out1)
	}
	// Must NOT be retained in Go RAM (turn1.values).
	if len(turn1.values) != 0 || turn1.bytes != 0 {
		t.Fatalf("expected 0 bytes in turn RAM for >4MiB read, got entries=%d bytes=%d", len(turn1.values), turn1.bytes)
	}
	// Projects folder must stay clean (zero cache files).
	projEntries, err := os.ReadDir(a.cwd)
	if err != nil {
		t.Fatal(err)
	}
	if len(projEntries) != 0 {
		t.Fatalf("expected empty project workspace, found %d files", len(projEntries))
	}

	rid := resultID(out1)
	if !strings.HasPrefix(rid, "r_") {
		t.Fatalf("missing r_ result ID in receipt: %q", out1)
	}

	// Script 2 (same turn): reload from thread disk cache and group by chart type.
	out2, err := runPython(t, a, turn1, fmt.Sprintf(`charts = dxh.result(%q)
tables = sum(1 for c in charts if c["type"] == "table")
bars = sum(1 for c in charts if c["type"] == "bar")
print(tables, bars)`, rid))
	if err != nil || out2 != "250 500" {
		t.Fatalf("same-turn disk reload failed: out=%q err=%v", out2, err)
	}

	// Turn 2 (fresh Agent + Resume, simulating follow-up turn after server restart):
	// reload same r_ ID from thread folder without re-hitting upstream API!
	sid, cwd := a.sessionID, a.cwd
	reg2 := NewRegistry(a.cfg)
	defer reg2.Close()
	b := NewAgent(a.cfg, reg2, a.store)
	defer b.Close()
	if err := b.Resume(t.Context(), sid, adapter.StartOptions{Cwd: cwd}); err != nil {
		t.Fatal(err)
	}
	out3, err := runPython(t, b, new(turnResults), fmt.Sprintf(`charts = dxh.result(%q)
print("reloaded", len(charts), charts[42]["id"])`, rid))
	if err != nil || out3 != "reloaded 750 43" {
		t.Fatalf("cross-turn disk reload failed: out=%q err=%v", out3, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected upstream API to be called once, got %d", hits.Load())
	}

	// Exceeding 16 MiB still fails closed with incomplete response.
	if out, err := runPython(t, b, new(turnResults), `dxh.call_http("microset", "toobig")`); err == nil || !strings.Contains(err.Error(), "incomplete response") || out != "" {
		t.Fatalf("expected >16MiB read to fail closed, got out=%q err=%v", out, err)
	}

	// Security isolation: cross-session, cross-project, and catalog-change reloads MUST fail closed.
	loadCode := fmt.Sprintf(`print(len(dxh.result(%q)))`, rid)
	if _, err := b.Start(t.Context(), adapter.StartOptions{Cwd: cwd}); err != nil {
		t.Fatal(err)
	}
	if out, err := runPython(t, b, new(turnResults), loadCode); err == nil || out != "" {
		t.Fatalf("cross-session disk reload should fail, got out=%q err=%v", out, err)
	}
	otherProj := filepath.Join(b.cfg.ProjectsRoot(), "Other")
	if err := os.MkdirAll(otherProj, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := b.Resume(t.Context(), sid, adapter.StartOptions{Cwd: otherProj}); err != nil {
		t.Fatal(err)
	}
	if out, err := runPython(t, b, new(turnResults), loadCode); err == nil || out != "" {
		t.Fatalf("cross-project disk reload should fail, got out=%q err=%v", out, err)
	}
	if err := b.Resume(t.Context(), sid, adapter.StartOptions{Cwd: cwd}); err != nil {
		t.Fatal(err)
	}
	reg2.UpdateCatalog(nil, nil)
	if out, err := runPython(t, b, new(turnResults), loadCode); err == nil || out != "" {
		t.Fatalf("post-catalog-change disk reload should fail, got out=%q err=%v", out, err)
	}
}

func TestThreadCacheLRUEvictionExpirySymlinkAndPrune(t *testing.T) {
	sessionsRoot := filepath.Join(t.TempDir(), "sessions")
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	cache := newThreadReadCache(sessionsRoot, "work-abc123", "scope-1")
	cache.maxBytes = 100
	cache.maxEntries = 3
	cache.maxAge = 24 * time.Hour
	cache.now = func() time.Time { return now }

	if err := cache.Save("r_one111", strings.Repeat("a", 40), false); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	if err := cache.Save("r_two222", strings.Repeat("b", 40), false); err != nil {
		t.Fatal(err)
	}
	// Touch r_one111 so r_two222 becomes least-recently-used.
	now = now.Add(time.Minute)
	if raw, _, ok := cache.Load("r_one111"); !ok || len(raw) != 40 {
		t.Fatalf("expected r_one111 load ok, got ok=%v len=%d", ok, len(raw))
	}
	// Adding 50 bytes exceeds 100 byte cap -> should evict r_two222 and keep r_one111.
	now = now.Add(time.Minute)
	if err := cache.Save("r_three333", strings.Repeat("c", 50), false); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := cache.Load("r_two222"); ok {
		t.Fatal("expected LRU entry r_two222 to be evicted")
	}
	if _, _, ok := cache.Load("r_one111"); !ok {
		t.Fatal("expected recently touched r_one111 to survive eviction")
	}
	if _, _, ok := cache.Load("r_three333"); !ok {
		t.Fatal("expected r_three333 to be readable")
	}

	// Path traversal / invalid IDs fail closed.
	if _, _, ok := cache.Load("../escape"); ok {
		t.Fatal("expected traversal ID to fail")
	}

	// Symlinked .dat file inside cache dir must fail closed.
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	sessionDir := filepath.Join(sessionsRoot, "work-abc123")
	_ = os.Remove(filepath.Join(sessionDir, "r_three333.dat"))
	if err := os.Symlink(outside, filepath.Join(sessionDir, "r_three333.dat")); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := cache.Load("r_three333"); ok {
		t.Fatal("expected symlinked .dat file to fail closed")
	}

	// Expiry + PruneThreadCaches cleans expired entries and empty session dir.
	now = now.Add(25 * time.Hour)
	if _, _, ok := cache.Load("r_one111"); ok {
		t.Fatal("expected expired r_one111 to fail load")
	}
	PruneThreadCaches(sessionsRoot, time.Second)
	// Manually test DeleteThreadCache on a second thread.
	cache2 := newThreadReadCache(sessionsRoot, "work-del999", "scope-1")
	if err := cache2.Save("r_keep1", "hi", false); err != nil {
		t.Fatal(err)
	}
	DeleteThreadCache(sessionsRoot, "work-del999")
	if _, err := os.Stat(filepath.Join(sessionsRoot, "work-del999")); !os.IsNotExist(err) {
		t.Fatalf("expected deleted thread cache dir to be removed, err=%v", err)
	}
}

func TestSkillReadListsReferencesAndPromptMentionsFullRead(t *testing.T) {
	dir := t.TempDir()
	skillDir := filepath.Join(dir, "skills", "microset")
	refsDir := filepath.Join(skillDir, "references")
	if err := os.MkdirAll(refsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	skillMD := "---\nname: microset\ndescription: Microset CLI guide\n---\n# Microset\nRun commands carefully.\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skillMD), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(refsDir, "charts.md"), []byte("# Charts Reference\nUse chart list."), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(refsDir, "pages.md"), []byte("# Pages Reference"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Hidden and symlinked reference files must NOT be exposed.
	if err := os.WriteFile(filepath.Join(refsDir, ".hidden.md"), []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(dir, "outside.md")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(refsDir, "escape.md")); err != nil {
		t.Fatal(err)
	}

	ig := IntegrationConfig{
		Name:                "microset",
		Label:               "Microset",
		Type:                "cli",
		Command:             "echo",
		Skill:               filepath.Join(skillDir, "SKILL.md"),
		ReadOnlySubcommands: []string{"chart list"},
	}
	a := nativeAgent(t, "http://127.0.0.1:8080", ig)

	// System prompt mentions printing full skill guide and reference doc count.
	prompt := a.buildSystemPrompt()
	if !strings.Contains(prompt, `read and print its full text first (do not truncate with slices like [:4000])`) {
		t.Fatalf("missing full-read instruction in system prompt: %.400s", prompt)
	}
	if !strings.Contains(prompt, `first print full dxh.read_skill("microset"); 2 reference docs available`) {
		t.Fatalf("missing reference doc count in system prompt:\n%s", prompt)
	}

	// SkillSummary lists only safe non-hidden regular reference files.
	sums := a.reg.Skills().Summaries()
	if len(sums) != 1 || !sums[0].HasReferences || len(sums[0].References) != 2 ||
		sums[0].References[0] != "references/charts.md" || sums[0].References[1] != "references/pages.md" {
		t.Fatalf("unexpected skill summaries: %+v", sums)
	}

	// dxh.read_skill("microset") appends available reference list, and sub-file read works.
	turn := new(turnResults)
	out, err := runPython(t, a, turn, `print(dxh.read_skill("microset"))`)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Run commands carefully.", "references/charts.md", "references/pages.md"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in read_skill output:\n%s", want, out)
		}
	}
	for _, forbid := range []string{".hidden.md", "escape.md"} {
		if strings.Contains(out, forbid) {
			t.Fatalf("unexpected %q leaked in read_skill output:\n%s", forbid, out)
		}
	}
	refOut, err := runPython(t, a, turn, `print(dxh.read_skill("microset", "references/charts.md"))`)
	if err != nil || !strings.Contains(refOut, "# Charts Reference") {
		t.Fatalf("reference doc read failed: out=%q err=%v", refOut, err)
	}
}
