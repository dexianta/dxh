package peer

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dexianta/dxh/internal/store"
)

// PingResult is one peer's answer to a ping.
type PingResult struct {
	Peer    store.PeerRecord
	Version string // its dxh version, without a leading "v"
	Latency time.Duration
	Err     error
}

// InboundOnly reports a peer with no URL to reach it at, so it wasn't pinged.
func (r PingResult) InboundOnly() bool { return r.Peer.URL == "" }

// PingPeers pings the named peer, or every registered one when name is "", all at once, and
// records when each one answered.
func PingPeers(st *store.Store, name string) ([]PingResult, error) {
	var peers []store.PeerRecord
	if name != "" {
		p, err := st.GetPeerByName(name)
		if err != nil {
			return nil, fmt.Errorf("peer %q not found", name)
		}
		peers = append(peers, *p)
	} else {
		var err error
		if peers, err = st.ListPeers(); err != nil {
			return nil, err
		}
	}
	return PingPeerList(st, peers, nil), nil
}

// PingPeerList pings every peer in peers concurrently. When st is non-nil, direct peers
// (non-relay) update their last_seen_at timestamp in SQLite upon answering.
func PingPeerList(st *store.Store, peers []store.PeerRecord, cl *Client) []PingResult {
	if cl == nil {
		cl = NewClient()
	}
	out := make([]PingResult, len(peers))
	var wg sync.WaitGroup
	for i, p := range peers {
		out[i].Peer = p
		if p.URL == "" {
			continue
		}
		wg.Add(1)
		go func(r *PingResult) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			t0 := time.Now()
			info, err := cl.Info(ctx, r.Peer)
			r.Latency = time.Since(t0).Round(time.Millisecond)
			if err != nil {
				r.Err = err
				return
			}
			r.Version = strings.TrimPrefix(info.DXHVersion, "v")
			if st != nil && !IsRelayPeerURL(r.Peer.URL) {
				_ = st.TouchPeerLastSeen(r.Peer.ID, time.Now())
			}
		}(&out[i])
	}
	wg.Wait()
	return out
}
