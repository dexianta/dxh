package remote

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
)

const (
	defaultQueueMaxFrames = 64
	defaultQueueMaxBytes  = 16 << 20 // 16 MiB cap per outbound connection
)

type queueItem struct {
	data           []byte
	replaceableKey string
}

// boundedQueue is a concurrency-safe outbound WebSocket queue bounded by both frame count
// and total buffered bytes. Items with a non-empty replaceableKey (e.g. task_update snapshots)
// coalesce in-place (latest-state-wins) so slow mobile clients never pile up stale frames.
type boundedQueue struct {
	// Set before publishing a connection's queue. Losing an ordered frame
	// invalidates that stream, so stop both reader and writer for resync.
	cancelOnOverflow context.CancelFunc

	mu        sync.Mutex
	items     []queueItem
	curBytes  int
	maxFrames int
	maxBytes  int
	closed    bool
	notify    chan struct{}
}

func newBoundedQueue(maxFrames, maxBytes int) *boundedQueue {
	if maxFrames <= 0 {
		maxFrames = defaultQueueMaxFrames
	}
	if maxBytes <= 0 {
		maxBytes = defaultQueueMaxBytes
	}
	return &boundedQueue{
		maxFrames: maxFrames,
		maxBytes:  maxBytes,
		notify:    make(chan struct{}, 1),
	}
}

func (q *boundedQueue) signal() {
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

// Notify returns a channel signalled whenever items are available or the queue closes.
func (q *boundedQueue) Notify() <-chan struct{} {
	return q.notify
}

// Push enqueues data. If replaceableKey is non-empty and an item with the same key is already
// queued, it is replaced in-place (latest-state-wins). If adding data would exceed maxFrames
// or maxBytes, oldest replaceable items are evicted first; if it still doesn't fit, Push
// returns false. Connection queues also disconnect on nonreplaceable failure.
func (q *boundedQueue) Push(data []byte, replaceableKey string) bool {
	return q.push(data, replaceableKey, false)
}

// PushUrgent enqueues a small frame someone is waiting for ahead of the queued snapshots
// (which can be megabytes), but behind everything else.
func (q *boundedQueue) PushUrgent(data []byte) bool {
	return q.push(data, "", true)
}

func (q *boundedQueue) push(data []byte, replaceableKey string, urgent bool) bool {
	if q == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return false
	}
	if len(data) == 0 || len(data) > q.maxBytes {
		return q.rejectLocked(replaceableKey)
	}
	if replaceableKey != "" {
		for i := range q.items {
			if q.items[i].replaceableKey == replaceableKey {
				delta := len(data) - len(q.items[i].data)
				if q.curBytes+delta <= q.maxBytes {
					q.items[i].data = data
					q.curBytes += delta
					q.signal()
					return true
				}
				// Remove stale entry and fall through to evict other replaceable frames if needed.
				q.curBytes -= len(q.items[i].data)
				q.items = append(q.items[:i], q.items[i+1:]...)
				break
			}
		}
	}
	// Evict oldest replaceable items to make room when at frame or byte cap.
	for (len(q.items) >= q.maxFrames || q.curBytes+len(data) > q.maxBytes) && len(q.items) > 0 {
		evicted := false
		for i := range q.items {
			if q.items[i].replaceableKey != "" {
				q.curBytes -= len(q.items[i].data)
				q.items = append(q.items[:i], q.items[i+1:]...)
				evicted = true
				break
			}
		}
		if !evicted {
			return q.rejectLocked(replaceableKey)
		}
	}
	at := len(q.items)
	for urgent && at > 0 && q.items[at-1].replaceableKey != "" {
		at--
	}
	q.items = slices.Insert(q.items, at, queueItem{data: data, replaceableKey: replaceableKey})
	q.curBytes += len(data)
	q.signal()
	return true
}

func (q *boundedQueue) rejectLocked(key string) bool {
	if key == "" && q.cancelOnOverflow != nil {
		q.closeLocked()
		q.cancelOnOverflow()
	}
	return false
}

func (q *boundedQueue) PushJSON(v any, replaceableKey string) bool {
	if q == nil {
		return false
	}
	b, err := json.Marshal(v)
	if err != nil {
		q.mu.Lock()
		defer q.mu.Unlock()
		return q.rejectLocked(replaceableKey)
	}
	return q.Push(b, replaceableKey)
}

// Len is how many frames are waiting.
func (q *boundedQueue) Len() int {
	if q == nil {
		return 0
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items)
}

// Pop removes and returns the next queued frame.
func (q *boundedQueue) Pop() ([]byte, bool) {
	if q == nil {
		return nil, false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return nil, false
	}
	it := q.items[0]
	q.items[0] = queueItem{}
	q.items = q.items[1:]
	if len(q.items) == 0 {
		q.items = nil
	}
	q.curBytes -= len(it.data)
	if len(q.items) > 0 {
		q.signal()
	}
	return it.data, true
}

func (q *boundedQueue) Close() {
	if q == nil {
		return
	}
	q.mu.Lock()
	q.closeLocked()
	q.mu.Unlock()
}

func (q *boundedQueue) closeLocked() {
	q.closed = true
	q.items = nil
	q.curBytes = 0
	q.signal()
}
