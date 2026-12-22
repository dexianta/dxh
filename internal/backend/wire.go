package backend

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

// Call is one Backend method invocation on the wire (docs/server.md §7.3). Method is the Backend
// method's name. Args holds its parameters by name (the names in backend.go), JSON-encoded,
// leaving out context.Context parameters: the connection carries cancellation instead.
//
// Arguments are named so the protocol can grow: a server treats a missing argument as its zero
// value, which lets a method gain a parameter without breaking older windows, and rejects one it
// doesn't know, so a newer window never has a request silently half-applied.
type Call struct {
	ID     uint64                     `json:"id"`
	Method string                     `json:"method"`
	Args   map[string]json.RawMessage `json:"args,omitempty"`
}

// Result answers a Call. Results holds the method's return values in order (many are unnamed in
// Go), leaving out a final error, which travels as Err.
type Result struct {
	ID      uint64            `json:"id"`
	Results []json.RawMessage `json:"results,omitempty"`
	Err     *WireError        `json:"error,omitempty"`
}

// WireError is an error that crossed the wire. Code names a sentinel the window may test with
// errors.Is; Message is the original error text.
type WireError struct {
	Code    string `json:"code,omitempty"`
	Message string `json:"message"`
}

// sentinels are the errors a window tests with errors.Is. An error wrapping one of them keeps
// that identity across the wire; any other error arrives as its message alone.
var sentinels = []struct {
	code string
	err  error
}{
	{"turn_running", manager.ErrTurnRunning},
	{"external_session_active", manager.ErrExternalSessionActive},
	{"canceled", context.Canceled},
	{"deadline_exceeded", context.DeadlineExceeded},
	{"not_exist", fs.ErrNotExist},
	{"draining", manager.ErrDraining},
	{"queue_changed", manager.ErrQueueChanged},
	{"overloaded", ErrOverloaded},
	{"unknown_outcome", ErrUnknownOutcome},
}

func toWireError(err error) *WireError {
	if err == nil {
		return nil
	}
	we := &WireError{Message: err.Error()}
	for _, s := range sentinels {
		if errors.Is(err, s.err) {
			we.Code = s.code
			break
		}
	}
	return we
}

// remoteError is a WireError turned back into an error: same text, and errors.Is still matches
// the sentinel it wrapped on the other side.
type remoteError struct {
	msg      string
	sentinel error
}

func (e *remoteError) Error() string { return e.msg }
func (e *remoteError) Unwrap() error { return e.sentinel }

func fromWireError(we *WireError) error {
	if we == nil {
		return nil
	}
	e := &remoteError{msg: we.Message}
	for _, s := range sentinels {
		if s.code == we.Code {
			e.sentinel = s.err
			break
		}
	}
	return e
}

// QueueSelection identifies the exact item displayed when a window issued a command.
type QueueSelection struct {
	TaskID   string `json:"task_id"`
	PromptID string `json:"prompt_id"`
}

// QueuedDraft contains only what the composer can edit.
type QueuedDraft struct {
	Text        string            `json:"text"`
	Attachments []core.Attachment `json:"attachments,omitempty"`
}

// SideSession is the acknowledgement for a move. Session state arrives through updates.
type SideSession struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Harness core.Harness `json:"harness"`
}
