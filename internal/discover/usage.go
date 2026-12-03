package discover

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// FetchAllUsage gathers live rate-limit / weekly quota windows and 5h/7d local activity
// across all three harnesses concurrently, merging any persisted live stream snapshots.
func FetchAllUsage(ctx context.Context, persisted map[core.Harness]core.ProviderUsage) map[core.Harness]core.ProviderUsage {
	uCtx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()

	harnesses := []core.Harness{core.HarnessCodex, core.HarnessClaude, core.HarnessAgy}
	out := make(map[core.Harness]core.ProviderUsage, len(harnesses))
	var mu sync.Mutex
	var wg sync.WaitGroup

	for _, h := range harnesses {
		h := h
		var cached core.ProviderUsage
		if persisted != nil {
			cached = persisted[h]
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := FetchUsage(uCtx, h, cached)
			mu.Lock()
			out[h] = res
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

// FetchUsage probes usage & weekly limits for a single harness.
func FetchUsage(ctx context.Context, h core.Harness, cached core.ProviderUsage) core.ProviderUsage {
	switch h {
	case core.HarnessCodex:
		return fetchCodexUsage(ctx, cached)
	case core.HarnessClaude:
		return fetchClaudeUsage(ctx, cached)
	case core.HarnessAgy:
		return fetchAgyUsage(ctx, cached)
	default:
		return core.ProviderUsage{Harness: h, UpdatedAt: time.Now()}
	}
}

// FormatWindowDurationLabel turns a rate-limit window duration in minutes into a crisp UI label.
func FormatWindowDurationLabel(mins int) string {
	switch {
	case mins <= 0:
		return "Limit"
	case mins >= 9000 && mins <= 11520: // ~7 days (10080 mins)
		return "Weekly"
	case mins >= 1380 && mins <= 1500: // ~24h
		return "Daily"
	case mins%60 == 0:
		return fmt.Sprintf("%dh", mins/60)
	default:
		return fmt.Sprintf("%dm", mins)
	}
}

// MergeUsageWindows merges incoming live windows into an existing slice, updating matching
// labels in place and dropping expired windows whose ResetsAt is in the past.
func MergeUsageWindows(existing, incoming []core.UsageWindow, now time.Time) []core.UsageWindow {
	byLabel := make(map[string]core.UsageWindow, len(existing)+len(incoming))
	var order []string
	add := func(w core.UsageWindow) {
		if w.Label == "" {
			return
		}
		if !w.ResetsAt.IsZero() && now.After(w.ResetsAt.Add(2*time.Minute)) {
			return
		}
		if _, seen := byLabel[w.Label]; !seen {
			order = append(order, w.Label)
		}
		byLabel[w.Label] = w
	}
	for _, w := range existing {
		add(w)
	}
	for _, w := range incoming {
		add(w)
	}
	out := make([]core.UsageWindow, 0, len(order))
	for _, lbl := range order {
		out = append(out, byLabel[lbl])
	}
	sort.SliceStable(out, func(i, j int) bool {
		// Put shorter windows (5h) before longer windows (Weekly), keeping named extras after.
		wi, wj := out[i].WindowMins, out[j].WindowMins
		if wi == 0 {
			wi = 999999
		}
		if wj == 0 {
			wj = 999999
		}
		return wi < wj
	})
	return out
}

// --- Codex usage & weekly limits ---

type codexWindowWire struct {
	UsedPercent        float64 `json:"usedPercent"`
	UsedPercentSnake   float64 `json:"used_percent"`
	WindowDurationMins int     `json:"windowDurationMins"`
	WindowMinutesSnake int     `json:"window_minutes"`
	ResetsAt           int64   `json:"resetsAt"`
	ResetsAtSnake      int64   `json:"resets_at"`
}

func (w codexWindowWire) toUsageWindow(prefix string) core.UsageWindow {
	mins := w.WindowDurationMins
	if mins == 0 {
		mins = w.WindowMinutesSnake
	}
	pct := w.UsedPercent
	if pct == 0 && w.UsedPercentSnake != 0 {
		pct = w.UsedPercentSnake
	}
	resetsUnix := w.ResetsAt
	if resetsUnix == 0 {
		resetsUnix = w.ResetsAtSnake
	}
	lbl := FormatWindowDurationLabel(mins)
	if prefix != "" {
		lbl = prefix + " " + lbl
	}
	var resetsAt time.Time
	if resetsUnix > 0 {
		resetsAt = time.Unix(resetsUnix, 0)
	}
	return core.UsageWindow{
		Label:       lbl,
		WindowMins:  mins,
		UsedPercent: pct,
		HasPercent:  true,
		ResetsAt:    resetsAt,
	}
}

type codexRateLimitBucketWire struct {
	LimitID        string           `json:"limitId"`
	LimitIDSnake   string           `json:"limit_id"`
	LimitName      string           `json:"limitName"`
	LimitNameSnake string           `json:"limit_name"`
	PlanType       string           `json:"planType"`
	PlanTypeSnake  string           `json:"plan_type"`
	Primary        *codexWindowWire `json:"primary"`
	Secondary      *codexWindowWire `json:"secondary"`
	Credits        *struct {
		HasCredits      bool   `json:"hasCredits"`
		HasCreditsSnake bool   `json:"has_credits"`
		Unlimited       bool   `json:"unlimited"`
		Balance         string `json:"balance"`
	} `json:"credits"`
}

func (b codexRateLimitBucketWire) extractWindows(prefix string) []core.UsageWindow {
	var out []core.UsageWindow
	if b.Primary != nil {
		out = append(out, b.Primary.toUsageWindow(prefix))
	}
	if b.Secondary != nil {
		out = append(out, b.Secondary.toUsageWindow(prefix))
	}
	return out
}

// ParseCodexRateLimitsJSON parses the JSON result of Codex `account/rateLimits/read` or
// `account/rateLimits/updated` notification payload into a ProviderUsage snapshot.
func ParseCodexRateLimitsJSON(raw []byte) (core.ProviderUsage, bool) {
	var resp struct {
		RateLimits            *codexRateLimitBucketWire           `json:"rateLimits"`
		RateLimitsSnake       *codexRateLimitBucketWire           `json:"rate_limits"`
		RateLimitsByLimitID   map[string]codexRateLimitBucketWire `json:"rateLimitsByLimitId"`
		RateLimitResetCredits *struct {
			AvailableCount int `json:"availableCount"`
		} `json:"rateLimitResetCredits"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return core.ProviderUsage{}, false
	}
	rl := resp.RateLimits
	if rl == nil {
		rl = resp.RateLimitsSnake
	}
	if rl == nil {
		// Support raw bucket JSON directly (e.g. from rollout jsonl rate_limits field).
		var direct codexRateLimitBucketWire
		if json.Unmarshal(raw, &direct) == nil && (direct.Primary != nil || direct.Secondary != nil) {
			rl = &direct
		}
	}
	if rl == nil {
		return core.ProviderUsage{}, false
	}

	u := core.ProviderUsage{
		Harness:   core.HarnessCodex,
		Plan:      strings.TrimSpace(firstNonEmpty(rl.PlanType, rl.PlanTypeSnake)),
		UpdatedAt: time.Now(),
	}
	u.Windows = append(u.Windows, rl.extractWindows("")...)

	if rl.Credits != nil {
		if rl.Credits.Unlimited {
			u.ExtraCredits = "unlimited"
		} else if (rl.Credits.HasCredits || rl.Credits.HasCreditsSnake) && rl.Credits.Balance != "" && rl.Credits.Balance != "0" {
			u.ExtraCredits = rl.Credits.Balance
		}
	}
	if resp.RateLimitResetCredits != nil && resp.RateLimitResetCredits.AvailableCount > 0 {
		u.ResetCredits = resp.RateLimitResetCredits.AvailableCount
	}

	// Include distinct secondary limit buckets (e.g. specialized model pools) sorted by limitId.
	if len(resp.RateLimitsByLimitID) > 1 {
		primaryID := firstNonEmpty(rl.LimitID, rl.LimitIDSnake, "codex")
		keys := make([]string, 0, len(resp.RateLimitsByLimitID))
		for k := range resp.RateLimitsByLimitID {
			if k != primaryID {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			b := resp.RateLimitsByLimitID[k]
			prefix := strings.TrimSpace(firstNonEmpty(b.LimitName, b.LimitNameSnake, k))
			u.Windows = append(u.Windows, b.extractWindows(prefix)...)
		}
	}

	if len(u.Windows) == 0 {
		return core.ProviderUsage{}, false
	}
	u.Windows = MergeUsageWindows(nil, u.Windows, time.Now())
	return u, true
}

func fetchCodexUsage(ctx context.Context, cached core.ProviderUsage) core.ProviderUsage {
	now := time.Now()
	u := core.ProviderUsage{
		Harness:   core.HarnessCodex,
		UpdatedAt: now,
	}

	// 1. Live official RPC: codex app-server account/rateLimits/read.
	bin := resolveBin("codex")
	rpcCtx, cancel := context.WithTimeout(ctx, 4500*time.Millisecond)
	raw, err := codexOneShot(rpcCtx, bin, false, []any{
		map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "initialize",
			"params": map[string]any{
				"clientInfo":   map[string]any{"name": "dxh", "title": "Dexian Harness", "version": core.Version},
				"capabilities": map[string]any{"experimentalApi": true},
			},
		},
		map[string]any{"jsonrpc": "2.0", "method": "initialized"},
		map[string]any{"jsonrpc": "2.0", "id": 2, "method": "account/rateLimits/read", "params": map[string]any{}},
	}, 2)
	cancel()
	if err == nil {
		if parsed, ok := ParseCodexRateLimitsJSON(raw); ok {
			u = parsed
			u.Source = "codex rpc"
		}
	}

	// 2. Fast local tail scan of ~/.codex/sessions (7d mtime window) for local tokens + fallback limits.
	local5h, local7d, fallback := scanCodexLocalUsage(now)
	u.Local5h = local5h
	u.Local7d = local7d
	if len(u.Windows) == 0 && len(fallback.Windows) > 0 {
		u.Windows = fallback.Windows
		if u.Plan == "" {
			u.Plan = fallback.Plan
		}
		if u.ExtraCredits == "" {
			u.ExtraCredits = fallback.ExtraCredits
		}
		u.Source = "codex session logs"
	}
	if len(u.Windows) == 0 && len(cached.Windows) > 0 {
		u.Windows = MergeUsageWindows(cached.Windows, nil, now)
		if u.Plan == "" {
			u.Plan = cached.Plan
		}
		u.Source = "cached"
	}
	if len(u.Windows) == 0 && err != nil && !isMissingBinaryErr(err) {
		u.Note = "Codex limits unavailable (" + truncateSimple(err.Error(), 40) + ")"
	}
	return u
}

func scanCodexLocalUsage(now time.Time) (b5h, b7d core.LocalUsageBucket, fallback core.ProviderUsage) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	root := filepath.Join(home, ".codex", "sessions")
	cutoff7d := now.Add(-7 * 24 * time.Hour)
	cutoff5h := now.Add(-5 * time.Hour)

	type fileMeta struct {
		path  string
		mtime time.Time
		size  int64
	}
	var recent []fileMeta
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.ModTime().Before(cutoff7d) {
			return nil
		}
		recent = append(recent, fileMeta{path: path, mtime: info.ModTime(), size: info.Size()})
		return nil
	})

	sort.Slice(recent, func(i, j int) bool {
		return recent[i].mtime.After(recent[j].mtime)
	})

	const tailBytes = 128 * 1024
	for _, fm := range recent {
		b7d.Sessions++
		in5h := !fm.mtime.Before(cutoff5h)
		if in5h {
			b5h.Sessions++
		}
		tail := readFileTail(fm.path, fm.size, tailBytes)
		if len(tail) == 0 {
			continue
		}
		lines := bytes.Split(tail, []byte{'\n'})
		var lastTotal struct {
			in, out, cache int64
			found          bool
		}
		for i := len(lines) - 1; i >= 0; i-- {
			ln := bytes.TrimSpace(lines[i])
			if len(ln) == 0 || !bytes.Contains(ln, []byte(`"token_count"`)) {
				continue
			}
			var ev struct {
				Payload struct {
					Type string `json:"type"`
					Info *struct {
						Total struct {
							Input  int64 `json:"input_tokens"`
							Output int64 `json:"output_tokens"`
							Cached int64 `json:"cached_input_tokens"`
						} `json:"total_token_usage"`
					} `json:"info"`
					RateLimits json.RawMessage `json:"rate_limits"`
				} `json:"payload"`
			}
			if json.Unmarshal(ln, &ev) != nil || ev.Payload.Type != "token_count" {
				continue
			}
			if !lastTotal.found && ev.Payload.Info != nil {
				t := ev.Payload.Info.Total
				lastTotal.in = t.Input
				lastTotal.out = t.Output
				lastTotal.cache = t.Cached
				lastTotal.found = true
			}
			if len(fallback.Windows) == 0 && len(ev.Payload.RateLimits) > 0 && string(ev.Payload.RateLimits) != "null" {
				if parsed, ok := ParseCodexRateLimitsJSON(ev.Payload.RateLimits); ok {
					fallback = parsed
				}
			}
			if lastTotal.found && len(fallback.Windows) > 0 {
				break
			}
		}
		if lastTotal.found {
			b7d.InputTokens += lastTotal.in
			b7d.OutputTokens += lastTotal.out
			b7d.CacheTokens += lastTotal.cache
			if in5h {
				b5h.InputTokens += lastTotal.in
				b5h.OutputTokens += lastTotal.out
				b5h.CacheTokens += lastTotal.cache
			}
		}
	}
	return b5h, b7d, fallback
}

// --- Claude usage & rate-limit capture ---

// ParseClaudeRateLimitJSON parses a Claude stream-json `rate_limit_event` payload
// (specifically the `rate_limit_info` object) into a UsageWindow.
func ParseClaudeRateLimitJSON(raw []byte) (core.UsageWindow, bool) {
	var info struct {
		Status          string   `json:"status"`
		ResetsAt        int64    `json:"resetsAt"`
		ResetsAtSnake   int64    `json:"resets_at"`
		RateLimitType   string   `json:"rateLimitType"`
		RateLimitSnake  string   `json:"rate_limit_type"`
		Utilization     *float64 `json:"utilization"`
		OverageStatus   string   `json:"overageStatus"`
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return core.UsageWindow{}, false
	}
	rlType := strings.ToLower(strings.TrimSpace(firstNonEmpty(info.RateLimitType, info.RateLimitSnake)))
	resetsUnix := info.ResetsAt
	if resetsUnix == 0 {
		resetsUnix = info.ResetsAtSnake
	}
	if rlType == "" && info.Status == "" && info.Utilization == nil && resetsUnix == 0 {
		return core.UsageWindow{}, false
	}

	label := "Limit"
	mins := 0
	switch rlType {
	case "five_hour", "5h":
		label = "5h"
		mins = 300
	case "seven_day", "7d", "weekly":
		label = "Weekly"
		mins = 10080
	case "seven_day_opus":
		label = "Weekly Opus"
		mins = 10080
	case "seven_day_sonnet":
		label = "Weekly Sonnet"
		mins = 10080
	default:
		if rlType != "" {
			label = strings.ReplaceAll(rlType, "_", " ")
		}
	}

	w := core.UsageWindow{
		Label:      label,
		WindowMins: mins,
		Status:     strings.TrimSpace(info.Status),
	}
	if resetsUnix > 0 {
		// Claude occasionally uses milliseconds for timestamps; normalize cleanly.
		if resetsUnix > 1_000_000_000_000 {
			resetsUnix /= 1000
		}
		w.ResetsAt = time.Unix(resetsUnix, 0)
	}
	if info.Utilization != nil {
		pct := *info.Utilization
		if pct >= 0 && pct <= 1.0 {
			pct *= 100
		}
		if pct > 100 {
			pct = 100
		}
		w.UsedPercent = pct
		w.HasPercent = true
	}
	return w, true
}

func fetchClaudeUsage(_ context.Context, cached core.ProviderUsage) core.ProviderUsage {
	now := time.Now()
	u := core.ProviderUsage{
		Harness:   core.HarnessClaude,
		Plan:      cached.Plan,
		Windows:   MergeUsageWindows(cached.Windows, nil, now),
		UpdatedAt: now,
	}
	b5h, b7d := scanClaudeLocalUsage(now)
	u.Local5h = b5h
	u.Local7d = b7d

	if len(u.Windows) > 0 {
		u.Source = "claude stream"
	} else {
		u.Source = "local logs"
		u.Note = "Live 5h/7d % updates during Claude turns (or Ctrl+O → /usage)"
	}
	return u
}

func scanClaudeLocalUsage(now time.Time) (b5h, b7d core.LocalUsageBucket) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	root := filepath.Join(home, ".claude", "projects")
	cutoff7d := now.Add(-7 * 24 * time.Hour)
	cutoff5h := now.Add(-5 * time.Hour)

	var files []string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.ModTime().Before(cutoff7d) {
			return nil
		}
		files = append(files, path)
		return nil
	})

	usageNeedle := []byte(`"usage"`)
	costNeedle := []byte(`"cost-state"`)

	for _, fp := range files {
		f, err := os.Open(fp)
		if err != nil {
			continue
		}
		br := bufio.NewReaderSize(f, 128*1024)
		saw7d := false
		saw5h := false
		var maxSessionCost float64
		for {
			line, readErr := br.ReadBytes('\n')
			if len(line) > 0 {
				hasUsage := bytes.Contains(line, usageNeedle)
				hasCost := bytes.Contains(line, costNeedle)
				if hasUsage || hasCost {
					var rec struct {
						Type         string  `json:"type"`
						Timestamp    string  `json:"timestamp"`
						TotalCostUSD float64 `json:"totalCostUSD"`
						Message      *struct {
							Usage *struct {
								InputTokens         int64 `json:"input_tokens"`
								OutputTokens        int64 `json:"output_tokens"`
								CacheReadTokens     int64 `json:"cache_read_input_tokens"`
								CacheCreationTokens int64 `json:"cache_creation_input_tokens"`
							} `json:"usage"`
						} `json:"message"`
					}
					if json.Unmarshal(line, &rec) == nil {
						if rec.Type == "cost-state" && rec.TotalCostUSD > maxSessionCost {
							maxSessionCost = rec.TotalCostUSD
						}
						if rec.Type == "assistant" && rec.Message != nil && rec.Message.Usage != nil {
							ts, err := time.Parse(time.RFC3339Nano, rec.Timestamp)
							if err != nil {
								ts = now
							}
							if !ts.Before(cutoff7d) {
								u := rec.Message.Usage
								b7d.InputTokens += u.InputTokens
								b7d.OutputTokens += u.OutputTokens
								b7d.CacheTokens += u.CacheReadTokens + u.CacheCreationTokens
								b7d.Messages++
								saw7d = true
								if !ts.Before(cutoff5h) {
									b5h.InputTokens += u.InputTokens
									b5h.OutputTokens += u.OutputTokens
									b5h.CacheTokens += u.CacheReadTokens + u.CacheCreationTokens
									b5h.Messages++
									saw5h = true
								}
							}
						}
					}
				}
			}
			if readErr != nil {
				break
			}
		}
		_ = f.Close()
		if saw7d {
			b7d.Sessions++
			b7d.CostUSD += maxSessionCost
		}
		if saw5h {
			b5h.Sessions++
		}
	}
	return b5h, b7d
}

// --- Agy usage ---

func fetchAgyUsage(_ context.Context, cached core.ProviderUsage) core.ProviderUsage {
	now := time.Now()
	u := core.ProviderUsage{
		Harness:   core.HarnessAgy,
		Plan:      cached.Plan,
		Windows:   MergeUsageWindows(cached.Windows, nil, now),
		UpdatedAt: now,
		Source:    "local logs",
	}
	b5h, b7d := scanAgyLocalUsage(now)
	u.Local5h = b5h
	u.Local7d = b7d
	if len(u.Windows) == 0 {
		u.Note = "Exact 5h/weekly % in native agy (Ctrl+O → /usage)"
	}
	return u
}

func scanAgyLocalUsage(now time.Time) (b5h, b7d core.LocalUsageBucket) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	brainRoot := filepath.Join(home, ".gemini", "antigravity-cli", "brain")
	entries, err := os.ReadDir(brainRoot)
	if err != nil {
		return
	}
	cutoff7d := now.Add(-7 * 24 * time.Hour)
	cutoff5h := now.Add(-5 * time.Hour)
	inNeedle := []byte(`"input_tokens"`)
	outNeedle := []byte(`"output_tokens"`)

	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		tp := filepath.Join(brainRoot, e.Name(), ".system_generated", "logs", "transcript.jsonl")
		info, err := os.Stat(tp)
		if err != nil || info.ModTime().Before(cutoff7d) {
			continue
		}
		f, err := os.Open(tp)
		if err != nil {
			continue
		}
		br := bufio.NewReaderSize(f, 64*1024)
		saw7d := false
		saw5h := false
		for {
			line, readErr := br.ReadBytes('\n')
			if len(line) > 0 && (bytes.Contains(line, inNeedle) || bytes.Contains(line, outNeedle)) {
				var rec struct {
					CreatedAt       string `json:"created_at"`
					InputTokens     int64  `json:"input_tokens"`
					OutputTokens    int64  `json:"output_tokens"`
					CacheReadTokens int64  `json:"cache_read_tokens"`
				}
				if json.Unmarshal(line, &rec) == nil && (rec.InputTokens > 0 || rec.OutputTokens > 0 || rec.CacheReadTokens > 0) {
					ts, err := time.Parse(time.RFC3339Nano, rec.CreatedAt)
					if err != nil {
						ts = info.ModTime()
					}
					if !ts.Before(cutoff7d) {
						b7d.InputTokens += rec.InputTokens
						b7d.OutputTokens += rec.OutputTokens
						b7d.CacheTokens += rec.CacheReadTokens
						b7d.Messages++
						saw7d = true
						if !ts.Before(cutoff5h) {
							b5h.InputTokens += rec.InputTokens
							b5h.OutputTokens += rec.OutputTokens
							b5h.CacheTokens += rec.CacheReadTokens
							b5h.Messages++
							saw5h = true
						}
					}
				}
			}
			if readErr != nil {
				break
			}
		}
		_ = f.Close()
		if saw7d {
			b7d.Sessions++
		}
		if saw5h {
			b5h.Sessions++
		}
	}
	return b5h, b7d
}

func readFileTail(path string, size, maxBytes int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if size > maxBytes {
		if _, err := f.Seek(size-maxBytes, io.SeekStart); err != nil {
			return nil
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return nil
	}
	return b
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func truncateSimple(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	if maxLen <= 1 {
		return s[:maxLen]
	}
	return s[:maxLen-1] + "…"
}
