package discover

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"

	"github.com/dexianta/dxh/internal/core"
)

// SessionContext reports the latest estimated or exact context-window occupancy for a session.
type SessionContext struct {
	UsedTokens   int
	WindowTokens int
	Estimated    bool
}

// Percent returns 0..100 context occupancy (clamped to 100), or 0 when unknown.
func (c SessionContext) Percent() int {
	if c.UsedTokens <= 0 || c.WindowTokens <= 0 {
		return 0
	}
	pct := (c.UsedTokens * 100) / c.WindowTokens
	if pct > 100 {
		pct = 100
	}
	return pct
}

// ContextWindowForModel returns the standard context window size (tokens) for a harness+model.
func ContextWindowForModel(h core.Harness, model string) int {
	low := strings.ToLower(strings.TrimSpace(model))
	if strings.Contains(low, "[1m]") || strings.Contains(low, "1m") {
		return 1_000_000
	}
	switch h {
	case core.HarnessAgy:
		if strings.Contains(low, "claude") {
			return 200_000
		}
		return 1_000_000
	case core.HarnessCodex:
		if strings.Contains(low, "gpt-5") {
			return 272_000
		}
		return 200_000
	case core.HarnessClaude:
		return 200_000
	default:
		return 200_000
	}
}

// ProbeSessionContext inspects the tail of a native transcript file (zero subprocesses)
// to determine the latest context-window token occupancy for a session.
func ProbeSessionContext(h core.Harness, transcriptPath, model string) SessionContext {
	win := ContextWindowForModel(h, model)
	if strings.TrimSpace(transcriptPath) == "" {
		return SessionContext{WindowTokens: win}
	}
	f, err := os.Open(transcriptPath)
	if err != nil {
		return SessionContext{WindowTokens: win}
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.Size() <= 0 {
		return SessionContext{WindowTokens: win}
	}

	const maxTail = 256 * 1024
	offset := int64(0)
	if info.Size() > maxTail {
		offset = info.Size() - maxTail
	}
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return SessionContext{WindowTokens: win}
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, maxTail+4096))
	if err != nil || len(data) == 0 {
		return SessionContext{WindowTokens: win}
	}
	if offset > 0 {
		// Drop partial leading line after seeking into the middle of the file.
		if nl := bytes.IndexByte(data, '\n'); nl >= 0 && nl+1 < len(data) {
			data = data[nl+1:]
		}
	}
	lines := bytes.Split(data, []byte{'\n'})

	switch h {
	case core.HarnessClaude:
		return probeClaudeContextLines(lines, win)
	case core.HarnessCodex:
		return probeCodexContextLines(lines, win)
	case core.HarnessAgy:
		return probeAgyContextLines(lines, info.Size(), offset, win)
	default:
		return SessionContext{WindowTokens: win}
	}
}

func probeClaudeContextLines(lines [][]byte, win int) SessionContext {
	for i := len(lines) - 1; i >= 0; i-- {
		ln := bytes.TrimSpace(lines[i])
		if len(ln) == 0 || !bytes.Contains(ln, []byte(`"usage"`)) {
			continue
		}
		var env struct {
			Message struct {
				Model string `json:"model"`
				Usage struct {
					InputTokens              int `json:"input_tokens"`
					CacheReadInputTokens     int `json:"cache_read_input_tokens"`
					CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
				} `json:"usage"`
			} `json:"message"`
		}
		if err := json.Unmarshal(ln, &env); err != nil {
			continue
		}
		used := env.Message.Usage.InputTokens + env.Message.Usage.CacheReadInputTokens + env.Message.Usage.CacheCreationInputTokens
		if used <= 0 {
			continue
		}
		if env.Message.Model != "" {
			win = ContextWindowForModel(core.HarnessClaude, env.Message.Model)
		}
		if used > win && win < 1_000_000 {
			win = 1_000_000
		}
		return SessionContext{UsedTokens: used, WindowTokens: win}
	}
	return SessionContext{WindowTokens: win}
}

func probeCodexContextLines(lines [][]byte, win int) SessionContext {
	for i := len(lines) - 1; i >= 0; i-- {
		ln := bytes.TrimSpace(lines[i])
		if len(ln) == 0 || !bytes.Contains(ln, []byte(`"token_count"`)) {
			continue
		}
		var env struct {
			Payload struct {
				Type string `json:"type"`
				Info struct {
					ModelContextWindow int `json:"model_context_window"`
					LastTokenUsage     struct {
						InputTokens       int `json:"input_tokens"`
						CachedInputTokens int `json:"cached_input_tokens"`
						TotalTokens       int `json:"total_tokens"`
					} `json:"last_token_usage"`
				} `json:"info"`
			} `json:"payload"`
		}
		if err := json.Unmarshal(ln, &env); err != nil {
			continue
		}
		if env.Payload.Type != "token_count" {
			continue
		}
		if env.Payload.Info.ModelContextWindow > 0 {
			win = env.Payload.Info.ModelContextWindow
		}
		used := env.Payload.Info.LastTokenUsage.InputTokens
		if used <= 0 {
			used = env.Payload.Info.LastTokenUsage.TotalTokens
		}
		if used > 0 {
			return SessionContext{UsedTokens: used, WindowTokens: win}
		}
	}
	return SessionContext{WindowTokens: win}
}

func probeAgyContextLines(lines [][]byte, fileSize, offset int64, win int) SessionContext {
	// 1. Prefer exact token counts if recorded on recent lines.
	for i := len(lines) - 1; i >= 0; i-- {
		ln := bytes.TrimSpace(lines[i])
		if len(ln) == 0 {
			continue
		}
		if !bytes.Contains(ln, []byte("input_tokens")) && !bytes.Contains(ln, []byte("prompt_token")) {
			continue
		}
		var env struct {
			InputTokens      int `json:"input_tokens"`
			PromptTokenCount int `json:"prompt_token_count"`
			Usage            struct {
				InputTokens      int `json:"input_tokens"`
				PromptTokenCount int `json:"prompt_token_count"`
			} `json:"usage"`
		}
		if err := json.Unmarshal(ln, &env); err != nil {
			continue
		}
		used := env.Usage.InputTokens
		if used <= 0 {
			used = env.Usage.PromptTokenCount
		}
		if used <= 0 {
			used = env.InputTokens
		}
		if used <= 0 {
			used = env.PromptTokenCount
		}
		if used > 0 {
			if used > win && win < 1_000_000 {
				win = 1_000_000
			}
			return SessionContext{UsedTokens: used, WindowTokens: win}
		}
	}

	// 2. Fallback: estimate from bytes written since the last CHECKPOINT compaction entry.
	var activeBytes int64
	sawCheckpoint := false
	for i := len(lines) - 1; i >= 0; i-- {
		ln := bytes.TrimSpace(lines[i])
		if len(ln) == 0 {
			continue
		}
		activeBytes += int64(len(ln))
		if bytes.Contains(ln, []byte(`"CHECKPOINT"`)) {
			sawCheckpoint = true
			break
		}
	}
	if !sawCheckpoint && offset > 0 {
		// No checkpoint in tail; full file size approximates accumulated transcript.
		activeBytes = fileSize
	}
	est := int(activeBytes / 4)
	if est <= 0 {
		return SessionContext{WindowTokens: win}
	}
	return SessionContext{UsedTokens: est, WindowTokens: win, Estimated: true}
}
