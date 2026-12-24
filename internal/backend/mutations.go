package backend

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Capabilities are offered in hello and confirmed in welcome. Absent flags are false.
type Capabilities struct {
	QueueIDs  bool `json:"queue_ids,omitempty"`
	Receipts  bool `json:"receipts,omitempty"`
	BulkReads bool `json:"bulk_reads,omitempty"`
}

// MutationRef names one submission independently of the link's call ID.
// A lookup carries no command arguments and can never execute the original command.
type MutationRef struct {
	ID       string `json:"id"`
	ServerID string `json:"server_id"`
}

const (
	lookupMutation  = "LookupMutation"
	maxWindowCalls  = 32
	maxServerCalls  = 128
	maxReceipts     = 512
	maxReceiptBytes = 8 << 20
	receiptLifetime = 15 * time.Second
)

var (
	ErrOverloaded     = errors.New("dxh server is busy, try again shortly")
	ErrUnknownOutcome = errors.New("lost the server's reply, check the session before trying again")
)

func (s *Server) admit() bool {
	for {
		n := s.active.Load()
		if n >= maxServerCalls {
			return false
		}
		if s.active.CompareAndSwap(n, n+1) {
			return true
		}
	}
}

func (s *Server) CallStats() (active int64, rejected uint64) {
	return s.active.Load(), s.rejected.Load()
}

func tracksMutation(method string) bool {
	switch method {
	case "SendPrompt", "SendPromptWithAttachments", "SendPromptNowWithAttachments",
		"SendPromptForceWithAttachments", "SendQueuedNow", "SpawnSideSubagent",
		"MoveQueuedPromptToSubagent", "RemoveQueuedPrompt":
		return true
	}
	return false
}

type receipt struct {
	method string
	done   chan struct{}
	result Result
}

type receiptStore struct {
	mu      sync.Mutex
	entries map[string]*receipt
	bytes   int
}

func (s *Server) dispatch(ctx context.Context, d *Dispatcher, c Call, ref *MutationRef, logf func(string, ...any)) Result {
	if ref == nil && c.Method != lookupMutation {
		return handleSafely(ctx, d, c, logf)
	}
	unknown := Result{ID: c.ID, Err: toWireError(ErrUnknownOutcome)}
	if ref == nil || ref.ServerID != s.serverID || len(ref.ID) != 32 {
		return unknown
	}
	store := &s.receipts
	store.mu.Lock()
	if r := store.entries[ref.ID]; r != nil {
		store.mu.Unlock()
		if c.Method != lookupMutation && c.Method != r.method {
			return unknown
		}
		select {
		case <-r.done:
			res := r.result
			res.ID = c.ID
			return res
		case <-ctx.Done():
			return unknown
		}
	}
	if !tracksMutation(c.Method) {
		store.mu.Unlock()
		return unknown
	}
	// At capacity still accept normal work. A lost reply then has an unknown outcome.
	if len(store.entries) >= maxReceipts {
		store.mu.Unlock()
		return handleSafely(ctx, d, c, logf)
	}
	if store.entries == nil {
		store.entries = make(map[string]*receipt)
	}
	r := &receipt{method: c.Method, done: make(chan struct{})}
	store.entries[ref.ID] = r
	store.mu.Unlock()

	res := handleSafely(ctx, d, c, logf)
	size := 0
	for _, b := range res.Results {
		size += len(b)
	}
	if res.Err != nil {
		size += len(res.Err.Message)
	}
	store.mu.Lock()
	if size+store.bytes > maxReceiptBytes {
		r.result = unknown
		size = 0
	} else {
		r.result = res
	}
	store.bytes += size
	close(r.done)
	store.mu.Unlock()
	time.AfterFunc(receiptLifetime, func() {
		store.mu.Lock()
		delete(store.entries, ref.ID)
		store.bytes -= size
		store.mu.Unlock()
	})
	return res
}
