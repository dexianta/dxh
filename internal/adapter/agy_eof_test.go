package adapter

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

func TestAgyResponseBeforeEOF(t *testing.T) {
	for i := 0; i < 50; i++ {
		a := NewAgyAdapter()
		r, w := io.Pipe()
		p := newRPCPeer(r, io.Discard, nil, nil, nil, a.onExit)
		if err := a.startSessionPrompt(context.Background(), p, "session", nil); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"stopReason":"end_turn"}}`); err != nil {
			t.Fatal(err)
		}
		w.Close()
		select {
		case <-p.done:
		case <-time.After(time.Second):
			t.Fatal("EOF stalled")
		}
		turns := 0
		for ev := range a.Events() {
			if ev.Type == core.EventTurnDone {
				turns++
			}
			if ev.Error != "" {
				t.Fatal(ev.Error)
			}
		}
		if turns != 1 {
			t.Fatalf("got %d terminal events", turns)
		}
		r.Close()
	}
}
