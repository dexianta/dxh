package adapter

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

func TestRPCPeerOversizedResponseFailsFastAndStreamSurvives(t *testing.T) {
	srvR, cliW := io.Pipe()
	cliR, srvW := io.Pipe()
	t.Cleanup(func() {
		_ = cliW.Close()
		_ = srvW.Close()
		_ = srvR.Close()
		_ = cliR.Close()
	})

	const limit = 256
	peer := newRPCPeerWithLimit(cliR, cliW, nil, limit, nil, nil, nil)

	// Fake JSON-RPC server responding on the pipe pair.
	go func() {
		br := bufio.NewReader(srvR)
		for {
			line, err := br.ReadBytes('\n')
			if err != nil {
				return
			}
			var req rpcMessage
			if err := json.Unmarshal(line, &req); err != nil {
				return
			}
			switch req.Method {
			case "big_id_first":
				fmt.Fprintf(srvW, `{"jsonrpc":"2.0","id":%s,"result":{"blob":"%s"}}`+"\n",
					string(req.ID), strings.Repeat("x", 2048))
			case "big_id_last":
				fmt.Fprintf(srvW, `{"jsonrpc":"2.0","result":{"blob":"%s"},"id":%s}`+"\n",
					strings.Repeat("y", 2048), string(req.ID))
			case "notify_then_ok":
				// Oversized notification must not fail the in-flight request.
				fmt.Fprintf(srvW, `{"jsonrpc":"2.0","method":"huge/notify","params":{"blob":"%s"}}`+"\n",
					strings.Repeat("z", 2048))
				fmt.Fprintf(srvW, `{"jsonrpc":"2.0","id":%s,"result":{"ok":true}}`+"\n", string(req.ID))
			case "ping":
				fmt.Fprintf(srvW, `{"jsonrpc":"2.0","id":%s,"result":{"ok":true}}`+"\n", string(req.ID))
			}
		}
	}()

	// 1. Oversized reply with id at start fails fast instead of hanging until context timeout.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	err := peer.Call(ctx, "big_id_first", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "exceeded 256 bytes line limit") {
		t.Fatalf("big_id_first: got err=%v, want line limit error", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("big_id_first did not fail fast: took %v", time.Since(start))
	}

	// 2. Oversized reply with id at end also fails fast.
	start = time.Now()
	err = peer.Call(ctx, "big_id_last", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "exceeded 256 bytes line limit") {
		t.Fatalf("big_id_last: got err=%v, want line limit error", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("big_id_last did not fail fast: took %v", time.Since(start))
	}

	// 3. Oversized notification does not fail a concurrent in-flight request.
	var out struct {
		OK bool `json:"ok"`
	}
	if err := peer.Call(ctx, "notify_then_ok", nil, &out); err != nil || !out.OK {
		t.Fatalf("notify_then_ok: out=%+v err=%v", out, err)
	}

	// 4. Subsequent normal calls still work on the same stream.
	out.OK = false
	if err := peer.Call(ctx, "ping", nil, &out); err != nil || !out.OK {
		t.Fatalf("ping after oversized replies: out=%+v err=%v", out, err)
	}
}

func TestExtractTruncatedRPCResponseID(t *testing.T) {
	tests := []struct {
		name   string
		prefix string
		suffix string
		wantID string
		wantOK bool
	}{
		{
			name:   "id first numeric",
			prefix: `{"jsonrpc":"2.0","id":42,"result":{"turns":[`,
			suffix: `]}}`,
			wantID: "42",
			wantOK: true,
		},
		{
			name:   "id first string",
			prefix: `{"id":"req-7","result":{"big":"aaa`,
			suffix: `aaa"}}`,
			wantID: `"req-7"`,
			wantOK: true,
		},
		{
			name:   "id last numeric",
			prefix: `{"jsonrpc":"2.0","result":{"big":"aaa`,
			suffix: `aaa"},"id":9}`,
			wantID: "9",
			wantOK: true,
		},
		{
			name:   "id last before jsonrpc",
			prefix: `{"result":{"big":"aaa`,
			suffix: `aaa"},"id":12,"jsonrpc":"2.0"}` + "\n",
			wantID: "12",
			wantOK: true,
		},
		{
			name:   "notification rejected",
			prefix: `{"jsonrpc":"2.0","method":"item/delta","params":{"text":"aaa`,
			suffix: `aaa"}}`,
			wantOK: false,
		},
		{
			name:   "server request with id before method rejected",
			prefix: `{"jsonrpc":"2.0","id":1,"method":"server/ask","params":{"text":"aaa`,
			suffix: `aaa"}}`,
			wantOK: false,
		},
		{
			name:   "server request with method and id at end rejected",
			prefix: `{"params":{"text":"aaa`,
			suffix: `aaa"},"method":"server/ask","id":1}`,
			wantOK: false,
		},
		{
			name:   "server request with id at start and method at end rejected",
			prefix: `{"jsonrpc":"2.0","id":1,"params":{"text":"aaa`,
			suffix: `aaa"},"method":"server/ask"}`,
			wantOK: false,
		},
		{
			name:   "nested id inside result not mistaken for top-level id",
			prefix: `{"result":{"nested":{"text":"aaa`,
			suffix: `aaa","id":77}}}`,
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotID, gotOK := extractTruncatedRPCResponseID([]byte(tc.prefix), []byte(tc.suffix))
			if gotOK != tc.wantOK || gotID != tc.wantID {
				t.Fatalf("got (%q, %v), want (%q, %v)", gotID, gotOK, tc.wantID, tc.wantOK)
			}
		})
	}
}
