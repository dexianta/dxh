package adapter

import (
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

func drainClaudeTurnEvents(t *testing.T, c *ClaudeAdapter) []core.Event {
	t.Helper()
	var out []core.Event
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev, ok := <-c.Events():
			if !ok {
				return out
			}
			out = append(out, ev)
			if ev.Type == core.EventStateChanged && (ev.State == core.StateIdle || ev.State == core.StateError) {
				return out
			}
		case <-deadline:
			t.Fatalf("timed out waiting for turn completion, got %+v", out)
		}
	}
}

func TestClaudeResultErrorClassification(t *testing.T) {
	t.Run("suppresses false-positive is_error on normal streamed reply", func(t *testing.T) {
		c := NewClaudeAdapter()
		defer c.bus.Close()

		c.handleLine([]byte(`{"type":"stream_event","event":{"type":"message_start"}}`))
		c.handleLine([]byte(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"0.222.4 is live on microset.ai: reload any open Page to see it."}}}`))
		c.handleLine([]byte(`{"type":"result","subtype":"success","is_error":true,"result":"0.222.4 is live on microset.ai: reload any open Page to see it.","session_id":"s1"}`))

		evs := drainClaudeTurnEvents(t, c)
		var sawDone, sawIdle bool
		for _, ev := range evs {
			if ev.Type == core.EventTurnDone {
				sawDone = true
				if ev.Error != "" {
					t.Fatalf("expected false-positive is_error cleared on normal reply, got err=%q", ev.Error)
				}
			}
			if ev.Type == core.EventStateChanged && ev.State == core.StateError {
				t.Fatalf("expected StateIdle, got StateError")
			}
			if ev.Type == core.EventStateChanged && ev.State == core.StateIdle {
				sawIdle = true
			}
		}
		if !sawDone || !sawIdle {
			t.Fatalf("expected TurnDone and StateIdle, got %+v", evs)
		}
	})

	t.Run("preserves real API error with isApiErrorMessage without duplicating prose", func(t *testing.T) {
		c := NewClaudeAdapter()
		defer c.bus.Close()

		c.handleLine([]byte(`{"type":"assistant","isApiErrorMessage":true,"message":{"content":[{"type":"text","text":"API Error: 529 Overloaded"}]}}`))
		c.handleLine([]byte(`{"type":"result","subtype":"success","is_error":true,"result":"API Error: 529 Overloaded","session_id":"s1"}`))

		evs := drainClaudeTurnEvents(t, c)
		var sawText, sawErrDone bool
		for _, ev := range evs {
			if ev.Type == core.EventTextDelta {
				sawText = true
			}
			if ev.Type == core.EventTurnDone && ev.Error == "API Error: 529 Overloaded" {
				sawErrDone = true
			}
		}
		if sawText {
			t.Fatalf("isApiErrorMessage must not emit duplicate EventTextDelta prose")
		}
		if !sawErrDone {
			t.Fatalf("expected TurnDone with API error, got %+v", evs)
		}
	})

	t.Run("preserves error_during_execution and real unstreamed errors", func(t *testing.T) {
		c := NewClaudeAdapter()
		defer c.bus.Close()

		c.handleLine([]byte(`{"type":"result","subtype":"error_during_execution","is_error":true,"errors":["No conversation found with session ID: abc"]}`))
		evs := drainClaudeTurnEvents(t, c)
		found := false
		for _, ev := range evs {
			if ev.Type == core.EventTurnDone && ev.Error == "No conversation found with session ID: abc" {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected error_during_execution preserved, got %+v", evs)
		}

		c.handleLine([]byte(`{"type":"stream_event","event":{"type":"message_start"}}`))
		c.handleLine([]byte(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"API Error: 429 rate limited"}}}`))
		c.handleLine([]byte(`{"type":"result","subtype":"success","is_error":true,"result":"API Error: 429 rate limited"}`))
		evs2 := drainClaudeTurnEvents(t, c)
		found2 := false
		for _, ev := range evs2 {
			if ev.Type == core.EventTurnDone && ev.Error == "API Error: 429 rate limited" {
				found2 = true
			}
		}
		if !found2 {
			t.Fatalf("expected streamed API error text preserved, got %+v", evs2)
		}
	})
}
