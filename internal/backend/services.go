package backend

import (
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/peer"
	"github.com/dexianta/dxh/internal/remote"
)

// RemoteState is the phone link (remote control) as the session owner runs it.
type RemoteState struct {
	Running   bool
	Status    remote.AgentStatus
	Peers     []remote.RelayPeerInfo // other dxh hosts online on the same relay
	HubActive bool                   // the relay brokers peer connections between hosts
}

// PeerEntry is a peer as /peer lists it: live relay peers first, then saved direct peers. Name is
// unique and is what the peer methods take; a saved peer that shares its name with a live relay
// peer appears as "<name>-direct". It carries no credentials.
type PeerEntry struct {
	ID          string
	Name        string
	URL         string
	ViaRelay    bool
	StorageName string // the saved row's name for a direct peer, "" for a relay peer
	// ShadowsDirect is set on a relay peer when a saved direct peer has the same name (that one
	// is listed as "<name>-direct").
	ShadowsDirect bool
	Version       string         // the peer's dxh version, when the relay reports it
	Harnesses     []core.Harness // harnesses a relay peer has, when the relay reports them
	LastSeenAt    time.Time      // when a direct peer last answered
}

// PeerRef names a peer for a call. Name alone means whichever peer has that name now. With ID and
// URL from a PeerEntry picked earlier, the call goes to that peer or fails: it never goes to
// another peer that took the name meanwhile (a relay peer going offline hands "<name>" back to
// the saved direct peer).
type PeerRef struct {
	Name string
	ID   string
	URL  string
}

// PeerCatalogSession carries a session summary across the owner boundary.
type PeerCatalogSession = peer.PeerTaskSummary

// Ref pins e for a later call.
func (e PeerEntry) Ref() PeerRef { return PeerRef{Name: e.Name, ID: e.ID, URL: e.URL} }

// PeerListenerState is the direct peer HTTP listener.
type PeerListenerState struct {
	Running bool
	Name    string
	URL     string
}

// PeerPairResult is a finished /peer add.
type PeerPairResult struct {
	PeerName     string
	PeerURL      string
	MutualPaired bool
	DXHVersion   string
}

// PeerPingResult is one peer's answer to /peer ping.
type PeerPingResult struct {
	Name        string
	ViaRelay    bool
	InboundOnly bool
	Version     string
	Latency     time.Duration
	Err         string
}

// PeerRepoResult answers which of a peer's clones matches a local repository.
type PeerRepoResult struct {
	PeerName string
	PeerID   string
	PeerURL  string
	// IsGitRepo is false when the local folder isn't a git repository; the rest is then empty.
	IsGitRepo bool
	Repo      peer.ResolveRepoResponse
}

// ReloadRequest asks a window to reload onto a new binary, after a peer updated this host.
type ReloadRequest struct {
	ExecPath string
	Version  string
}

// UploadImage carries one image's name and raw bytes for UploadAttachments.
type UploadImage struct {
	Name string `json:"name,omitempty"`
	Data []byte `json:"data"`
}
