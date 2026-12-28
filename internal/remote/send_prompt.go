package remote

import (
	"errors"
	"strings"
	"sync"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/hq"
	"github.com/dexianta/dxh/internal/manager"
)

// sentPrompts remembers the prompts phones sent, by the msg_id the phone gave them. A phone
// whose connection drops before the answer arrives sends the prompt again, and must not get
// it run twice. It is memory only: bootID tells the phone when it has started over.
type sentPrompts struct {
	mu    sync.Mutex
	boot  string
	seen  map[string]*sentPrompt
	order []string // ids of seen, oldest first
}

type sentPrompt struct {
	done    chan struct{} // closed once ok and message are set
	ok      bool
	message string
}

const maxSentPrompts = 512

var errSubUsage = errors.New("Usage: /sub [agy|codex|claude] <prompt>")

func (s *sentPrompts) bootID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.boot == "" {
		s.boot, _ = core.RandomToken(9)
	}
	return s.boot
}

// once runs send for a prompt not sent before and reports what it did. A repeat of one that
// went through gets its answer; one that failed runs again.
func (s *sentPrompts) once(id string, send func() (message string, err error)) (string, error) {
	if id == "" { // an older phone app
		return send()
	}
	for {
		s.mu.Lock()
		p := s.seen[id]
		if p == nil {
			break
		}
		s.mu.Unlock()
		<-p.done
		if p.ok {
			return p.message, nil
		}
	}
	p := &sentPrompt{done: make(chan struct{})}
	if s.seen == nil {
		s.seen = make(map[string]*sentPrompt)
	}
	s.seen[id] = p
	s.order = append(s.order, id)
	if len(s.order) > maxSentPrompts {
		delete(s.seen, s.order[0])
		s.order = s.order[1:]
	}
	s.mu.Unlock()

	defer func() { // also if send panics: a repeat must not wait forever
		s.mu.Lock()
		if !p.ok && s.seen[id] == p {
			delete(s.seen, id)
		}
		s.mu.Unlock()
		close(p.done)
	}()
	message, err := send()
	p.ok, p.message = err == nil, message
	return message, err
}

func (a *Agent) handleSendPrompt(clientID string, msg ClientEnvelope) {
	tid := strings.TrimSpace(msg.TaskID)
	text := strings.TrimSpace(msg.Text)
	if tid == "" || (text == "" && len(msg.Attachments) == 0) {
		a.sendActionResult(clientID, msg.ReqID, false, "task_id and text or image are required", tid, "")
		return
	}
	if (text == "/clear --fresh" || text == "/hq clear --fresh") && len(msg.Attachments) == 0 {
		id, err := a.sentPrompts.once(msg.MsgID, func() (string, error) {
			return hq.ClearFresh(a.mgr, tid, nil, msg.HQCleared)
		})
		if err != nil {
			a.sendActionResult(clientID, msg.ReqID, false, remoteHQErrorCopy.Replace(err.Error()), tid, "")
			return
		}
		a.sendActionResult(clientID, msg.ReqID, true, "", id, freshThreadMessage)
		a.sendFullState(clientID, id)
		return
	}
	a.markTaskSeen(tid)
	if a.isWorkMode() && text != "" {
		if snap, ok := a.mgr.SnapshotMeta(tid); ok && snap.Task.ActiveHarness == core.HarnessWork && snap.Task.Name == "New session" {
			if title := truncateRunesSingleLine(text, 44); title != "" {
				_ = a.mgr.RenameTask(tid, title)
			}
		}
	}
	spawned := false
	message, err := a.sentPrompts.once(msg.MsgID, func() (string, error) {
		var atts []core.Attachment
		if len(msg.Attachments) > 0 {
			var err error
			if atts, err = saveUploadedImages(msg.Attachments); err != nil {
				return "", err
			}
		}
		// Allow `/sub [harness] <prompt>` (or `/side ...`) from mobile to immediately spin off
		// a parallel child sub-agent without touching or distracting the main thread.
		if snap, ok := a.mgr.Snapshot(tid); ok {
			if h, subPrompt, isSub := manager.ParseSubagentCommand(text, snap.Task.ActiveHarness); isSub {
				if subPrompt == "" && len(atts) == 0 {
					return "", errSubUsage
				}
				child, err := a.mgr.SpawnSideSubagent(tid, h, subPrompt, atts)
				if err != nil {
					return "", err
				}
				spawned = true
				return "Started side sub-agent: " + child.Name, nil
			}
		}
		if len(atts) > 0 {
			return "", a.mgr.SendPromptWithAttachments(tid, text, atts)
		}
		return "", a.mgr.SendPrompt(tid, text)
	})
	if err != nil {
		a.sendActionResult(clientID, msg.ReqID, false, err.Error(), tid, "")
		return
	}
	a.sendActionResult(clientID, msg.ReqID, true, "", tid, message)
	if spawned {
		a.sendFullState(clientID, tid)
	}
}
