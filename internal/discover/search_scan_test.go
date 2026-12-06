package discover

import (
	"context"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// A deep (search) scan asks for far more threads than codex returns per page; discovery must
// follow nextCursor instead of stopping at the first page.
func TestDiscoverCodexFollowsPagesForDeepScans(t *testing.T) {
	mockCodex := writeMock(t, "mock-codex-pages", `
import sys, json
threads = [{"id":"cx-%d" % i, "name":"thread %d" % i, "cwd":"/w", "status":{"type":"idle"}, "updatedAt": 1795890000 - i*86400*30} for i in range(7)]
for line in sys.stdin:
    msg = json.loads(line)
    if msg.get("method") == "initialize":
        print(json.dumps({"jsonrpc":"2.0","id":msg["id"],"result":{"userAgent":"mock"}}), flush=True)
    elif msg.get("method") == "thread/list":
        p = msg.get("params", {})
        start = int(p.get("cursor") or 0)
        n = min(int(p.get("limit", 25)), 3)  # server-side page cap
        page = threads[start:start+n]
        nxt = str(start+n) if start+n < len(threads) else None
        print(json.dumps({"jsonrpc":"2.0","id":msg["id"],"result":{"data":page,"nextCursor":nxt}}), flush=True)
`)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	list, err := One(ctx, core.HarnessCodex, Options{CodexBinary: mockCodex, LimitPerProv: 1000, DetailLimit: 2})
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if len(list) != 7 || list[0].SessionID != "cx-0" || list[6].SessionID != "cx-6" {
		t.Fatalf("got %d threads: %+v", len(list), list)
	}
	// A server that rejects large limits still serves a deep scan through smaller pages.
	strict := writeMock(t, "mock-codex-strict", `
import sys, json
threads = [{"id":"cx-%d" % i, "name":"thread %d" % i, "cwd":"/w", "status":{"type":"idle"}, "updatedAt": 1795890000 - i*86400} for i in range(5)]
for line in sys.stdin:
    msg = json.loads(line)
    if msg.get("method") == "initialize":
        print(json.dumps({"jsonrpc":"2.0","id":msg["id"],"result":{"userAgent":"mock"}}), flush=True)
    elif msg.get("method") == "thread/list":
        p = msg.get("params", {})
        if int(p.get("limit", 25)) > 40:
            print(json.dumps({"jsonrpc":"2.0","id":msg["id"],"error":{"code":-32602,"message":"limit too large"}}), flush=True)
            continue
        start = int(p.get("cursor") or 0)
        page = threads[start:start+2]
        nxt = str(start+2) if start+2 < len(threads) else None
        print(json.dumps({"jsonrpc":"2.0","id":msg["id"],"result":{"data":page,"nextCursor":nxt}}), flush=True)
`)
	if list, err = One(ctx, core.HarnessCodex, Options{CodexBinary: strict, LimitPerProv: 1000}); err != nil || len(list) != 5 {
		t.Fatalf("strict server: err=%v, %d threads", err, len(list))
	}

	// The inbox's small limit still asks for a single page.
	list, _ = One(ctx, core.HarnessCodex, Options{CodexBinary: mockCodex, LimitPerProv: 2})
	if len(list) != 2 {
		t.Fatalf("limit 2 returned %d", len(list))
	}
}

func TestDiscoverAgyKeepsMostRecentBeforeReadingTranscripts(t *testing.T) {
	mockAgy := writeMock(t, "mock-agy-many", `
import sys, json
for line in sys.stdin:
    msg = json.loads(line)
    if msg.get("method") == "initialize":
        print(json.dumps({"jsonrpc":"2.0","id":msg["id"],"result":{"protocolVersion":1}}), flush=True)
    elif msg.get("method") == "session/list":
        s = [{"sessionId":"agy-old-%d" % i, "title":"old %d" % i, "cwd":"/w", "updatedAt":"2026-0%d-01T00:00:00Z" % (i+1)} for i in range(5)]
        s.append({"sessionId":"agy-run", "title":"busy", "cwd":"/w", "runState":"RUN_STATE_RUNNING", "updatedAt":"2025-01-01T00:00:00Z"})
        s.append({"sessionId":"agy-arch", "title":"archived", "cwd":"/w", "status":"archived", "updatedAt":"2025-01-02T00:00:00Z"})
        print(json.dumps({"jsonrpc":"2.0","id":msg["id"],"result":{"sessions":s}}), flush=True)
`)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	list, err := One(ctx, core.HarnessAgy, Options{AgyBinary: mockAgy, LimitPerProv: 3, DetailLimit: 1})
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	got := map[string]bool{}
	for _, s := range list {
		got[s.SessionID] = true
	}
	if len(list) != 3 || !got["agy-run"] || !got["agy-old-4"] || !got["agy-old-3"] {
		t.Fatalf("want the running session plus the two most recent, got %+v", got)
	}
}
