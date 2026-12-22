package backend

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"
)

// Control requests: `dxh server status`, `stop` and `restart` ask the running server over its
// socket, as plain HTTP beside the windows' WebSocket (docs/server.md §8.2). A control request
// is not a window: it opens no Conn, doesn't keep an idle server up, and never starts a server.

const controlPath = "/control"

// ControlRequest is one control command.
type ControlRequest struct {
	Command string `json:"command"` // ControlStatus, ControlStop, ControlRestart or ControlUpgrade
	Now     bool   `json:"now,omitempty"`
	// WhenIdle (restart): restart at the first moment with no work in flight, refusing nothing
	// meanwhile, rather than draining. For a binary updated in place (dxh update, a peer).
	WhenIdle bool `json:"when_idle,omitempty"`
	// Version (upgrade) is the dxh of the window asking.
	Version string `json:"version,omitempty"`
}

// The control commands.
const (
	ControlStatus  = "status"
	ControlStop    = "stop"
	ControlRestart = "restart"
	// ControlUpgrade asks the server to leave for a window's newer dxh at its first moment with
	// no work in flight, telling windows it is upgrading; the window that asked starts the new
	// one. With no window attached by then, it runs the binary on disk again instead.
	ControlUpgrade = "upgrade"
)

// ControlEvent is one line of a control reply: what a stop or restart is waiting for, while it
// waits, then the outcome.
type ControlEvent struct {
	Status  *ServerStatus `json:"status,omitempty"`
	Waiting string        `json:"waiting,omitempty"`
	Done    bool          `json:"done,omitempty"`
	Error   string        `json:"error,omitempty"`
}

// ServerStatus is what `dxh server status` shows.
type ServerStatus struct {
	ActiveCalls   int64         `json:"active_calls,omitempty"`
	RejectedCalls uint64        `json:"rejected_calls,omitempty"`
	PID           int           `json:"pid"`
	DxhVersion    string        `json:"dxh_version"`
	ServerID      string        `json:"server_id"`
	DBPath        string        `json:"db_path"`
	Started       time.Time     `json:"started"`
	Windows       int           `json:"windows"`
	Work          string        `json:"work,omitempty"`     // work in flight, if any
	StaysUp       string        `json:"stays_up,omitempty"` // what keeps it up when idle besides work
	IdleAfter     time.Duration `json:"idle_after"`         // 0: stays up for good
	Draining      string        `json:"draining,omitempty"`
	Leaving       string        `json:"leaving,omitempty"` // what it does at its first idle moment, if anything
}

// ControlFunc answers a control request. A stop or restart reports what it waits for through
// progress, and returns once it is done or ctx ends (the asker went away, which cancels it).
// then, if set, runs once the final answer has been sent: the place to start leaving, since
// closing the server cuts off an answer still on its way.
type ControlFunc func(ctx context.Context, req ControlRequest, progress func(ControlEvent)) (ev ControlEvent, then func(), err error)

func (s *Server) handleControl(w http.ResponseWriter, r *http.Request) {
	if s.opts.Control == nil {
		http.NotFound(w, r)
		return
	}
	if id, ok := allowedPeer(r.Context()); !ok {
		s.logf("control: refused %s", id.User)
		http.Error(w, "not this server's user", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "POST a ControlRequest", http.StatusMethodNotAllowed)
		return
	}
	var req ControlRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	flusher, _ := w.(http.Flusher)
	enc := json.NewEncoder(w)
	send := func(ev ControlEvent) {
		_ = enc.Encode(ev)
		if flusher != nil {
			flusher.Flush()
		}
	}
	ev, then, err := s.opts.Control(r.Context(), req, send)
	if err != nil {
		ev = ControlEvent{Error: err.Error()}
	}
	ev.Done = true
	send(ev)
	if then != nil {
		then()
	}
}

// Control sends req to the server on the socket at path and returns its final answer, passing
// each progress line to progress (which may be nil). It never starts a server: with nobody
// listening it fails with an error NobodyListening recognizes.
func Control(ctx context.Context, path string, req ControlRequest, progress func(ControlEvent)) (ControlEvent, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return ControlEvent{}, err
	}
	hc := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		},
	}}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://dxh"+controlPath, bytes.NewReader(body))
	if err != nil {
		return ControlEvent{}, err
	}
	resp, err := hc.Do(hreq)
	if err != nil {
		return ControlEvent{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusServiceUnavailable {
		return ControlEvent{}, errServerBusy
	}
	if resp.StatusCode != http.StatusOK {
		return ControlEvent{}, fmt.Errorf("the dxh server answered %s", resp.Status)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var ev ControlEvent
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			return ControlEvent{}, fmt.Errorf("reading the dxh server's answer: %w", err)
		}
		if ev.Done {
			if ev.Error != "" {
				return ev, errors.New(ev.Error)
			}
			return ev, nil
		}
		if progress != nil {
			progress(ev)
		}
	}
	if err := sc.Err(); err != nil {
		return ControlEvent{}, err
	}
	return ControlEvent{}, errors.New("the dxh server went away before answering")
}

// IsServerBusy reports whether err is a server on its way out turning a request away: ask
// again in a moment.
func IsServerBusy(err error) bool { return errors.Is(err, errServerBusy) }
