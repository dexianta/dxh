package adapter

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"
)

// A zero-value writeGate permits cancellation while another frame is blocked.
type writeGate struct {
	once sync.Once
	busy chan struct{}
}

func (g *writeGate) acquire(ctx context.Context) error {
	g.once.Do(func() { g.busy = make(chan struct{}, 1) })
	select {
	case <-ctx.Done():
		return ctx.Err()
	case g.busy <- struct{}{}:
		if err := ctx.Err(); err != nil {
			g.release()
			return err
		}
		return nil
	}
}
func (g *writeGate) release() { <-g.busy }

type pipeWriter struct {
	gate    writeGate
	retired bool // guarded by gate
}

// Write a whole frame (or an inseparable batch). On cancellation close the
// subprocess pipe to wake Write. No writer goroutine outlives the caller.
func (p *pipeWriter) write(ctx context.Context, w io.Writer, frame []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if err := p.gate.acquire(ctx); err != nil {
		return err
	}
	defer p.gate.release()
	if p.retired {
		return io.ErrClosedPipe
	}
	closer, _ := w.(io.Closer)
	stop := context.AfterFunc(ctx, func() {
		if closer != nil {
			_ = closer.Close()
		}
	})
	n, err := w.Write(frame)
	interrupted := !stop()
	if n == len(frame) && err == nil {
		// A complete frame can already have been acted on. Never replay it.
		p.retired = interrupted
		return nil
	}
	if err == nil {
		err = io.ErrShortWrite
	}
	if interrupted || n > 0 {
		p.retired = true
		if !interrupted && closer != nil {
			_ = closer.Close()
		}
		return errors.Join(io.ErrClosedPipe, ctx.Err(), err)
	}
	return err
}
