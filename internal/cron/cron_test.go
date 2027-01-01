package cron

import (
	"testing"
	"time"
)

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Skipf("no timezone data: %v", err)
	}
	return loc
}

func TestNext(t *testing.T) {
	const layout = "2006-01-02 15:04:05"
	for _, tc := range []struct {
		expr, after string
		want        []string // successive runs; none: it never runs
	}{
		{"* * * * *", "2026-03-10 10:00:30", []string{"2026-03-10 10:01:00", "2026-03-10 10:02:00"}},
		{"0 9 * * *", "2026-03-10 09:00:00", []string{"2026-03-11 09:00:00"}}, // strictly after
		{"0 9 * * *", "2026-03-10 08:59:59", []string{"2026-03-10 09:00:00"}},
		{"*/15 * * * *", "2026-03-10 10:46:00", []string{"2026-03-10 11:00:00", "2026-03-10 11:15:00"}},
		{"0-30/10 8 * * *", "2026-03-10 08:05:00", []string{"2026-03-10 08:10:00", "2026-03-10 08:20:00", "2026-03-10 08:30:00", "2026-03-11 08:00:00"}},
		{"5,10-12,50 0 * * *", "2026-03-10 00:05:00", []string{"2026-03-10 00:10:00", "2026-03-10 00:11:00", "2026-03-10 00:12:00", "2026-03-10 00:50:00"}},
		{"0 9 * * 1-5", "2026-03-13 09:00:00", []string{"2026-03-16 09:00:00"}}, // Friday to Monday
		{"0 9 * * mon-FRI", "2026-03-13 09:00:00", []string{"2026-03-16 09:00:00"}},
		{"0 0 * * 0", "2026-03-10 00:00:00", []string{"2026-03-15 00:00:00"}},
		{"0 0 * * 7", "2026-03-10 00:00:00", []string{"2026-03-15 00:00:00"}},
		{"0 0 * * SUN", "2026-03-10 00:00:00", []string{"2026-03-15 00:00:00"}},
		{"0 0 * * 5-7", "2026-03-10 00:00:00", []string{"2026-03-13 00:00:00", "2026-03-14 00:00:00", "2026-03-15 00:00:00", "2026-03-20 00:00:00"}},
		{"0 0 * * FRI-SUN", "2026-03-14 00:00:00", []string{"2026-03-15 00:00:00"}},
		{"0 0 * * */2", "2026-03-10 00:00:00", []string{"2026-03-12 00:00:00", "2026-03-14 00:00:00", "2026-03-15 00:00:00"}},
		{"0 0 1 JAN,jul *", "2026-03-10 00:00:00", []string{"2026-07-01 00:00:00", "2027-01-01 00:00:00"}},
		// Both days restricted: either matches.
		{"0 0 13 * 5", "2026-03-10 00:00:00", []string{"2026-03-13 00:00:00", "2026-03-20 00:00:00", "2026-03-27 00:00:00", "2026-04-03 00:00:00", "2026-04-10 00:00:00", "2026-04-13 00:00:00"}},
		// A leading * leaves a day field unrestricted, step or not: both must match.
		{"0 0 */2 * 1", "2026-03-01 00:00:00", []string{"2026-03-09 00:00:00", "2026-03-23 00:00:00"}},
		// Leap years, over 2100 too, and dates that never come.
		{"0 0 29 2 *", "2026-01-01 00:00:00", []string{"2028-02-29 00:00:00", "2032-02-29 00:00:00"}},
		{"0 0 29 2 *", "2096-03-01 00:00:00", []string{"2104-02-29 00:00:00"}},
		{"0 0 31 * *", "2026-03-31 00:00:00", []string{"2026-05-31 00:00:00"}},
		{"0 0 31 2 *", "2026-01-01 00:00:00", nil},
		{"0 0 31 4,6 *", "2026-01-01 00:00:00", nil},

		{"@hourly", "2026-12-31 23:30:00", []string{"2027-01-01 00:00:00"}},
		{"@daily", "2026-03-10 10:00:00", []string{"2026-03-11 00:00:00"}},
		{"@midnight", "2026-03-10 10:00:00", []string{"2026-03-11 00:00:00"}},
		{"@Weekly", "2026-03-10 10:00:00", []string{"2026-03-15 00:00:00"}},
		{"@monthly", "2026-03-10 10:00:00", []string{"2026-04-01 00:00:00"}},
		{"@yearly", "2026-03-10 10:00:00", []string{"2027-01-01 00:00:00"}},
		{"@annually", "2026-03-10 10:00:00", []string{"2027-01-01 00:00:00"}},

		{"@every 90m", "2026-03-10 10:00:05", []string{"2026-03-10 11:30:05", "2026-03-10 13:00:05"}},
		{"every 1d", "2026-03-10 10:00:00", []string{"2026-03-11 10:00:00"}},
		{"Every 1h 30m", "2026-03-10 10:00:00", []string{"2026-03-10 11:30:00"}},

		{"2026-03-10 18:00", "2026-03-10 10:00:00", []string{"2026-03-10 18:00:00", ""}},
		{"at 2026-03-10 18:00", "2026-03-10 10:00:00", []string{"2026-03-10 18:00:00"}},
		{"At 2026-03-10T18:00:00+02:00", "2026-03-10 10:00:00", []string{"2026-03-10 16:00:00", ""}},
		{"2026-03-10T18:00:00Z", "2026-03-10 18:00:00", nil}, // not after

		// Multi-schedule expressions: earliest upcoming run across all sub-schedules wins.
		{"0 9 * * *; 30 14 * * *; 15 19 * * *", "2026-03-10 08:00:00", []string{
			"2026-03-10 09:00:00", "2026-03-10 14:30:00", "2026-03-10 19:15:00", "2026-03-11 09:00:00",
		}},
		{"0 9 * * 1-5\n0 11 * * 0,6", "2026-03-13 10:00:00", []string{
			"2026-03-14 11:00:00", "2026-03-15 11:00:00", "2026-03-16 09:00:00",
		}},
		// Multiple one-shot timestamps run each time in order, then stop.
		{"2026-03-10 09:00; 2026-03-10 18:00", "2026-03-10 08:00:00", []string{
			"2026-03-10 09:00:00", "2026-03-10 18:00:00", "",
		}},
	} {
		s, err := Parse(tc.expr)
		if err != nil {
			t.Errorf("Parse(%q): %v", tc.expr, err)
			continue
		}
		after, err := time.ParseInLocation(layout, tc.after, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		if len(tc.want) == 0 {
			tc.want = []string{""}
		}
		for _, want := range tc.want {
			got, ok := s.Next(after, time.UTC)
			text := ""
			if ok {
				text = got.Format(layout)
			}
			if text != want {
				t.Errorf("%q after %s = %q, want %q", tc.expr, after.Format(layout), text, want)
				break
			}
			after = got
		}
	}
}

// TestNextAcrossClockChanges: New York springs forward at 02:00 on 2026-03-08 and falls back at
// 02:00 on 2026-11-01. Fixed hours run exactly once a day; wildcard hours follow real time.
func TestNextAcrossClockChanges(t *testing.T) {
	ny := zone(t, "America/New_York")
	for _, tc := range []struct {
		expr, after string
		want        []string
	}{
		{"30 2 * * *", "2026-03-07T02:30:00-05:00", []string{"2026-03-08T03:30:00-04:00", "2026-03-09T02:30:00-04:00"}},
		{"0 9 * * *", "2026-03-07T09:00:00-05:00", []string{"2026-03-08T09:00:00-04:00"}},
		{"30 * * * *", "2026-03-08T01:00:00-05:00", []string{"2026-03-08T01:30:00-05:00", "2026-03-08T03:30:00-04:00"}},
		{"30 1 * * *", "2026-10-31T01:30:00-04:00", []string{"2026-11-01T01:30:00-04:00", "2026-11-02T01:30:00-05:00"}},
		{"30 * * * *", "2026-11-01T01:00:00-04:00", []string{"2026-11-01T01:30:00-04:00", "2026-11-01T01:30:00-05:00", "2026-11-01T02:30:00-05:00"}},
		{"*/30 * * * *", "2026-11-01T01:30:00-04:00", []string{"2026-11-01T01:00:00-05:00", "2026-11-01T01:30:00-05:00", "2026-11-01T02:00:00-05:00"}},
		{"@every 24h", "2026-03-07T12:00:00-05:00", []string{"2026-03-08T13:00:00-04:00"}},
		{"2026-03-08 02:30", "2026-03-07T00:00:00-05:00", []string{"2026-03-08T03:30:00-04:00"}},
		{"2026-11-01 01:30", "2026-10-31T00:00:00-04:00", []string{"2026-11-01T01:30:00-04:00"}},
		{"2026-07-01 09:00", "2026-03-07T00:00:00-05:00", []string{"2026-07-01T09:00:00-04:00"}},
	} {
		s, err := Parse(tc.expr)
		if err != nil {
			t.Fatal(err)
		}
		after, err := time.Parse(time.RFC3339, tc.after)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range tc.want {
			got, ok := s.Next(after, ny)
			if !ok || got.Format(time.RFC3339) != want {
				t.Errorf("%q after %s = %s, want %s", tc.expr, after.In(ny).Format(time.RFC3339), got.Format(time.RFC3339), want)
				break
			}
			after = got
		}
	}

	// Clocks that change at midnight, and a location far from UTC.
	sp := zone(t, "America/Sao_Paulo")
	s, _ := Parse("0 0 * * *")
	got, _ := s.Next(time.Date(2018, 11, 3, 12, 0, 0, 0, sp), sp)
	if want := "2018-11-04T01:00:00-02:00"; got.Format(time.RFC3339) != want {
		t.Errorf("midnight skipped in Sao Paulo: %s, want %s", got.Format(time.RFC3339), want)
	}
	tokyo := zone(t, "Asia/Tokyo")
	s, _ = Parse("0 9 * * *")
	got, _ = s.Next(time.Date(2026, 3, 10, 1, 0, 0, 0, time.UTC), tokyo)
	if want := "2026-03-11T00:00:00Z"; got.UTC().Format(time.RFC3339) != want {
		t.Errorf("09:00 in Tokyo = %s, want %s", got.UTC().Format(time.RFC3339), want)
	}
}

func TestParseRejects(t *testing.T) {
	for _, expr := range []string{
		"", "  ", "* * * *", "* * * * * *", "60 * * * *", "* 24 * * *", "* * 0 * *", "* * 32 * *",
		"* * * 0 *", "* * * 13 *", "* * * * 8", "-1 * * * *", "+1 * * * *", "a * * * *", "5-1 * * * *",
		"*/0 * * * *", "*/x * * * *", "5/15 * * * *", "1,,2 * * * *", "1- * * * *", "* * * MON *", "* * * * JAN",
		"@fortnightly", "@every", "@every 30s", "every soon", "every -5m", "every 1d-5m",
		"2026-02-30 09:00", "2026-13-01 09:00", "at tomorrow", "at", "2026-03-10",
		";", "; ;", "0 9 * * *; not a schedule",
	} {
		if s, err := Parse(expr); err == nil {
			t.Errorf("Parse(%q) accepted: %+v", expr, s)
		}
	}
	if _, ok := (Schedule{}).Next(time.Now(), nil); ok {
		t.Error("the zero schedule runs")
	}
}

func TestScheduleKind(t *testing.T) {
	for expr, want := range map[string]struct {
		once    bool
		allOnce bool
		every   time.Duration
	}{
		"0 9 * * *":                          {},
		"every 30m":                          {every: 30 * time.Minute},
		"2026-03-10 18:00":                   {once: true, allOnce: true},
		"0 9 * * *; 30 14 * * *; 0 19 * * *": {},
		"2026-03-10 09:00; 2026-03-10 18:00": {once: false, allOnce: true},
	} {
		s, err := Parse(expr)
		if err != nil || s.OneShot() != want.once || s.AllOneShot() != want.allOnce || s.Interval() != want.every {
			t.Errorf("%q: once %v allOnce %v every %v err %v", expr, s.OneShot(), s.AllOneShot(), s.Interval(), err)
		}
	}
	if got := Canonicalize(" 0 9 * * *\n30 14 * * * ; 0 19 * * * ; "); got != "0 9 * * *; 30 14 * * *; 0 19 * * *" {
		t.Errorf("Canonicalize = %q", got)
	}
}

func TestDescribe(t *testing.T) {
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	for expr, want := range map[string]string{
		"0 9 * * 1-5":               "Weekdays at 09:00",
		"0 9 * * MON-FRI":           "Weekdays at 09:00",
		"0 10 * * 0,6":              "Weekends at 10:00",
		"30 8 * * *":                "Daily at 08:30",
		"0 9,17 * * *":              "Daily at 09:00, 17:00",
		"0 9 * * 1":                 "Mondays at 09:00",
		"0 9 * * 0,1,3":             "Mon, Wed, Sun at 09:00",
		"* * * * *":                 "Every minute",
		"*/15 * * * *":              "Every 15m",
		"*/7 * * * *":               "*/7 * * * *", // starts over each hour
		"*/10 9-17 * * 1-5":         "Weekdays, every 10m from 09:00 to 17:59",
		"0 9-17 * * 1-5":            "Weekdays, hourly from 09:00 to 17:00",
		"0 */2 * * *":               "Every 2h",
		"15 */6 * * *":              "Daily at 00:15, 06:15, 12:15, 18:15",
		"5 * * * *":                 "Hourly at :05",
		"0 0 1 * *":                 "Monthly on day 1 at 00:00",
		"0 6 1,15 * *":              "Monthly on days 1, 15 at 06:00",
		"0 6 1 1,7 *":               "On day 1 in Jan, Jul at 06:00",
		"0 0 25 12 *":               "Yearly on Dec 25 at 00:00",
		"0 0 13 * 5":                "On day 13 or Fridays at 00:00",
		"@hourly":                   "Hourly",
		"@daily":                    "Daily at 00:00",
		"@weekly":                   "Sundays at 00:00",
		"@every 30m":                "Every 30m",
		"every 90m":                 "Every 1h30m",
		"every 120m":                "Every 2h",
		"every 24h":                 "Every 1d",
		"2026-12-26 18:00":          "Once on Dec 26 18:00",
		"at 2027-01-02 08:05":       "Once on Jan 2, 2027 08:05",
		"2026-12-26T18:00:00Z":      "Once on Dec 26 18:00 UTC",
		"2026-12-26T18:00:00+02:00":         "Once on Dec 26 18:00 +02:00",
		"0 9 * * *; 30 14 * * *; 0 19 * * *": "Daily at 09:00, 14:30, 19:00",
		"0 9 * * 1-5; 30 14 * * 1-5; 15 19 * * 1-5": "Weekdays at 09:00, 14:30, 19:15",
		"0 9 * * 1-5; 0 11 * * 0,6":         "Weekdays at 09:00 · Weekends at 11:00",
		"not a schedule":                    "not a schedule",
	} {
		if got := describe(expr, now); got != want {
			t.Errorf("Describe(%q) = %q, want %q", expr, got, want)
		}
	}
	if got := Describe("@daily"); got != "Daily at 00:00" {
		t.Errorf("Describe = %q", got)
	}
}

func TestIntervalSurvivesWallClockRun(t *testing.T) {
	s, err := Parse("every 7m; 5 9 * * *")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC)
	after := start
	for _, minutes := range []time.Duration{5, 7, 14} {
		got, ok := s.NextFrom(after, start, time.UTC)
		if !ok || !got.Equal(start.Add(minutes*time.Minute)) {
			t.Fatalf("got %v, want +%dm", got, minutes)
		}
		after = got
	}
}
