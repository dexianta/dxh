package core

import (
	"fmt"
	"strings"
)

// IsFiveHour reports whether w is a provider's 5-hour usage window.
func (w UsageWindow) IsFiveHour() bool {
	low := strings.ToLower(strings.TrimSpace(w.Label))
	return low == "5h" || (w.WindowMins > 0 && w.WindowMins <= 360 && !strings.Contains(low, " "))
}

// IsWeekly reports whether w is a provider's weekly usage window.
func (w UsageWindow) IsWeekly() bool {
	low := strings.ToLower(strings.TrimSpace(w.Label))
	return low == "weekly" || low == "7d" || (w.WindowMins >= 9000 && w.WindowMins <= 11520 && !strings.Contains(low, " "))
}

// TotalTokens returns all tokens recorded on this day (input + output + cache).
func (d DailyTokenUsage) TotalTokens() int64 {
	return d.InputTokens + d.OutputTokens + d.CacheTokens
}

// DirectTokens returns non-cached tokens recorded on this day (input + output).
func (d DailyTokenUsage) DirectTokens() int64 {
	return d.InputTokens + d.OutputTokens
}

// CompactTokens formats a token count briefly: 950, 12k, 3.4M, 1.2B.
func CompactTokens(n int64) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.1fB", float64(n)/1_000_000_000)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.0fk", float64(n)/1_000)
	default:
		return fmt.Sprintf("%d", n)
	}
}
