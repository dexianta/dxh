// Package cron parses schedules and works out when they run next. It knows nothing of jobs.
//
// A schedule is one or more entries (separated by ';' or newlines), where each entry is a
// standard 5-field cron expression, a macro (@daily), an interval (@every 30m, every 2h) or
// a one-shot time (2026-12-26 18:00, at 2026-12-26T18:00:00Z).
package cron

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// MinInterval is the shortest interval `every` accepts.
const MinInterval = time.Minute

// MaxSchedulesPerJob caps how many combined schedules one cron entry may carry.
const MaxSchedulesPerJob = 24

// maxSearchDays bounds the search for the next match. 29 February on a given weekday can be 40
// years away (it skips 2100); only impossible dates like 31 February run to the end.
const maxSearchDays = 41 * 366

type kind int

const (
	kindCron kind = iota + 1
	kindEvery
	kindOnce
	kindMulti
)

// Schedule is a parsed schedule. The zero value never runs.
type Schedule struct {
	kind  kind
	parts []Schedule // kindMulti: 2+ sub-schedules; Next returns the earliest across all parts

	// kindCron: the allowed values of each field as bits.
	minute, hour, dom, month, dow uint64
	// Fields written with a leading '*' (cron's own rule, so */2 counts too). They decide how
	// day-of-month and day-of-week combine, and how a daylight-saving change is handled.
	minuteStar, hourStar, domStar, dowStar bool

	every time.Duration // kindEvery

	// kindOnce: an instant, or a wall time in the job's timezone when zoned is false.
	at    time.Time
	zoned bool
}

type field struct {
	name     string
	min, max int
	names    map[string]int
}

var (
	monthNames = map[string]int{"JAN": 1, "FEB": 2, "MAR": 3, "APR": 4, "MAY": 5, "JUN": 6,
		"JUL": 7, "AUG": 8, "SEP": 9, "OCT": 10, "NOV": 11, "DEC": 12}
	dayNames = map[string]int{"SUN": 0, "MON": 1, "TUE": 2, "WED": 3, "THU": 4, "FRI": 5, "SAT": 6}

	minuteField = field{name: "minute", max: 59}
	hourField   = field{name: "hour", max: 23}
	domField    = field{name: "day of month", min: 1, max: 31}
	monthField  = field{name: "month", min: 1, max: 12, names: monthNames}
	dowField    = field{name: "day of week", max: 7, names: dayNames}

	macros = map[string]string{
		"@hourly":   "0 * * * *",
		"@daily":    "0 0 * * *",
		"@midnight": "0 0 * * *",
		"@weekly":   "0 0 * * 0",
		"@monthly":  "0 0 1 * *",
		"@yearly":   "0 0 1 1 *",
		"@annually": "0 0 1 1 *",
	}

	zonedLayouts = []string{time.RFC3339, "2006-01-02T15:04Z07:00"}
	wallLayouts  = []string{"2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02T15:04:05"}
)

// SplitSchedules splits a single or multi-schedule expression on ';' or newlines, trimming
// whitespace and skipping empty segments.
func SplitSchedules(expr string) []string {
	var parts []string
	for _, chunk := range strings.FieldsFunc(expr, func(r rune) bool {
		return r == ';' || r == '\n' || r == '\r'
	}) {
		if s := strings.TrimSpace(chunk); s != "" {
			parts = append(parts, s)
		}
	}
	return parts
}

// Canonicalize normalizes whitespace and joins multi-schedule entries with "; ".
func Canonicalize(expr string) string {
	parts := SplitSchedules(expr)
	if len(parts) == 0 {
		return strings.TrimSpace(expr)
	}
	if len(parts) == 1 {
		return parts[0]
	}
	return strings.Join(parts, "; ")
}

// Parse reads a single schedule or multiple schedules separated by ';' or newlines.
func Parse(expr string) (Schedule, error) {
	parts := SplitSchedules(expr)
	if len(parts) == 0 {
		return Schedule{}, errors.New("schedule is empty")
	}
	if len(parts) == 1 {
		return parseSingle(parts[0])
	}
	if len(parts) > MaxSchedulesPerJob {
		return Schedule{}, fmt.Errorf("too many schedules in one job (%d; max %d)", len(parts), MaxSchedulesPerJob)
	}
	parsed := make([]Schedule, len(parts))
	for i, part := range parts {
		s, err := parseSingle(part)
		if err != nil {
			return Schedule{}, fmt.Errorf("schedule %d (%q): %w", i+1, part, err)
		}
		parsed[i] = s
	}
	return Schedule{kind: kindMulti, parts: parsed}, nil
}

func parseSingle(expr string) (Schedule, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return Schedule{}, errors.New("schedule is empty")
	}
	low := strings.ToLower(expr)
	fields := strings.Fields(expr)
	switch first := strings.ToLower(fields[0]); {
	case first == "@every" || first == "every":
		return parseEvery(strings.Join(fields[1:], ""))
	case first == "at" || first == "@at":
		return parseOnce(strings.Join(fields[1:], " "))
	case strings.HasPrefix(first, "@"):
		std, ok := macros[low]
		if !ok {
			return Schedule{}, fmt.Errorf("unknown schedule %q (expected @hourly, @daily, @weekly, @monthly, @yearly or @every <duration>)", expr)
		}
		return parseFields(strings.Fields(std))
	case looksLikeDate(first):
		return parseOnce(strings.Join(fields, " "))
	}
	if len(fields) != 5 {
		return Schedule{}, fmt.Errorf("schedule %q needs 5 fields (minute hour day month weekday), a macro like @daily, \"every 30m\", or a time like \"2026-01-31 09:00\"", expr)
	}
	return parseFields(fields)
}

func looksLikeDate(s string) bool {
	return len(s) >= 10 && s[4] == '-' && s[7] == '-' && s[0] >= '0' && s[0] <= '9'
}

func parseEvery(s string) (Schedule, error) {
	d, err := parseDuration(strings.ToLower(s))
	if err != nil {
		return Schedule{}, fmt.Errorf("bad interval %q (a duration like 30m, 2h or 1d)", s)
	}
	if d < MinInterval {
		return Schedule{}, fmt.Errorf("interval %q is too short (at least 1m)", s)
	}
	return Schedule{kind: kindEvery, every: d}, nil
}

// parseDuration is time.ParseDuration plus leading days ("1d", "1d12h").
func parseDuration(s string) (time.Duration, error) {
	days, rest, ok := strings.Cut(s, "d")
	if !ok {
		return time.ParseDuration(s)
	}
	n, err := strconv.ParseUint(days, 10, 16)
	if err != nil {
		return 0, err
	}
	d := time.Duration(n) * 24 * time.Hour
	if rest == "" {
		return d, nil
	}
	more, err := time.ParseDuration(rest)
	if err != nil || more < 0 {
		return 0, errors.New("bad duration")
	}
	return d + more, nil
}

func parseOnce(s string) (Schedule, error) {
	up := strings.ToUpper(s) // RFC 3339 allows a lower-case t and z
	for _, layout := range zonedLayouts {
		if t, err := time.Parse(layout, up); err == nil {
			return Schedule{kind: kindOnce, at: t, zoned: true}, nil
		}
	}
	for _, layout := range wallLayouts {
		if t, err := time.Parse(layout, up); err == nil {
			return Schedule{kind: kindOnce, at: t}, nil
		}
	}
	return Schedule{}, fmt.Errorf("bad time %q (expected \"2026-01-31 09:00\" or RFC 3339)", s)
}

func parseFields(f []string) (Schedule, error) {
	s := Schedule{kind: kindCron}
	for i, p := range []struct {
		f    field
		bits *uint64
		star *bool
	}{
		{minuteField, &s.minute, &s.minuteStar}, {hourField, &s.hour, &s.hourStar},
		{domField, &s.dom, &s.domStar}, {monthField, &s.month, new(bool)}, {dowField, &s.dow, &s.dowStar},
	} {
		bits, err := p.f.parse(f[i])
		if err != nil {
			return Schedule{}, err
		}
		*p.bits, *p.star = bits, strings.HasPrefix(f[i], "*")
	}
	if s.dow&(1<<7) != 0 { // 7 is Sunday too
		s.dow = s.dow&^(1<<7) | 1
	}
	return s, nil
}

func (f field) parse(s string) (uint64, error) {
	var bits uint64
	for _, part := range strings.Split(s, ",") {
		b, err := f.parsePart(part)
		if err != nil {
			return 0, fmt.Errorf("bad %s %q: %w", f.name, s, err)
		}
		bits |= b
	}
	return bits, nil
}

// parsePart reads one item of a list: *, a, a-b, each with an optional /step.
func (f field) parsePart(s string) (uint64, error) {
	rng, stepText, hasStep := strings.Cut(s, "/")
	step := 1
	if hasStep {
		n, ok := number(stepText)
		if !ok || n < 1 {
			return 0, fmt.Errorf("step %q must be a positive number", stepText)
		}
		step = n
	}
	var lo, hi int
	if rng == "*" {
		lo, hi = f.min, f.max
		if hi == 7 { // a week has 7 days, though Sunday has two numbers
			hi = 6
		}
	} else {
		from, to, isRange := strings.Cut(rng, "-")
		var err error
		if lo, err = f.value(from); err != nil {
			return 0, err
		}
		switch {
		case isRange:
			if hi, err = f.value(to); err != nil {
				return 0, err
			}
			if f.max == 7 && hi == 0 && lo > 0 { // FRI-SUN
				hi = 7
			}
			if hi < lo {
				return 0, fmt.Errorf("range %q runs backwards", rng)
			}
		case hasStep:
			return 0, fmt.Errorf("a step needs * or a range, as in %d-%d/%d", lo, f.max, step)
		default:
			hi = lo
		}
	}
	var bits uint64
	for v := lo; v <= hi; v += step {
		bits |= 1 << v
	}
	return bits, nil
}

func (f field) value(s string) (int, error) {
	if v, ok := f.names[strings.ToUpper(s)]; ok {
		return v, nil
	}
	v, ok := number(s)
	if !ok {
		return 0, fmt.Errorf("%q is not a value", s)
	}
	if v < f.min || v > f.max {
		return 0, fmt.Errorf("%d is out of range %d-%d", v, f.min, f.max)
	}
	return v, nil
}

// number reads plain digits: strconv.Atoi alone would take a sign.
func number(s string) (int, bool) {
	if s == "" || len(s) > 4 || strings.Trim(s, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

// OneShot reports whether the schedule is a single point in time.
// Multi-schedule entries return false so every configured time runs until none remain.
func (s Schedule) OneShot() bool { return s.kind == kindOnce }

// AllOneShot reports whether every entry in the schedule is a one-shot timestamp.
func (s Schedule) AllOneShot() bool {
	if s.kind == kindOnce {
		return true
	}
	if s.kind != kindMulti || len(s.parts) == 0 {
		return false
	}
	for _, p := range s.parts {
		if !p.AllOneShot() {
			return false
		}
	}
	return true
}

// Interval is the period of an `every` schedule, or 0.
func (s Schedule) Interval() time.Duration { return s.every }

// Next returns the first time after `after` the schedule runs, with wall times read in loc (nil
// means time.Local). ok is false when it never runs again.
//
// Where clocks change, a job at fixed hours still runs once: a time skipped in spring runs as
// much later as the clocks moved, and one repeated in autumn runs the first time only. A job
// with a wildcard hour follows real time instead.
func (s Schedule) Next(after time.Time, loc *time.Location) (next time.Time, ok bool) {
	return s.NextFrom(after, after, loc)
}

// NextFrom is Next with a stable origin for interval parts. Reuse the same
// anchor across calls so one part firing cannot reset another part's clock.
// A zero anchor starts the intervals at after.
func (s Schedule) NextFrom(after, anchor time.Time, loc *time.Location) (time.Time, bool) {
	if loc == nil {
		loc = time.Local
	}
	switch s.kind {
	case kindEvery:
		if anchor.IsZero() {
			anchor = after
		}
		if after.Before(anchor) {
			return anchor.Add(s.every).In(loc), true
		}
		return after.Add(s.every - after.Sub(anchor)%s.every).In(loc), true
	case kindOnce:
		at := s.at
		if !s.zoned {
			at = resolve(at, loc)[0]
		}
		return at.In(loc), at.After(after)
	case kindCron:
		return s.nextCron(after, loc)
	case kindMulti:
		var earliest time.Time
		var found bool
		for _, p := range s.parts {
			t, pok := p.NextFrom(after, anchor, loc)
			if pok && (!found || t.Before(earliest)) {
				earliest, found = t, true
			}
		}
		return earliest, found
	}
	return time.Time{}, false
}

func (s Schedule) nextCron(after time.Time, loc *time.Location) (time.Time, bool) {
	y, mon, d := after.In(loc).Date()
	// A day early: a run moved out of a spring gap can cross midnight.
	day := time.Date(y, mon, d-1, 0, 0, 0, 0, time.UTC)
	for range maxSearchDays {
		if s.matchesDay(day) {
			if t, ok := s.firstOnDay(day, after, loc); ok {
				return t, true
			}
		}
		day = day.AddDate(0, 0, 1)
	}
	return time.Time{}, false
}

// matchesDay applies cron's day rule: with both day fields restricted, either may match.
func (s Schedule) matchesDay(day time.Time) bool {
	if s.month&(1<<int(day.Month())) == 0 {
		return false
	}
	dom, dow := s.dom&(1<<day.Day()) != 0, s.dow&(1<<int(day.Weekday())) != 0
	if s.domStar || s.dowStar {
		return dom && dow
	}
	return dom || dow
}

// firstOnDay returns the earliest run after `after` among day's matching wall times.
func (s Schedule) firstOnDay(day, after time.Time, loc *time.Location) (first time.Time, ok bool) {
	for h := range 24 {
		if s.hour&(1<<h) == 0 {
			continue
		}
		for m := range 60 {
			if s.minute&(1<<m) == 0 {
				continue
			}
			wall := day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute)
			runs := resolve(wall, loc)
			if s.hourStar {
				if !sameWall(runs[0], wall) {
					continue // skipped by the clocks; the hours around it run
				}
			} else {
				runs = runs[:1]
			}
			for _, t := range runs {
				if t.After(after) && (!ok || t.Before(first)) {
					first, ok = t, true
				}
			}
		}
	}
	return first, ok
}

// resolve returns the instants at which clocks in loc read wall (given as a UTC time), earliest
// first: two when the clocks went back over it. For a time the clocks skipped, it returns the
// one instant as much later as they moved. time.Date promises neither.
func resolve(wall time.Time, loc *time.Location) []time.Time {
	at := func(near time.Time) time.Time { // wall, by the offset in force near then
		_, offset := near.In(loc).Zone()
		return wall.Add(-time.Duration(offset) * time.Second).In(loc)
	}
	before, later := at(wall.Add(-24*time.Hour)), at(wall.Add(24*time.Hour))
	okBefore, okLater := sameWall(before, wall), sameWall(later, wall)
	switch {
	case okBefore && okLater && !before.Equal(later):
		return []time.Time{before, later}
	case okLater && !okBefore:
		return []time.Time{later}
	default:
		return []time.Time{before}
	}
}

func sameWall(t, wall time.Time) bool {
	y, mon, d := t.Date()
	wy, wmon, wd := wall.Date()
	return y == wy && mon == wmon && d == wd && t.Hour() == wall.Hour() && t.Minute() == wall.Minute() && t.Second() == wall.Second()
}
