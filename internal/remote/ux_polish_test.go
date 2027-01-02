package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
)

func TestHostsStatusReturnsLiveCountsAndPreservesNoOracle(t *testing.T) {
	srv := NewServer(ServerConfig{
		OpenRelay: true,
	})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/host"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial host ws: %v", err)
	}
	defer conn.CloseNow()

	clientSec := "secret-token-for-counts-test-123456"
	derived := DeriveRelayAuthToken(clientSec)
	reg := HostEnvelope{
		Type:            "register",
		Protocol:        ProtocolVersion,
		TunnelID:        "counts_test_tunnel",
		ClientSecret:    derived,
		ReconnectSecret: "reconnect-secret-123456",
		HostName:        "MacBook-Pro",
		DXHVersion:      "0.2.142",
		SessionCount:    7,
		RunningCount:    2,
		NeedsInputCount: 1,
	}
	if err := writeWSJSON(ctx, conn, reg); err != nil {
		t.Fatalf("write register: %v", err)
	}
	_, raw, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read registered: %v", err)
	}
	var regResp HostEnvelope
	if err := json.Unmarshal(raw, &regResp); err != nil || regResp.Type != "registered" {
		t.Fatalf("unexpected register response: %s", string(raw))
	}

	queryStatus := func(token string) HostStatusView {
		body, _ := json.Marshal(hostStatusRequest{
			Hosts: []hostStatusQueryItem{{TunnelID: "counts_test_tunnel", Token: token}},
		})
		resp, err := http.Post(ts.URL+"/api/hosts/status", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("POST /api/hosts/status: %v", err)
		}
		defer resp.Body.Close()
		var out hostStatusResponse
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode status: %v", err)
		}
		if len(out.Results) != 1 {
			t.Fatalf("expected 1 result, got %d", len(out.Results))
		}
		return out.Results[0]
	}

	// Valid token sees initial counts.
	got := queryStatus(derived)
	if !got.Online || got.SessionCount != 7 || got.RunningCount != 2 || got.NeedsInputCount != 1 {
		t.Fatalf("unexpected initial counts: %+v", got)
	}

	// Wrong token gets metadata-free offline (no oracle).
	bad := queryStatus("wrong-token")
	if bad.Online || bad.SessionCount != 0 || bad.RunningCount != 0 || bad.NeedsInputCount != 0 {
		t.Fatalf("wrong token leaked metadata: %+v", bad)
	}

	// Host pushes live host_counts update.
	if err := writeWSJSON(ctx, conn, HostEnvelope{
		Type:            "host_counts",
		SessionCount:    12,
		RunningCount:    3,
		NeedsInputCount: 4,
	}); err != nil {
		t.Fatalf("write host_counts: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		got = queryStatus(derived)
		if got.SessionCount == 12 && got.RunningCount == 3 && got.NeedsInputCount == 4 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for updated host counts; got %+v", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestCollectGitDiffForRemote(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}

	// Non-git directory returns a clear error.
	nonGit := t.TempDir()
	if _, err := collectGitDiffForRemote(context.Background(), nonGit); err == nil {
		t.Fatalf("expected error for non-git dir")
	}

	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}

	runGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "hello.txt"), []byte("line1\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "hello.txt")
	runGit("commit", "-m", "init")

	// Clean repo returns 0 files.
	clean, err := collectGitDiffForRemote(context.Background(), repo)
	if err != nil {
		t.Fatalf("clean collectGitDiffForRemote: %v", err)
	}
	if clean.Branch != "main" || len(clean.Files) != 0 {
		t.Fatalf("unexpected clean diff: %+v", clean)
	}

	// Modify tracked file and add untracked file.
	if err := os.WriteFile(filepath.Join(repo, "hello.txt"), []byte("line1\nline2-updated\nline3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "new.txt"), []byte("fresh\nfile\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := collectGitDiffForRemote(context.Background(), repo)
	if err != nil {
		t.Fatalf("dirty collectGitDiffForRemote: %v", err)
	}
	if len(got.Files) != 2 {
		t.Fatalf("expected 2 changed files, got %d: %+v", len(got.Files), got.Files)
	}
	byPath := map[string]DiffFileView{}
	for _, f := range got.Files {
		byPath[f.Path] = f
	}
	h := byPath["hello.txt"]
	if h.Status != "M" || h.Additions != 2 || h.Deletions != 1 || !strings.Contains(h.Diff, "+line2-updated") {
		t.Fatalf("unexpected tracked diff: %+v", h)
	}
	n := byPath["new.txt"]
	if n.Status != "??" || n.Additions != 2 || !strings.Contains(n.Diff, "+fresh") {
		t.Fatalf("unexpected untracked diff: %+v", n)
	}
}

func TestComputeHostCountsAndPWAVersionSync(t *testing.T) {
	counts := computeHostCounts([]SessionSummary{
		{ID: "1", State: core.StateRunning},
		{ID: "2", State: core.StateIdle, Working: true},
		{ID: "3", State: core.StateNeedsInput, NeedsInput: true},
		{ID: "4", State: core.StateIdle},
	})
	if counts.sessions != 4 || counts.running != 2 || counts.needsInput != 1 {
		t.Fatalf("unexpected counts: %+v", counts)
	}

	htmlBytes, err := webFS.ReadFile("web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	swBytes, err := webFS.ReadFile("web/sw.js")
	if err != nil {
		t.Fatal(err)
	}
	html := string(htmlBytes)
	sw := string(swBytes)
	for _, needle := range []string{
		"const PWA_VERSION = 'v156';",
		`function renderSessionPicker(`,
		`function* draftSessionRefs(`,
		`class="file-link session-link"`,
		`id="hqTab"`,
		`id="hqNotesTab"`,
		`id="hqDialog"`,
		`id="hqFresh"`,
		`aria-label="Topics and agents"`,
		`function isSafeHttpURL(`,
		`function clearHQRequests(`,
		`storagePrefix + 'dxh_outbox'`,
		`Other topics (`,
		`name: 'agents'`,
		`name: 'restore'`,
		`Topics &amp; history`,
		`name: 'topics'`,
		"matchFoldersForSearch",
		"patchFolderResultList",
		"folder-result",
		"failVoiceForRetry",
		"openDiffSheet",
		"openChatFind",
		"toggleTurnJumpPop",
		"machine-attn",
		`<select id="ctrlModel"></select>`,
		`<select id="ctrlEffort"></select>`,
		"case 'models_data':",
		"name: 'sub'",
		"name: 'diff'",
		"name: 'compact'",
		"name: 'clear'",
		"name: 'review'",
		"name: 'grep'",
		"name: 'find'",
	} {
		if !strings.Contains(html, needle) {
			t.Fatalf("index.html missing expected UX polish token %q", needle)
		}
	}
	for _, removed := range []string{"btnhqtop", "btnhqdrawer", "hqopencatalog", "hqfoldersrail", "hqfoldersdialog", "hqfoldersbtn", "has-modes", "hq-active", "btnenablehq", "btnsubagentfilter", "sess-hq-badge", "hq_enabled", "enable topics"} {
		if strings.Contains(strings.ToLower(html), removed) {
			t.Fatalf("index.html still contains the legacy HQ control or label %q", removed)
		}
	}
	if !strings.Contains(sw, "dxh-pwa-v156") {
		t.Fatalf("sw.js cache version out of sync with index.html v156")
	}
}

// DXH_DEVICE_BROWSER=1 go test -race -run TestCronBrowser ./internal/remote
func TestCronBrowser(t *testing.T) {
	if os.Getenv("DXH_DEVICE_BROWSER") != "1" {
		t.Skip("requires Playwright Chromium")
	}
	m, dir := hqFixture(t, nil)
	root := hqTestThread(t, m, dir, "Project chat")
	other := filepath.Join(t.TempDir(), "design")
	if err := os.Mkdir(other, 0755); err != nil {
		t.Fatal(err)
	}
	_, link := cronRelay(t, m, root)
	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/cron.cjs")
	cmd.Env = append(os.Environ(), "DXH_TEST_LINK="+link, "DXH_TEST_CWD="+dir, "DXH_TEST_OTHER="+other)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatal(err)
	}
	if jobs := m.CronList(""); len(jobs) != 0 {
		t.Fatalf("jobs remain after delete: %+v", jobs)
	}
}

type previewBrowserAdapter struct {
	*mockAdapter
	port int
}

func (a *previewBrowserAdapter) Prompt(_ context.Context, _ string) error {
	a.events <- core.Event{
		Type: core.EventToolActivity, Timestamp: time.Now(), ToolID: "dev", ToolName: "dev server",
		ToolInfo: fmt.Sprintf("Listening at http://127.0.0.1:%d/logs", a.port), ToolState: core.ToolCompleted,
	}
	a.events <- core.Event{Type: core.EventTextDelta, Timestamp: time.Now(), Text: fmt.Sprintf(
		"Dev server running at http://localhost:%d/app\n\n[View dashboard](http://[::1]:%d/dashboard?q=a&mode=dev) · [README](file:///tmp/README.md)",
		a.port, a.port)}
	a.events <- core.Event{Type: core.EventTurnDone, Timestamp: time.Now()}
	return nil
}

// DXH_DEVICE_BROWSER=1 go test -run TestPreviewBrowser ./internal/remote
func TestPreviewBrowser(t *testing.T) {
	if os.Getenv("DXH_DEVICE_BROWSER") != "1" {
		t.Skip("requires Playwright Chromium")
	}
	dev := httptest.NewUnstartedServer(nil)
	host := fmt.Sprintf("localhost:%d", dev.Listener.Addr().(*net.TCPAddr).Port)
	dev.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host {
			t.Errorf("%s reached upstream with Host %q, want %q", r.URL.Path, r.Host, host)
			http.Error(w, "unexpected host", http.StatusBadRequest)
			return
		}
		for _, cookie := range r.Cookies() {
			if strings.HasPrefix(cookie.Name, "_dxh_pv") {
				t.Errorf("preview credential reached upstream at %s", r.URL.Path)
				http.Error(w, "unexpected preview cookie", http.StatusBadRequest)
				return
			}
		}
		switch r.URL.Path {
		case "/app", "/dashboard":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, `<!doctype html><meta name="viewport" content="width=device-width">
<h1>Preview dev app</h1>
<p id="ping">Waiting for API</p>
<p id="hmr">Waiting for HMR</p>
<script>
fetch('/api/ping').then(res => res.json()).then(data => {
  document.querySelector('#ping').textContent = data.message;
});
const ws = new WebSocket((location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + '/hmr');
ws.onopen = () => ws.send('browser ready');
ws.onmessage = event => { document.querySelector('#hmr').textContent = event.data; };
</script>`)
		case "/api/ping":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"message":"API ping received"}`)
		case "/hmr":
			ws, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Errorf("accept upstream WebSocket: %v", err)
				return
			}
			defer ws.CloseNow()
			for {
				kind, data, err := ws.Read(r.Context())
				if err != nil || ws.Write(r.Context(), kind, append([]byte("HMR echo: "), data...)) != nil {
					return
				}
			}
		default:
			http.NotFound(w, r)
		}
	})
	dev.Start()
	t.Cleanup(dev.Close)
	port := dev.Listener.Addr().(*net.TCPAddr).Port

	m, dir := hqFixture(t, nil)
	m.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &previewBrowserAdapter{mockAdapter: newMockAdapter(h), port: port}, nil
	})
	root := hqTestThread(t, m, dir, "Preview chat")
	if err := m.SendPrompt(root, "Start the dev server"); err != nil {
		t.Fatal(err)
	}
	waitForCondition(t, 5*time.Second, "assistant preview reply", func() bool {
		s, _ := m.Snapshot(root)
		return s.Task.State == core.StateIdle && strings.Contains(s.LastAssistant, "Dev server running")
	})

	ts := httptest.NewUnstartedServer(nil)
	srv := NewServer(ServerConfig{HostToken: "tok", ServePWA: true,
		PublicURL: "http://" + ts.Listener.Addr().String(), PreviewDomain: "preview.localhost"})
	ts.Config.Handler = srv.Handler()
	ts.Start()
	t.Cleanup(ts.Close)
	t.Cleanup(srv.Close)
	a, err := StartAgent(m, AgentConfig{ServerURL: ts.URL, HostToken: "tok", DefaultTaskID: root})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Stop)
	waitForCondition(t, 5*time.Second, "preview relay registration", func() bool { return a.Status().Connected })

	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/preview.cjs")
	cmd.Env = append(os.Environ(), "DXH_TEST_LINK="+a.Status().ShareURL, fmt.Sprintf("DXH_PREVIEW_PORT=%d", port))
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatal(err)
	}
}

// DXH_DEVICE_BROWSER=1 go test -race -run TestFileReaderBrowser ./internal/remote
func TestFileReaderBrowser(t *testing.T) {
	if os.Getenv("DXH_DEVICE_BROWSER") != "1" {
		t.Skip("requires Playwright Chromium")
	}
	m, dir := hqFixture(t, nil)
	root := hqTestThread(t, m, dir, "Reading room")
	files := map[string]string{
		"README.md":    "# A tiny language model\n\nFollow a token from text to vector.\n\n## Chapters\n\n1. [Byte pair encoding](./02_bpe.md)\n2. [Embedding lookup](src/tllm/embedding.py#L10-L14)\n3. [Explore token pairs](viz/bpe.html)\n\n[Further reading](https://example.org/)",
		"02_bpe.md":    "## Tokenization\n\n[Continue](./src/notes.md)",
		"src/notes.md": "[Home](../README.md)",
		"src/tllm/embedding.py": `"""Look up a token in the embedding table.

Rows correspond to vocabulary IDs.
Each column is a learned feature.
"""
from functools import lru_cache

# Cache the most recent lookups.
@lru_cache(maxsize=256)
def embedding(token: int):
    '''Return one row.
    Leave the table unchanged.'''
    label = "token"
    return table[token]


def sequence(tokens):
    return [embedding(t) for t in tokens]


table = [
` + strings.Repeat("    [0.12, -0.07, 0.53, 0.18],\n", 70) + "]\n",
		"src/offset.go": strings.Repeat("package example\n", 1600) + "/* first\nsecond */\nfunc Value() int { return 7 }",
		"viz/bpe.html": `<!doctype html><meta charset="utf-8"><style>
body{font:16px system-ui;background:#f6f7fb;color:#24324b;padding:6%}
button{font:inherit;background:#234db5;color:white;border:0;border-radius:8px;padding:12px 20px}
output{display:block;font:24px monospace;margin:32px 0}
</style><h1>Byte pair encoding</h1><p>Merge the most frequent pair in this sequence.</p>
<output>b a n a n a</output><button>Merge pair</button><p id="status">Static preview</p>
<script>
document.querySelector('#status').textContent='Ready';
document.querySelector('button').onclick=()=>{
 document.querySelector('output').textContent='b an an a';
 document.querySelector('#status').textContent='Merged a + n';
};
</script>`,
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	_, link := cronRelay(t, m, root)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/file-reader.cjs")
	cmd.Env = append(os.Environ(), "DXH_TEST_LINK="+link, "DXH_TEST_CWD="+dir)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatal(err)
	}
}
