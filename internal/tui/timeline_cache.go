package tui

import (
	"fmt"
	"hash/fnv"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

type mdCacheKey struct {
	width   int
	themeID string
	length  int
	hash    uint64
}

type mdCacheEntry struct {
	raw   string
	lines []string
	metas []mdLine
}

type timelineCacheKey struct {
	taskID        string
	paneWidth     int
	showThinking  bool
	expandTools   bool
	themeID         string
	state           core.TaskState
	timelineRev     uint64
	timelineHash    uint64
	timelineLen     int
	stepsHash     uint64
	bgCount       int
	runningSubs   int
	ctxPct        int
	spinnerChar   string
	spinnerStyle  string
	minuteBucket  int64
	elapsedBucket int64
	findActive      bool
	findQuery       string
	findMatchIdx    int
	hasOlderHistory bool
	olderLoading    bool
}

type timelinePrefixKey struct {
	taskID          string
	paneWidth       int
	showThinking    bool
	expandTools     bool
	themeID         string
	prefixLen       int
	prefixHash      uint64
	minuteBucket    int64
	hasOlderHistory bool
	olderLoading    bool
}

type timelineTurnSpan struct {
	turnNum    int
	headerLine int
	promptEnd  int
	endLine    int
	prompt     string
	openTag    string
	ageTag     string
	closeTag   string
	closeLive  bool
}

type timelineRenderCache struct {
	valid            bool
	key              timelineCacheKey
	hasRunningTool   bool
	lines            []string
	spans            []timelineTurnSpan
	copies           []replyCopyTarget // finished replies' header lines, for their copy icons
	sideOpens        []sideOpenTarget  // inline side sub-agent headers, for click-to-open
	sels             []selLine         // how each line copies, for selecting
	prefixValid      bool
	prefixRev        uint64
	prefixKey        timelinePrefixKey
	prefixLines      []string
	prefixSpans      []timelineTurnSpan
	prefixCopies     []replyCopyTarget
	prefixSideOpens  []sideOpenTarget
	prefixSels       []selLine
	prefixInTurn     bool
	prefixTurnClosed bool
	prefixCloseMeta  string
	mdCache          map[mdCacheKey]mdCacheEntry
}

const maxMarkdownCacheEntries = 512

func hashTimelineItems(items []manager.TimelineItem) uint64 {
	h := fnv.New64a()
	var buf [32]byte
	for i := range items {
		it := &items[i]
		_, _ = h.Write([]byte(it.Kind))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(it.Harness))
		_, _ = h.Write([]byte{0})
		// Mix length, timestamp, and head/tail bytes (plus full text for short/recent items)
		// so any streaming delta or history reload changes the fingerprint in sub-microsecond time.
		n := len(it.Text)
		b := strconv.AppendInt(buf[:0], int64(n), 16)
		b = append(b, ':')
		b = strconv.AppendInt(b, it.Timestamp.UnixNano(), 16)
		_, _ = h.Write(b)
		if n <= 128 {
			_, _ = h.Write([]byte(it.Text))
		} else {
			_, _ = h.Write([]byte(it.Text[:48]))
			_, _ = h.Write([]byte(it.Text[n-48:]))
		}
		if it.Tool != nil {
			_, _ = h.Write([]byte(it.Tool.ID))
			_, _ = h.Write([]byte(it.Tool.Name))
			_, _ = h.Write([]byte(it.Tool.Status))
			_, _ = h.Write([]byte(it.Tool.Info))
		}
		for _, att := range it.Attachments {
			_, _ = h.Write([]byte(att.Ref))
			_, _ = h.Write([]byte{0})
			_, _ = h.Write([]byte(att.Name))
			_, _ = h.Write(strconv.AppendInt(buf[:0], att.Size, 16))
		}
		if it.Side != nil {
			_, _ = h.Write([]byte(it.Side.ChildTaskID))
			_, _ = h.Write([]byte{0})
			_, _ = h.Write([]byte(it.Side.Harness))
			_, _ = h.Write([]byte{0})
			_, _ = h.Write([]byte(it.Side.Status))
			_, _ = h.Write([]byte{0})
			pn := len(it.Side.Prompt)
			_, _ = h.Write(strconv.AppendInt(buf[:0], int64(pn), 16))
			if pn <= 128 {
				_, _ = h.Write([]byte(it.Side.Prompt))
			} else {
				_, _ = h.Write([]byte(it.Side.Prompt[:48]))
				_, _ = h.Write([]byte(it.Side.Prompt[pn-48:]))
			}
			rn := len(it.Side.Result)
			_, _ = h.Write(strconv.AppendInt(buf[:0], int64(rn), 16))
			if rn <= 128 {
				_, _ = h.Write([]byte(it.Side.Result))
			} else {
				_, _ = h.Write([]byte(it.Side.Result[:48]))
				_, _ = h.Write([]byte(it.Side.Result[rn-48:]))
			}
		}
	}
	return h.Sum64()
}

func hashStepItems(steps []core.StepItem) uint64 {
	if len(steps) == 0 {
		return 0
	}
	h := fnv.New64a()
	for _, sp := range steps {
		_, _ = h.Write([]byte(sp.Status))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(sp.Title))
		_, _ = h.Write([]byte{0})
	}
	return h.Sum64()
}

func timelineRangeHasRunningTool(items []manager.TimelineItem) bool {
	for i := range items {
		if items[i].Tool != nil && (items[i].Tool.Status == core.ToolRunning || items[i].Tool.Status == core.ToolPending) {
			return true
		}
		if items[i].Kind == "side" && items[i].Side != nil && items[i].Side.Status == "running" {
			return true
		}
	}
	return false
}

func timelineNeedsSpinner(snap manager.TaskSnapshot) bool {
	return timelineNeedsSpinnerMeta(snap, timelineRangeHasRunningTool(snap.Timeline))
}

func timelineNeedsSpinnerMeta(snap manager.TaskSnapshot, hasRunningTool bool) bool {
	if snap.Task.State == core.StateRunning {
		return true
	}
	if len(snap.Steps) > 0 && (len(snap.BgTasks) > 0 || countRunningSubagents(snap.Subagents) > 0) && shouldShowChecklist(snap.Steps, true) {
		return true
	}
	return hasRunningTool
}

func (c *timelineRenderCache) renderMarkdownCached(body string, width int, cacheable bool) ([]string, []mdLine) {
	if !cacheable {
		return renderMarkdownProseSel(body, width)
	}
	if c.mdCache == nil {
		c.mdCache = make(map[mdCacheKey]mdCacheEntry, 64)
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(body))
	k := mdCacheKey{
		width:   width,
		themeID: ActiveThemeID(),
		length:  len(body),
		hash:    h.Sum64(),
	}
	if ent, ok := c.mdCache[k]; ok && ent.raw == body {
		return ent.lines, ent.metas
	}
	lines, metas := renderMarkdownProseSel(body, width)
	if len(c.mdCache) >= maxMarkdownCacheEntries {
		clear(c.mdCache)
	}
	c.mdCache[k] = mdCacheEntry{raw: body, lines: lines, metas: metas}
	return lines, metas
}

// renderTimelineCached returns rendered prose lines for snap, reusing the cached output
// on scroll / typing / mouse motion / idle ticks in O(1) (zero timeline copies or hashing)
// and reusing per-message Markdown renders across active streaming turns.
func (m *Model) renderTimelineCached(snap manager.TaskSnapshot, paneWidth int, spin string, now time.Time) []string {
	findActive := m.mode == modeFind && len(m.findInput) > 0
	findQuery := ""
	findIdx := 0
	if findActive {
		findQuery = string(m.findInput)
		findIdx = m.findMatchIdx
	}

	ctxPct := 0
	if snap.ContextTokens > 0 && snap.ContextWindow > 0 {
		ctxPct = (snap.ContextTokens * 100) / snap.ContextWindow
	}

	isWorking := snap.Task.State == core.StateRunning || len(snap.BgTasks) > 0 || countRunningSubagents(snap.Subagents) > 0
	var elapsedBucket int64
	if timelineLeftGutter(paneWidth) > 0 && isWorking {
		elapsedBucket = now.Unix()
	}

	olderLoading := m.olderHistoryLoading && m.olderHistoryTaskID == snap.Task.ID
	stepsHash := hashStepItems(snap.Steps)
	themeID := ActiveThemeID()
	runningSubs := countRunningSubagents(snap.Subagents)
	minuteBucket := now.Unix() / 60

	// O(1) fast path: when Manager tells us the timeline revision is unchanged, reuse the
	// cached timelineHash & hasRunningTool without scanning or hashing snap.Timeline at all.
	revMatched := snap.TimelineRev != 0 &&
		m.tlCache.valid &&
		m.tlCache.key.taskID == snap.Task.ID &&
		m.tlCache.key.timelineRev == snap.TimelineRev &&
		m.tlCache.key.timelineLen == snap.TimelineLen

	var timelineHash uint64
	var tlLen int
	var hasRunningTool bool
	if revMatched {
		timelineHash = m.tlCache.key.timelineHash
		tlLen = m.tlCache.key.timelineLen
		hasRunningTool = m.tlCache.hasRunningTool
	} else {
		if snap.TimelineOmitted && m.mgr != nil {
			if fullSnap, ok := m.mgr.Snapshot(snap.Task.ID); ok {
				snap = fullSnap
			}
		}
		timelineHash = hashTimelineItems(snap.Timeline)
		tlLen = len(snap.Timeline)
		hasRunningTool = timelineRangeHasRunningTool(snap.Timeline)
	}

	effSpin, spinStyle := "", ""
	if timelineNeedsSpinnerMeta(snap, hasRunningTool) {
		effSpin, spinStyle = spin, spinnerCacheKey()
	}

	key := timelineCacheKey{
		taskID:          snap.Task.ID,
		paneWidth:       paneWidth,
		showThinking:    m.showThinking,
		expandTools:     m.expandTools,
		themeID:         themeID,
		state:           snap.Task.State,
		timelineRev:     snap.TimelineRev,
		timelineHash:    timelineHash,
		timelineLen:     tlLen,
		stepsHash:       stepsHash,
		bgCount:         len(snap.BgTasks),
		runningSubs:     runningSubs,
		ctxPct:          ctxPct,
		spinnerChar:     effSpin,
		spinnerStyle:    spinStyle,
		minuteBucket:    minuteBucket,
		elapsedBucket:   elapsedBucket,
		findActive:      findActive,
		findQuery:       findQuery,
		findMatchIdx:    findIdx,
		hasOlderHistory: snap.HasOlderHistory,
		olderLoading:    olderLoading,
	}

	if m.tlCache.valid && m.tlCache.key == key {
		return m.tlCache.lines
	}

	// Cache missed on a render parameter (e.g. width, spinner, theme, find): hydrate Timeline
	// once if SnapshotIfTimelineChanged omitted it.
	if snap.TimelineOmitted && m.mgr != nil {
		if fullSnap, ok := m.mgr.Snapshot(snap.Task.ID); ok {
			snap = fullSnap
			key.timelineRev = snap.TimelineRev
			key.timelineHash = hashTimelineItems(snap.Timeline)
			key.timelineLen = len(snap.Timeline)
			hasRunningTool = timelineRangeHasRunningTool(snap.Timeline)
		}
	}

	if !findActive {
		snap = m.visibleHQTimeline(snap)
	}
	lines, spans, copies, sideOpens, sels := renderTimelineFullWithOlder(snap, paneWidth, m.showThinking, m.expandTools, spin, now, m.tlCache.renderMarkdownCached, &m.tlCache, olderLoading)
	if findActive {
		lines = markFindMatches(lines, findQuery, findIdx)
	}
	m.tlCache.valid = true
	m.tlCache.key = key
	m.tlCache.hasRunningTool = hasRunningTool
	m.tlCache.lines = lines
	m.tlCache.spans = spans
	m.tlCache.copies = copies
	m.tlCache.sideOpens = sideOpens
	m.tlCache.sels = sels
	return lines
}

// --- Defensive SGR mouse escape fragment filter ---
//
// In tmux or under terminal input bursts, an SGR mouse sequence ("\x1b[<65;29;39M") can
// occasionally lose its leading ESC byte and arrive as literal runes "[<65;29;39M".
// Intercepting these keeps the composer clean and converts stray wheel sequences (64/65)
// back into smooth scrolling.

var (
	sgrMouseExactRE  = regexp.MustCompile(`^(?:\[<\d+;\d+;\d+[Mm])+$`)
	sgrMouseSingleRE = regexp.MustCompile(`\[<(\d+);\d+;\d+([Mm])`)
	sgrMouseSuffixRE = regexp.MustCompile(`\[<(\d+);\d+;\d+([Mm])$`)
)

// parseSGRMouseFragments checks whether raw consists solely of leaked SGR mouse escape
// fragments (e.g. "[<65;29;39M" or "[<65;29;39M[<65;29;39M"). If so, it returns
// (true, scrollDeltaLines) where positive scrolls up and negative scrolls down.
func parseSGRMouseFragments(raw string) (matched bool, scrollDelta int) {
	if !strings.HasPrefix(raw, "[<") || !sgrMouseExactRE.MatchString(raw) {
		return false, 0
	}
	for _, sub := range sgrMouseSingleRE.FindAllStringSubmatch(raw, -1) {
		if len(sub) < 3 {
			continue
		}
		code, err := strconv.Atoi(sub[1])
		if err != nil {
			continue
		}
		switch code {
		case 64:
			scrollDelta += 3
		case 65:
			scrollDelta -= 3
		}
	}
	return true, scrollDelta
}

// stripTrailingSGRMouseFragment removes a completed leaked SGR mouse sequence that arrived
// one character at a time directly before pos in runes, returning the updated slice, new pos,
// whether anything was stripped, and any wheel scroll delta.
func stripTrailingSGRMouseFragment(runes []rune, pos int) ([]rune, int, bool, int) {
	if pos < 7 || pos > len(runes) {
		return runes, pos, false, 0
	}
	last := runes[pos-1]
	if last != 'M' && last != 'm' {
		return runes, pos, false, 0
	}
	// Only inspect at most the last 24 runes before cursor.
	winStart := max(0, pos-24)
	tail := string(runes[winStart:pos])
	loc := sgrMouseSuffixRE.FindStringSubmatchIndex(tail)
	if loc == nil {
		return runes, pos, false, 0
	}
	matchedStr := tail[loc[0]:loc[1]]
	_, delta := parseSGRMouseFragments(matchedStr)
	cutStart := winStart + loc[0]
	next := make([]rune, 0, len(runes)-(pos-cutStart))
	next = append(next, runes[:cutStart]...)
	next = append(next, runes[pos:]...)
	return next, cutStart, true, delta
}

// formatMouseDebug is unused at runtime; kept tidy.
var _ = fmt.Sprintf
