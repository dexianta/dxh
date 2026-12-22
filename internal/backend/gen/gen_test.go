package main

import (
	"bytes"
	"os"
	"testing"
)

// TestClientGenUpToDate fails when backend.go changed without regenerating client_gen.go.
func TestClientGenUpToDate(t *testing.T) {
	src, err := os.ReadFile("../backend.go")
	if err != nil {
		t.Fatal(err)
	}
	want, err := generate(src)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("../client_gen.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("internal/backend/client_gen.go is stale: run `go generate ./internal/backend`")
	}
}
