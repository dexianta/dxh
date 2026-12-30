package work

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Only the header and preview enter chat history. Full reads belong to one
// runTurn, including when a session is resumed or a provider reuses call IDs.
type turnResults struct {
	values   map[string]turnValue
	bytes    int
	sdkCalls int
}

type turnValue struct {
	raw  string
	json bool
	gen  uint64 // zero for workspace files
}

const (
	// ponytail: bound live memory independently of the model's context. Revisit
	// if a typical single integration response no longer fits.
	maxResultBytes   = 4 << 20
	maxTurnBytes     = 8 << 20
	maxResultPreview = 8 << 10
	maxTurnResults   = 64
)

func validateRead(raw string, truncated bool) error {
	if truncated || len(raw) > maxResultBytes {
		return errors.New("incomplete response. Narrow the request or fetch a page. No count or Python input is available")
	}
	if !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
		return errors.New("binary response. Request text or JSON instead")
	}
	return nil
}

func (t *turnResults) observe(raw string, gen uint64, field string) string {
	data := []byte(raw)
	isJSON := json.Valid(data)
	var b strings.Builder
	if t.bytes+len(raw) <= maxTurnBytes && len(t.values) < maxTurnResults {
		if t.values == nil {
			t.values = make(map[string]turnValue)
		}
		id := "r_" + rand.Text()[:12]
		// Trimmed output can still reference a much larger backing string.
		t.values[id] = turnValue{strings.Clone(raw), isJSON, gen}
		t.bytes += len(raw)
		fmt.Fprintf(&b, "result_id=%s ", id)
	} else {
		b.WriteString("Turn input limit reached. No Python input for this result. ")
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
	preview, short := truncateTextPreview(raw, maxResultPreview)
	if short {
		fmt.Fprintf(&b, "preview only (%d of %d bytes)", len(preview), len(raw))
	} else {
		b.WriteString("full response")
	}
	b.WriteByte('\n')
	b.WriteString(preview)
	return b.String()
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
