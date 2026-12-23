package peer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

const (
	maxPeerStreamFrameBytes = 4 << 20
	maxPeerTimelineItems    = 1000
	maxPeerItemTextBytes    = 32 << 10
	peerStreamDebounce      = 80 * time.Millisecond
)

// StreamEnvelope is sent from the peer server to a viewing client over GET /api/peer/ws.
type StreamEnvelope struct {
	Artifact       *core.Artifact        `json:"artifact,omitempty"`
	ArtifactRef    string                `json:"artifact_ref,omitempty"`
	Type           string                `json:"type"` // "state" | "action_result" | "artifact" | "models" | "error"
	PeerName       string                `json:"peer_name,omitempty"`
	DXHVersion     string                `json:"dxh_version,omitempty"`
	SelectedTaskID string                `json:"selected_task_id,omitempty"`
	Sessions       []PeerTaskSummary     `json:"sessions,omitempty"`
	Task           *manager.TaskSnapshot `json:"task,omitempty"`
	OK             bool                  `json:"ok,omitempty"`
	Message        string                `json:"message,omitempty"`
	Error          string                `json:"error,omitempty"`
	// Models answers "list_models": this host's model list for one harness.
	Models *discover.ProviderModels `json:"models,omitempty"`
	// Features lists what this host's stream does beyond the original actions (state frames);
	// a viewer offers those only when listed, so an older host is told apart without versions.
	Features []string `json:"features,omitempty"`
}

// StreamAction is sent from a viewing client to the peer server over GET /api/peer/ws.
type StreamAction struct {
	Type     string              `json:"type"` // "select_task" | "send_prompt" | "answer_input" | "cancel" | "set_permission" | "set_model" | "list_models" | "read_artifact"
	TaskID   string              `json:"task_id,omitempty"`
	Text     string              `json:"text,omitempty"`
	Mode     core.PermissionMode `json:"mode,omitempty"`
	Decision *core.InputDecision `json:"decision,omitempty"`
	// set_model (PeerFeatureModels): the session's new model and effort, as /model takes them.
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	// list_models (PeerFeatureModels): which harness's models; empty means the task's harness.
	Harness core.Harness `json:"harness,omitempty"`
}

// PeerFeatureModels in a state frame's Features: the host answers set_model and list_models.
const PeerFeatureModels = "models"

func peerCanAccessTask(p store.PeerRecord, t core.Task) bool {
	if t.ForkedFrom != nil && t.ForkedFrom.SourcePeerID != "" && t.ForkedFrom.SourcePeerID != p.ID {
		return false
	}
	return true
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request, p store.PeerRecord) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		CompressionMode: websocket.CompressionContextTakeover,
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(2 << 20)
	defer conn.Close(websocket.StatusNormalClosure, "closed")

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	catalogOnly := r.URL.Query().Get("catalog_only") == "1"

	var (
		selMu          sync.Mutex
		selectedTaskID = strings.TrimSpace(r.URL.Query().Get("task_id"))
		writeMu        sync.Mutex
	)

	writeFrame := func(env StreamEnvelope) error {
		b, err := json.Marshal(env)
		if err != nil {
			return err
		}
		if len(b) > maxPeerStreamFrameBytes {
			// Fallback: trim timeline more aggressively if a single snapshot is huge.
			if env.Task != nil && len(env.Task.Timeline) > 20 {
				env.Task.Timeline = env.Task.Timeline[len(env.Task.Timeline)-20:]
				b, err = json.Marshal(env)
				if err != nil {
					return err
				}
			}
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		wCtx, wCancel := context.WithTimeout(ctx, 10*time.Second)
		defer wCancel()
		return conn.Write(wCtx, websocket.MessageText, b)
	}

	buildState := func() StreamEnvelope {
		snaps := s.mgr.SortedSnapshots()
		summaries := make([]PeerTaskSummary, 0, len(snaps))
		var bestDefault string
		var selectedFound bool

		selMu.Lock()
		curSel := selectedTaskID
		selMu.Unlock()

		for _, sn := range snaps {
			if sn.Task.Archived || !peerCanAccessTask(p, sn.Task) {
				continue
			}
			needsInput := sn.Task.State == core.StateNeedsInput || sn.PendingInput != nil
			summaries = append(summaries, PeerTaskSummary{
				TaskID:        sn.Task.ID,
				Name:          sn.Task.Name,
				Harness:       sn.Task.ActiveHarness,
				State:         sn.Task.State,
				NeedsInput:    needsInput,
				AttentionNote: sn.Task.AttentionNote,
				Cwd:           sn.Task.Cwd,
				UpdatedAt:     sn.Task.UpdatedAt,
			})
			if curSel != "" && sn.Task.ID == curSel {
				selectedFound = true
			}
			if bestDefault == "" {
				bestDefault = sn.Task.ID
			} else if needsInput {
				// Prefer a session needing attention if nothing was explicitly selected yet.
				if curSel == "" {
					bestDefault = sn.Task.ID
				}
			}
		}
		if catalogOnly {
			return StreamEnvelope{Type: "state", PeerName: s.peerName, Sessions: summaries}
		}
		if !selectedFound {
			curSel = bestDefault
			selMu.Lock()
			selectedTaskID = curSel
			selMu.Unlock()
		}

		var taskSnap *manager.TaskSnapshot
		if curSel != "" {
			if sn, ok := s.mgr.Snapshot(curSel); ok && peerCanAccessTask(p, sn.Task) {
				trimmed := trimSnapshotForWire(sn)
				taskSnap = &trimmed
			}
		}
		return StreamEnvelope{
			Type:           "state",
			PeerName:       s.peerName,
			DXHVersion:     core.Version,
			Features:       []string{PeerFeatureModels},
			SelectedTaskID: curSel,
			Sessions:       summaries,
			Task:           taskSnap,
		}
	}

	// Push initial state immediately.
	if err := writeFrame(buildState()); err != nil {
		return
	}
	if catalogOnly {
		return
	}

	// Subscribe to Manager updates and coalesce rapid streaming deltas cleanly.
	subCh, unsub := s.mgr.SubscribeUpdates()
	defer unsub()

	pushCh := make(chan struct{}, 1)
	triggerPush := func() {
		select {
		case pushCh <- struct{}{}:
		default:
		}
	}

	go func() {
		defer core.RecoverPanic("peer.stream")
		defer cancel()
		var timer *time.Timer
		var timerC <-chan time.Time
		for {
			select {
			case <-ctx.Done():
				if timer != nil {
					timer.Stop()
				}
				return
			case <-subCh:
				if timer == nil {
					timer = time.NewTimer(peerStreamDebounce)
					timerC = timer.C
				}
			case <-timerC:
				timer = nil
				timerC = nil
				if err := writeFrame(buildState()); err != nil {
					return
				}
			case <-pushCh:
				if timer != nil {
					timer.Stop()
					timer = nil
					timerC = nil
				}
				if err := writeFrame(buildState()); err != nil {
					return
				}
			}
		}
	}()

	// Read client actions until disconnect.
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var act StreamAction
		if err := json.Unmarshal(data, &act); err != nil {
			_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "invalid action JSON"})
			continue
		}
		tid := strings.TrimSpace(act.TaskID)
		if tid == "" {
			selMu.Lock()
			tid = selectedTaskID
			selMu.Unlock()
		}
		switch act.Type {
		case "read_artifact":
			sn, ok := s.mgr.SnapshotMeta(tid)
			if !ok || sn.Task.Archived || !peerCanAccessTask(p, sn.Task) {
				_ = writeFrame(StreamEnvelope{Type: "artifact", SelectedTaskID: tid, ArtifactRef: act.Text, Error: "Session attachment unavailable"})
				continue
			}
			art, err := s.mgr.ReadArtifact(tid, act.Text)
			frame := StreamEnvelope{Type: "artifact", SelectedTaskID: tid, ArtifactRef: act.Text}
			if err != nil {
				frame.Error = "Session attachment unavailable"
			} else {
				frame.Artifact = &art
			}
			if err := writeFrame(frame); err != nil {
				return
			}
		case "select_task":
			if tid != "" {
				sn, ok := s.mgr.Snapshot(tid)
				if !ok || !peerCanAccessTask(p, sn.Task) {
					_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "task is not accessible to this peer"})
					continue
				}
				selMu.Lock()
				selectedTaskID = tid
				selMu.Unlock()
				triggerPush()
			}
		case "send_prompt":
			if tid == "" || strings.TrimSpace(act.Text) == "" {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "task_id and text required"})
				continue
			}
			sn, ok := s.mgr.Snapshot(tid)
			if !ok || !peerCanAccessTask(p, sn.Task) {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "task is not accessible to this peer"})
				continue
			}
			// Enforce peer MaxPermission ceiling: a PermAsk-capped peer cannot drive a PermAuto task.
			if p.MaxPermission == core.PermAsk && sn.Task.PermissionMode == core.PermAuto {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "peer max_permission=ask cannot prompt an auto-permission session"})
				continue
			}
			if err := s.mgr.SendPrompt(tid, act.Text); err != nil {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: err.Error()})
			} else {
				triggerPush()
			}
		case "answer_input":
			if tid == "" || act.Decision == nil {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "task_id and decision required"})
				continue
			}
			sn, ok := s.mgr.Snapshot(tid)
			if !ok || !peerCanAccessTask(p, sn.Task) {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "task is not accessible to this peer"})
				continue
			}
			// A PermAsk-capped peer cannot answer approvals on an auto-permission session or grant allow_always.
			dec := *act.Decision
			if p.MaxPermission == core.PermAsk {
				if sn.Task.PermissionMode == core.PermAuto {
					_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "peer max_permission=ask cannot answer input on an auto-permission session"})
					continue
				}
				if dec.Action == "allow_always" {
					_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "peer max_permission=ask cannot grant allow_always"})
					continue
				}
			}
			if err := s.mgr.RespondInput(tid, dec); err != nil {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: err.Error()})
			} else {
				triggerPush()
			}
		case "cancel":
			if tid != "" {
				sn, ok := s.mgr.Snapshot(tid)
				if !ok || !peerCanAccessTask(p, sn.Task) {
					_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "task is not accessible to this peer"})
					continue
				}
				if p.MaxPermission == core.PermAsk && sn.Task.PermissionMode == core.PermAuto {
					_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "peer max_permission=ask cannot cancel an auto-permission session"})
					continue
				}
				if err := s.mgr.CancelTurn(tid); err != nil {
					_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: err.Error()})
				} else {
					triggerPush()
				}
			}
		case "set_permission":
			if tid == "" || (act.Mode != core.PermAuto && act.Mode != core.PermAsk) {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "invalid permission mode"})
				continue
			}
			sn, ok := s.mgr.Snapshot(tid)
			if !ok || !peerCanAccessTask(p, sn.Task) {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "task is not accessible to this peer"})
				continue
			}
			if p.MaxPermission == core.PermAsk && sn.Task.PermissionMode == core.PermAuto {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "peer max_permission=ask cannot modify an auto-permission session"})
				continue
			}
			// Respect receiver's peer ceiling.
			eff := applyReceiverPermissionCeiling(act.Mode, p.MaxPermission, s.mgr.ProviderPermissions(sn.Task.ActiveHarness).DefaultMode)
			if err := s.mgr.SetPermissionMode(tid, eff); err != nil {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: err.Error()})
			} else {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: true, Message: fmt.Sprintf("Permission mode: %s", eff)})
				triggerPush()
			}
		case "set_model":
			if tid == "" {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "task_id required"})
				continue
			}
			sn, ok := s.mgr.Snapshot(tid)
			if !ok || !peerCanAccessTask(p, sn.Task) {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "task is not accessible to this peer"})
				continue
			}
			if p.MaxPermission == core.PermAsk && sn.Task.PermissionMode == core.PermAuto {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "peer max_permission=ask cannot modify an auto-permission session"})
				continue
			}
			model, effort := strings.TrimSpace(act.Model), strings.TrimSpace(act.Effort)
			// A live switch can wait on the harness for seconds: keep reading (cancel, answers) meanwhile.
			go func() {
				defer core.RecoverPanic("peer.stream.set_model")
				if err := s.mgr.SetTaskModelEffort(tid, model, effort); err != nil {
					_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: err.Error()})
					return
				}
				label := model
				if after, ok := s.mgr.Snapshot(tid); ok {
					label = after.Task.Model
					if after.Task.Effort != "" {
						label += " · " + after.Task.Effort
					}
				}
				if strings.TrimSpace(label) == "" {
					label = "the harness's default"
				}
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: true, Message: "Session model: " + label})
				triggerPush()
			}()
		case "list_models":
			h := act.Harness
			if h == "" && tid != "" {
				if sn, ok := s.mgr.SnapshotMeta(tid); ok && peerCanAccessTask(p, sn.Task) {
					h = sn.Task.ActiveHarness
				}
			}
			if h != core.HarnessAgy && h != core.HarnessCodex && h != core.HarnessClaude {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "unknown harness"})
				continue
			}
			go func() {
				defer core.RecoverPanic("peer.stream.list_models")
				mctx, mcancel := context.WithTimeout(ctx, 12*time.Second)
				defer mcancel()
				fetch := s.fetchModels
				if fetch == nil {
					fetch = discover.FetchModels
				}
				pm := fetch(mctx, h)
				pm.Harness = h
				_ = writeFrame(StreamEnvelope{Type: "models", Models: &pm})
			}()
		default:
			_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: fmt.Sprintf("unknown action %q", act.Type)})
		}
	}
}

func trimSnapshotForWire(sn manager.TaskSnapshot) manager.TaskSnapshot {
	if len(sn.Timeline) > maxPeerTimelineItems {
		sn.Timeline = append([]manager.TimelineItem(nil), sn.Timeline[len(sn.Timeline)-maxPeerTimelineItems:]...)
	} else {
		sn.Timeline = append([]manager.TimelineItem(nil), sn.Timeline...)
	}
	for i := range sn.Timeline {
		if len(sn.Timeline[i].Text) > maxPeerItemTextBytes {
			sn.Timeline[i].Text = sn.Timeline[i].Text[:maxPeerItemTextBytes] + "\n…"
		}
	}
	if len(sn.LatestThought) > 4096 {
		sn.LatestThought = sn.LatestThought[:4096] + "…"
	}
	// Peer streams do not expose local LoadOlderHistory RPCs yet, so don't advertise a
	// local-only "load older history" banner on remote snapshots.
	sn.HasOlderHistory = false
	return sn
}

// StreamClient holds an active live WebSocket connection to a remote peer's /api/peer/ws.
type StreamClient struct {
	peerName string
	conn     *websocket.Conn
	ctx      context.Context
	cancel   context.CancelFunc
	frames   chan StreamEnvelope

	mu     sync.Mutex
	err    error
	closed bool
}

// DialStream opens a live /api/peer/ws stream to peer p (optionally pre-selecting initialTaskID).
func (c *Client) DialStream(ctx context.Context, p store.PeerRecord, initialTaskID string) (*StreamClient, error) {
	return c.dialStream(ctx, p, initialTaskID, false)
}

// CatalogSessions reads the same roster as the live view. Older peers send
// their usual first frame, which still contains the roster.
func (c *Client) CatalogSessions(ctx context.Context, p store.PeerRecord) ([]PeerTaskSummary, error) {
	stream, err := c.dialStream(ctx, p, "", true)
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	select {
	case frame, ok := <-stream.Frames():
		if ok && frame.Type == "state" {
			return frame.Sessions, nil
		}
		if err := stream.Err(); err != nil {
			return nil, err
		}
		return nil, errors.New("host did not send a catalog")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *Client) dialStream(ctx context.Context, p store.PeerRecord, initialTaskID string, catalogOnly bool) (*StreamClient, error) {
	base, err := ValidatePeerURL(p.URL)
	if err != nil {
		return nil, err
	}
	var (
		u  *url.URL
		hc = c.http
	)
	if targetID, ok := ParseRelayTargetID(base); ok {
		dialer := c.effectiveRelayDialer()
		if dialer == nil {
			return nil, fmt.Errorf("relay peer %q unavailable — connect to your remote server first", p.Name)
		}
		u = &url.URL{
			Scheme: "ws",
			Host:   "relay.peer",
			Path:   "/api/peer/ws",
		}
		hc = &http.Client{
			Transport: &http.Transport{
				DisableKeepAlives: true,
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return dialer(ctx, targetID)
				},
			},
			CheckRedirect: rejectPeerRedirect,
		}
	} else {
		u, err = url.Parse(base)
		if err != nil {
			return nil, err
		}
		if strings.EqualFold(u.Scheme, "https") {
			u.Scheme = "wss"
		} else {
			u.Scheme = "ws"
		}
		u.Path = strings.TrimRight(u.Path, "/") + "/api/peer/ws"
	}
	q := u.Query()
	if id := strings.TrimSpace(initialTaskID); id != "" {
		q.Set("task_id", id)
	}
	if catalogOnly {
		q.Set("catalog_only", "1")
	}
	u.RawQuery = q.Encode()

	dialCtx, dialCancel := context.WithTimeout(ctx, 20*time.Second)
	defer dialCancel()

	hdr := http.Header{}
	if p.OutboundToken != "" {
		hdr.Set("Authorization", "Bearer "+p.OutboundToken)
	}
	conn, _, err := websocket.Dial(dialCtx, u.String(), &websocket.DialOptions{
		HTTPClient: hc,
		HTTPHeader: hdr,
	})
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(maxPeerStreamFrameBytes)

	sCtx, sCancel := context.WithCancel(context.Background())
	sc := &StreamClient{
		peerName: p.Name,
		conn:     conn,
		ctx:      sCtx,
		cancel:   sCancel,
		frames:   make(chan StreamEnvelope, 32),
	}

	go sc.readLoop()
	return sc, nil
}

func (sc *StreamClient) readLoop() {
	defer close(sc.frames)
	for {
		_, data, err := sc.conn.Read(sc.ctx)
		if err != nil {
			sc.mu.Lock()
			if !sc.closed {
				sc.err = err
			}
			sc.mu.Unlock()
			return
		}
		var env StreamEnvelope
		if err := json.Unmarshal(data, &env); err != nil {
			continue
		}
		select {
		case sc.frames <- env:
		case <-sc.ctx.Done():
			return
		}
	}
}

func (sc *StreamClient) PeerName() string              { return sc.peerName }
func (sc *StreamClient) Frames() <-chan StreamEnvelope { return sc.frames }

func (sc *StreamClient) Err() error {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return sc.err
}

func (sc *StreamClient) Send(act StreamAction) error {
	b, err := json.Marshal(act)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(sc.ctx, 10*time.Second)
	defer cancel()
	return sc.conn.Write(ctx, websocket.MessageText, b)
}

func (sc *StreamClient) Close() error {
	sc.mu.Lock()
	if sc.closed {
		sc.mu.Unlock()
		return nil
	}
	sc.closed = true
	sc.mu.Unlock()
	sc.cancel()
	if sc.conn != nil {
		return sc.conn.Close(websocket.StatusNormalClosure, "client closed")
	}
	return nil
}

var _ = errors.New
