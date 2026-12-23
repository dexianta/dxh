package peer

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

const (
	// ProtocolVersion is negotiated between peer dxh instances.
	ProtocolVersion = 1

	// DefaultInviteTTL is how long a one-time /peer share invite stays valid.
	DefaultInviteTTL = 10 * time.Minute

	// MaxForkMetadataBytes caps ForkBundle JSON metadata in multipart uploads.
	MaxForkMetadataBytes = 4 << 20

	// MaxForkBundleBytes caps git bundle uploads (100 MiB).
	MaxForkBundleBytes = 100 << 20
)

var peerNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,47}$`)

// ValidPeerName checks whether name is a valid, non-reserved peer alias.
func ValidPeerName(name string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" || name == "local" || name == "all" || name == "self" {
		return false
	}
	return peerNamePattern.MatchString(name)
}

// SanitizePeerName turns a hostname into a valid peer alias.
func SanitizePeerName(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if idx := strings.IndexByte(s, '.'); idx > 0 {
		s = s[:idx] // strip .local / domain suffix
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else if r == ' ' || r == '.' {
			b.WriteByte('-')
		}
		if b.Len() >= 32 {
			break
		}
	}
	out := strings.Trim(b.String(), "-_.")
	if !ValidPeerName(out) {
		return "dxh-node"
	}
	return out
}

// RandomToken returns a URL-safe random secret with n random bytes.

// NewPeerID returns an immutable peer UUID-like identifier.
func NewPeerID() (string, error) {
	tok, err := core.RandomToken(16)
	if err != nil {
		return "", err
	}
	return "p_" + tok, nil
}

// TokenHash returns the lowercase SHA-256 hex digest of token.
func TokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// IsAllowedPeerIP reports whether ip is loopback or inside Tailscale CGNAT (100.64.0.0/10).
func IsAllowedPeerIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	return core.TailscalePrefix.Contains(addr)
}

// IsAllowedPeerHost reports whether a URL host is loopback or a Tailscale IP/MagicDNS host.
func IsAllowedPeerHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(host, ".")))
	if h == "" {
		return false
	}
	if h == "localhost" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return IsAllowedPeerIP(ip)
	}
	// Tailscale MagicDNS hostnames end in .ts.net
	return strings.HasSuffix(h, ".ts.net")
}

// ValidatePeerURL ensures an outbound peer URL uses HTTPS, or HTTP strictly on loopback / Tailscale.
func ValidatePeerURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("empty peer URL")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid peer URL: %w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		if u.Hostname() == "" {
			return "", errors.New("peer URL missing host")
		}
	case "http":
		if !IsAllowedPeerHost(u.Hostname()) {
			return "", fmt.Errorf("plain http:// peer URL %q is only allowed on loopback or Tailscale (100.64.0.0/10 / *.ts.net); use https:// elsewhere", raw)
		}
	case RelayURLScheme:
		id, ok := ParseRelayTargetID(raw)
		if !ok {
			return "", fmt.Errorf("invalid relay peer URL %q", raw)
		}
		return FormatRelayPeerURL(id), nil
	default:
		return "", fmt.Errorf("unsupported peer URL scheme %q (use http, https, or dxh-relay)", u.Scheme)
	}
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/"), nil
}

// InviteURI holds the parsed components of a dxh-peer://<name>@<host>:<port>#<invite_token> URI.
type InviteURI struct {
	Name   string
	URL    string // normalized http:// or https:// base URL
	Invite string
}

// FormatInviteURI builds a compact one-line pairing URI.
func FormatInviteURI(name, baseURL, inviteToken string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if !ValidPeerName(name) {
		return "", fmt.Errorf("invalid peer name %q", name)
	}
	cleanURL, err := ValidatePeerURL(baseURL)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(cleanURL)
	if err != nil {
		return "", err
	}
	scheme := "dxh-peer"
	if strings.EqualFold(u.Scheme, "https") {
		scheme = "dxh-peers"
	}
	return fmt.Sprintf("%s://%s@%s%s#%s", scheme, name, u.Host, strings.TrimRight(u.Path, "/"), inviteToken), nil
}

// ParseInviteURI parses a dxh-peer:// or dxh-peers:// pairing URI.
func ParseInviteURI(raw string) (InviteURI, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil {
		return InviteURI{}, fmt.Errorf("invalid invite URI: %w", err)
	}
	var httpScheme string
	switch strings.ToLower(u.Scheme) {
	case "dxh-peer":
		httpScheme = "http"
	case "dxh-peers":
		httpScheme = "https"
	default:
		return InviteURI{}, fmt.Errorf("expected dxh-peer:// or dxh-peers:// URI, got %q", u.Scheme)
	}
	name := ""
	if u.User != nil {
		name = strings.ToLower(strings.TrimSpace(u.User.Username()))
	}
	if !ValidPeerName(name) {
		return InviteURI{}, fmt.Errorf("invalid peer name %q in invite URI", name)
	}
	invite := strings.TrimSpace(u.Fragment)
	if invite == "" {
		return InviteURI{}, errors.New("invite URI missing #token fragment")
	}
	baseURL := httpScheme + "://" + u.Host + strings.TrimRight(u.Path, "/")
	validURL, err := ValidatePeerURL(baseURL)
	if err != nil {
		return InviteURI{}, err
	}
	return InviteURI{
		Name:   name,
		URL:    validURL,
		Invite: invite,
	}, nil
}

// --- HTTP API payloads ---

type InfoResponse struct {
	Protocol   int            `json:"protocol"`
	PeerName   string         `json:"peer_name"`
	DXHVersion string         `json:"dxh_version"`
	Harnesses  []core.Harness `json:"harnesses"`
}

type PairRequest struct {
	Protocol      int    `json:"protocol"`
	InviteToken   string `json:"invite_token"`
	CallerName    string `json:"caller_name"`
	CallerURL     string `json:"caller_url,omitempty"`   // optional: enables mutual pairing
	CallerToken   string `json:"caller_token,omitempty"` // token this receiver can use to call back to caller
	CallerVersion string `json:"caller_version,omitempty"`
}

type PairResponse struct {
	Protocol     int            `json:"protocol"`
	PeerID       string         `json:"peer_id"`      // receiver's ID for the caller (for logging)
	PeerName     string         `json:"peer_name"`    // receiver's alias
	IssuedToken  string         `json:"issued_token"` // per-peer bearer token the caller uses going forward
	DXHVersion   string         `json:"dxh_version"`
	Harnesses    []core.Harness `json:"harnesses"`
	MutualPaired bool           `json:"mutual_paired"`
}

type ResolveRepoRequest struct {
	RepoName   string `json:"repo_name,omitempty"`
	OriginURL  string `json:"origin_url,omitempty"`
	RootCommit string `json:"root_commit,omitempty"`
	BaseCommit string `json:"base_commit,omitempty"`
	RemoteBase string `json:"remote_base,omitempty"`

	// FetchInto, when set, must be a path this peer returns in Matches. The peer then
	// reports which Want commits that repo has and, when it has none of them, first runs
	// `git fetch --no-tags` from its own remote whose URL matches OriginURL (remote-tracking
	// refs only). Only the sender's fork sets it; previews never fetch.
	FetchInto string   `json:"fetch_into,omitempty"`
	Want      []string `json:"want,omitempty"` // candidate bundle bases, most useful first (HEAD, then the merge-base with origin)
}

type RepoMatch struct {
	Path    string `json:"path"`
	HasBase bool   `json:"has_base"`
	MatchBy string `json:"match_by"` // "origin" (same root commit and origin URL) | "root_commit"
}

type ResolveRepoResponse struct {
	IsolatedHasBase       bool         `json:"isolated_has_base"`
	IsolatedHasRemoteBase bool         `json:"isolated_has_remote_base,omitempty"`
	IsolatedDir           string       `json:"isolated_dir,omitempty"`     // this peer's ~/.dxh/repos/<repo>-<root8> for the request
	WorktreesDir          string       `json:"worktrees_dir,omitempty"`    // this peer's ~/.dxh/worktrees/<repo>-<root8> for the request
	Matches               []RepoMatch  `json:"matches,omitempty"`          // origin matches first, then most recently used
	DefaultBaseDir        string       `json:"default_base_dir,omitempty"` // e.g. "~/code" hint for new_dir
	Fetch                 *FetchReport `json:"fetch,omitempty"`            // answer to FetchInto
}

// FetchReport says what a peer did to make a fork's commits available in FetchInto.
type FetchReport struct {
	Path      string   `json:"path"`
	Have      []string `json:"have,omitempty"`      // the Want commits present after any fetch
	Remote    string   `json:"remote,omitempty"`    // name of the remote fetched (or that would have been)
	Attempted bool     `json:"attempted,omitempty"` // a fetch ran
	Commits   int      `json:"commits,omitempty"`   // commits newly reachable from that remote's tracking refs
	Error     string   `json:"error,omitempty"`     // why no fetch ran or why it failed: git's own reason, URL credentials removed
}

type ForkResponse struct {
	TaskID       string         `json:"task_id"`
	Branch       string         `json:"branch"`
	Cwd          string         `json:"cwd"`
	WorktreePath string         `json:"worktree_path,omitempty"` // the new worktree's root (Cwd may be a subfolder of it)
	State        core.TaskState `json:"state"`
	Isolated     bool           `json:"isolated"`
	Duplicate    bool           `json:"duplicate,omitempty"`
	Notes        []string       `json:"notes,omitempty"`
}

// ForkStatusResponse reports the receiver's recorded state for a client's fork_id.
type ForkStatusResponse struct {
	Status string        `json:"status"` // "in_flight" | "pending" | "created" | "dispatched"
	Fork   *ForkResponse `json:"fork,omitempty"`
}

type PeerTaskSummary struct {
	TaskID        string         `json:"task_id"`
	Name          string         `json:"name"`
	Harness       core.Harness   `json:"harness,omitempty"`
	State         core.TaskState `json:"state"`
	NeedsInput    bool           `json:"needs_input,omitempty"`
	AttentionNote string         `json:"attention_note,omitempty"`
	Branch        string         `json:"branch,omitempty"`
	Cwd           string         `json:"cwd,omitempty"`
	// Project is the project folder Cwd belongs to when that's another folder: the checkout a
	// fork's worktree is of. Only the host can tell, so it says; empty means Cwd itself.
	Project    string    `json:"project,omitempty"`
	SourceRepo string    `json:"source_repo,omitempty"`
	BaseCommit string    `json:"base_commit,omitempty"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type TasksResponse struct {
	PeerName string            `json:"peer_name"`
	Tasks    []PeerTaskSummary `json:"tasks"`
}

type ExportDeltaRequest struct {
	TaskID      string `json:"task_id"`
	SinceCommit string `json:"since_commit,omitempty"`
}

type UpdatePeerRequest struct {
	TargetVersion string `json:"target_version,omitempty"`
	CheckOnly     bool   `json:"check_only,omitempty"`
	Force         bool   `json:"force,omitempty"`
}

type UpdatePeerResponse struct {
	PeerName        string `json:"peer_name"`
	PreviousVersion string `json:"previous_version"`
	LatestVersion   string `json:"latest_version"`
	Updated         bool   `json:"updated"`
	UpToDate        bool   `json:"up_to_date"`
	Reloading       bool   `json:"reloading"`
}
