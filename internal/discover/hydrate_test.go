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

func TestHydrateHistoryTurnsCountsTurnsNotTools(t *testing.T) {
	dir := t.TempDir()
	var cb, ab strings.Builder
	// 10 turns, each with 30 tool calls (320 total items — well past the old 120-item cap).
	for turn := 0; turn < 10; turn++ {
		ts := fmt.Sprintf("2026-12-01T10:%02d:00Z", turn)
		cb.WriteString(claudeLine(t, claudeUser(fmt.Sprintf("turn %d", turn), ts, nil)))
		blocks := make([]any, 0, 31)
		for k := 0; k < 30; k++ {
			blocks = append(blocks, map[string]any{"type": "tool_use", "name": "Bash", "input": map[string]any{"command": fmt.Sprintf("cmd-%d-%d", turn, k)}})
		}
		blocks = append(blocks, map[string]any{"type": "text", "text": fmt.Sprintf("reply %d", turn)})
		cb.WriteString(claudeLine(t, map[string]any{"type": "assistant", "timestamp": ts, "message": map[string]any{"role": "assistant", "content": blocks}}))

		fmt.Fprintf(&ab, `{"type":"USER_INPUT","content":"<USER_REQUEST>turn %d</USER_REQUEST>","created_at":%q}`+"\n", turn, ts)
		var tcParts []string
		for k := 0; k < 30; k++ {
			tcParts = append(tcParts, fmt.Sprintf(`{"name":"run_command","args":{"CommandLine":"cmd-%d-%d"}}`, turn, k))
		}
		fmt.Fprintf(&ab, `{"type":"PLANNER_RESPONSE","content":"reply %d","tool_calls":[%s],"created_at":%q}`+"\n", turn, strings.Join(tcParts, ","), ts)
	}
	cp := filepath.Join(dir, "claude.jsonl")
	ap := filepath.Join(dir, "transcript.jsonl")
	if err := os.WriteFile(cp, []byte(cb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ap, []byte(ab.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		sess Session
	}{
		{"claude", Session{Harness: core.HarnessClaude, SessionID: "c", Transcript: cp}},
		{"agy", Session{Harness: core.HarnessAgy, SessionID: "a", Transcript: ap}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			all := HydrateHistoryTurns(context.Background(), tc.sess, 10, 4000)
			if all.HasMore {
				t.Fatalf("expected HasMore=false when all 10 turns fit, got true (len=%d)", len(all.Messages))
			}
			if len(all.Messages) != 320 {
				t.Fatalf("expected all 320 items across 10 turns, got %d", len(all.Messages))
			}

			sub := HydrateHistoryTurns(context.Background(), tc.sess, 4, 4000)
			if !sub.HasMore {
				t.Fatalf("expected HasMore=true when requesting 4 of 10 turns")
			}
			if len(sub.Messages) == 0 || sub.Messages[0].Role != "user" || sub.Messages[0].Text != "turn 6" {
				t.Fatalf("expected window to start cleanly at user turn 6, got %+v", sub.Messages[0])
			}
			userCount := 0
			for _, m := range sub.Messages {
				if m.Role == "user" {
					userCount++
				}
			}
			if userCount != 4 {
				t.Fatalf("expected 4 user turns, got %d", userCount)
			}

			// When maxItems hits mid-turn, snap cleanly to the first included user message.
			capped := HydrateHistoryTurns(context.Background(), tc.sess, 50, 75)
			if !capped.HasMore {
				t.Fatalf("expected HasMore=true when capped by maxItems")
			}
			if len(capped.Messages) > 75 || len(capped.Messages) == 0 || capped.Messages[0].Role != "user" {
				t.Fatalf("expected <=75 items starting on a user turn, got len=%d first=%+v", len(capped.Messages), capped.Messages[0])
			}
		})
	}
}

func TestHydrateHistoryTurnsNoFalseHasMoreOnMetaPrefix(t *testing.T) {
	dir := t.TempDir()
	var cb strings.Builder
	// Meta bookkeeping rows before turn 0 must not trigger HasMore=true.
	cb.WriteString(`{"type":"user","isMeta":true,"timestamp":"2026-12-01T09:59:00Z","message":{"role":"user","content":"internal meta"}}` + "\n")
	for turn := 0; turn < 3; turn++ {
		ts := fmt.Sprintf("2026-12-01T10:%02d:00Z", turn)
		cb.WriteString(claudeLine(t, claudeUser(fmt.Sprintf("turn %d", turn), ts, nil)))
		cb.WriteString(claudeLine(t, map[string]any{"type": "assistant", "timestamp": ts, "message": map[string]any{"role": "assistant", "content": "ok"}}))
	}
	cp := filepath.Join(dir, "meta.jsonl")
	if err := os.WriteFile(cp, []byte(cb.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	res := HydrateHistoryTurns(context.Background(), Session{Harness: core.HarnessClaude, SessionID: "m", Transcript: cp}, 3, 4000)
	if res.HasMore {
		t.Fatalf("expected HasMore=false when only meta lines precede the 3 turns")
	}
	if len(res.Messages) != 6 {
		t.Fatalf("expected 6 messages, got %d", len(res.Messages))
	}
}
