package peer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

// Client talks to remote peer dxh instances over /api/peer/*.
// Redirects are explicitly rejected so bearer tokens are never forwarded across hosts.
type Client struct {
	http        *http.Client
	relayDialer RelayDialFunc
}

// NewClient creates a peer HTTP client with strict redirect refusal.
func NewClient() *Client {
	return &Client{
		http: &http.Client{
			Timeout:       2 * time.Minute,
			CheckRedirect: rejectPeerRedirect,
		},
	}
}

// NewClientWithRelayDialer creates a peer Client using fn for dxh-relay:// peers
// instead of the process-wide default relay dialer.
func NewClientWithRelayDialer(fn RelayDialFunc) *Client {
	cl := NewClient()
	cl.relayDialer = fn
	return cl
}

// doJSON uses GET for a nil request and POST for a JSON body. Pairing
// uses an invite instead of a peer token, and bundles stream separately.
func (c *Client) doJSON(ctx context.Context, p store.PeerRecord, path string, body, out any, limit int64, label string) error {
	reqURL, hc, cleanup, err := c.prepareRequest(p, path)
	if err != nil {
		return err
	}
	defer cleanup()
	method := http.MethodGet
	var payload io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		method = http.MethodPost
		payload = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, reqURL, payload)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if p.OutboundToken != "" {
		req.Header.Set("Authorization", "Bearer "+p.OutboundToken)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return readPeerError(resp)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, limit)).Decode(out); err != nil {
		return fmt.Errorf("decode %s: %w", label, err)
	}
	return nil
}

// Info pings GET /api/peer/info on p.
func (c *Client) Info(ctx context.Context, p store.PeerRecord) (InfoResponse, error) {
	var resp InfoResponse
	err := c.doJSON(ctx, p, "/api/peer/info", nil, &resp, 1<<20, "peer info")
	return resp, err
}

// Pair exchanges a one-time InviteURI for a long-lived per-peer credential via POST /api/peer/pair.
func (c *Client) Pair(ctx context.Context, inv InviteURI, reqBody PairRequest) (PairResponse, error) {
	var resp PairResponse
	base, err := ValidatePeerURL(inv.URL)
	if err != nil {
		return resp, err
	}
	reqBody.Protocol = ProtocolVersion
	reqBody.InviteToken = inv.Invite
	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return resp, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/peer/pair", bytes.NewReader(bodyBytes))
	if err != nil {
		return resp, err
	}
	req.Header.Set("Content-Type", "application/json")
	httpResp, err := c.http.Do(req)
	if err != nil {
		return resp, err
	}
	defer httpResp.Body.Close()
	if httpResp.StatusCode != http.StatusOK {
		return resp, readPeerError(httpResp)
	}
	if err := json.NewDecoder(io.LimitReader(httpResp.Body, 1<<20)).Decode(&resp); err != nil {
		return resp, fmt.Errorf("decode pair response: %w", err)
	}
	return resp, nil
}

// ResolveRepo queries POST /api/peer/resolve-repo on p.
func (c *Client) ResolveRepo(ctx context.Context, p store.PeerRecord, body ResolveRepoRequest) (ResolveRepoResponse, error) {
	var resp ResolveRepoResponse
	err := c.doJSON(ctx, p, "/api/peer/resolve-repo", body, &resp, 1<<20, "resolve-repo response")
	return resp, err
}

// SendFork streams metadata + optional git bundle file to POST /api/peer/fork.
func (c *Client) SendFork(ctx context.Context, p store.PeerRecord, b core.ForkBundle, bundlePath string) (ForkResponse, error) {
	var resp ForkResponse
	reqURL, hc, cleanup, err := c.prepareRequest(p, "/api/peer/fork")
	if err != nil {
		return resp, err
	}
	defer cleanup()
	b.Version = core.ForkBundleVersion
	metaBytes, err := json.Marshal(b)
	if err != nil {
		return resp, err
	}

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		defer pw.Close()
		defer mw.Close()
		mwPart, err := mw.CreateFormField("metadata")
		if err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		if _, err := mwPart.Write(metaBytes); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		if bundlePath != "" && b.BundleMode != "none" {
			f, err := os.Open(bundlePath)
			if err != nil {
				_ = pw.CloseWithError(err)
				return
			}
			defer f.Close()
			fw, err := mw.CreateFormFile("bundle", filepath.Base(bundlePath))
			if err != nil {
				_ = pw.CloseWithError(err)
				return
			}
			if _, err := io.Copy(fw, f); err != nil {
				_ = pw.CloseWithError(err)
				return
			}
		}
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, pr)
	if err != nil {
		_ = pr.Close()
		return resp, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if p.OutboundToken != "" {
		req.Header.Set("Authorization", "Bearer "+p.OutboundToken)
	}

	httpResp, err := hc.Do(req)
	if err != nil {
		return resp, err
	}
	defer httpResp.Body.Close()
	if httpResp.StatusCode != http.StatusOK {
		return resp, readPeerError(httpResp)
	}
	if err := json.NewDecoder(io.LimitReader(httpResp.Body, 1<<20)).Decode(&resp); err != nil {
		return resp, fmt.Errorf("decode fork response: %w", err)
	}
	return resp, nil
}

// ForkStatus queries GET /api/peer/fork?fork_id=<id> on p. Returns found=false when the
// peer has no record of forkID (HTTP 404).
func (c *Client) ForkStatus(ctx context.Context, p store.PeerRecord, forkID string) (ForkStatusResponse, bool, error) {
	var resp ForkStatusResponse
	err := c.doJSON(ctx, p, "/api/peer/fork?fork_id="+url.QueryEscape(strings.TrimSpace(forkID)), nil, &resp, 1<<20, "fork status response")
	var httpErr *peerHTTPError
	if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
		return resp, false, nil
	}
	return resp, err == nil, err
}

// ListTasks fetches summaries of tasks forked by us onto p.
func (c *Client) ListTasks(ctx context.Context, p store.PeerRecord) (TasksResponse, error) {
	var resp TasksResponse
	err := c.doJSON(ctx, p, "/api/peer/tasks", nil, &resp, 2<<20, "peer tasks")
	return resp, err
}

// ExportDelta downloads a git delta bundle for taskID into a private temp file (caller must remove).
// Returns empty path and hasChanges=false when no new commits/edits exist since sinceCommit.
func (c *Client) ExportDelta(ctx context.Context, p store.PeerRecord, taskID, sinceCommit string) (bundlePath, tipCommit string, hasChanges bool, err error) {
	reqURL, hc, cleanup, err := c.prepareRequest(p, "/api/peer/export-delta")
	if err != nil {
		return "", "", false, err
	}
	defer cleanup()
	bodyBytes, err := json.Marshal(ExportDeltaRequest{TaskID: taskID, SinceCommit: sinceCommit})
	if err != nil {
		return "", "", false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", "", false, err
	}
	req.Header.Set("Content-Type", "application/json")
	if p.OutboundToken != "" {
		req.Header.Set("Authorization", "Bearer "+p.OutboundToken)
	}
	httpResp, err := hc.Do(req)
	if err != nil {
		return "", "", false, err
	}
	defer httpResp.Body.Close()
	if httpResp.StatusCode == http.StatusNoContent {
		return "", "", false, nil
	}
	if httpResp.StatusCode != http.StatusOK {
		return "", "", false, readPeerError(httpResp)
	}
	tmp, err := os.CreateTemp("", "dxh-pull-delta-*.bundle")
	if err != nil {
		return "", "", false, err
	}
	path := tmp.Name()
	_ = os.Chmod(path, 0o600)
	n, copyErr := io.Copy(tmp, io.LimitReader(httpResp.Body, MaxForkBundleBytes+1))
	_ = tmp.Close()
	if copyErr != nil || n > MaxForkBundleBytes {
		_ = os.Remove(path)
		if n > MaxForkBundleBytes {
			return "", "", false, errors.New("delta bundle exceeds 100 MiB limit")
		}
		return "", "", false, copyErr
	}
	return path, strings.TrimSpace(httpResp.Header.Get("X-DXH-Tip-Commit")), true, nil
}

// Update asks peer p to run its verified GitHub Release self-updater and reload cleanly.
func (c *Client) Update(ctx context.Context, p store.PeerRecord, body UpdatePeerRequest) (UpdatePeerResponse, error) {
	var resp UpdatePeerResponse
	err := c.doJSON(ctx, p, "/api/peer/update", body, &resp, 1<<20, "peer update response")
	return resp, err
}

type peerHTTPError struct {
	StatusCode int
	Message    string
}

func (e *peerHTTPError) Error() string {
	return fmt.Sprintf("peer HTTP %d: %s", e.StatusCode, e.Message)
}

func readPeerError(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	var payload struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &payload) == nil && strings.TrimSpace(payload.Error) != "" {
		return &peerHTTPError{StatusCode: resp.StatusCode, Message: payload.Error}
	}
	msg := strings.TrimSpace(string(raw))
	if msg == "" {
		msg = resp.Status
	}
	return &peerHTTPError{StatusCode: resp.StatusCode, Message: msg}
}
