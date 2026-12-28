package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/dexianta/dxh/internal/core"
)

// SessionInfo describes one live session exposed by the running dxh server.
type SessionInfo struct {
	ID           string           `json:"id"`
	ParentTaskID string           `json:"parent_task_id,omitempty"`
	ForkedFrom   *core.ForkedFrom `json:"forked_from,omitempty"`
	Name         string           `json:"name"`
	Harness      core.Harness     `json:"harness"`
	State        core.TaskState   `json:"state"`
	Cwd          string           `json:"cwd"`
	LastActivity string           `json:"last_activity,omitempty"`
}

// ListSessionsResponse is returned by /sessions.
type ListSessionsResponse struct {
	Sessions []SessionInfo `json:"sessions"`
}

// ReadItem is a single normalized timeline entry returned by /read.
type ReadItem struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// ReadResponse is returned by /read.
type ReadResponse struct {
	Session string         `json:"session"`
	Harness core.Harness   `json:"harness"`
	State   core.TaskState `json:"state"`
	Items   []ReadItem     `json:"items"`
}

// SendRequest is sent to /send.
type SendRequest struct {
	Session string `json:"session"`
	From    string `json:"from,omitempty"`
	Message string `json:"message"`
	Wait    *bool  `json:"wait,omitempty"`
}

// SendResponse is returned by /send.
type SendResponse struct {
	Session string       `json:"session"`
	Harness core.Harness `json:"harness"`
	Waited  bool         `json:"waited"`
	Reply   string       `json:"reply"`
}

// SpawnRequest is sent to /spawn.
type SpawnRequest struct {
	Name          string `json:"name,omitempty"`
	Harness       string `json:"harness"`
	ParentSession string `json:"parent_session,omitempty"`
	Cwd           string `json:"cwd,omitempty"`
	Model         string `json:"model,omitempty"`
	Effort        string `json:"effort,omitempty"`
	TopicSlug     string `json:"topic,omitempty"`
	Prompt        string `json:"prompt,omitempty"`
	Wait          bool   `json:"wait,omitempty"`
}

// SpawnResponse is returned by /spawn.
type SpawnResponse struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Harness core.Harness `json:"harness"`
	Cwd     string       `json:"cwd"`
	Reply   string       `json:"reply,omitempty"`
}

// Client talks to a running dxh instance over its local Unix bridge socket.
type Client struct {
	sockPath string
	token    string
	http     *http.Client
}

// NewClient constructs a Client bound to sockPath (or DefaultSocketPath() when empty).
func NewClient(sockPath string) *Client {
	if sockPath == "" {
		sockPath = DefaultSocketPath()
	}
	return &Client{
		sockPath: sockPath,
		token:    strings.TrimSpace(os.Getenv(TokenEnv)),
		http: &http.Client{
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(ctx, "unix", sockPath)
				},
			},
		},
	}
}

// NewClientWithHTTP constructs a Client with a custom http.Client (used by tests).
func NewClientWithHTTP(hc *http.Client) *Client {
	return &Client{http: hc}
}

// WithToken returns a copy of c that identifies itself with a session's DXH_TASK_TOKEN.
func (c *Client) WithToken(token string) *Client {
	cp := *c
	cp.token = strings.TrimSpace(token)
	return &cp
}

func (c *Client) postJSON(ctx context.Context, path string, payload any, out any) error {
	return c.requestJSON(ctx, http.MethodPost, path, payload, out)
}

func (c *Client) requestJSON(ctx context.Context, method, path string, payload any, out any) error {
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	} else if method == http.MethodPost {
		body = bytes.NewReader([]byte("{}"))
	}

	req, err := http.NewRequestWithContext(ctx, method, "http://dxh"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	setBridgeCwd(req)
	if c.token != "" {
		req.Header.Set(TokenHeader, c.token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		sockHint := c.sockPath
		if sockHint == "" {
			sockHint = "~/.dxh/bridge.sock"
		}
		return fmt.Errorf("cannot reach the dxh bridge at %s (no dxh server running? open a dxh window to start one, or check sandbox permissions): %w", sockHint, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		var errBody struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &errBody) == nil && errBody.Error != "" {
			return fmt.Errorf("%s", errBody.Error)
		}
		return fmt.Errorf("bridge HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode bridge response: %w", err)
		}
	}
	return nil
}

// ListSessions returns all active sessions managed by the running dxh server.
func (c *Client) ListSessions(ctx context.Context) (ListSessionsResponse, error) {
	var out ListSessionsResponse
	err := c.postJSON(ctx, "/sessions", nil, &out)
	return out, err
}

// ReadSession fetches recent normalized timeline entries for session (name, prefix, or ID).
func (c *Client) ReadSession(ctx context.Context, session string, limit int) (ReadResponse, error) {
	var out ReadResponse
	err := c.postJSON(ctx, "/read", map[string]any{
		"session": session,
		"limit":   limit,
	}, &out)
	return out, err
}

// SendMessage delivers a message to another session, optionally waiting for its reply.
func (c *Client) SendMessage(ctx context.Context, req SendRequest) (SendResponse, error) {
	var out SendResponse
	err := c.postJSON(ctx, "/send", req, &out)
	return out, err
}

// SpawnSession creates a new session (optionally linked to a parent) and runs an optional prompt.
func (c *Client) SpawnSession(ctx context.Context, req SpawnRequest) (SpawnResponse, error) {
	var out SpawnResponse
	err := c.postJSON(ctx, "/spawn", req, &out)
	return out, err
}

func setBridgeCwd(req *http.Request) {
	if strings.HasPrefix(req.URL.Path, "/hq/") || strings.HasPrefix(req.URL.Path, "/cron/") {
		if cwd, err := os.Getwd(); err == nil {
			req.Header.Set("X-Dxh-Cwd", cwd)
		}
	}
}

type HQIndexResponse struct {
	ProjectRoot string `json:"project_root"`
	Index       string `json:"index"`
}

type HQTopicResponse struct {
	Topic   core.HQTopic        `json:"topic"`
	Entries []core.HQTopicEntry `json:"entries"`
}

func (c *Client) HQIndex(ctx context.Context, project string) (HQIndexResponse, error) {
	var out HQIndexResponse
	q := url.Values{"project": {project}}
	err := c.requestJSON(ctx, http.MethodGet, "/hq/index?"+q.Encode(), nil, &out)
	return out, err
}

func (c *Client) HQTopics(ctx context.Context, project, status string) ([]core.HQTopic, error) {
	var out []core.HQTopic
	q := url.Values{"project": {project}, "status": {status}}
	err := c.requestJSON(ctx, http.MethodGet, "/hq/topics?"+q.Encode(), nil, &out)
	return out, err
}

func (c *Client) HQTopicSet(ctx context.Context, patch core.HQTopicPatch) (core.HQTopic, error) {
	var out core.HQTopic
	err := c.postJSON(ctx, "/hq/topics", patch, &out)
	return out, err
}

func (c *Client) HQShow(ctx context.Context, project, slug string) (HQTopicResponse, error) {
	var out HQTopicResponse
	q := url.Values{"project": {project}, "slug": {slug}}
	err := c.requestJSON(ctx, http.MethodGet, "/hq/topic?"+q.Encode(), nil, &out)
	return out, err
}

func (c *Client) HQSearch(ctx context.Context, project, query string, limit int) ([]core.HQSearchHit, error) {
	var out []core.HQSearchHit
	q := url.Values{"project": {project}, "q": {query}, "limit": {strconv.Itoa(limit)}}
	err := c.requestJSON(ctx, http.MethodGet, "/hq/search?"+q.Encode(), nil, &out)
	return out, err
}

func (c *Client) HQLog(ctx context.Context, entry core.HQTopicEntry) (core.HQTopicEntry, error) {
	var out core.HQTopicEntry
	err := c.postJSON(ctx, "/hq/log", entry, &out)
	return out, err
}

type HQTopicsAutoRequest struct {
	ProjectRoot string `json:"project_root,omitempty"`
	Action      string `json:"action,omitempty"`
}

type HQTopicsAutoResponse struct {
	ProjectRoot string `json:"project_root"`
	Enabled     bool   `json:"enabled"`
	Provider    string `json:"provider"`
	Updated     int    `json:"updated,omitempty"`
	Message     string `json:"message"`
}

func (c *Client) HQTopicsAuto(ctx context.Context, project, action string) (HQTopicsAutoResponse, error) {
	var out HQTopicsAutoResponse
	err := c.postJSON(ctx, "/hq/topics/auto", HQTopicsAutoRequest{ProjectRoot: project, Action: action}, &out)
	return out, err
}
