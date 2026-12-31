package discover

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// FetchAllUsage gathers live rate-limit / weekly quota windows and 5h/7d local activity
// across all three harnesses concurrently, merging any persisted live stream snapshots.
func FetchAllUsage(ctx context.Context, persisted map[core.Harness]core.ProviderUsage) map[core.Harness]core.ProviderUsage {
	uCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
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
	if !HarnessInstalled(h) {
		// Don't start a CLI that isn't there; say so in the /usage panel instead.
		return core.ProviderUsage{Harness: h, Note: string(h) + " isn't installed on this machine", UpdatedAt: time.Now()}
	}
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
		prev, seen := byLabel[w.Label]
		if !seen {
			order = append(order, w.Label)
		} else if !w.HasPercent && prev.HasPercent &&
			(w.ResetsAt.IsZero() || prev.ResetsAt.IsZero() || absDuration(w.ResetsAt.Sub(prev.ResetsAt)) < 10*time.Minute) {
			// A status-only update for the same window (Claude's rate_limit_event while far
			// from a limit) must not blank the percentage the usage probe measured.
			w.UsedPercent, w.HasPercent = prev.UsedPercent, true
			if w.ResetsAt.IsZero() {
				w.ResetsAt = prev.ResetsAt
			}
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
		// Put primary windows (e.g. "5h", "Weekly") before named/prefixed extra pools
		// (e.g. "3P 5h", "3P Weekly"), sorting shorter windows first within each tier.
		ei := strings.Contains(out[i].Label, " ")
		ej := strings.Contains(out[j].Label, " ")
		if ei != ej {
			return !ei
		}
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

	// Run local 14d transcript scan concurrently with the live app-server RPC probe.
	type codexLocalRes struct {
		b5h, b7d core.LocalUsageBucket
		daily    []core.DailyTokenUsage
		fallback core.ProviderUsage
	}
	localCh := make(chan codexLocalRes, 1)
	go func() {
		b5h, b7d, daily, fb := scanCodexLocalUsage(now)
		localCh <- codexLocalRes{b5h: b5h, b7d: b7d, daily: daily, fallback: fb}
	}()

	// 1. Live official RPC: codex app-server account/rateLimits/read.
	// Use standalone stdio:// directly instead of `app-server proxy` so an idle/unreachable
	// desktop daemon socket never burns 2.5s of our budget before falling back.
	bin := resolveBin("codex")
	rpcCtx, cancel := context.WithTimeout(ctx, 4500*time.Millisecond)
	raw, err := rpcOneShot(rpcCtx, bin, []string{"app-server", "--listen", "stdio://"}, []any{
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

	local := <-localCh
	u.Local5h = local.b5h
	u.Local7d = local.b7d
	u.Daily = local.daily
	if len(u.Windows) == 0 && len(local.fallback.Windows) > 0 {
		u.Windows = local.fallback.Windows
		if u.Plan == "" {
			u.Plan = local.fallback.Plan
		}
		if u.ExtraCredits == "" {
			u.ExtraCredits = local.fallback.ExtraCredits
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
		u.Note = "Codex limits unavailable (" + core.Truncate(err.Error(), 40) + ")"
	}
	return u
}

var codexTokenCountNeedle = []byte(`"token_count"`)

func scanCodexLocalUsage(now time.Time) (b5h, b7d core.LocalUsageBucket, daily []core.DailyTokenUsage, fallback core.ProviderUsage) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	return scanCodexLocalUsageIn(filepath.Join(home, ".codex", "sessions"), now, codexUsageCache, true)
}

func scanCodexLocalUsageIn(root string, now time.Time, cache *usageCache, persist bool) (b5h, b7d core.LocalUsageBucket, daily []core.DailyTokenUsage, fallback core.ProviderUsage) {
	if cache == nil {
		cache = &usageCache{files: make(map[string]*usageFile)}
	}
	firstDay, _, _ := usageDailyWindow(now)
	files := make(map[string]os.FileInfo)
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.ModTime().Before(firstDay) {
			return nil
		}
		files[path] = info
		return nil
	})
	res := cache.collect(files, now, parseCodexUsageLine, false, persist)
	if len(res.latestRateLim) > 0 {
		if parsed, ok := ParseCodexRateLimitsJSON(res.latestRateLim); ok {
			fallback = parsed
		}
	}
	return res.b5h, res.b7d, res.daily, fallback
}

func parseCodexUsageLine(line []byte, f *usageFile, fileMod, now, firstDay time.Time, cutoff7d int64) {
	if !bytes.Contains(line, codexTokenCountNeedle) {
		return
	}
	var ev struct {
		Timestamp string `json:"timestamp"`
		Payload   struct {
			Type string `json:"type"`
			Info *struct {
				Total *struct {
					Input  int64 `json:"input_tokens"`
					Output int64 `json:"output_tokens"`
					Cached int64 `json:"cached_input_tokens"`
				} `json:"total_token_usage"`
				Last *struct {
					Input  int64 `json:"input_tokens"`
					Output int64 `json:"output_tokens"`
					Cached int64 `json:"cached_input_tokens"`
				} `json:"last_token_usage"`
			} `json:"info"`
			RateLimits json.RawMessage `json:"rate_limits"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &ev) != nil || ev.Payload.Type != "token_count" {
		return
	}
	if len(ev.Payload.RateLimits) > 0 && string(ev.Payload.RateLimits) != "null" {
		f.lastRateLimits = append(f.lastRateLimits[:0], ev.Payload.RateLimits...)
	}
	if ev.Payload.Info == nil {
		return
	}

	var rawIn, dOut, dCache int64
	if tot := ev.Payload.Info.Total; tot != nil {
		cur := [3]int64{tot.Input, tot.Output, tot.Cached}
		if f.hasCodexPrev {
			if cur == f.codexPrev {
				// Duplicate token_count event with identical cumulative total: skip.
				return
			}
			if cur[0] >= f.codexPrev[0] && cur[1] >= f.codexPrev[1] && cur[2] >= f.codexPrev[2] {
				rawIn = cur[0] - f.codexPrev[0]
				dOut = cur[1] - f.codexPrev[1]
				dCache = cur[2] - f.codexPrev[2]
			} else if lst := ev.Payload.Info.Last; lst != nil {
				rawIn, dOut, dCache = lst.Input, lst.Output, lst.Cached
			} else {
				rawIn, dOut, dCache = cur[0], cur[1], cur[2]
			}
		} else {
			rawIn, dOut, dCache = cur[0], cur[1], cur[2]
		}
		f.codexPrev = cur
		f.hasCodexPrev = true
	} else if lst := ev.Payload.Info.Last; lst != nil {
		rawIn, dOut, dCache = lst.Input, lst.Output, lst.Cached
	} else {
		return
	}

	// OpenAI/Codex input_tokens already includes cached_input_tokens; separate them so
	// InputTokens + OutputTokens + CacheTokens equals total_tokens without double-counting.
	uncachedIn := rawIn - dCache
	if uncachedIn < 0 {
		uncachedIn = 0
	}
	if uncachedIn == 0 && dOut == 0 && dCache == 0 {
		return
	}
	ts, err := time.Parse(time.RFC3339Nano, ev.Timestamp)
	if err != nil {
		ts = fileMod
	}
	f.record(ts, uncachedIn, dOut, dCache, true, cutoff7d, firstDay)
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

func fetchClaudeUsage(ctx context.Context, cached core.ProviderUsage) core.ProviderUsage {
	now := time.Now()
	u := core.ProviderUsage{
		Harness:   core.HarnessClaude,
		Plan:      cached.Plan,
		Windows:   MergeUsageWindows(cached.Windows, nil, now),
		UpdatedAt: now,
	}

	type claudeLocalRes struct {
		b5h, b7d core.LocalUsageBucket
		daily    []core.DailyTokenUsage
	}
	localCh := make(chan claudeLocalRes, 1)
	go func() {
		b5h, b7d, daily := scanClaudeLocalUsage(now)
		localCh <- claudeLocalRes{b5h: b5h, b7d: b7d, daily: daily}
	}()

	pu, probed := maybeProbeClaudePlanUsage(ctx, now)
	local := <-localCh
	u.Local5h = local.b5h
	u.Local7d = local.b7d
	u.Daily = local.daily

	if probed {
		u.Windows = MergeUsageWindows(u.Windows, pu.windows, now)
		if pu.plan != "" {
			u.Plan = pu.plan
		}
		u.Source = "claude usage"
		return u
	}
	if len(u.Windows) > 0 {
		if cached.Source == "claude usage" {
			u.Source = cached.Source
		} else {
			u.Source = "claude stream"
		}
	} else {
		u.Source = "local logs"
		u.Note = "Live 5h/7d % updates during Claude turns (or Ctrl+O → /usage)"
	}
	return u
}

func scanClaudeLocalUsage(now time.Time) (b5h, b7d core.LocalUsageBucket, daily []core.DailyTokenUsage) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	return scanClaudeLocalUsageDailyIn(filepath.Join(home, ".claude", "projects"), now, claudeUsageCache, true)
}

var (
	usageNeedle     = []byte(`"usage"`)
	assistantNeedle = []byte(`"assistant"`)
	costStateNeedle = []byte(`"cost-state"`)
)

func scanClaudeLocalUsageIn(root string, now time.Time) (b5h, b7d core.LocalUsageBucket) {
	b5h, b7d, _ = scanClaudeLocalUsageDailyIn(root, now, claudeUsageCache, false)
	return b5h, b7d
}

func scanClaudeLocalUsageDailyIn(root string, now time.Time, cache *usageCache, persist bool) (b5h, b7d core.LocalUsageBucket, daily []core.DailyTokenUsage) {
	if cache == nil {
		cache = &usageCache{files: make(map[string]*usageFile)}
	}
	firstDay, _, _ := usageDailyWindow(now)
	files := make(map[string]os.FileInfo)
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.ModTime().Before(firstDay) {
			return nil
		}
		files[path] = info
		return nil
	})
	res := cache.collect(files, now, parseClaudeUsageLine, true, persist)
	return res.b5h, res.b7d, res.daily
}

func parseClaudeUsageLine(line []byte, f *usageFile, fileMod, now, firstDay time.Time, cutoff7d int64) {
	isCost := bytes.Contains(line, costStateNeedle)
	isAsst := bytes.Contains(line, usageNeedle) && bytes.Contains(line, assistantNeedle)
	if !isCost && !isAsst {
		return
	}
	var rec struct {
		Type         string  `json:"type"`
		Timestamp    string  `json:"timestamp"`
		TotalCostUSD float64 `json:"totalCostUSD"`
		Message      *struct {
			ID    string `json:"id"`
			Usage *struct {
				InputTokens         int64 `json:"input_tokens"`
				OutputTokens        int64 `json:"output_tokens"`
				CacheReadTokens     int64 `json:"cache_read_input_tokens"`
				CacheCreationTokens int64 `json:"cache_creation_input_tokens"`
			} `json:"usage"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &rec) != nil {
		return
	}
	ts, err := time.Parse(time.RFC3339Nano, rec.Timestamp)
	if err != nil {
		if rec.Type == "cost-state" {
			ts = fileMod
		} else {
			ts = now
		}
	}
	if rec.Type == "cost-state" {
		f.recordCost(ts, rec.TotalCostUSD, firstDay)
	}
	if rec.Type == "assistant" && rec.Message != nil && rec.Message.Usage != nil {
		u := rec.Message.Usage
		in, out, cache := u.InputTokens, u.OutputTokens, u.CacheReadTokens+u.CacheCreationTokens
		// Claude writes one JSONL row per content block (thinking/text/tool_use) sharing
		// the same message.id and usage. Deduplicate by message.id when present.
		if mid := rec.Message.ID; mid != "" {
			if f.seenMsgs == nil {
				f.seenMsgs = make(map[string]usageTuple)
			}
			if prev, seen := f.seenMsgs[mid]; seen {
				dIn := max(int64(0), in-prev.In)
				dOut := max(int64(0), out-prev.Out)
				dCache := max(int64(0), cache-prev.CacheToks)
				if dIn == 0 && dOut == 0 && dCache == 0 {
					return
				}
				f.seenMsgs[mid] = usageTuple{
					In:        max(prev.In, in),
					Out:       max(prev.Out, out),
					CacheToks: max(prev.CacheToks, cache),
				}
				f.record(ts, dIn, dOut, dCache, false, cutoff7d, firstDay)
				return
			}
			f.seenMsgs[mid] = usageTuple{In: in, Out: out, CacheToks: cache}
			f.seenOrder = append(f.seenOrder, mid)
		}
		f.record(ts, in, out, cache, true, cutoff7d, firstDay)
	}
}

// --- Agy usage ---

type agyUsageBucketWire struct {
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	Window            string  `json:"window"`
	RemainingFraction float64 `json:"remaining_fraction"`
	ResetTime         string  `json:"reset_time"`
}

type agyUsageGroupWire struct {
	Name    string               `json:"name"`
	Buckets []agyUsageBucketWire `json:"buckets"`
}

func agyWindowMinutes(win string) int {
	low := strings.ToLower(strings.TrimSpace(win))
	switch low {
	case "weekly", "7d":
		return 10080
	case "daily", "24h":
		return 1440
	}
	if strings.HasSuffix(low, "h") {
		if h, err := strconv.Atoi(strings.TrimSuffix(low, "h")); err == nil && h > 0 {
			return h * 60
		}
	}
	if strings.HasSuffix(low, "m") {
		if m, err := strconv.Atoi(strings.TrimSuffix(low, "m")); err == nil && m > 0 {
			return m
		}
	}
	return 0
}

func agyGroupPrefix(name string, buckets []agyUsageBucketWire) string {
	low := strings.ToLower(strings.TrimSpace(name))
	if strings.Contains(low, "claude") || strings.Contains(low, "gpt") {
		return "3P"
	}
	for _, b := range buckets {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(b.ID)), "3p-") {
			return "3P"
		}
	}
	fields := strings.Fields(strings.TrimSpace(name))
	if len(fields) == 0 {
		return "Other"
	}
	p := fields[0]
	if len(p) > 6 {
		p = p[:6]
	}
	return p
}

// ParseAgyUsageJSON parses the JSON output of `agy usage --json` into a ProviderUsage snapshot.
func ParseAgyUsageJSON(raw []byte) (core.ProviderUsage, bool) {
	trimmed := bytes.TrimSpace(raw)
	if idx := bytes.IndexByte(trimmed, '{'); idx > 0 {
		trimmed = trimmed[idx:]
	}
	if len(trimmed) == 0 {
		return core.ProviderUsage{}, false
	}
	var env struct {
		Status  string `json:"status"`
		Command *struct {
			Name string `json:"name"`
			Data *struct {
				Groups []agyUsageGroupWire `json:"groups"`
			} `json:"data"`
		} `json:"command"`
		Groups []agyUsageGroupWire `json:"groups"`
	}
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return core.ProviderUsage{}, false
	}
	var groups []agyUsageGroupWire
	if env.Command != nil && env.Command.Data != nil && len(env.Command.Data.Groups) > 0 {
		groups = env.Command.Data.Groups
	} else if len(env.Groups) > 0 {
		groups = env.Groups
	}
	if len(groups) == 0 {
		return core.ProviderUsage{}, false
	}

	// Pick the primary model group (Gemini Models when present, otherwise the first group).
	primaryIdx := 0
	for i, g := range groups {
		if strings.Contains(strings.ToLower(g.Name), "gemini") {
			primaryIdx = i
			break
		}
	}

	now := time.Now()
	u := core.ProviderUsage{
		Harness:   core.HarnessAgy,
		UpdatedAt: now,
		Source:    "agy usage",
	}
	for i, g := range groups {
		prefix := ""
		if i != primaryIdx {
			prefix = agyGroupPrefix(g.Name, g.Buckets)
		}
		for _, b := range g.Buckets {
			mins := agyWindowMinutes(b.Window)
			if mins == 0 {
				lowName := strings.ToLower(b.Name)
				switch {
				case strings.Contains(lowName, "weekly"):
					mins = 10080
				case strings.Contains(lowName, "five hour") || strings.Contains(lowName, "5-hour") || strings.Contains(lowName, "5h"):
					mins = 300
				case strings.Contains(lowName, "daily") || strings.Contains(lowName, "24h"):
					mins = 1440
				}
			}
			lbl := FormatWindowDurationLabel(mins)
			if prefix != "" {
				lbl = prefix + " " + lbl
			}
			rem := b.RemainingFraction
			if rem < 0 {
				rem = 0
			}
			if rem > 1 {
				rem = 1
			}
			usedPct := (1.0 - rem) * 100.0
			status := "allowed"
			if rem <= 0 {
				status = "rejected"
			}
			var resetsAt time.Time
			if rt := strings.TrimSpace(b.ResetTime); rt != "" {
				if parsed, err := time.Parse(time.RFC3339Nano, rt); err == nil && parsed.Unix() > 0 {
					resetsAt = parsed
				}
			}
			u.Windows = append(u.Windows, core.UsageWindow{
				Label:       lbl,
				WindowMins:  mins,
				UsedPercent: usedPct,
				HasPercent:  true,
				Status:      status,
				ResetsAt:    resetsAt,
			})
		}
	}
	if len(u.Windows) == 0 {
		return core.ProviderUsage{}, false
	}
	u.Windows = MergeUsageWindows(nil, u.Windows, now)
	return u, true
}

func fetchAgyUsage(ctx context.Context, cached core.ProviderUsage) core.ProviderUsage {
	now := time.Now()
	u := core.ProviderUsage{
		Harness:   core.HarnessAgy,
		Plan:      cached.Plan,
		UpdatedAt: now,
		Source:    "local logs",
	}

	// Run local 14d transcript scan concurrently with `agy usage --json`.
	type agyLocalRes struct {
		b5h, b7d core.LocalUsageBucket
		daily    []core.DailyTokenUsage
	}
	localCh := make(chan agyLocalRes, 1)
	go func() {
		b5h, b7d, daily := scanAgyLocalUsage(now)
		localCh <- agyLocalRes{b5h: b5h, b7d: b7d, daily: daily}
	}()

	// 1. Live official CLI: `agy usage --json`.
	bin := resolveBin("agy")
	cliCtx, cancel := context.WithTimeout(ctx, 5500*time.Millisecond)
	cmd := harnessCmd(cliCtx, bin, "usage", "--json")
	cmd.Stderr = io.Discard
	out, err := cmd.Output()
	cancel()
	if err == nil {
		if parsed, ok := ParseAgyUsageJSON(out); ok {
			u = parsed
			if u.Plan == "" {
				u.Plan = cached.Plan
			}
		}
	}

	local := <-localCh
	u.Local5h = local.b5h
	u.Local7d = local.b7d
	u.Daily = local.daily
	if len(u.Windows) == 0 && len(cached.Windows) > 0 {
		u.Windows = MergeUsageWindows(cached.Windows, nil, now)
		u.Source = "cached"
	}
	if len(u.Windows) == 0 {
		if err != nil && !isMissingBinaryErr(err) {
			u.Note = "Agy limits unavailable (" + core.Truncate(err.Error(), 40) + ")"
		} else {
			u.Note = "Exact 5h/weekly % in native agy (Ctrl+O → /usage)"
		}
	}
	return u
}

func scanAgyLocalUsage(now time.Time) (b5h, b7d core.LocalUsageBucket, daily []core.DailyTokenUsage) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	return scanAgyLocalUsageDailyIn(filepath.Join(home, ".gemini", "antigravity-cli", "brain"), now, agyUsageCache, true)
}

var (
	agyInTokensNeedle  = []byte(`"input_tokens"`)
	agyOutTokensNeedle = []byte(`"output_tokens"`)
)

func scanAgyLocalUsageIn(brainRoot string, now time.Time) (b5h, b7d core.LocalUsageBucket) {
	b5h, b7d, _ = scanAgyLocalUsageDailyIn(brainRoot, now, agyUsageCache, false)
	return b5h, b7d
}

func scanAgyLocalUsageDailyIn(brainRoot string, now time.Time, cache *usageCache, persist bool) (b5h, b7d core.LocalUsageBucket, daily []core.DailyTokenUsage) {
	if cache == nil {
		cache = &usageCache{files: make(map[string]*usageFile)}
	}
	entries, err := os.ReadDir(brainRoot)
	if err != nil {
		return
	}
	firstDay, _, _ := usageDailyWindow(now)
	files := make(map[string]os.FileInfo)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		tp := filepath.Join(brainRoot, e.Name(), ".system_generated", "logs", "transcript.jsonl")
		info, err := os.Stat(tp)
		if err != nil || info.ModTime().Before(firstDay) {
			continue
		}
		files[tp] = info
	}
	res := cache.collect(files, now, parseAgyUsageLine, false, persist)
	return res.b5h, res.b7d, res.daily
}

func parseAgyUsageLine(line []byte, f *usageFile, fileMod, _, firstDay time.Time, cutoff7d int64) {
	if !bytes.Contains(line, agyInTokensNeedle) && !bytes.Contains(line, agyOutTokensNeedle) {
		return
	}
	var rec struct {
		CreatedAt       string `json:"created_at"`
		InputTokens     int64  `json:"input_tokens"`
		OutputTokens    int64  `json:"output_tokens"`
		CacheReadTokens int64  `json:"cache_read_tokens"`
	}
	if json.Unmarshal(line, &rec) != nil || (rec.InputTokens <= 0 && rec.OutputTokens <= 0 && rec.CacheReadTokens <= 0) {
		return
	}
	ts, err := time.Parse(time.RFC3339Nano, rec.CreatedAt)
	if err != nil {
		ts = fileMod
	}
	f.record(ts, rec.InputTokens, rec.OutputTokens, rec.CacheReadTokens, true, cutoff7d, firstDay)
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

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}
