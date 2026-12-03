package adapter

import (
	"sync"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

const (
	eventBusChanCap     = 512
	eventBusCoalesceAt  = 2048
)

// eventBus decouples high-throughput RPC readers from event consumers while guaranteeing
// that lifecycle events (EventTurnDone, EventStateChanged, EventInputRequest, EventError, etc.)
// are never silently dropped and multi-event transitions can be emitted atomically.
type eventBus struct {
	harness core.Harness
	out     chan core.Event
	stop    chan struct{}

	mu       sync.Mutex
	cond     *sync.Cond
	queue    []core.Event
	finished bool // graceful EOF: drain pending queue, then close out
	closed   bool // explicit Close: abort immediately and close out

	stopOnce sync.Once
}

func newEventBus(harness core.Harness) *eventBus {
	eb := &eventBus{
		harness: harness,
		out:     make(chan core.Event, eventBusChanCap),
		stop:    make(chan struct{}),
	}
	eb.cond = sync.NewCond(&eb.mu)
	go eb.pump()
	return eb
}

func (eb *eventBus) Events() <-chan core.Event {
	return eb.out
}

func (eb *eventBus) Emit(ev core.Event) {
	eb.EmitMany(ev)
}

// EmitMany enqueues one or more events atomically in order without ever blocking the caller.
func (eb *eventBus) EmitMany(evs ...core.Event) {
	if len(evs) == 0 {
		return
	}
	now := time.Now()
	eb.mu.Lock()
	if eb.finished || eb.closed {
		eb.mu.Unlock()
		return
	}
	for _, ev := range evs {
		if ev.Harness == "" {
			ev.Harness = eb.harness
		}
		if ev.Timestamp.IsZero() {
			ev.Timestamp = now
		}
		// Under extreme consumer backpressure, coalesce consecutive streaming text/think deltas
		// at the tail instead of ever dropping lifecycle events or stalling the RPC reader.
		if len(eb.queue) >= eventBusCoalesceAt &&
			(ev.Type == core.EventTextDelta || ev.Type == core.EventThinkDelta) &&
			eb.queue[len(eb.queue)-1].Type == ev.Type {
			eb.queue[len(eb.queue)-1].Text += ev.Text
			continue
		}
		eb.queue = append(eb.queue, ev)
	}
	eb.cond.Signal()
	eb.mu.Unlock()
}

// Finish marks the stream as ended after a natural subprocess exit; all already-enqueued
// events are drained to Events() before the output channel closes (unless Close is called).
func (eb *eventBus) Finish() {
	eb.mu.Lock()
	if !eb.finished {
		eb.finished = true
		eb.cond.Broadcast()
	}
	eb.mu.Unlock()
}

// Close immediately terminates forwarding and closes Events() without blocking on slow readers.
func (eb *eventBus) Close() {
	eb.stopOnce.Do(func() {
		close(eb.stop)
	})
	eb.mu.Lock()
	eb.closed = true
	eb.finished = true
	eb.queue = nil
	eb.cond.Broadcast()
	eb.mu.Unlock()
}

func (eb *eventBus) pump() {
	defer close(eb.out)

	for {
		eb.mu.Lock()
		for len(eb.queue) == 0 && !eb.finished && !eb.closed {
			eb.cond.Wait()
		}
		if eb.closed || (len(eb.queue) == 0 && eb.finished) {
			eb.mu.Unlock()
			return
		}
		ev := eb.queue[0]
		eb.queue[0] = core.Event{} // avoid retaining pointers
		eb.queue = eb.queue[1:]
		if len(eb.queue) == 0 && cap(eb.queue) > 256 {
			eb.queue = nil
		}
		eb.mu.Unlock()

		select {
		case eb.out <- ev:
		case <-eb.stop:
			return
		}
	}
}
