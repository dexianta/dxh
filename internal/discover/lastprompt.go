package discover

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"sync"

	"github.com/dexianta/dxh/internal/core"
)

// lastPromptMaxBytes bounds how far back LastUserPrompt looks. Long tool output can push the
// latest prompt megabytes back in an active session; the scan stops at the first prompt.
const lastPromptMaxBytes int64 = 4 << 20

// promptCache remembers each transcript's size and last prompt. Transcripts are append-only,
// so a refresh only scans the bytes appended since the previous call.
var promptCache = struct {
	sync.Mutex
	m map[string]promptCacheEntry
}{m: make(map[string]promptCacheEntry)}

type promptCacheEntry struct {
	info     os.FileInfo // identity (inode) and mtime when last scanned
	size     int64       // file size when last scanned
	complete int64       // offset just past the last complete line scanned (next scan starts here)
	marker   []byte      // the bytes just before complete (see scannedPrefixMarker)
	prompt   string
}

// scannedPrefixMarker returns up to 64 bytes of path ending at offset end. A cache can only
// resume a scan at end if those bytes are unchanged: that tells an append from a file that
// was rewritten or deleted and recreated, which on Linux can even keep the inode number.
func scannedPrefixMarker(path string, end int64) []byte {
	if end <= 0 {
		return nil
	}
	start := max(0, end-64)
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	buf := make([]byte, end-start)
	if _, err := f.ReadAt(buf, start); err != nil {
		return nil
	}
	return buf
}

// LastUserPrompt returns the latest genuine user prompt in a native transcript, reading only
// a bounded part of the file's tail. Harness-injected messages (Claude task notifications,
// slash-command echoes and compaction summaries, Codex environment context / AGENTS.md
// preambles) are skipped. "" if none is found within the last few MB.
func LastUserPrompt(h core.Harness, path string) string {
	if path == "" {
		return ""
	}
	st, err := os.Stat(path)
	if err != nil {
		return ""
	}
	size := st.Size()

	promptCache.Lock()
	ent, cached := promptCache.m[path]
	promptCache.Unlock()
	// Transcripts are append-only, but a file can still be replaced (deleted and recreated,
	// or rewritten in place): only trust the cache for the same file.
	sameFile := cached && ent.info != nil && os.SameFile(ent.info, st)
	if sameFile && ent.size == size && ent.info.ModTime().Equal(st.ModTime()) {
		return ent.prompt
	}

	lo := int64(0)
	if sameFile && size > ent.size && bytes.Equal(scannedPrefixMarker(path, ent.complete), ent.marker) {
		// Appended since last time: only the new bytes can hold a newer prompt. Resume at the
		// last complete line so a line that was mid-write during the previous scan is re-read.
		lo = ent.complete
	}
	var prompt string
	scan, err := scanLinesReverse(nil, path, lo, lastPromptMaxBytes, func(line []byte) bool {
		prompt = userPromptFromLine(h, line)
		return prompt == ""
	})
	if err != nil {
		if sameFile {
			return ent.prompt
		}
		return ""
	}
	if prompt == "" && lo > 0 {
		prompt = ent.prompt
	}

	promptCache.Lock()
	promptCache.m[path] = promptCacheEntry{info: st, size: scan.size, complete: scan.complete, marker: scannedPrefixMarker(path, scan.complete), prompt: prompt}
	promptCache.Unlock()
	return prompt
}

func userPromptFromLine(h core.Harness, line []byte) string {
	if len(line) == 0 || line[0] != '{' {
		return ""
	}
	switch h {
	case core.HarnessClaude:
		var row struct {
			Type                      string          `json:"type"`
			IsMeta                    bool            `json:"isMeta"`
			IsSidechain               bool            `json:"isSidechain"`
			IsCompactSummary          bool            `json:"isCompactSummary"`
			IsVisibleInTranscriptOnly bool            `json:"isVisibleInTranscriptOnly"`
			Message                   json.RawMessage `json:"message"`
		}
		if json.Unmarshal(line, &row) != nil || row.Type != "user" ||
			claudeRowHidden(row.IsMeta, row.IsSidechain, row.IsCompactSummary, row.IsVisibleInTranscriptOnly) {
			return ""
		}
		return genuinePrompt(extractClaudeMessageText(row.Message))

	case core.HarnessAgy:
		var row struct {
			Type    string `json:"type"`
			Content string `json:"content"`
		}
		if json.Unmarshal(line, &row) != nil || row.Type != "USER_INPUT" {
			return ""
		}
		return genuinePrompt(row.Content)

	case core.HarnessCodex:
		var row struct {
			Type    string `json:"type"`
			Payload struct {
				Type    string          `json:"type"`
				Role    string          `json:"role"`
				Message string          `json:"message"`
				Content json.RawMessage `json:"content"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &row) != nil {
			return ""
		}
		switch {
		case row.Type == "event_msg" && row.Payload.Type == "user_message":
			return genuinePrompt(row.Payload.Message)
		case row.Type == "response_item" && row.Payload.Type == "message" && row.Payload.Role == "user":
			return genuinePrompt(extractTextArray(row.Payload.Content))
		}
	}
	return ""
}

// genuinePrompt cleans a user message for one-line previews and rejects harness-injected
// scaffolding that CleanUserPrompt leaves alone because it may matter in a full timeline.
func genuinePrompt(raw string) string {
	txt := strings.TrimSpace(CleanUserPrompt(raw))
	// Codex wraps pasted images as <image name=... path=...></image> before the prompt text.
	for strings.HasPrefix(txt, "<image ") {
		end := strings.Index(txt, "</image>")
		if end < 0 {
			break
		}
		txt = strings.TrimSpace(txt[end+len("</image>"):])
	}
	switch {
	case txt == "",
		strings.HasPrefix(txt, "# AGENTS.md instructions"),
		strings.HasPrefix(txt, "<user_instructions>"),
		strings.HasPrefix(txt, "<turn_aborted>"),
		strings.HasPrefix(txt, "[Request interrupted by user"):
		return ""
	}
	return txt
}
