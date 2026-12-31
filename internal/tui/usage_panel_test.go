package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func seedDailyUsage(now time.Time) map[core.Harness]core.ProviderUsage {
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	firstDay := todayStart.AddDate(0, 0, -(discover.UsageDailyDays - 1))

	makeDaily := func(inScale, outScale, cacheScale int64, costPerDay float64) []core.DailyTokenUsage {
		out := make([]core.DailyTokenUsage, discover.UsageDailyDays)
		for i := range out {
			mult := int64((i%5) + 1)
			if i == discover.UsageDailyDays-1 {
				mult = 4
			}
			out[i] = core.DailyTokenUsage{
				Date:         firstDay.AddDate(0, 0, i).Format("2006-01-02"),
				InputTokens:  inScale * mult,
				OutputTokens: outScale * mult,
				CacheTokens:  cacheScale * mult,
				Messages:     int(mult * 3),
				Sessions:     int(mult),
				CostUSD:      costPerDay * float64(mult),
			}
		}
		return out
	}

	return map[core.Harness]core.ProviderUsage{
		core.HarnessCodex: {
			Harness: core.HarnessCodex,
			Plan:    "prolite",
			Windows: []core.UsageWindow{
				{Label: "Weekly", WindowMins: 10080, UsedPercent: 62, HasPercent: true, ResetsAt: now.Add(5 * 24 * time.Hour)},
			},
			Local5h: core.LocalUsageBucket{InputTokens: 2_000_000, OutputTokens: 200_000, CacheTokens: 85_000_000, Sessions: 3},
			Local7d: core.LocalUsageBucket{InputTokens: 40_000_000, OutputTokens: 5_000_000, CacheTokens: 1_450_000_000, Sessions: 114},
			Daily:   makeDaily(1_200_000, 150_000, 45_000_000, 0),
		},
		core.HarnessClaude: {
			Harness: core.HarnessClaude,
			Plan:    "max",
			Windows: []core.UsageWindow{
				{Label: "5h", WindowMins: 300, UsedPercent: 25, HasPercent: true, ResetsAt: now.Add(2 * time.Hour)},
				{Label: "Weekly", WindowMins: 10080, UsedPercent: 37, HasPercent: true, ResetsAt: now.Add(18 * time.Hour)},
			},
			Local5h: core.LocalUsageBucket{InputTokens: 1_000_000, OutputTokens: 150_000, CacheTokens: 107_000_000, Sessions: 4},
			Local7d: core.LocalUsageBucket{InputTokens: 20_000_000, OutputTokens: 3_000_000, CacheTokens: 750_000_000, Sessions: 27, CostUSD: 142.50},
			Daily:   makeDaily(800_000, 120_000, 55_000_000, 4.25),
		},
		core.HarnessAgy: {
			Harness: core.HarnessAgy,
			Windows: []core.UsageWindow{
				{Label: "5h", WindowMins: 300, UsedPercent: 8, HasPercent: true, ResetsAt: now.Add(45 * time.Minute)},
				{Label: "Weekly", WindowMins: 10080, UsedPercent: 21, HasPercent: true, ResetsAt: now.Add(54 * time.Hour)},
			},
			Local5h: core.LocalUsageBucket{InputTokens: 3_000_000, OutputTokens: 300_000, CacheTokens: 242_000_000, Sessions: 6},
			Local7d: core.LocalUsageBucket{InputTokens: 50_000_000, OutputTokens: 7_000_000, CacheTokens: 2_840_000_000, Sessions: 78},
			Daily:   makeDaily(1_500_000, 200_000, 60_000_000, 0),
		},
	}
}

func TestUsagePanelPersonalTokenChartLayoutsAndControls(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	now := time.Now()
	for _, u := range seedDailyUsage(now) {
		mgr.RecordProviderUsage(u)
	}

	task, err := mgr.CreateTaskWithOptions("chart", core.HarnessCodex, t.TempDir(), "", "")
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	m := newTestModel(mgr)
	m.providerUsage = mgr.ProviderUsageSnapshot()
	m.lastUsageRefresh = now
	m.mode = modeUsage
	m.prevMode = modeChat
	m.activeTaskID = task.ID

	// 1. Wide side-by-side layout (200x40): both Limits and Personal Token Usage fit cleanly.
	m.width = 200
	m.height = 40
	wideView := m.View()
	assertLayoutFits(t, "usage-chart-wide-200x40", wideView, 200, 40)
	plainWide := stripANSI(wideView)
	for _, want := range []string{"Usage & Limits", "Personal Token Usage", "today ", "7d ", "14d ", "avg ", "peak ", "Today", "│", "codex", "claude", "agy"} {
		if !strings.Contains(plainWide, want) {
			t.Fatalf("wide /usage missing %q:\n%s", want, plainWide)
		}
	}

	// 2. Medium stacked layout (120x32) and narrow compact layout (80x24) both fit strictly.
	for _, sz := range [][2]int{{120, 32}, {120, 28}, {80, 24}} {
		m.width = sz[0]
		m.height = sz[1]
		v := m.View()
		assertLayoutFits(t, fmt.Sprintf("usage-chart-%dx%d", sz[0], sz[1]), v, sz[0], sz[1])
		plain := stripANSI(v)
		if !strings.Contains(plain, "Personal Token Usage") {
			t.Fatalf("expected Personal Token Usage at %dx%d:\n%s", sz[0], sz[1], plain)
		}
	}

	// 3. Tab cycles filter: "" -> codex -> claude -> agy -> "".
	m.width = 200
	m.height = 40
	wantFilters := []core.Harness{core.HarnessCodex, core.HarnessClaude, core.HarnessAgy, ""}
	for _, wf := range wantFilters {
		m.Update(tea.KeyMsg{Type: tea.KeyTab})
		if m.usageFilter != wf {
			t.Fatalf("after Tab: usageFilter = %q, want %q", m.usageFilter, wf)
		}
		assertLayoutFits(t, "usage-filter-"+string(wf), m.View(), 200, 40)
	}

	// 4. 'c' toggles direct (in+out) vs total tokens (incl. cache) and updates displayed totals.
	beforeAll := stripANSI(m.View())
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	if !m.usageDirectOnly {
		t.Fatal("expected 'c' to toggle usageDirectOnly=true")
	}
	directView := stripANSI(m.View())
	if !strings.Contains(directView, "in+out") {
		t.Fatalf("expected in+out badge when usageDirectOnly=true:\n%s", directView)
	}
	if directView == beforeAll {
		t.Fatal("expected direct (in+out) view totals to differ from total-with-cache view")
	}
}

func TestUsagePanelCompactBarRoundingAndTight80x24(t *testing.T) {
	if got := compactBarTokens(999_600_000); got != "1.0B" {
		t.Fatalf("compactBarTokens(999.6M) = %q, want 1.0B", got)
	}
	if got := compactBarTokens(999_600); got != "1.0M" {
		t.Fatalf("compactBarTokens(999.6k) = %q, want 1.0M", got)
	}

	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	now := time.Now()
	seeded := seedDailyUsage(now)
	// Add extra windows (like Weekly Fable, 3P 5h, 3P Weekly) to stress tight 80x24 vertical budget.
	cl := seeded[core.HarnessClaude]
	cl.Windows = append(cl.Windows, core.UsageWindow{Label: "Weekly Fable", UsedPercent: 27, HasPercent: true})
	seeded[core.HarnessClaude] = cl
	ag := seeded[core.HarnessAgy]
	ag.Windows = append(ag.Windows,
		core.UsageWindow{Label: "3P 5h", UsedPercent: 0, HasPercent: true},
		core.UsageWindow{Label: "3P Weekly", UsedPercent: 0, HasPercent: true},
	)
	seeded[core.HarnessAgy] = ag
	for _, u := range seeded {
		mgr.RecordProviderUsage(u)
	}

	m := newTestModel(mgr)
	m.providerUsage = mgr.ProviderUsageSnapshot()
	m.lastUsageRefresh = now
	m.mode = modeUsage

	// 80x24 must still render a compact Personal Token Usage sparkline line without overflowing.
	m.width, m.height = 80, 24
	tight := m.View()
	assertLayoutFits(t, "usage-tight-80x24", tight, 80, 24)
	if !strings.Contains(stripANSI(tight), "Personal Token Usage") {
		t.Fatalf("expected Personal Token Usage even on 80x24 with extra windows:\n%s", stripANSI(tight))
	}

	// 190x40 side-by-side must display the token mix breakdown (in/out/cache) on its own line when legend is full.
	m.width, m.height = 190, 40
	wide := stripANSI(m.View())
	if !strings.Contains(wide, "in ") || !strings.Contains(wide, "out ") || !strings.Contains(wide, "Weekly Fable") {
		t.Fatalf("expected mix breakdown and full Weekly Fable label at 190x40:\n%s", wide)
	}
}
