package cron

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// NaturalDraft is a best-effort scheduled job prefill extracted from plain-language text
// typed after `/cron` or `/schedule`.
type NaturalDraft struct {
	Name         string `json:"name,omitempty"`
	Schedule     string `json:"schedule,omitempty"`
	ScheduleDesc string `json:"schedule_desc,omitempty"`
	Timezone     string `json:"timezone,omitempty"`
	Prompt       string `json:"prompt"`
	Matched      bool   `json:"matched"`
}

var (
	reLeadingMacro  = regexp.MustCompile(`(?i)^(@(?:hourly|daily|midnight|weekly|monthly|yearly|annually))\b[\s,:-]*(.*)$`)
	reLeadingOneSh  = regexp.MustCompile(`(?i)^(?:at\s+)?(\d{4}-\d{2}-\d{2}(?:[T\s]\d{2}:\d{2}(?::\d{2})?(?:Z|[+-]\d{2}:?\d{2})?))\b[\s,:-]*(.*)$`)
	reNaturalEvery  = regexp.MustCompile(`(?i)\b(?:every|each)\s+(\d+)\s*(m|min|mins|minute|minutes|h|hr|hrs|hour|hours|d|day|days)\b`)
	reEverySimple   = regexp.MustCompile(`(?i)\b(?:every\s+hour|hourly)\b`)
	reEveryWeekday  = regexp.MustCompile(`(?i)\b(?:(?:every|each)\s+weekday|weekdays|mon(?:day)?\s*(?:-|to|through)\s*fri(?:day)?)\b`)
	reEveryWeekend  = regexp.MustCompile(`(?i)\b(?:(?:every|each)\s+weekend|weekends|sat(?:urday)?\s*(?:-|to|and|&)\s*sun(?:day)?)\b`)
	reEveryDay      = regexp.MustCompile(`(?i)\b(?:(?:every|each)\s+(?:day|morning|evening|night)|daily)\b`)
	reTimesPerDay   = regexp.MustCompile(`(?i)\b(?:(twice|two|2|three|3)\s+times\s+(?:a|per)\s+day|(twice)\s+daily)\b`)
	reDayNames      = regexp.MustCompile(`(?i)\b(?:(?:every|each|on)\s+)?((?:(?:sun(?:day)?|mon(?:day)?|tue(?:s(?:day)?)?|wed(?:nesday)?|thu(?:r(?:s(?:day)?)?)?|fri(?:day)?|sat(?:urday)?)s?)(?:\s*(?:,|and|&)\s*(?:sun(?:day)?|mon(?:day)?|tue(?:s(?:day)?)?|wed(?:nesday)?|thu(?:r(?:s(?:day)?)?)?|fri(?:day)?|sat(?:urday)?)s?)*)\b`)
	reTimeOfDay     = regexp.MustCompile(`(?i)(?:\b(?:at|and)\s+|,\s*)?(?:(\bnoon\b|\bmidnight\b)|\b(\d{1,2})(?::(\d{2}))?\s*(a\.?m\.?|p\.?m\.?)\b)|(?:\b(?:at|and)\s+|,\s*)(\d{1,2}):(\d{2})\b`)
	reIANA          = regexp.MustCompile(`\b((?:Africa|America|Antarctica|Arctic|Asia|Atlantic|Australia|Europe|Indian|Pacific)/[A-Za-z0-9_+-]+(?:/[A-Za-z0-9_+-]+)?|UTC|GMT)\b`)
	reCityTZ        *regexp.Regexp
	cityTZMap       map[string]string
	cityTZLowerList []string
)

func init() {
	cityTZMap = map[string]string{
		"barcelona":     "Europe/Madrid",
		"madrid":        "Europe/Madrid",
		"spain":         "Europe/Madrid",
		"paris":         "Europe/Paris",
		"france":        "Europe/Paris",
		"berlin":        "Europe/Berlin",
		"munich":        "Europe/Berlin",
		"frankfurt":     "Europe/Berlin",
		"germany":       "Europe/Berlin",
		"london":        "Europe/London",
		"uk":            "Europe/London",
		"amsterdam":     "Europe/Amsterdam",
		"zurich":        "Europe/Zurich",
		"geneva":        "Europe/Zurich",
		"rome":          "Europe/Rome",
		"milan":         "Europe/Rome",
		"lisbon":        "Europe/Lisbon",
		"dublin":        "Europe/Dublin",
		"stockholm":     "Europe/Stockholm",
		"warsaw":        "Europe/Warsaw",
		"vienna":        "Europe/Vienna",
		"prague":        "Europe/Prague",
		"brussels":      "Europe/Brussels",
		"new york":      "America/New_York",
		"nyc":           "America/New_York",
		"boston":        "America/New_York",
		"toronto":       "America/Toronto",
		"chicago":       "America/Chicago",
		"denver":        "America/Denver",
		"san francisco": "America/Los_Angeles",
		"sf":            "America/Los_Angeles",
		"los angeles":   "America/Los_Angeles",
		"la":            "America/Los_Angeles",
		"seattle":       "America/Los_Angeles",
		"vancouver":     "America/Vancouver",
		"sao paulo":     "America/Sao_Paulo",
		"tokyo":         "Asia/Tokyo",
		"japan":         "Asia/Tokyo",
		"seoul":         "Asia/Seoul",
		"korea":         "Asia/Seoul",
		"shanghai":      "Asia/Shanghai",
		"beijing":       "Asia/Shanghai",
		"china":         "Asia/Shanghai",
		"hong kong":     "Asia/Hong_Kong",
		"singapore":     "Asia/Singapore",
		"taipei":        "Asia/Taipei",
		"sydney":        "Australia/Sydney",
		"melbourne":     "Australia/Melbourne",
		"auckland":      "Pacific/Auckland",
		"mumbai":        "Asia/Kolkata",
		"bangalore":     "Asia/Kolkata",
		"bengaluru":     "Asia/Kolkata",
		"delhi":         "Asia/Kolkata",
		"india":         "Asia/Kolkata",
		"dubai":         "Asia/Dubai",
		"cet":           "Europe/Berlin",
		"cest":          "Europe/Berlin",
		"bst":           "Europe/London",
		"est":           "America/New_York",
		"edt":           "America/New_York",
		"et":            "America/New_York",
		"cst":           "America/Chicago",
		"cdt":           "America/Chicago",
		"mst":           "America/Denver",
		"mdt":           "America/Denver",
		"pst":           "America/Los_Angeles",
		"pdt":           "America/Los_Angeles",
		"pt":            "America/Los_Angeles",
		"jst":           "Asia/Tokyo",
		"kst":           "Asia/Seoul",
		"ist":           "Asia/Kolkata",
	}
	cityTZLowerList = make([]string, 0, len(cityTZMap))
	for k := range cityTZMap {
		cityTZLowerList = append(cityTZLowerList, k)
	}
	// Longest names first so "new york" or "san francisco" beats shorter tokens.
	sort.Slice(cityTZLowerList, func(i, j int) bool {
		if len(cityTZLowerList[i]) != len(cityTZLowerList[j]) {
			return len(cityTZLowerList[i]) > len(cityTZLowerList[j])
		}
		return cityTZLowerList[i] < cityTZLowerList[j]
	})
	quoted := make([]string, len(cityTZLowerList))
	for i, k := range cityTZLowerList {
		quoted[i] = regexp.QuoteMeta(k)
	}
	// Match "<city> time" / "in <city>" / explicit timezone abbreviations so casual words like
	// "la" or "et" don't false-match unless paired with time/tz context or full city name.
	reCityTZ = regexp.MustCompile(`(?i)\b(?:in\s+)?(` + strings.Join(quoted, "|") + `)(?:\s+time(?:zone)?|\s+tz)?\b`)
}

// shortAmbiguousTZ lists short timezone abbreviations that should only count as timezones when
// explicitly accompanied by "time"/"tz" or written in ALL CAPS (e.g. "EST", "CET", "PT", "SF").
// That avoids false positives on normal words like French "est"/"cet"/"la" or German "ist".
var shortAmbiguousTZ = map[string]bool{
	"la": true, "sf": true, "uk": true, "et": true, "pt": true, "nyc": true,
	"cet": true, "cest": true, "bst": true, "est": true, "edt": true,
	"cst": true, "cdt": true, "mst": true, "mdt": true, "pst": true, "pdt": true,
	"jst": true, "kst": true, "ist": true,
}

// ParseNatural extracts a best-effort schedule, timezone, prompt, and short name from a plain
// sentence passed to `/cron <text>`. When no schedule can be recognized, Matched is false and
// Prompt keeps the original text so the user never loses what they typed.
func ParseNatural(raw string) NaturalDraft {
	text := strings.TrimSpace(raw)
	if text == "" {
		return NaturalDraft{}
	}
	draft := NaturalDraft{Prompt: text}

	// 1. Check for a leading explicit 5-field cron expression: "0 18 * * * check logs".
	if fields := strings.Fields(text); len(fields) >= 6 {
		cand := strings.Join(fields[:5], " ")
		if _, err := Parse(cand); err == nil {
			draft.Schedule = cand
			draft.ScheduleDesc = Describe(cand)
			draft.Matched = true
			if rest := trimCronAfterPrefix(text, fields[:5]); rest != "" {
				draft.Prompt = rest
			}
			tz, tzSpan := extractTimezone(draft.Prompt)
			if tz != "" {
				draft.Timezone = tz
				draft.Prompt = stripEdgeSpan(draft.Prompt, tzSpan)
			}
			draft.Name = suggestCronName(stripAllSpans(draft.Prompt, [][2]int{tzSpan}))
			return draft
		}
	}

	// 2. Check for leading @macro or one-shot timestamp ("@daily ...", "2026-12-28 18:00 ...").
	if m := reLeadingMacro.FindStringSubmatch(text); m != nil {
		if _, err := Parse(m[1]); err == nil {
			draft.Schedule = strings.ToLower(m[1])
			draft.ScheduleDesc = Describe(draft.Schedule)
			draft.Matched = true
			if rest := cleanDraftPrompt(m[2]); rest != "" {
				draft.Prompt = rest
			}
			draft.Name = suggestCronName(draft.Prompt)
			return draft
		}
	}
	if m := reLeadingOneSh.FindStringSubmatch(text); m != nil {
		if _, err := Parse(m[1]); err == nil {
			draft.Schedule = m[1]
			draft.ScheduleDesc = Describe(draft.Schedule)
			draft.Matched = true
			if rest := cleanDraftPrompt(m[2]); rest != "" {
				draft.Prompt = rest
			}
			draft.Name = suggestCronName(draft.Prompt)
			return draft
		}
	}

	// 3. Extract optional timezone anywhere in the sentence.
	tz, tzSpan := extractTimezone(text)
	if tz != "" {
		draft.Timezone = tz
	}

	// 4. Try natural interval ("every 30 minutes", "every 2 hours", "hourly").
	if loc := reNaturalEvery.FindStringSubmatchIndex(text); loc != nil {
		num, _ := strconv.Atoi(text[loc[2]:loc[3]])
		unit := strings.ToLower(text[loc[4]:loc[5]])
		var spec string
		switch {
		case strings.HasPrefix(unit, "m") && num >= 1:
			spec = fmt.Sprintf("every %dm", num)
		case strings.HasPrefix(unit, "h") && num >= 1:
			spec = fmt.Sprintf("every %dh", num)
		case strings.HasPrefix(unit, "d") && num == 1:
			spec = "@daily"
		case strings.HasPrefix(unit, "d") && num > 1:
			spec = fmt.Sprintf("every %dh", num*24)
		}
		if spec != "" {
			if _, err := Parse(spec); err == nil {
				draft.Schedule = spec
				draft.ScheduleDesc = Describe(spec)
				draft.Matched = true
				draft.Prompt = stripEdgeSpans(text, [][2]int{{loc[0], loc[1]}, tzSpan})
				draft.Name = suggestCronName(stripAllSpans(text, [][2]int{{loc[0], loc[1]}, tzSpan}))
				return draft
			}
		}
	}
	if loc := reEverySimple.FindStringIndex(text); loc != nil {
		draft.Schedule = "@hourly"
		draft.ScheduleDesc = Describe(draft.Schedule)
		draft.Matched = true
		draft.Prompt = stripEdgeSpans(text, [][2]int{{loc[0], loc[1]}, tzSpan})
		draft.Name = suggestCronName(stripAllSpans(text, [][2]int{{loc[0], loc[1]}, tzSpan}))
		return draft
	}

	// 5. Try time(s)-of-day + cadence ("each day at 6pm", "daily at 9am, 2:30pm and 7pm",
	//    "weekdays at 9am", "3 times a day", "every Monday at 8:30").
	times, timeSpans := extractTimesOfDay(text)
	hasTime := len(times) > 0
	dow, hasCadence, cadenceSpan := extractCadence(text, hasTime)
	timesPerDaySpan := [2]int{-1, -1}
	if !hasTime {
		if loc := reTimesPerDay.FindStringSubmatchIndex(text); loc != nil {
			timesPerDaySpan = [2]int{loc[0], loc[1]}
			word := strings.ToLower(strings.TrimSpace(text[loc[0]:loc[1]]))
			if strings.HasPrefix(word, "3") || strings.HasPrefix(word, "three") {
				times = []wallClock{{9, 0}, {14, 0}, {19, 0}}
			} else {
				times = []wallClock{{9, 0}, {18, 0}}
			}
			hasTime = true
			if !hasCadence {
				dow = "*"
				hasCadence = true
			}
		}
	}

	if hasTime || hasCadence {
		if !hasTime {
			// Default hour when cadence mentions morning/evening/night or plain daily/weekday.
			low := strings.ToLower(text[cadenceSpan[0]:cadenceSpan[1]])
			switch {
			case strings.Contains(low, "evening"):
				times = []wallClock{{18, 0}}
			case strings.Contains(low, "night"):
				times = []wallClock{{21, 0}}
			default:
				times = []wallClock{{9, 0}}
			}
		}
		if dow == "" {
			dow = "*"
		}
		exprs := make([]string, len(times))
		for i, tc := range times {
			exprs[i] = fmt.Sprintf("%d %d * * %s", tc.minute, tc.hour, dow)
		}
		spec := strings.Join(exprs, "; ")
		if _, err := Parse(spec); err == nil {
			draft.Schedule = spec
			draft.ScheduleDesc = Describe(spec)
			draft.Matched = true
			spans := make([][2]int, 0, len(timeSpans)+3)
			spans = append(spans, cadenceSpan, timesPerDaySpan, tzSpan)
			spans = append(spans, timeSpans...)
			draft.Prompt = stripEdgeSpans(text, spans)
			draft.Name = suggestCronName(stripAllSpans(text, spans))
			return draft
		}
	}

	// No schedule found — keep original prompt intact so user can fill schedule in the modal.
	draft.Name = suggestCronName(draft.Prompt)
	return draft
}

func extractTimezone(text string) (string, [2]int) {
	if loc := reIANA.FindStringSubmatchIndex(text); loc != nil {
		cand := text[loc[2]:loc[3]]
		if cand == "GMT" {
			cand = "UTC"
		}
		if _, err := time.LoadLocation(cand); err == nil {
			return cand, [2]int{loc[0], loc[1]}
		}
	}
	for _, loc := range reCityTZ.FindAllStringSubmatchIndex(text, -1) {
		full := text[loc[0]:loc[1]]
		token := text[loc[2]:loc[3]]
		key := strings.ToLower(token)
		if shortAmbiguousTZ[key] {
			hasTimeWord := strings.Contains(strings.ToLower(full), "time") || strings.Contains(strings.ToLower(full), "tz")
			isAllCaps := token == strings.ToUpper(token)
			if !hasTimeWord && !isAllCaps {
				continue
			}
		}
		if iana, ok := cityTZMap[key]; ok {
			if _, err := time.LoadLocation(iana); err == nil {
				return iana, [2]int{loc[0], loc[1]}
			}
		}
	}
	return "", [2]int{-1, -1}
}

type wallClock struct {
	hour   int
	minute int
}

func extractTimesOfDay(text string) ([]wallClock, [][2]int) {
	locs := reTimeOfDay.FindAllStringSubmatchIndex(text, -1)
	if len(locs) == 0 {
		return nil, nil
	}
	var out []wallClock
	var spans [][2]int
	seen := make(map[wallClock]bool)
	for _, loc := range locs {
		var wc wallClock
		var ok bool
		if loc[2] >= 0 {
			if strings.EqualFold(text[loc[2]:loc[3]], "noon") {
				wc, ok = wallClock{12, 0}, true
			} else {
				wc, ok = wallClock{0, 0}, true
			}
		} else if loc[4] >= 0 {
			h, _ := strconv.Atoi(text[loc[4]:loc[5]])
			m := 0
			if loc[6] >= 0 {
				m, _ = strconv.Atoi(text[loc[6]:loc[7]])
			}
			ampm := strings.ToLower(strings.ReplaceAll(text[loc[8]:loc[9]], ".", ""))
			if h >= 1 && h <= 12 && m >= 0 && m <= 59 {
				if ampm == "pm" && h != 12 {
					h += 12
				} else if ampm == "am" && h == 12 {
					h = 0
				}
				wc, ok = wallClock{h, m}, true
			}
		} else if loc[10] >= 0 && loc[12] >= 0 {
			h, _ := strconv.Atoi(text[loc[10]:loc[11]])
			m, _ := strconv.Atoi(text[loc[12]:loc[13]])
			if h >= 0 && h <= 23 && m >= 0 && m <= 59 {
				wc, ok = wallClock{h, m}, true
			}
		}
		if !ok {
			continue
		}
		spans = append(spans, [2]int{loc[0], loc[1]})
		if !seen[wc] {
			seen[wc] = true
			out = append(out, wc)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].hour != out[j].hour {
			return out[i].hour < out[j].hour
		}
		return out[i].minute < out[j].minute
	})
	return out, spans
}

func extractCadence(text string, hasTime bool) (dow string, ok bool, span [2]int) {
	if loc := reEveryWeekday.FindStringIndex(text); loc != nil {
		return "1-5", true, [2]int{loc[0], loc[1]}
	}
	if loc := reEveryWeekend.FindStringIndex(text); loc != nil {
		return "0,6", true, [2]int{loc[0], loc[1]}
	}
	if loc := reEveryDay.FindStringIndex(text); loc != nil {
		return "*", true, [2]int{loc[0], loc[1]}
	}
	for _, loc := range reDayNames.FindAllStringSubmatchIndex(text, -1) {
		full := text[loc[0]:loc[1]]
		list := text[loc[2]:loc[3]]
		days, count, hasFullName := parseDayNameList(list)
		if days == "" {
			continue
		}
		// Short 3-letter words like "sun", "sat", "wed", "mon" appear in ordinary prose
		// ("check the sun", "laptop sat idle"). Accept them only when prefaced by
		// every/each/on, paired with a time of day, or listed with another weekday.
		lowFull := strings.ToLower(full)
		hasPrefix := strings.HasPrefix(lowFull, "every ") || strings.HasPrefix(lowFull, "each ") || strings.HasPrefix(lowFull, "on ")
		if !hasFullName && !hasPrefix && !hasTime && count < 2 {
			continue
		}
		return days, true, [2]int{loc[0], loc[1]}
	}
	return "", false, [2]int{-1, -1}
}

func parseDayNameList(raw string) (days string, count int, hasFullName bool) {
	var nums []int
	seen := map[int]bool{}
	for _, tok := range strings.FieldsFunc(strings.ToLower(raw), func(r rune) bool {
		return !unicode.IsLetter(r)
	}) {
		base := strings.TrimSuffix(tok, "s")
		var d int
		switch {
		case strings.HasPrefix(base, "sun"):
			d = 0
		case strings.HasPrefix(base, "mon"):
			d = 1
		case strings.HasPrefix(base, "tue"):
			d = 2
		case strings.HasPrefix(base, "wed"):
			d = 3
		case strings.HasPrefix(base, "thu"):
			d = 4
		case strings.HasPrefix(base, "fri"):
			d = 5
		case strings.HasPrefix(base, "sat"):
			d = 6
		default:
			continue
		}
		if strings.HasSuffix(base, "day") {
			hasFullName = true
		}
		if !seen[d] {
			seen[d] = true
			nums = append(nums, d)
		}
	}
	if len(nums) == 0 {
		return "", 0, false
	}
	sort.Ints(nums)
	parts := make([]string, len(nums))
	for i, d := range nums {
		parts[i] = strconv.Itoa(d)
	}
	return strings.Join(parts, ","), len(nums), hasFullName
}

func trimCronAfterPrefix(text string, fields []string) string {
	pos := 0
	for _, f := range fields {
		i := strings.Index(text[pos:], f)
		if i < 0 {
			return ""
		}
		pos += i + len(f)
	}
	return cleanDraftPrompt(text[pos:])
}

// stripEdgeSpan removes a single span only if it sits cleanly at the start or end of text.
func stripEdgeSpan(text string, span [2]int) string {
	return stripEdgeSpans(text, [][2]int{span})
}

// stripEdgeSpans merges contiguous schedule/time/timezone spans and strips them only when the
// combined schedule clause sits cleanly at the beginning or end of the sentence. When the clause
// is embedded mid-sentence (e.g. "check each day at 6pm Barcelona time, of that day's activity"),
// keeping the original sentence intact avoids awkward grammar fragments while still filling in
// the parsed schedule and timezone fields.
func stripEdgeSpans(text string, spans [][2]int) string {
	valid := make([][2]int, 0, len(spans))
	for _, sp := range spans {
		if sp[0] >= 0 && sp[1] > sp[0] && sp[1] <= len(text) {
			valid = append(valid, sp)
		}
	}
	if len(valid) == 0 {
		return text
	}
	sort.Slice(valid, func(i, j int) bool { return valid[i][0] < valid[j][0] })
	// Merge spans separated only by whitespace, commas, or connector words ("at", "in", "on").
	merged := [][2]int{valid[0]}
	for _, sp := range valid[1:] {
		last := &merged[len(merged)-1]
		if sp[0] <= last[1] {
			if sp[1] > last[1] {
				last[1] = sp[1]
			}
			continue
		}
		gap := strings.TrimSpace(strings.Trim(text[last[1]:sp[0]], ",:-"))
		low := strings.ToLower(gap)
		if gap == "" || low == "at" || low == "in" || low == "on" || low == "time" {
			last[1] = sp[1]
			continue
		}
		merged = append(merged, sp)
	}
	// Strip only a single contiguous schedule block at the leading or trailing edge.
	if len(merged) == 1 {
		start, end := merged[0][0], merged[0][1]
		before := strings.TrimSpace(strings.TrimRight(text[:start], ",:-"))
		after := strings.TrimSpace(strings.TrimLeft(text[end:], ",:-"))
		if before == "" && after != "" {
			return cleanDraftPrompt(after)
		}
		if after == "" && before != "" {
			return cleanDraftPrompt(before)
		}
	}
	return text
}

// stripAllSpans removes all matched schedule/time/timezone spans from text so auto-suggested
// job names describe the task itself instead of repeating the schedule words.
func stripAllSpans(text string, spans [][2]int) string {
	valid := make([][2]int, 0, len(spans))
	for _, sp := range spans {
		if sp[0] >= 0 && sp[1] > sp[0] && sp[1] <= len(text) {
			valid = append(valid, sp)
		}
	}
	if len(valid) == 0 {
		return text
	}
	sort.Slice(valid, func(i, j int) bool { return valid[i][0] < valid[j][0] })
	merged := [][2]int{valid[0]}
	for _, sp := range valid[1:] {
		last := &merged[len(merged)-1]
		if sp[0] <= last[1] {
			if sp[1] > last[1] {
				last[1] = sp[1]
			}
			continue
		}
		gap := strings.TrimSpace(strings.Trim(text[last[1]:sp[0]], ",:-"))
		low := strings.ToLower(gap)
		if gap == "" || low == "at" || low == "in" || low == "on" || low == "time" {
			last[1] = sp[1]
			continue
		}
		merged = append(merged, sp)
	}
	var b strings.Builder
	pos := 0
	for _, sp := range merged {
		before := strings.TrimRight(text[pos:sp[0]], " \t,:-")
		if before != "" {
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(before)
		}
		pos = sp[1]
	}
	if pos < len(text) {
		rest := strings.TrimLeft(text[pos:], " \t,:-")
		low := strings.ToLower(rest)
		for _, glue := range []string{"of ", "for ", "about ", "to "} {
			if strings.HasPrefix(low, glue) && b.Len() > 0 {
				rest = strings.TrimSpace(rest[len(glue):])
				break
			}
		}
		if rest != "" {
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(rest)
		}
	}
	out := cleanDraftPrompt(b.String())
	if out == "" {
		return text
	}
	return out
}

func cleanDraftPrompt(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimLeft(s, ",:;-")
	s = strings.TrimSpace(s)
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "to ") && len(s) > 3 {
		s = strings.TrimSpace(s[3:])
	}
	return s
}

func suggestCronName(prompt string) string {
	words := strings.Fields(prompt)
	if len(words) == 0 {
		return ""
	}
	var kept []string
	total := 0
	for _, w := range words {
		w = strings.Trim(w, ",.;:!?\"'`()[]{}")
		if w == "" {
			continue
		}
		if total > 0 && total+1+len(w) > 36 {
			break
		}
		kept = append(kept, w)
		total += len(w) + 1
		if len(kept) >= 5 {
			break
		}
	}
	if len(kept) == 0 {
		return ""
	}
	name := strings.Join(kept, " ")
	runes := []rune(name)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}
