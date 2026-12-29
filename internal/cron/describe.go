package cron

import (
	"fmt"
	"math/bits"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Describe returns a short human-readable form of a schedule ("Weekdays at 09:00"). What has no
// crisp form, or doesn't parse, comes back as written.
func Describe(expr string) string { return describe(expr, time.Now()) }

func describe(expr string, now time.Time) string {
	expr = strings.TrimSpace(expr)
	s, err := Parse(expr)
	if err != nil {
		return expr
	}
	switch s.kind {
	case kindMulti:
		return describeMulti(expr, s.parts, now)
	case kindEvery:
		return "Every " + shortDuration(s.every)
	case kindOnce:
		layout := "Jan 2 15:04"
		if s.at.Year() != now.Year() {
			layout = "Jan 2, 2006 15:04"
		}
		out := "Once on " + s.at.Format(layout)
		if s.zoned { // the job's timezone doesn't apply
			if _, offset := s.at.Zone(); offset == 0 {
				out += " UTC"
			} else {
				out += s.at.Format(" -07:00")
			}
		}
		return out
	}
	days, okDays := s.describeDays()
	at, okTime := s.describeTime()
	if !okDays || !okTime {
		return expr
	}
	switch {
	case strings.HasPrefix(at, "at "):
		return days + " " + at
	case days == "Daily":
		return strings.ToUpper(at[:1]) + at[1:]
	default:
		return days + ", " + at
	}
}

func describeMulti(expr string, parts []Schedule, now time.Time) string {
	// If every entry shares the exact same day filter and specifies explicit HH:MM clock times,
	// merge them into one clean phrase like "Daily at 09:00, 14:30, 19:00".
	if merged, ok := describeMergedClockTimes(parts); ok {
		return merged
	}
	rawParts := SplitSchedules(expr)
	if len(rawParts) != len(parts) {
		return expr
	}
	descs := make([]string, len(rawParts))
	for i, raw := range rawParts {
		descs[i] = describe(raw, now)
	}
	return strings.Join(descs, " · ")
}

func describeMergedClockTimes(parts []Schedule) (string, bool) {
	if len(parts) < 2 {
		return "", false
	}
	first := parts[0]
	if first.kind != kindCron {
		return "", false
	}
	days, ok := first.describeDays()
	if !ok {
		return "", false
	}
	var minsOfDay []int
	seen := make(map[int]bool)
	for _, p := range parts {
		if p.kind != kindCron {
			return "", false
		}
		if p.dom != first.dom || p.month != first.month || p.dow != first.dow || p.domStar != first.domStar || p.dowStar != first.dowStar {
			return "", false
		}
		minutes, hours := values(p.minute), values(p.hour)
		if len(minutes) == 0 || len(hours) == 0 || len(minutes) > 4 || len(hours) > 6 || len(hours) == 24 || len(minutes) == 60 {
			return "", false
		}
		for _, h := range hours {
			for _, m := range minutes {
				t := h*60 + m
				if !seen[t] {
					seen[t] = true
					minsOfDay = append(minsOfDay, t)
				}
			}
		}
	}
	if len(minsOfDay) == 0 || len(minsOfDay) > 8 {
		return "", false
	}
	slices.Sort(minsOfDay)
	formatted := make([]string, len(minsOfDay))
	for i, t := range minsOfDay {
		formatted[i] = fmt.Sprintf("%02d:%02d", t/60, t%60)
	}
	return days + " at " + strings.Join(formatted, ", "), true
}

// describeTime returns "at 09:00" or a repetition such as "every 15m", "hourly at :05".
func (s Schedule) describeTime() (string, bool) {
	minutes, hours := values(s.minute), values(s.hour)
	allHours := len(hours) == 24
	if len(minutes) == 1 {
		m := minutes[0]
		if allHours {
			if m == 0 {
				return "hourly", true
			}
			return fmt.Sprintf("hourly at :%02d", m), true
		}
		if len(hours) <= 4 {
			times := make([]string, len(hours))
			for i, h := range hours {
				times[i] = fmt.Sprintf("%02d:%02d", h, m)
			}
			return "at " + strings.Join(times, ", "), true
		}
		if step, whole := evenStep(hours, 24); whole {
			if m == 0 {
				return fmt.Sprintf("every %dh", step), true
			}
			return fmt.Sprintf("every %dh at :%02d", step, m), true
		}
		if step, ok := constantStep(hours); ok && step == 1 {
			return fmt.Sprintf("hourly from %02d:%02d to %02d:%02d", hours[0], m, hours[len(hours)-1], m), true
		}
		return "", false
	}
	step, whole := evenStep(minutes, 60)
	if !whole {
		return "", false
	}
	every := "every minute"
	if step > 1 {
		every = fmt.Sprintf("every %dm", step)
	}
	if allHours {
		return every, true
	}
	if hourStep, ok := constantStep(hours); len(hours) == 1 || ok && hourStep == 1 {
		return fmt.Sprintf("%s from %02d:00 to %02d:59", every, hours[0], hours[len(hours)-1]), true
	}
	return "", false
}

func (s Schedule) describeDays() (string, bool) {
	doms, months, dows := values(s.dom), values(s.month), values(s.dow)
	allDoms, allMonths, allDows := len(doms) == 31, len(months) == 12, len(dows) == 7
	monthList := make([]string, len(months))
	for i, m := range months {
		monthList[i] = time.Month(m).String()[:3]
	}
	inMonths := ""
	if !allMonths {
		if len(months) > 4 {
			return "", false
		}
		inMonths = " in " + strings.Join(monthList, ", ")
	}
	switch {
	case allDoms && allDows:
		return "Daily" + inMonths, true
	case allDoms:
		return dayList(s.dow) + inMonths, true
	case len(doms) > 4:
		return "", false
	case allDows && len(doms) == 1 && len(months) == 1:
		return fmt.Sprintf("Yearly on %s %d", monthList[0], doms[0]), true
	case allDows && allMonths:
		return "Monthly on " + domList(doms), true
	case allDows:
		return "On " + domList(doms) + inMonths, true
	case !s.domStar && !s.dowStar: // either day matches
		return "On " + domList(doms) + " or " + dayList(s.dow) + inMonths, true
	}
	return "", false
}

func domList(doms []int) string {
	text := make([]string, len(doms))
	for i, d := range doms {
		text[i] = strconv.Itoa(d)
	}
	if len(text) == 1 {
		return "day " + text[0]
	}
	return "days " + strings.Join(text, ", ")
}

func dayList(dow uint64) string {
	switch dow {
	case 0b0111110:
		return "Weekdays"
	case 0b1000001:
		return "Weekends"
	}
	days := values(dow)
	if len(days) == 1 {
		return time.Weekday(days[0]).String() + "s"
	}
	if days[0] == 0 { // weeks read from Monday
		days = append(days[1:], 0)
	}
	names := make([]string, len(days))
	for i, d := range days {
		names[i] = time.Weekday(d).String()[:3]
	}
	return strings.Join(names, ", ")
}

func values(set uint64) []int {
	var out []int
	for ; set != 0; set &= set - 1 {
		out = append(out, bits.TrailingZeros64(set))
	}
	return out
}

// constantStep reports the distance between vals when it is always the same.
func constantStep(vals []int) (int, bool) {
	if len(vals) < 2 {
		return 0, false
	}
	step := vals[1] - vals[0]
	for i := 2; i < len(vals); i++ {
		if vals[i]-vals[i-1] != step {
			return 0, false
		}
	}
	return step, true
}

// evenStep is constantStep for values that go round `cycle` evenly from 0, so that "every step"
// is the whole truth: */7 minutes isn't, as it starts over each hour.
func evenStep(vals []int, cycle int) (int, bool) {
	step, ok := constantStep(vals)
	return step, ok && vals[0] == 0 && step*len(vals) == cycle
}

func shortDuration(d time.Duration) string {
	if days := d / (24 * time.Hour); days > 0 && d%(24*time.Hour) == 0 {
		return fmt.Sprintf("%dd", days)
	}
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}
