package cron

import (
	"testing"
	"time"
)

func TestParseNatural(t *testing.T) {
	cases := []struct {
		name      string
		in        string
		wantSched string
		wantTZ    string
		wantMatch bool
		wantText  string // substring expected in Prompt
	}{
		{
			name:      "dexian barcelona daily",
			in:        "check each day at 6pm Barcelona time, of that days agent activity on Microset, and check if there's something to improve",
			wantSched: "0 18 * * *",
			wantTZ:    "Europe/Madrid",
			wantMatch: true,
			wantText:  "agent activity on Microset",
		},
		{
			name:      "leading daily schedule stripped cleanly",
			in:        "every day at 9am check CI and report failures",
			wantSched: "0 9 * * *",
			wantMatch: true,
			wantText:  "check CI and report failures",
		},
		{
			name:      "trailing weekdays and iana timezone",
			in:        "Review open PRs and flag blockers weekdays at 8:30am Europe/London",
			wantSched: "30 8 * * 1-5",
			wantTZ:    "Europe/London",
			wantMatch: true,
			wantText:  "Review open PRs and flag blockers",
		},
		{
			name:      "interval every 30 minutes",
			in:        "every 30 minutes check the deploy queue",
			wantSched: "every 30m",
			wantMatch: true,
			wantText:  "check the deploy queue",
		},
		{
			name:      "interval every 2 hours",
			in:        "Poll staging health every 2 hours",
			wantSched: "every 2h",
			wantMatch: true,
			wantText:  "Poll staging health",
		},
		{
			name:      "specific weekday and 24h time",
			in:        "every Monday and Friday at 17:15 New York time summarize metrics",
			wantSched: "15 17 * * 1,5",
			wantTZ:    "America/New_York",
			wantMatch: true,
			wantText:  "summarize metrics",
		},
		{
			name:      "explicit leading 5-field cron",
			in:        "0 9 * * 1-5 Check nightly test logs",
			wantSched: "0 9 * * 1-5",
			wantMatch: true,
			wantText:  "Check nightly test logs",
		},
		{
			name:      "leading macro",
			in:        "@daily summarize open topics",
			wantSched: "@daily",
			wantMatch: true,
			wantText:  "summarize open topics",
		},
		{
			name:      "leading one-shot timestamp",
			in:        "2026-12-28 18:00 Draft release notes",
			wantSched: "2026-12-28 18:00",
			wantMatch: true,
			wantText:  "Draft release notes",
		},
		{
			name:      "plain prompt without schedule keeps full text",
			in:        "audit Microset database queries for slow joins",
			wantSched: "",
			wantMatch: false,
			wantText:  "audit Microset database queries for slow joins",
		},
		{
			name:      "casual short words not misread as timezone",
			in:        "every day at 10am review la mesa notes and et cetera est cet ist",
			wantSched: "0 10 * * *",
			wantTZ:    "",
			wantMatch: true,
			wantText:  "review la mesa notes",
		},
		{
			name:      "uppercase timezone abbreviation matches",
			in:        "every Mon, Wed, Fri at 9am EST triage support tickets",
			wantSched: "0 9 * * 1,3,5",
			wantTZ:    "America/New_York",
			wantMatch: true,
			wantText:  "triage support tickets",
		},
		{
			name:      "bare short prose words not misread as weekdays",
			in:        "check why the worker sat idle under the sun",
			wantSched: "",
			wantTZ:    "",
			wantMatch: false,
			wantText:  "check why the worker sat idle under the sun",
		},
		{
			name:      "multiple times per day with mixed minutes",
			in:        "daily at 9am, 2:30pm and 7pm Barcelona time check Microset agent activity",
			wantSched: "0 9 * * *; 30 14 * * *; 0 19 * * *",
			wantTZ:    "Europe/Madrid",
			wantMatch: true,
			wantText:  "check Microset agent activity",
		},
		{
			name:      "multiple 24h times on weekdays",
			in:        "weekdays at 09:00, 14:30, 19:15 check agent queues",
			wantSched: "0 9 * * 1-5; 30 14 * * 1-5; 15 19 * * 1-5",
			wantMatch: true,
			wantText:  "check agent queues",
		},
		{
			name:      "three times a day natural phrase",
			in:        "3 times a day check Microset agent health",
			wantSched: "0 9 * * *; 0 14 * * *; 0 19 * * *",
			wantMatch: true,
			wantText:  "check Microset agent health",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseNatural(tc.in)
			if got.Matched != tc.wantMatch {
				t.Fatalf("Matched=%v want %v (draft=%+v)", got.Matched, tc.wantMatch, got)
			}
			if got.Schedule != tc.wantSched {
				t.Fatalf("Schedule=%q want %q (draft=%+v)", got.Schedule, tc.wantSched, got)
			}
			if got.Timezone != tc.wantTZ {
				t.Fatalf("Timezone=%q want %q (draft=%+v)", got.Timezone, tc.wantTZ, got)
			}
			if got.Schedule != "" {
				if _, err := Parse(got.Schedule); err != nil {
					t.Fatalf("produced invalid cron %q: %v", got.Schedule, err)
				}
				if got.ScheduleDesc == "" {
					t.Fatalf("expected non-empty ScheduleDesc for %q", got.Schedule)
				}
			}
			if got.Timezone != "" {
				if _, err := time.LoadLocation(got.Timezone); err != nil {
					t.Fatalf("produced invalid timezone %q: %v", got.Timezone, err)
				}
			}
			if tc.wantText != "" && !containsString(got.Prompt, tc.wantText) {
				t.Fatalf("Prompt=%q does not contain %q", got.Prompt, tc.wantText)
			}
			if got.Name == "" {
				t.Fatalf("expected non-empty suggested Name for %q", tc.in)
			}
			if tc.name == "dexian barcelona daily" && (containsString(got.Name, "6pm") || containsString(got.Name, "each day")) {
				t.Fatalf("suggested Name %q should describe task rather than schedule words", got.Name)
			}
		})
	}
}

func containsString(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexString(s, sub) >= 0)
}

func indexString(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
