package adapter

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"time"
)

func TestBlockedStdinHonorsDeadlines(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	var writer pipeWriter
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- writer.write(ctx, signalWriter{w, started}, make([]byte, 4<<20)) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("writer never started")
	}
	short, stop := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer stop()
	if err := writer.write(short, w, []byte("cancel")); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued cancel: %v", err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("writer wedged")
	}
	if err := writer.write(context.Background(), w, []byte("next")); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal("transport reused", err)
	}
}

type signalWriter struct {
	io.WriteCloser
	started chan struct{}
}

func (w signalWriter) Write(b []byte) (int, error) { close(w.started); return w.WriteCloser.Write(b) }
