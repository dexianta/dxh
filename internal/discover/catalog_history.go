package discover

import (
	"context"
	"encoding/json"

	"github.com/dexianta/dxh/internal/core"
)

func catalogTranscript(s Session) (string, func([]byte) []HistoryMessage) {
	path := s.Transcript
	if path == "" {
		path = LocateTranscript(s.Harness, s.SessionID)
	}
	switch s.Harness {
	case core.HarnessCodex:
		return path, codexCatalogText
	case core.HarnessAgy:
		return path, agyHistoryItems
	case core.HarnessClaude:
		return path, claudeHistoryItems
	default:
		return "", nil
	}
}

// CatalogTextHistory reads recent turns from disk without starting a harness process.
func CatalogTextHistory(ctx context.Context, s Session, limit int) []HistoryMessage {
	path, parse := catalogTranscript(s)
	if path == "" {
		return nil
	}
	return hydrateTail(ctx, path, limit, func(line []byte) []HistoryMessage {
		items := parse(line)
		out := items[:0]
		for _, it := range items {
			if it.Role == "user" || it.Role == "assistant" {
				out = append(out, it)
			}
		}
		return out
	})
}

// SearchCatalogTextHistory finds the highest-scoring turn in the available transcript.
// It retains only that turn and reports whether the scan stopped before reading the whole file.
func SearchCatalogTextHistory(ctx context.Context, s Session, score func(user, assistant string) int) (user, assistant string, limited bool) {
	path, parse := catalogTranscript(s)
	if path == "" {
		return "", "", true
	}
	best := -1
	var reply string
	consider := func(prompt string) {
		if n := score(prompt, reply); n > best {
			user, assistant, best = prompt, reply, n
		}
		reply = ""
	}
	const maxSearchBytes = 16 << 20
	scan, err := scanLinesReverse(ctx, path, 0, maxSearchBytes, func(line []byte) bool {
		items := parse(line)
		for i := len(items) - 1; i >= 0; i-- {
			item := items[i]
			switch item.Role {
			case "assistant":
				if reply == "" || score("", item.Text) > score("", reply) {
					reply = item.Text
				}
			case "user":
				if prompt := CleanUserPrompt(item.Text); prompt != "" {
					consider(prompt)
				}
			}
		}
		return ctx.Err() == nil
	})
	if reply != "" {
		consider("")
	}
	return user, assistant, err != nil || ctx.Err() != nil || scan.read < scan.size
}

func codexCatalogText(line []byte) []HistoryMessage {
	var row struct {
		Type    string `json:"type"`
		Payload struct {
			Type    string          `json:"type"`
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &row) != nil || row.Type != "response_item" || row.Payload.Type != "message" {
		return nil
	}
	if role := row.Payload.Role; role == "user" || role == "assistant" {
		if text := extractTextArray(row.Payload.Content); text != "" {
			return []HistoryMessage{{Role: role, Text: text}}
		}
	}
	return nil
}
