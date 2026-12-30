package work

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/dexianta/dxh/internal/store"
)

// Reads can be reloaded within a turn from RAM (for small reads) or across
// follow-up scripts and turns from the thread's private disk folder (so large
// responses never sit in Go RAM and do not need to be re-downloaded). Only an
// explicit Python return is committed to SQLite alongside that script's reply.
type turnResults struct {
	values   map[string]turnValue
	bytes    int
	sdkCalls int
	pending  *store.WorkResult
	disk     *threadReadCache
}

type turnValue struct {
	raw  string
	json bool
	gen  uint64
}

const (
	// maxResultBytes caps a single CLI or HTTP read passed into a Python script.
	// Reads larger than maxCachedResultBytes skip in-memory retention and spill
	// directly to the thread's private disk folder (sessions/<session-id>/).
	maxResultBytes       = 16 << 20
	maxCachedResultBytes = 4 << 20
	maxTurnBytes         = 8 << 20
	maxResultPreview     = 8 << 10
	maxTurnResults       = 64
)

func (t *turnResults) bindThreadCache(sessionsRoot, sessionID, scope string) {
	t.disk = newThreadReadCache(sessionsRoot, sessionID, scope)
}

func validateRead(raw string, truncated bool) error {
	if truncated || len(raw) > maxResultBytes {
		return errors.New("incomplete response. Narrow the request or fetch a page. No count or Python input is available")
	}
	if !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
		return errors.New("binary response. Request text or JSON instead")
	}
	return nil
}

// Only a small receipt is sent to the model. Small reads stay in turn RAM for
// fast reuse; reads also (or exclusively when > 4 MiB) spill to the thread's
// private disk folder so follow-up scripts/turns can call dxh.result(id)
// without holding megabytes in server memory or re-fetching from the source.
func (t *turnResults) remember(raw string, gen uint64, field string) string {
	data := []byte(raw)
	isJSON := json.Valid(data)
	var b strings.Builder
	id := "r_" + rand.Text()[:12]
	inMem := false
	if len(raw) <= maxCachedResultBytes && t.bytes+len(raw) <= maxTurnBytes && len(t.values) < maxTurnResults {
		if t.values == nil {
			t.values = make(map[string]turnValue)
		}
		// Trimmed output can still reference a much larger backing string.
		t.values[id] = turnValue{strings.Clone(raw), isJSON, gen}
		t.bytes += len(raw)
		inMem = true
	}
	onDisk := false
	if t.disk != nil {
		onDisk = t.disk.Save(id, raw, isJSON) == nil
	}
	switch {
	case inMem:
		fmt.Fprintf(&b, "result_id=%s ", id)
	case onDisk:
		fmt.Fprintf(&b, "result_id=%s (cached on thread disk) ", id)
	default:
		b.WriteString("Turn storage full. Cannot reload this value. ")
	}
	if isJSON {
		b.WriteString("JSON ")
		if n, key, ok := returnedItems(data, field); ok {
			fmt.Fprintf(&b, "returned_items=%d ", n)
			if key != "" {
				fmt.Fprintf(&b, "field=%q ", key)
			}
		}
	} else {
		b.WriteString("text ")
	}
	return strings.TrimSpace(b.String())
}

func (t *turnResults) load(id string, gen uint64) (any, error) {
	if v, ok := t.values[id]; ok {
		if v.gen != gen {
			return nil, fmt.Errorf("result %.64q is unavailable because the integration changed. Read it again", id)
		}
		return pythonValue(v.raw, v.json), nil
	}
	if t.disk != nil {
		if raw, isJSON, ok := t.disk.Load(id); ok {
			return pythonValue(raw, isJSON), nil
		}
	}
	return nil, fmt.Errorf("result %.64q is unavailable in this thread or the integration changed. Read it again", id)
}

func pythonValue(raw string, isJSON bool) any {
	if isJSON {
		return json.RawMessage(raw)
	}
	return raw
}

// Count the actual JSON array, never a clipped preview or a guessed total
// across pages. Reuse one element buffer even for a long list of small values.
func returnedItems(raw []byte, field string) (int, string, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) > 0 && raw[0] == '{' && field != "" {
		var obj map[string]json.RawMessage
		if json.Unmarshal(raw, &obj) != nil {
			return 0, "", false
		}
		raw = bytes.TrimSpace(obj[field])
	} else {
		field = ""
	}
	if len(raw) == 0 || raw[0] != '[' {
		return 0, "", false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return 0, "", false
	}
	n := 0
	var item json.RawMessage
	for dec.More() {
		if dec.Decode(&item) != nil {
			return 0, "", false
		}
		n++
	}
	return n, field, true
}

func truncateTextPreview(text string, maxBytes int) (string, bool) {
	if len(text) <= maxBytes {
		return text, false
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut], true
}

// Each user has a separate Work database. Within it, use the same chat and
// workspace and a stable catalog identity (the generation resets on restart).
// No credentials or filesystem paths are stored in the lookup key.
func (a *Agent) resultScope() (string, string) {
	a.mu.Lock()
	sid, cwd := a.sessionID, a.cwd
	a.mu.Unlock()
	cat := a.reg.cat.Load()
	parts := []any{cwd, cat.byName, cat.skills.order}
	for _, status := range a.reg.statuses(cat) {
		parts = append(parts, status.Name, status.Ready, status.Connected, status.Account)
	}
	blob, _ := json.Marshal(parts)
	return sid, fmt.Sprintf("%x", sha256.Sum256(blob))
}

func (s *pythonRun) saved(id string, list bool) (any, error) {
	a := s.agent
	if a.store == nil {
		return nil, errors.New("chat storage is unavailable")
	}
	sid, scope := s.session, s.scope
	if list {
		return a.store.ListWorkResults(sid, scope)
	}
	value, err := a.store.WorkResultValue(sid, scope, id)
	if err != nil {
		return nil, errors.New("saved result unavailable. Use dxh.results() to see this chat's recent snapshots")
	}
	return value, nil
}

func (s *pythonRun) returned(label, result string) (string, error) {
	if !json.Valid([]byte(result)) || len(result) > store.MaxWorkResultBytes {
		return "", errors.New("return a JSON value up to 1 MiB. Select fewer fields or aggregate first")
	}
	if s.agent.store == nil {
		return "", errors.New("chat storage unavailable. Use print for a temporary observation")
	}
	id := "e_" + rand.Text()[:12]
	s.turn.pending = &store.WorkResult{ID: id, Scope: s.scope, Label: label, Value: []byte(result)}
	view, short := truncateTextPreview(result, maxResultPreview)
	header := "Python result_id=" + id
	if short {
		header += " (preview only, reload the full value with dxh.result)"
	}
	return header + "\n" + view, nil
}
