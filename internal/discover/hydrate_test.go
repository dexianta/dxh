package discover

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/core"
)

// fullParse is the reference: parse every line front to back, keep the last max items.
func fullParse(t *testing.T, path string, max int, parse func([]byte) []HistoryMessage) []HistoryMessage {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	var out []HistoryMessage
	for sc.Scan() {
		out = append(out, parse(sc.Bytes())...)
	}
	if len(out) > max {
		out = out[len(out)-max:]
	}
	return out
}

func writeLongHydrateTranscripts(t *testing.T) (claudePath, agyPath string) {
	t.Helper()
	dir := t.TempDir()
	var cb, ab strings.Builder
	for i := 0; i < 1500; i++ {
		ts := fmt.Sprintf("2026-12-01T10:%02d:%02dZ", (i/60)%60, i%60)
		cb.WriteString(claudeLine(t, claudeUser(fmt.Sprintf("prompt %d", i), ts, nil)))
		cb.WriteString(claudeLine(t, map[string]any{"type": "assistant", "timestamp": ts, "message": map[string]any{"role": "assistant",
			"content": []any{
				map[string]any{"type": "text", "text": fmt.Sprintf("answer %d", i)},
				map[string]any{"type": "tool_use", "name": "Bash", "input": map[string]any{"command": fmt.Sprintf("echo %d", i)}},
			}}}))
		cb.WriteString(claudeLine(t, claudeToolResult(ts, 3000)))
		fmt.Fprintf(&ab, `{"type":"USER_INPUT","content":"<USER_REQUEST>ask %d</USER_REQUEST>","created_at":%q}`+"\n", i, ts)
		fmt.Fprintf(&ab, `{"type":"PLANNER_RESPONSE","thinking":"think %d","content":"reply %d","tool_calls":[{"name":"view_file","args":{"path":"/f%d"}}],"created_at":%q}`+"\n", i, i, i, ts)
	}
	claudePath = filepath.Join(dir, "c.jsonl")
	agyPath = filepath.Join(dir, "transcript.jsonl")
	if err := os.WriteFile(claudePath, []byte(cb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agyPath, []byte(ab.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return claudePath, agyPath
}

func TestHydrateHistoryTailMatchesFullParse(t *testing.T) {
	cp, ap := writeLongHydrateTranscripts(t)
	for _, max := range []int{1, 7, 120, 5000} {
		got := HydrateHistory(context.Background(), Session{Harness: core.HarnessClaude, SessionID: "c", Transcript: cp}, max)
		if want := fullParse(t, cp, max, claudeHistoryItems); !reflect.DeepEqual(got, want) {
			t.Fatalf("claude max=%d: got %d items, want %d (first %+v vs %+v)", max, len(got), len(want), got[0], want[0])
		}
		got = HydrateHistory(context.Background(), Session{Harness: core.HarnessAgy, SessionID: "a", Transcript: ap}, max)
		if want := fullParse(t, ap, max, agyHistoryItems); !reflect.DeepEqual(got, want) {
			t.Fatalf("agy max=%d: got %d items, want %d", max, len(got), len(want))
		}
	}
}

func TestHydrateHistoryHonoursContext(t *testing.T) {
	cp, ap := writeLongHydrateTranscripts(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := HydrateHistory(ctx, Session{Harness: core.HarnessClaude, SessionID: "c", Transcript: cp}, 120); len(got) != 0 {
		t.Fatalf("claude hydration ignored a cancelled ctx: %d items", len(got))
	}
	if got := HydrateHistory(ctx, Session{Harness: core.HarnessAgy, SessionID: "a", Transcript: ap}, 120); len(got) != 0 {
		t.Fatalf("agy hydration ignored a cancelled ctx: %d items", len(got))
	}
}
