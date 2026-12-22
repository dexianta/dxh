package backend

import (
	"sync"

	"github.com/dexianta/dxh/internal/manager"
)

// UpdateQueue holds change notifications until a reader takes them. It keeps them as a set of
// (session, kind), so Add never blocks and never drops: a slow reader gets every change once,
// coalesced. The server keeps one per window connection, and a socket client keeps one between
// the connection and the window, so neither end ever waits on the other's reader.
type UpdateQueue struct {
	startOnce sync.Once
	closeOnce sync.Once
	out       chan manager.Update
	wake      chan struct{}
	done      chan struct{}

	mu    sync.Mutex // innermost: Add runs inside the manager's notify
	dirty map[manager.Update]struct{}
}

// NewUpdateQueue returns an empty queue. Its goroutine starts with the first call to C.
func NewUpdateQueue() *UpdateQueue {
	return &UpdateQueue{
		out:   make(chan manager.Update, 64),
		wake:  make(chan struct{}, 1),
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
	case q.wake <- struct{}{}:
	default:
	}
}

// C delivers the queued updates.
func (q *UpdateQueue) C() <-chan manager.Update {
	q.startOnce.Do(func() { go q.pump() })
	return q.out
}

// Close stops delivery. C's channel is never closed, so a reader just stops hearing from it.
func (q *UpdateQueue) Close() {
	q.closeOnce.Do(func() { close(q.done) })
}

func (q *UpdateQueue) pump() {
	for {
		select {
		case <-q.done:
			return
		case <-q.wake:
		}
		q.mu.Lock()
		batch := q.dirty
		q.dirty = make(map[manager.Update]struct{}, len(batch))
		q.mu.Unlock()
		for u := range batch {
			select {
			case q.out <- u:
			case <-q.done:
				return
			}
		}
	}
}
