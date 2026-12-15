package discover

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

const (
	// claudeHeadMaxBytes bounds the forward read for the session's cwd and first prompt.
	claudeHeadMaxBytes int64 = 1 << 20
	// claudeTailMaxBytes bounds the backward read for the latest title, message time, model
	// and answer. Claude re-emits custom-title rows every turn, so they sit near the end.
	claudeTailMaxBytes int64 = 2 << 20
)

// claudeSessionInfo is the parsed, cacheable part of a Claude catalog entry.
type claudeSessionInfo struct {
	sess          Session
	lastType      string
	lastAssistant string
	ok            bool
}

// claudeInfoCache memoizes parsed Claude transcripts per path, keyed by size and mtime, so
// periodic and deep (search) catalog rescans don't re-read unchanged transcripts.
var claudeInfoCache = struct {
	sync.Mutex
	m map[string]claudeInfoCacheEntry
}{m: make(map[string]claudeInfoCacheEntry)}

type claudeInfoCacheEntry struct {
	size    int64
	modTime time.Time
	info    claudeSessionInfo
}

// parseClaudeSessionFile builds a catalog entry from a Claude transcript. It reads a bounded
// head (cwd, first prompt) and a bounded tail (latest title, last message time, model, last
// answer, last prompt), so the cost stays flat for 100 MB transcripts and every "latest" field
// really comes from the end of the file.
func parseClaudeSessionFile(path string, modTime time.Time, size int64) (Session, bool) {
	info := cachedClaudeSessionInfo(path, modTime, size)
	if !info.ok {
		return Session{}, false
	}
	sess := info.sess
	// Heuristic: actively modified in the last 10s while mid-turn -> running.
	if time.Since(modTime) < 10*time.Second && info.lastType == "user" {
		sess.Status = "running"
	}
	if info.lastAssistant != "" {
		sess.Summary = ExtractQuestionOrTakeaway(info.lastAssistant)
		sess.NeedsReply = sess.Status == "idle" && DetectNeedsReply(info.lastAssistant)
	}
	return sess, true
}

// cachedClaudeSessionInfo parses a Claude transcript once per size and mtime. The catalog
// scan and the periodic disk refresh both read a transcript's state through it, so they
// agree on when it was last updated and on whether its last answer asks the user something.
func cachedClaudeSessionInfo(path string, modTime time.Time, size int64) claudeSessionInfo {
	claudeInfoCache.Lock()
	ent, hit := claudeInfoCache.m[path]
	claudeInfoCache.Unlock()
	if hit && ent.size == size && ent.modTime.Equal(modTime) {
		return ent.info
	}
	info := parseClaudeSessionInfo(path, modTime)
	claudeInfoCache.Lock()
	claudeInfoCache.m[path] = claudeInfoCacheEntry{size: size, modTime: modTime, info: info}
	claudeInfoCache.Unlock()
	return info
}

type claudeCatalogRow struct {
	Type                      string          `json:"type"`
	SessionID                 string          `json:"sessionId"`
	Cwd                       string          `json:"cwd"`
	Summary                   string          `json:"summary"`
	CustomTitle               string          `json:"customTitle"`
	Timestamp                 string          `json:"timestamp"`
	IsMeta                    bool            `json:"isMeta"`
	IsSidechain               bool            `json:"isSidechain"`
	IsCompactSummary          bool            `json:"isCompactSummary"`
	IsVisibleInTranscriptOnly bool            `json:"isVisibleInTranscriptOnly"`
	Message                   json.RawMessage `json:"message"`
}

func (r *claudeCatalogRow) hidden() bool {
	return claudeRowHidden(r.IsMeta, r.IsSidechain, r.IsCompactSummary, r.IsVisibleInTranscriptOnly)
}

var (
	customTitleNeedle = []byte(`"customTitle"`)
	summaryNeedle     = []byte(`"summary"`)
)

func parseClaudeSessionInfo(path string, modTime time.Time) claudeSessionInfo {
	sess := Session{
		Harness:    core.HarnessClaude,
		SessionID:  strings.TrimSuffix(filepath.Base(path), ".jsonl"),
		Status:     "idle",
		UpdatedAt:  modTime,
		Source:     "claude jsonl",
		Transcript: path,
	}

	// Head: session id, cwd, first prompt and any title recorded before it.
	var firstUserText, headCustomTitle, headSummary string
	f, err := os.Open(path)
	if err != nil {
		return claudeSessionInfo{}
	}
	br := bufio.NewReaderSize(f, 64*1024)
	var headRead int64
	for headRead < claudeHeadMaxBytes {
		line, err := br.ReadBytes('\n')
		headRead += int64(len(line))
		if len(line) > 0 {
			var row claudeCatalogRow
			if json.Unmarshal(line, &row) == nil {
				if row.SessionID != "" {
					sess.SessionID = row.SessionID
				}
				if row.Cwd != "" && sess.Cwd == "" {
					sess.Cwd = row.Cwd
				}
				if row.CustomTitle != "" && headCustomTitle == "" {
					headCustomTitle = row.CustomTitle
				}
				if row.Type == "summary" && row.Summary != "" && headSummary == "" {
					headSummary = row.Summary
				}
				if row.Type == "user" && firstUserText == "" && !row.hidden() {
					firstUserText = CleanUserPrompt(extractClaudeMessageText(row.Message))
				}
			}
		}
		if err != nil || (sess.Cwd != "" && firstUserText != "") {
			break
		}
	}
	_ = f.Close()

	// Tail: newest-first scan for the latest title and conversation state.
	var (
		customTitle, summaryTitle, lastType, model, lastAssistant, tailID string
		lastMsgTime                                                       time.Time
		sawPrompt, answerDone                                             bool
	)
	_, _ = scanLinesReverse(nil, path, 0, claudeTailMaxBytes, func(line []byte) bool {
		msgDone := lastType != "" && !lastMsgTime.IsZero() && model != "" && answerDone
		if msgDone {
			// Only titles are still missing: skip lines that can't carry one without decoding.
			if customTitle != "" || (!bytes.Contains(line, customTitleNeedle) && !bytes.Contains(line, summaryNeedle)) {
				return customTitle == ""
			}
		}
		var row claudeCatalogRow
		if json.Unmarshal(line, &row) != nil {
			return true
		}
		if row.CustomTitle != "" && customTitle == "" {
			customTitle = row.CustomTitle
		}
		if row.Type == "summary" && row.Summary != "" && summaryTitle == "" {
			summaryTitle = row.Summary
		}
		if row.SessionID != "" && tailID == "" {
			tailID = row.SessionID // the newest id wins, as with a full read
		}
		if row.Type != "" && lastType == "" {
			lastType = row.Type
		}
		if (row.Type == "user" || row.Type == "assistant") && !row.hidden() {
			if lastMsgTime.IsZero() {
				lastMsgTime = parseRFC3339(row.Timestamp)
			}
			if row.Type == "assistant" {
				if model == "" {
					var m struct {
						Model string `json:"model"`
					}
					if json.Unmarshal(row.Message, &m) == nil {
						if mm := strings.TrimSpace(m.Model); mm != "" && mm != "<synthetic>" {
							model = mm
						}
					}
				}
				if !answerDone {
					if txt := extractClaudeMessageText(row.Message); txt != "" {
						lastAssistant = txt
						answerDone = true
					}
				}
			} else if !sawPrompt && genuinePrompt(extractClaudeMessageText(row.Message)) != "" {
				// A newer prompt means any earlier answer is not the current one.
				sawPrompt = true
				answerDone = true
			}
		}
		return true
	})

	if !lastMsgTime.IsZero() {
		sess.UpdatedAt = lastMsgTime
	}
	if tailID != "" {
		sess.SessionID = tailID
	}
	sess.Model = model
	sess.PromptPreview = core.OneLine(LastUserPrompt(core.HarnessClaude, path), promptPreviewLimit)
	if sess.PromptPreview == "" && firstUserText != "" {
		sess.PromptPreview = core.OneLine(genuinePrompt(firstUserText), promptPreviewLimit)
	}

	switch {
	case customTitle != "":
		sess.Title = core.OneLine(customTitle, 80)
	case headCustomTitle != "":
		sess.Title = core.OneLine(headCustomTitle, 80)
	case summaryTitle != "":
		sess.Title = core.OneLine(summaryTitle, 80)
	case headSummary != "":
		sess.Title = core.OneLine(headSummary, 80)
	case firstUserText != "":
		sess.Title = core.OneLine(firstUserText, 80)
	default:
		return claudeSessionInfo{}
	}
	return claudeSessionInfo{sess: sess, lastType: lastType, lastAssistant: lastAssistant, ok: true}
}

func parseRFC3339(s string) time.Time {
	if ts, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return ts
	}
	if ts, err := time.Parse(time.RFC3339, s); err == nil {
		return ts
	}
	return time.Time{}
}
