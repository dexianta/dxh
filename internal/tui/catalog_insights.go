package tui

import (
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/discover"
)

type catalogAssistantState struct {
	folder       string
	editing      bool
	input        []rune
	question     string
	brief        catalogInsightBrief
	result       catalogAssistantMsg
	briefs       map[string]catalogAssistantMsg
	exchanges    []catalogAskExchange
	askIndex     catalogAskIndex
	loading      bool
	incremental  bool // the request in flight folds new activity into the current topics
	cancel       context.CancelFunc
	seq          int
	sources      []catalogInsightSource
	cursor       int
	scroll       int
	followSource bool
}

type catalogAssistantMsg struct {
	hostSeq  int
	ask      bool
	topics   bool
	full     bool                // a Topics build from scratch, not a running update
	noop     bool                // a Topics update with nothing new worth asking the model about
	seen     map[string][32]byte // Topics: the session activity this result folds in
	seq      int
	key      [32]byte
	at       time.Time
	backend  string
	provider [32]byte
	index    catalogAskIndex
	sources  []catalogInsightSource
	items    []catalogInsightItem
	note     string
	err      error
}

type catalogAskExchange struct {
	question string
	answer   string
	sources  []catalogInsightSource
	provider [32]byte
}

type catalogSourceJump struct {
	taskID string
	anchor string
}

func (s *catalogAssistantState) cancelRequest() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.loading = false
	s.seq++
}

// reset cancels any in-flight request and clears all host-scoped Ask/Brief/Topics context
// (exchanges, cached briefs, ask index, citations) while keeping seq monotonic.
func (s *catalogAssistantState) reset() {
	s.cancelRequest()
	seq := s.seq
	*s = catalogAssistantState{seq: seq}
}

func (m *Model) activeCatalogAssistant() *catalogAssistantState {
	if m.catalogTopicsActive() {
		return &m.catalogTopics
	}
	if m.catalogAsking {
		return &m.catalogAsk
	}
	return &m.catalogAssistant
}

func (m *Model) scrollCatalogAssistant(msg tea.MouseMsg) {
	s := m.activeCatalogAssistant()
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		s.scroll -= 3
	case tea.MouseButtonWheelDown:
		s.scroll += 3
	}
}

func (m *Model) openCatalogAsk() {
	s := &m.catalogAsk
	if !s.loading && (s.question == "" || (m.mode == modeCatalogAssistant && m.catalogAsking)) {
		s.editing, s.input = true, nil
	}
	m.catalogAsking = true
	m.mode = modeCatalogAssistant
}

func (m *Model) startCatalogAssistant(question string) tea.Cmd {
	if m.catalogTopicsActive() {
		return m.startTopicsRun(true, true)
	}
	return m.runCatalogAssistant(m.activeCatalogAssistant(), m.catalogAsking, question)
}

// runCatalogAssistant starts s's request: the brief when question is "", otherwise Ask.
func (m *Model) runCatalogAssistant(s *catalogAssistantState, ask bool, question string) tea.Cmd {
	s.cancelRequest()
	s.question, s.editing = question, false
	s.cursor, s.scroll = 0, 0
	s.result = catalogAssistantMsg{}
	harness, conn, err := m.selectedLLMProvider(catalogConnectionSetting)
	if harness == "" && conn.Name == "" && err == nil {
		snap, _ := m.mgr.Snapshot(m.activeTaskID)
		harness = catalogFallbackHarness(snap.Task.ActiveHarness)
	}
	backend := conn.Name
	if backend == "" {
		backend = string(harness)
	}
	provider := sha256.Sum256([]byte(fmt.Sprintf("%q|%q|%q|%q", backend, conn.BaseURL, conn.Model, conn.APIKeyEnv)))
	prior, index := s.exchanges, s.askIndex
	if len(prior) > 0 && prior[len(prior)-1].provider != provider {
		prior = nil
	}
	mgr := m.mgr
	entries := m.catalogEntries()
	hostSeq := m.hostSwitchSeq
	seq := s.seq
	folder := s.folder
	var recent []catalogInsightSource
	var key [32]byte
	if question == "" {
		s.brief = catalogBriefEntries(entries, folder, m.currentNow())
		recent = s.brief.recent
		// Metadata changes invalidate the brief before spending another model call.
		var fingerprint strings.Builder
		fmt.Fprintf(&fingerprint, "brief-3|%x|%q\n", provider, folder)
		for _, src := range recent {
			// A running session counts by what it was asked, not by every streamed line.
			fmt.Fprintf(&fingerprint, "%s|%x|%q\n", src.entry.SessionKey, topicFingerprint(src.entry), src.entry.Summary)
		}
		key = sha256.Sum256([]byte(fingerprint.String()))
		if cached, ok := s.briefs[folder]; ok && cached.key == key && err == nil {
			s.result = cached
			return nil
		}
		if len(recent) == 0 {
			return nil
		}
	}
	if err != nil {
		m.receiveCatalogAssistant(catalogAssistantMsg{hostSeq: hostSeq, ask: ask, seq: seq, err: err, at: time.Now()})
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 85*time.Second)
	s.cancel, s.loading = cancel, true
	runner := m.btwRunner
	if runner == nil {
		runner = adapter.RunBtw
	}
	remote := m.onRemoteHost() || isRemoteBackend(mgr)
	scanOpts := m.scopedDiscoverOptions(discover.Options{LimitPerProv: catalogSearchLimit, DetailLimit: 1})
	return func() tea.Msg {
		defer cancel()
		msg := catalogAssistantMsg{hostSeq: hostSeq, ask: ask, seq: seq, key: key, backend: backend, provider: provider}
		switch {
		case ask:
			msg.sources, msg.note, msg.index = catalogAskSources(ctx, mgr, entries, question, index, scanOpts)
			var cited []catalogInsightSource
			for i := len(prior) - 1; i >= 0; i-- {
				cited = append(cited, prior[i].sources...)
			}
			msg.sources = addFollowUpSources(msg.sources, cited)
		default:
			msg.sources = catalogEnrichBrief(ctx, recent, remote)
		}
		if len(msg.sources) == 0 {
			msg.at = time.Now()
			return msg
		}
		prompt := catalogSynthesisPrompt(question, msg.sources, false)
		if !ask {
			prompt = catalogBriefPrompt(msg.sources)
		}
		if question != "" && len(prior) > 0 {
			prompt += "\nEarlier side exchanges, for resolving references in the question. Verify claims using the numbered sources above.\n"
			for _, exchange := range prior {
				prompt += fmt.Sprintf("Previous question: %q\nPrevious answer: %q\n", exchange.question, exchange.answer)
			}
		}
		var raw string
		if conn.Name != "" {
			raw, msg.err = conn.synthesize(ctx, prompt)
		} else {
			raw, msg.backend, msg.err = runPrivateHarness(ctx, runner, harness, prompt, true)
		}
		if msg.err == nil {
			msg.items, msg.err = parseCatalogInsights(raw, len(msg.sources), ask, false)
			if !ask {
				msg.items = checkBriefItems(msg.items, msg.sources)
			}
		}
		msg.at = time.Now()
		return msg
	}
}

func (m *Model) receiveCatalogAssistant(msg catalogAssistantMsg) {
	if msg.hostSeq != m.hostSwitchSeq {
		return
	}
	if msg.topics {
		m.receiveTopics(msg)
		return
	}
	s := &m.catalogAssistant
	if msg.ask {
		s = &m.catalogAsk
	}
	if s.seq != msg.seq {
		return
	}
	s.cancel, s.loading = nil, false
	if msg.ask && !msg.index.scannedAt.IsZero() {
		s.askIndex = msg.index
	}
	if msg.err != nil && !msg.ask {
		if cached, ok := s.briefs[s.folder]; ok {
			cached.note = "Using the brief from " + cached.at.Local().Format("Jan 2 15:04") + ". Refresh failed: " + msg.err.Error()
			s.result = cached
			return
		}
	}
	s.result = msg
	if msg.ask && msg.err == nil && len(msg.items) > 0 {
		exchange := catalogAskExchange{question: s.question, provider: msg.provider}
		seen := make(map[int]bool)
		var answer []string
		for _, item := range msg.items {
			answer = append(answer, item.Text)
			for _, id := range item.Sources {
				if !seen[id] && len(exchange.sources) < 4 {
					exchange.sources = append(exchange.sources, msg.sources[id-1])
					seen[id] = true
				}
			}
		}
		exchange.answer = catalogInsightLine(strings.Join(answer, " "), 700)
		history := s.exchanges
		if len(history) > 0 {
			last := history[len(history)-1]
			if last.provider != msg.provider {
				history = nil
			} else if last.question == s.question {
				history = history[:len(history)-1]
			}
		}
		s.exchanges = append([]catalogAskExchange(nil), history[max(0, len(history)-2):]...)
		s.exchanges = append(s.exchanges, exchange)
	}
	if !msg.ask && msg.err == nil {
		if s.briefs == nil || len(s.briefs) >= 24 {
			s.briefs = make(map[string]catalogAssistantMsg)
		}
		s.briefs[s.folder] = msg
	}
}

func (m *Model) updateCatalogAssistant(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	s, ask := m.activeCatalogAssistant(), m.catalogAsking && !m.catalogTopicsActive()
	key := msg.String()
	if key == "ctrl+c" {
		if s.loading {
			s.cancelRequest()
			s.result.note = "Request canceled."
			return m, nil
		}
		return m.requestQuit("Ctrl+C")
	}
	if s.editing {
		switch key {
		case "esc":
			if s.question == "" {
				m.mode = modeCatalog
				m.catalogAsking = false
			} else {
				s.editing = false
			}
		case "enter":
			if q := strings.TrimSpace(string(s.input)); q != "" {
				return m, m.startCatalogAssistant(q)
			}
		case "ctrl+l":
			m.openConnectionPicker(catalogConnectionSetting)
		default:
			s.input = editLineBuf(s.input, msg)
			if len(s.input) > 500 {
				s.input = s.input[:500]
			}
		}
		return m, nil
	}
	switch key {
	case "esc":
		if !ask {
			s.cancelRequest()
		}
		m.mode = modeCatalog
		m.catalogAsking = false
	case "r", "R":
		return m, m.startCatalogAssistant(s.question)
	case "a", "A":
		m.openCatalogAsk()
	case "b", "B":
		return m, m.openBriefPane()
	case "c", "C":
		m.openConnectionPicker(catalogConnectionSetting)
	case "up", "k":
		s.cursor, s.followSource = max(0, s.cursor-1), true
	case "down", "j":
		s.cursor, s.followSource = min(max(0, len(s.sources)-1), s.cursor+1), true
	case "pgup":
		s.scroll -= max(1, m.height/2)
	case "pgdown":
		s.scroll += max(1, m.height/2)
	case "enter":
		if s.cursor < len(s.sources) && !m.catalogImporting {
			src := s.sources[s.cursor]
			src.entry = m.liveCatalogEntry(src.entry)
			s.cancelRequest()
			m.catalogJump = catalogSourceJump{taskID: src.entry.TaskID, anchor: src.ask}
			m.mode = modeCatalog
			m.catalogAsking = false
			cmd := m.openCatalogSession(src.entry)
			m.scrollFromBottom = 0
			return m, cmd
		}
	}
	return m, nil
}

func (m *Model) viewCatalogAssistant(paneWidth, height int) string {
	return m.renderCatalogAssistant(paneWidth, height, false)
}

// renderCatalogAssistant draws Topics, Ask or the brief; pane is the brief in its pane under
// the session list, which has a one-line header and its own keys.
func (m *Model) renderCatalogAssistant(paneWidth, height int, pane bool) string {
	topics := m.catalogTopicsActive() && !pane
	s, ask := m.activeCatalogAssistant(), m.catalogAsking && !topics && !pane
	if pane {
		s = &m.catalogAssistant
	}
	width := min(110, max(1, paneWidth-4))
	title := "Catalog Brief · All folders"
	if s.folder != "" {
		title = "Folder Brief · " + catalogInsightLine(filepath.Base(s.folder), 80)
	}
	if ask {
		title = "Ask Catalog · All folders"
	}
	if topics {
		title = "Topics · All folders"
	}
	header := []string{"  " + styleDrawerTitle.Render(truncateDisplay(title, width)), ""}
	if pane {
		header = header[:1]
	}
	var rows []string
	var positions []int
	s.sources = nil
	line := func(styled string) { rows = append(rows, "  "+styled) }
	text := func(value string, muted bool) {
		for _, part := range wrapPlain(value, width) {
			if muted {
				part = styleMuted.Render(part)
			}
			line(part)
		}
	}
	wait := func(value string) {
		for i, part := range wrapPlain(value, max(1, width-pixelSpinWidth-1)) {
			lead := strings.Repeat(" ", pixelSpinWidth)
			if i == 0 {
				lead = renderSpinner(m.spinTick(), "insights")
			}
			line(lead + " " + styleMuted.Render(part))
		}
	}
	source := func(src catalogInsightSource, label string, citation bool) {
		i := len(s.sources)
		s.sources = append(s.sources, src)
		positions = append(positions, len(rows))
		lead := ""
		if src.icon != "" {
			lead = src.icon + " "
		}
		label = truncateDisplay(label, max(1, width-2-lipgloss.Width(lead)))
		marker, labelStyle := "  ", styleText
		if i == s.cursor {
			marker = styleDim.Render("› ")
			if !pane || m.briefFocus {
				marker, labelStyle = styleSelectBar.Render("› "), styleBold
			}
		}
		if citation {
			labelStyle = styleMuted
		}
		line(marker + lead + labelStyle.Render(label))
	}
	hint := "Esc back · ↑/↓ sources · Enter open · PgUp/PgDn scroll · R refresh · C connection · A ask"
	if ask {
		hint = "A follow-up · Esc close · ↑/↓ sources · Enter open · c provider"
	} else if topics {
		hint = "↑/↓ sources · Enter open · r refresh · c provider · Tab folders"
	} else if pane && m.briefFocus {
		hint = "↑/↓ sources · Enter open · r refresh · Esc session list · B close"
	} else if pane {
		hint = "B focus Brief · follows the folder tab"
	}
	switch {
	case s.editing:
		text("Ask about work, decisions, or blockers across all sessions.", true)
		if n := len(s.exchanges); n > 0 {
			text("Previous question · "+catalogInsightLine(s.exchanges[n-1].question, width), true)
		}
		input := strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, string(s.input))
		input = truncateLeft(input, max(1, width-3))
		line(stylePromptCaret.Render("> ") + styleText.Render(input) + m.endCursor())
		hint = "Enter ask · Ctrl+L connection · Esc back"
	case !ask && !topics:
		m.renderBriefLists(s, width, line, text, wait, source)
	default:
		if ask {
			text(s.question, true)
		}
		switch {
		case s.loading && s.incremental:
			wait("Folding in new activity…")
		case s.loading:
			wait("Reading sessions…")
		case s.result.err != nil:
			text(catalogInsightLine(s.result.err.Error(), 420), true)
		case len(s.result.items) == 0:
			switch {
			case topics && s.result.at.IsZero():
				text("Press Enter to group recent session discussions by topic and status.", false)
				hint = "Enter generate · c provider · Tab folders"
			case topics:
				text("No topics found in recent sessions.", true)
				hint = "r refresh · c provider · Tab folders"
			default:
				text("No answer in the session evidence.", true)
			}
		}
		for _, item := range s.result.items {
			if topics {
				badge := topicBadge(item.Status)
				line(badge.Render("["+item.Status+"]") + " " + styleBold.Render(truncateDisplay(item.Topic, max(1, width-len(item.Status)-3))))
			}
			text(item.Text, false)
			for _, id := range item.Sources {
				src := s.result.sources[id-1]
				label := "↳ " + catalogInsightLine(src.entry.Title, 68) + " · " + string(src.entry.Harness)
				if topics && src.entry.Cwd != "" {
					label += " · " + shortenPath(src.entry.Cwd)
				}
				source(src, label, false)
				if ask && src.reply != "" {
					text("    “"+catalogInsightLine(src.reply, 155)+"”", true)
				}
			}
			if !ask {
				line("")
			}
		}
		if s.result.note != "" {
			text(catalogInsightLine(s.result.note, 420), true)
		}
		switch {
		case topics && !s.result.at.IsZero() && s.result.err == nil:
			line("")
			text("Updated "+s.result.at.Local().Format("15:04")+" with "+catalogInsightLine(s.result.backend, 60)+" · updates when you open Topics · r rebuilds", true)
		case s.result.backend != "" && s.result.err == nil:
			line("")
			text("Summarized with "+catalogInsightLine(s.result.backend, 80), true)
		}
	}
	budget := max(1, height-len(header)-2)
	if pane {
		budget = max(1, height-len(header)-1)
	}
	if s.followSource && s.cursor < len(positions) {
		pos := positions[s.cursor]
		s.scroll = min(s.scroll, pos)
		s.scroll = max(s.scroll, pos-budget+1)
	}
	s.followSource = false
	start := max(0, len(rows)-budget)
	if !s.editing {
		s.scroll = max(0, min(s.scroll, max(0, len(rows)-budget)))
		start = s.scroll
	}
	out := append(header, rows[start:min(len(rows), start+budget)]...)
	if pane {
		// Which lines hold which source, for clicks; and a cursor the sources no longer reach.
		m.briefSrcRows = make(map[int]int)
		for i, pos := range positions {
			if pos >= start && pos < start+budget {
				m.briefSrcRows[len(header)+pos-start] = i
			}
		}
		s.cursor = max(0, min(s.cursor, len(s.sources)-1))
		if m.briefFocus && s.cursor < len(s.sources) && s.sources[s.cursor].followUp != "" {
			hint = "↑/↓ sources · Enter open at the ask · f draft a follow-up · r refresh · Esc list · B close"
		}
		out = append(out, "  "+styleDim.Render(truncateDisplay(hint, width)))
		return strings.Join(out, "\n")
	}
	out = append(out, "", "  "+styleDim.Render(truncateDisplay(hint, width)))
	return strings.Join(out, "\n")
}

// renderBriefLists draws the brief: what you asked for that was dropped, what's under way
// (who's waiting on you and what's running come straight from the Catalog, so they show at
// once), and what's done. Dropped and Done appear only once a summary is in; while it loads or
// after it fails, they're absent rather than empty.
func (m *Model) renderBriefLists(s *catalogAssistantState, width int, line func(string), text func(string, bool), wait func(string), source func(catalogInsightSource, string, bool)) {
	summary := !s.loading && s.result.err == nil && !s.result.at.IsZero()
	byKind := make(map[string][]catalogInsightItem)
	if summary {
		for _, it := range s.result.items {
			byKind[it.Kind] = append(byKind[it.Kind], it)
		}
	}
	// An empty list is one line, so a short pane still reaches the lists that have something;
	// a list with items is followed by a blank line.
	spaced := false
	heading := func(title string, n int, style lipgloss.Style, empty string) {
		if spaced {
			line("")
		}
		h := style.Render(title) + " " + styleMuted.Render(fmt.Sprintf("(%d)", n))
		if n == 0 {
			h += styleMuted.Render(" · " + empty)
		}
		line(h)
		spaced = n > 0
	}
	item := func(it catalogInsightItem, bullet lipgloss.Style) {
		for i, part := range wrapPlain(it.Text, max(1, width-2)) {
			prefix := "  "
			if i == 0 {
				prefix = bullet.Render("•") + " "
			}
			line(prefix + styleBold.Render(part))
		}
		if it.Ask != "" {
			text("  “"+it.Ask+"”", true)
		}
		for _, id := range it.Sources {
			src := s.result.sources[id-1]
			if it.anchor != "" {
				src.ask = it.anchor // Enter opens the session at the turn that asked
				src.followUp = briefFollowUp(it)
			}
			source(src, "  ↳ "+catalogInsightLine(src.entry.Title, 64)+" · "+string(src.entry.Harness), true)
		}
	}
	session := func(src catalogInsightSource, icon string) {
		src.icon = icon
		src.ask = "" // open at the session's current state
		label := catalogInsightLine(src.entry.Title, 48)
		if detail := catalogInsightLine(src.entry.Summary, 95); detail != "" {
			label += " · " + detail
		}
		source(src, label, false)
	}

	switch {
	case s.loading:
		wait("Reading recent turns for what's done, under way and dropped…")
		line("")
	case s.result.err != nil:
		text(catalogInsightLine(s.result.err.Error(), 420), true)
		line("")
	}
	if s.result.note != "" {
		text(catalogInsightLine(s.result.note, 420), true)
		line("")
	}

	if summary {
		heading("Dropped", len(byKind[briefForgotten]), styleWarnBadge, "nothing you asked for looks dropped")
		for _, it := range byKind[briefForgotten] {
			item(it, styleWarnBadge)
		}
	}

	cited := make(map[string]bool)
	for _, it := range byKind[briefDoing] {
		for _, id := range it.Sources {
			cited[s.result.sources[id-1].entry.SessionKey] = true
		}
	}
	var waiting, running []catalogInsightSource
	for _, src := range s.brief.needs {
		if !cited[src.entry.SessionKey] {
			waiting = append(waiting, src)
		}
	}
	for _, src := range s.brief.working {
		if !cited[src.entry.SessionKey] {
			running = append(running, src)
		}
	}
	heading("Doing", len(waiting)+len(byKind[briefDoing])+len(running), styleRunBadge.Bold(true), "nothing under way")
	for _, src := range waiting {
		session(src, attentionIcon(entryAttention(src.entry), nil))
	}
	for _, it := range byKind[briefDoing] {
		item(it, styleRunBadge)
	}
	for _, src := range running {
		session(src, renderSpinner(m.spinTick(), src.entry.SessionKey))
	}

	if summary {
		heading("Done", len(byKind[briefDone]), styleToolOK.Bold(true), "nothing reported finished in the last two days")
		for _, it := range byKind[briefDone] {
			item(it, styleToolOK)
		}
	}
	if s.result.backend != "" && s.result.err == nil {
		line("")
		text("Summarized with "+catalogInsightLine(s.result.backend, 80), true)
	}
}
