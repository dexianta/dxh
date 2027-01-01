package remote

import (
	"context"
	"encoding/json"
	"testing"
)

func TestRelayQueueRecovery(t *testing.T) {
	s := NewServer(ServerConfig{})
	defer s.Close()
	reg := HostEnvelope{TunnelID: "test-tunnel", ClientSecret: "secret", ReconnectSecret: "reconnect"}
	register := func(frames int) (*boundedQueue, context.Context) {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		q := newBoundedQueue(frames, 4096)
		if _, _, _, err := s.registerHost(reg, "", "", q, ctx, cancel); err != nil {
			t.Fatal(err)
		}
		return q, ctx
	}
	expect := func(q *boundedQueue, want string) {
		t.Helper()
		b, ok := q.Pop()
		var env HostEnvelope
		if !ok || json.Unmarshal(b, &env) != nil || env.Type != want {
			t.Fatalf("want %s, got %s", want, b)
		}
	}
	host, hostCtx := register(1)
	expect(host, "registered")
	phone := newBoundedQueue(1, 4096)
	phoneCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, _, ok := s.attachClient(reg.TunnelID, reg.ClientSecret, "phone", false, phone, nil, cancel); !ok {
		t.Fatal("attach failed")
	}
	expect(phone, "auth_ok")
	expect(host, "client_joined")

	// A paused host writer cannot accept the second command. Its connection
	// must end, leaving the phone attached for the reconnect handshake.
	command := []byte(`{"type":"command"}`)
	s.relayClientToHost(reg.TunnelID, "phone", command)
	s.relayClientToHost(reg.TunnelID, "phone", command)
	if hostCtx.Err() == nil || phoneCtx.Err() != nil {
		t.Fatalf("expected only host disconnect, host=%v phone=%v", hostCtx.Err(), phoneCtx.Err())
	}
	s.markHostOffline(reg.TunnelID, host)
	expect(phone, "host_status")
	host, hostCtx = register(3)
	s.relayClientToHost(reg.TunnelID, "phone", command)
	expect(host, "registered")
	expect(host, "client_joined")
	expect(host, "relay")
	expect(phone, "host_status")

	// Snapshots can replace one another or yield to ordered results.
	send := func(raw string) { s.relayHostToClients(reg.TunnelID, host, "phone", json.RawMessage(raw)) }
	send(`{"type":"task_update","n":1}`)
	send(`{"type":"task_update","n":2}`)
	if b, _ := phone.Pop(); string(b) != `{"type":"task_update","n":2}` {
		t.Fatalf("expected latest snapshot, got %s", b)
	}
	send(`{"type":"task_update"}`)
	send(`{"type":"action_result"}`)
	send(`{"type":"task_update"}`)
	if phoneCtx.Err() != nil {
		t.Fatal("replaceable snapshot overflow disconnected phone")
	}
	send(`{"type":"e2e"}`)
	if phoneCtx.Err() == nil || hostCtx.Err() != nil {
		t.Fatalf("expected only phone disconnect, host=%v phone=%v", hostCtx.Err(), phoneCtx.Err())
	}
	for range 3 {
		if !host.Push(command, "") {
			t.Fatal("failed to fill host queue")
		}
	}
	s.detachClient(reg.TunnelID, "phone")
	if hostCtx.Err() == nil {
		t.Fatal("missing membership change must force host resync")
	}
}

func TestOrderedByteOverflowClosesStream(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	q := newBoundedQueue(4, 8)
	q.cancelOnOverflow = cancel
	if !q.Push([]byte("command"), "") || q.PushUrgent([]byte("ack")) {
		t.Fatal("expected ordered result to exceed remaining byte budget")
	}
	if ctx.Err() == nil || q.Len() != 0 || q.Push([]byte("later"), "") {
		t.Fatal("connection continued after losing an ordered frame")
	}
}
