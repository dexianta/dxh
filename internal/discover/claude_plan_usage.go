package discover

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// Claude plan usage (5h / weekly % used, as on Claude Code's /usage screen) comes from the
// claude CLI's `get_usage` control request: stream-json rate_limit_event rows only carry a
// percentage once a limit is close. The probe starts claude with no setting sources and no
// MCP config, so it runs no hooks or MCP servers, makes no model call and writes no
// transcript; it takes well under a second.

// claudeUsageProbeInterval bounds how often dxh starts that probe.
var claudeUsageProbeInterval = 2 * time.Minute

// probeClaudePlanUsage is swapped out in tests.
var probeClaudePlanUsage = runClaudePlanUsageProbe

var claudeProbeState struct {
	sync.Mutex
	last time.Time
}

// claudePlanUsage is what the probe reports.
type claudePlanUsage struct {
	plan    string
	windows []core.UsageWindow
}

// ParseClaudePlanUsage turns a get_usage response (from a live Claude session or the probe)
// into the plan name and usage windows.
func ParseClaudePlanUsage(raw []byte) (plan string, windows []core.UsageWindow, err error) {
	pu, err := parseClaudePlanUsage(raw)
	return pu.plan, pu.windows, err
}

// NoteClaudePlanUsageFresh records that plan usage was just read some other way (a live
// Claude session answered get_usage), so the probe doesn't start a claude process for it.
func NoteClaudePlanUsageFresh(t time.Time) {
	claudeProbeState.Lock()
	claudeProbeState.last = t
	claudeProbeState.Unlock()
}

// maybeProbeClaudePlanUsage runs the probe unless it ran within claudeUsageProbeInterval.
func maybeProbeClaudePlanUsage(ctx context.Context, now time.Time) (claudePlanUsage, bool) {
	claudeProbeState.Lock()
	if !claudeProbeState.last.IsZero() && now.Sub(claudeProbeState.last) < claudeUsageProbeInterval {
		claudeProbeState.Unlock()
		return claudePlanUsage{}, false
	}
	claudeProbeState.last = now
	claudeProbeState.Unlock()
	pu, err := probeClaudePlanUsage(ctx)
	if err != nil || len(pu.windows) == 0 {
		return claudePlanUsage{}, false
	}
	return pu, true
}

func runClaudePlanUsageProbe(ctx context.Context) (claudePlanUsage, error) {
	raw, err := runClaudeControlProbe(ctx, "get_usage")
	if err != nil {
		return claudePlanUsage{}, err
	}
	return parseClaudePlanUsage(raw)
}

// runClaudeControlProbe starts the probe claude (see above), sends one control request of
// the given subtype and returns the response body. Claude Code answers get_usage and
// initialize without a model call.
func runClaudeControlProbe(ctx context.Context, subtype string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	cmd := harnessCmd(ctx, resolveBin("claude"), "-p",
		"--setting-sources", "", "--strict-mcp-config",
		"--input-format", "stream-json", "--output-format", "stream-json", "--verbose")
	cmd.Dir = os.TempDir()
	cmd.WaitDelay = 500 * time.Millisecond
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan struct{})
	defer func() {
		close(done)
		_ = stdin.Close()
		_ = killProcessGroup(cmd)
		cancel()
		_ = cmd.Wait()
	}()
	reqID := "dxh-" + subtype
	req, _ := json.Marshal(map[string]any{"type": "control_request", "request_id": reqID, "request": map[string]any{"subtype": subtype}})
	if _, err := stdin.Write(append(req, '\n')); err != nil {
		return nil, err
	}
	type scanRes struct {
		line []byte
		ok   bool
	}
	lines := make(chan scanRes)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for sc.Scan() {
			cp := append([]byte(nil), sc.Bytes()...)
			select {
			case lines <- scanRes{line: cp, ok: true}:
			case <-done:
				return
			}
		}
	}()
	for {
		var line []byte
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case res, ok := <-lines:
			if !ok || !res.ok {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				return nil, fmt.Errorf("claude %s: no response", subtype)
			}
			line = res.line
		}
		if !strings.Contains(string(line), `"control_response"`) {
			continue
		}
		var env struct {
			Type     string `json:"type"`
			Response struct {
				Subtype   string          `json:"subtype"`
				RequestID string          `json:"request_id"`
				Error     string          `json:"error"`
				Response  json.RawMessage `json:"response"`
			} `json:"response"`
		}
		if json.Unmarshal(line, &env) != nil || env.Type != "control_response" || env.Response.RequestID != reqID {
			continue
		}
		if env.Response.Subtype != "success" {
			return nil, fmt.Errorf("claude %s: %s", subtype, env.Response.Error)
		}
		return env.Response.Response, nil
	}
}

// parseClaudePlanUsage turns a get_usage response into windows: 5h, Weekly, Weekly Opus /
// Sonnet, and per-model weekly limits (e.g. "Weekly Fable").
func parseClaudePlanUsage(raw []byte) (claudePlanUsage, error) {
	var resp struct {
		SubscriptionType    string                     `json:"subscription_type"`
		RateLimitsAvailable bool                       `json:"rate_limits_available"`
		RateLimits          map[string]json.RawMessage `json:"rate_limits"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return claudePlanUsage{}, err
	}
	out := claudePlanUsage{plan: strings.TrimSpace(resp.SubscriptionType)}
	if !resp.RateLimitsAvailable || resp.RateLimits == nil {
		return out, nil
	}
	type limitWire struct {
		Utilization        *float64 `json:"utilization"`
		UtilizationPrecise *float64 `json:"utilization_precise"`
		ResetsAt           string   `json:"resets_at"`
	}
	seen := map[string]bool{}
	add := func(label string, mins int, pct *float64, resets string) {
		if pct == nil || seen[label] {
			return
		}
		w := core.UsageWindow{Label: label, WindowMins: mins, UsedPercent: min(max(*pct, 0), 100), HasPercent: true}
		if t, err := time.Parse(time.RFC3339Nano, resets); err == nil {
			w.ResetsAt = t
		}
		seen[label] = true
		out.windows = append(out.windows, w)
	}
	for _, k := range []struct {
		key, label string
		mins       int
	}{
		{"five_hour", "5h", 300},
		{"seven_day", "Weekly", 10080},
		{"seven_day_opus", "Weekly Opus", 10080},
		{"seven_day_sonnet", "Weekly Sonnet", 10080},
	} {
		var lw *limitWire
		if json.Unmarshal(resp.RateLimits[k.key], &lw) != nil || lw == nil {
			continue
		}
		pct := lw.UtilizationPrecise
		if pct == nil {
			pct = lw.Utilization
		}
		add(k.label, k.mins, pct, lw.ResetsAt)
	}
	var limits []struct {
		Kind           string   `json:"kind"`
		Group          string   `json:"group"`
		Percent        *float64 `json:"percent"`
		PercentPrecise *float64 `json:"percent_precise"`
		ResetsAt       string   `json:"resets_at"`
		Scope          *struct {
			Model *struct {
				DisplayName string `json:"display_name"`
			} `json:"model"`
		} `json:"scope"`
	}
	_ = json.Unmarshal(resp.RateLimits["limits"], &limits)
	for _, l := range limits {
		if l.Kind != "weekly_scoped" || l.Scope == nil || l.Scope.Model == nil || strings.TrimSpace(l.Scope.Model.DisplayName) == "" {
			continue
		}
		pct := l.PercentPrecise
		if pct == nil {
			pct = l.Percent
		}
		add("Weekly "+strings.TrimSpace(l.Scope.Model.DisplayName), 10080, pct, l.ResetsAt)
	}
	return out, nil
}
