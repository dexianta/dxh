package backend

import (
	"sync"

	"github.com/dexianta/dxh/internal/manager"
)

// UpdateQueue holds change notifications until a reader takes them. It keeps them as a set of
// (session, kind), so Add never blocks and never drops: a slow reader gets every change once,
// coalesced. The server keeps one per window connection, and a socket client keeps one between
// the connection and the window, so neither end ever waits on the other's reader.
//
// It is read one of two ways, never both: C delivers updates on a channel (a window), or Ready
// and Take hand them over in batches, synchronously (the server's writer, which must send what
// a call changed before the call's result).
type UpdateQueue struct {
	startOnce sync.Once
	closeOnce sync.Once
	out       chan manager.Update
	ready     chan struct{}
	done      chan struct{}

	mu    sync.Mutex // innermost: Add runs inside the manager's notify
	dirty map[manager.Update]struct{}
}

// NewUpdateQueue returns an empty queue.
func NewUpdateQueue() *UpdateQueue {
	return &UpdateQueue{
		out:   make(chan manager.Update, 64),
		ready: make(chan struct{}, 1),
		done:  make(chan struct{}),
		dirty: map[manager.Update]struct{}{},
	}
}

// Add records u. It never blocks.
func (q *UpdateQueue) Add(u manager.Update) {
	q.mu.Lock()
	q.dirty[u] = struct{}{}
	q.mu.Unlock()
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

// Ready is signalled when there may be updates to Take.
func (q *UpdateQueue) Ready() <-chan struct{} { return q.ready }

// Take returns every update added since the last Take, and empties the queue.
func (q *UpdateQueue) Take() []manager.Update {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.dirty) == 0 {
		return nil
	}
	batch := make([]manager.Update, 0, len(q.dirty))
	for u := range q.dirty {
		batch = append(batch, u)
	}
	q.dirty = make(map[manager.Update]struct{}, len(batch))
	return batch
}

// C delivers the queued updates on a channel. Its goroutine starts with the first call.
func (q *UpdateQueue) C() <-chan manager.Update {
	q.startOnce.Do(func() { go q.pump() })
	return q.out
}

// Close stops delivery. C's channel is never closed, so a reader just stops hearing from it.
func (q *UpdateQueue) Close() {
	q.closeOnce.Do(func() { close(q.done) })
}

// Done is closed by Close.
func (q *UpdateQueue) Done() <-chan struct{} { return q.done }

func (q *UpdateQueue) pump() {
	for {
		select {
		case <-q.done:
			return
		case <-q.ready:
		}
		for _, u := range q.Take() {
			select {
			case q.out <- u:
			case <-q.done:
				return
			}
		}
	}
}

// UpdateSource is a Backend whose updates the server can take synchronously (host.Conn does).
// Pending reports this window's queue, subscribing it first if need be; nothing else may read
// the window's updates after that.
type UpdateSource interface {
	PendingUpdates() *UpdateQueue
}

// UpdateFilter is an optional interface a Backend can implement so the server filters updates
// synchronously on the writer goroutine right before sending them over the wire (preserving
// strict before-result cache invalidation without taking manager locks inside Watch callbacks).
type UpdateFilter interface {
	AllowUpdate(manager.Update) bool
}

// updatesOf returns b's updates as a queue the server can take from. A Backend that isn't an
// UpdateSource is read through its channel instead, which only orders its updates before a
// result if they reach the channel in time.
func updatesOf(b Backend) (q *UpdateQueue, stop func()) {
	if src, ok := b.(UpdateSource); ok {
		return src.PendingUpdates(), func() {}
	}
	q = NewUpdateQueue()
	ch := b.Updates()
	go func() {
		for {
			select {
			case u := <-ch:
				q.Add(u)
			case <-q.done:
				return
			}
		}
	}()
	return q, q.Close
}
