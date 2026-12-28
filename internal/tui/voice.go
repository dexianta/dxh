package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/voice"
)

type voicePhase int

const (
	voiceRecording voicePhase = iota
	voiceRecorded
	voiceTranscribing
	voiceRetry
)

type voiceRecorder interface {
	Stop() ([]byte, error)
	Cancel()
	Snapshot() voice.RecorderSnapshot
}

type voiceDriver struct {
	start      func(ctx context.Context) (voiceRecorder, error)
	transcribe func(ctx context.Context, pcm []byte) (string, error)
}

func defaultVoiceDriver() voiceDriver {
	return voiceDriver{
		start: func(ctx context.Context) (voiceRecorder, error) {
			return voice.StartRecorder(ctx)
		},
		transcribe: voice.TranscribePCM,
	}
}

type voiceSession struct {
	id                uint64
	phase             voicePhase
	taskID            string
	hostSeq           int
	rec               voiceRecorder
	pcm               []byte
	samples           []voice.LevelSample
	startedAt         time.Time
	duration          time.Duration
	transcribeStarted time.Time
	autoSend          bool
	lastErr           string
	cancelTranscribe  context.CancelFunc

	// Mouse hitboxes populated while rendering the voice bar.
	barY      int
	stopX0    int
	stopX1    int
	sendX0    int
	sendX1    int
	cancelX0  int
	cancelX1  int
}

type voiceTickMsg struct {
	id uint64
}

type voiceStoppedMsg struct {
	id       uint64
	pcm      []byte
	autoSend bool
	err      error
}

type voiceTranscribedMsg struct {
	id       uint64
	text     string
	autoSend bool
	err      error
}

const voiceTickInterval = 65 * time.Millisecond

func voiceTickCmd(id uint64) tea.Cmd {
	return tea.Tick(voiceTickInterval, func(time.Time) tea.Msg {
		return voiceTickMsg{id: id}
	})
}

func (m *Model) activeVoiceDriver() voiceDriver {
	if m.voiceHooks != nil {
		return *m.voiceHooks
	}
	return defaultVoiceDriver()
}

func (m *Model) startVoice(autoSend bool) tea.Cmd {
	if !m.inSessionChat() || m.activeTaskID == "" {
		return nil
	}
	if m.voice != nil {
		switch m.voice.phase {
		case voiceRecording:
			return m.finishVoiceRecording(autoSend || m.voice.autoSend)
		case voiceRecorded, voiceRetry:
			return m.startVoiceTranscription(autoSend || m.voice.autoSend)
		default:
			return nil
		}
	}
	drv := m.activeVoiceDriver()
	rec, err := drv.start(context.Background())
	if err != nil {
		m.setErrorToast(err.Error())
		return nil
	}
	m.voiceSeq++
	id := m.voiceSeq
	m.slashHidden = true
	m.mentionHidden = true
	m.voice = &voiceSession{
		id:        id,
		phase:     voiceRecording,
		taskID:    m.activeTaskID,
		hostSeq:   m.hostSwitchSeq,
		rec:       rec,
		startedAt: time.Now(),
		autoSend:  autoSend,
		barY:      -1,
	}
	return voiceTickCmd(id)
}

func (m *Model) closeVoice() {
	v := m.voice
	if v == nil {
		return
	}
	m.voice = nil
	if v.cancelTranscribe != nil {
		v.cancelTranscribe()
		v.cancelTranscribe = nil
	}
	if v.rec != nil {
		rec := v.rec
		v.rec = nil
		go rec.Cancel()
	}
	v.pcm = nil
}

func (m *Model) finishVoiceRecording(autoSend bool) tea.Cmd {
	v := m.voice
	if v == nil || v.phase != voiceRecording {
		return nil
	}
	v.autoSend = autoSend
	rec := v.rec
	v.rec = nil
	v.phase = voiceTranscribing
	v.transcribeStarted = time.Now()
	v.lastErr = ""
	if snap := rec.Snapshot(); snap.Elapsed > 0 {
		v.duration = snap.Elapsed
		v.samples = snap.Samples
	} else {
		v.duration = time.Since(v.startedAt)
	}
	id := v.id
	return func() tea.Msg {
		pcm, err := rec.Stop()
		return voiceStoppedMsg{id: id, pcm: pcm, autoSend: autoSend, err: err}
	}
}

func (m *Model) startVoiceTranscription(autoSend bool) tea.Cmd {
	v := m.voice
	if v == nil || len(v.pcm) == 0 {
		m.closeVoice()
		m.setErrorToast("No audio captured. Try again.")
		return nil
	}
	v.autoSend = autoSend
	v.phase = voiceTranscribing
	v.transcribeStarted = time.Now()
	v.lastErr = ""
	if v.cancelTranscribe != nil {
		v.cancelTranscribe()
	}
	ctx, cancel := context.WithTimeout(context.Background(), voice.TranscribeTimeout)
	v.cancelTranscribe = cancel
	id := v.id
	pcm := v.pcm
	drv := m.activeVoiceDriver()
	return func() tea.Msg {
		defer cancel()
		text, err := drv.transcribe(ctx, pcm)
		return voiceTranscribedMsg{id: id, text: text, autoSend: autoSend, err: err}
	}
}

func (m *Model) handleVoiceTick(msg voiceTickMsg) tea.Cmd {
	v := m.voice
	if v == nil || v.id != msg.id {
		return nil
	}
	if !m.inSessionChat() || v.taskID != m.activeTaskID || v.hostSeq != m.hostSwitchSeq {
		m.closeVoice()
		return nil
	}
	if v.phase != voiceRecording || v.rec == nil {
		return nil
	}
	snap := v.rec.Snapshot()
	v.samples = snap.Samples
	v.duration = snap.Elapsed
	if snap.Done {
		rec := v.rec
		v.rec = nil
		if snap.HasAudio {
			pcm, _ := rec.Stop()
			v.pcm = pcm
			v.phase = voiceRecorded
			if snap.ReachedLimit {
				v.duration = voice.MaxRecordDuration
				m.setToast("2:00 recording limit reached — Enter to transcribe or Esc to discard")
			} else {
				m.setToast("Mic interrupted — Enter to transcribe captured audio or Esc to discard")
			}
			return nil
		}
		errMsg := "Recording interrupted. Try again."
		if snap.Err != nil {
			errMsg = snap.Err.Error()
		}
		m.closeVoice()
		m.setErrorToast(errMsg)
		return nil
	}
	return voiceTickCmd(v.id)
}

func (m *Model) handleVoiceStopped(msg voiceStoppedMsg) tea.Cmd {
	v := m.voice
	if v == nil || v.id != msg.id {
		return nil
	}
	if !m.inSessionChat() || v.taskID != m.activeTaskID || v.hostSeq != m.hostSwitchSeq {
		m.closeVoice()
		return nil
	}
	if msg.err != nil || len(msg.pcm) == 0 {
		m.closeVoice()
		if msg.err != nil {
			m.setErrorToast(msg.err.Error())
		} else {
			m.setErrorToast("No audio captured. Try again.")
		}
		return nil
	}
	v.pcm = msg.pcm
	v.duration = time.Duration(len(msg.pcm)) * time.Second / (voice.Rate * 2)
	return m.startVoiceTranscription(msg.autoSend)
}

func (m *Model) handleVoiceTranscribed(msg voiceTranscribedMsg) (tea.Model, tea.Cmd) {
	v := m.voice
	if v == nil || v.id != msg.id {
		return m, nil
	}
	if !m.inSessionChat() || v.taskID != m.activeTaskID || v.hostSeq != m.hostSwitchSeq {
		m.closeVoice()
		return m, nil
	}
	if msg.err != nil {
		errText := msg.err.Error()
		if strings.Contains(strings.ToLower(errText), "no speech detected") {
			m.closeVoice()
			m.setToast(errText)
			return m, nil
		}
		// Keep captured PCM in RAM so the user can retry without re-recording.
		v.phase = voiceRetry
		v.lastErr = errText
		v.cancelTranscribe = nil
		m.setErrorToast(errText + " — Enter to retry or Esc to discard")
		return m, nil
	}

	text := strings.TrimSpace(msg.text)
	m.closeVoice()
	if text == "" {
		m.setToast("No speech detected. Try again.")
		return m, nil
	}

	m.insertVoiceTranscript(text)
	if msg.autoSend {
		if m.hostConnecting != "" {
			m.setToast("Transcribed into composer (still connecting to host)")
			return m, nil
		}
		if snap, ok := m.mgr.Snapshot(m.activeTaskID); ok {
			txt := strings.TrimSpace(string(m.inputRunes))
			if txt != "" {
				atts := append([]core.Attachment(nil), m.attachments...)
				if m.onRemoteHost() && len(atts) > 0 {
					return m, m.sendRemoteAttachmentsCmd(remoteSendPrompt, m.activeTaskID, txt, atts, "")
				}
				return m.sendPromptText(snap, txt, atts)
			}
		}
	}
	return m, nil
}

func (m *Model) insertVoiceTranscript(text string) {
	m.resetPromptHistory()
	pos := min(max(0, m.inputPos), len(m.inputRunes))
	needSpaceBefore := pos > 0 && !isVoiceSpace(m.inputRunes[pos-1])
	needSpaceAfter := pos < len(m.inputRunes) && !isVoiceSpace(m.inputRunes[pos])
	var ins strings.Builder
	if needSpaceBefore {
		ins.WriteByte(' ')
	}
	ins.WriteString(text)
	if needSpaceAfter {
		ins.WriteByte(' ')
	}
	insRunes := []rune(ins.String())
	next := make([]rune, 0, len(m.inputRunes)+len(insRunes))
	next = append(next, m.inputRunes[:pos]...)
	next = append(next, insRunes...)
	next = append(next, m.inputRunes[pos:]...)
	m.inputRunes = next
	m.inputPos = pos + len(insRunes)
	if needSpaceAfter && m.inputPos > 0 {
		m.inputPos--
	}
	m.slashHidden = false
	m.mentionHidden = false
}

func isVoiceSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n'
}

// handleVoiceKey intercepts keyboard input while voice mode is active in Chat.
func (m *Model) handleVoiceKey(key string) (bool, tea.Cmd) {
	v := m.voice
	if v == nil {
		return false, nil
	}
	switch key {
	case "esc", "ctrl+c":
		m.closeVoice()
		m.setToast("Voice cancelled")
		return true, nil
	case "enter", " ", "alt+m", "µ":
		switch v.phase {
		case voiceRecording:
			return true, m.finishVoiceRecording(v.autoSend)
		case voiceRecorded, voiceRetry:
			return true, m.startVoiceTranscription(v.autoSend)
		}
		return true, nil
	case "alt+s", "ß":
		switch v.phase {
		case voiceRecording:
			return true, m.finishVoiceRecording(true)
		case voiceRecorded, voiceRetry:
			return true, m.startVoiceTranscription(true)
		}
		return true, nil
	case "s":
		if v.phase == voiceRecording {
			return true, m.finishVoiceRecording(v.autoSend)
		}
		return true, nil
	case "r":
		if v.phase == voiceRetry {
			return true, m.startVoiceTranscription(v.autoSend)
		}
		return true, nil
	}
	// Swallow stray typing while voice mode is open so keys don't corrupt the draft.
	return true, nil
}

func (m *Model) handleVoiceBarClick(x int) (bool, tea.Cmd) {
	v := m.voice
	if v == nil {
		return false, nil
	}
	if v.cancelX1 >= v.cancelX0 && x >= v.cancelX0 && x <= v.cancelX1 {
		m.closeVoice()
		m.setToast("Voice cancelled")
		return true, nil
	}
	if v.sendX1 >= v.sendX0 && x >= v.sendX0 && x <= v.sendX1 {
		if v.phase == voiceRecording {
			return true, m.finishVoiceRecording(true)
		}
		if v.phase == voiceRecorded || v.phase == voiceRetry {
			return true, m.startVoiceTranscription(true)
		}
		return true, nil
	}
	if v.stopX1 >= v.stopX0 && x >= v.stopX0 && x <= v.stopX1 {
		if v.phase == voiceRecording {
			return true, m.finishVoiceRecording(v.autoSend)
		}
		if v.phase == voiceRecorded || v.phase == voiceRetry {
			return true, m.startVoiceTranscription(v.autoSend)
		}
		return true, nil
	}
	return false, nil
}

var voiceWaveGlyphs = []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

func renderVoiceWaveform(samples []voice.LevelSample, bars int, paused bool) string {
	if bars <= 0 {
		return ""
	}
	var b strings.Builder
	start := max(0, len(samples)-bars)
	visible := samples[start:]
	pad := bars - len(visible)
	for i := 0; i < pad; i++ {
		b.WriteString(styleDim.Render("▁"))
	}
	for _, s := range visible {
		lvl := s.Level
		if lvl < 0 {
			lvl = 0
		}
		if lvl > 1 {
			lvl = 1
		}
		idx := int(lvl*float64(len(voiceWaveGlyphs)-1) + 0.5)
		if idx < 0 {
			idx = 0
		}
		if idx >= len(voiceWaveGlyphs) {
			idx = len(voiceWaveGlyphs) - 1
		}
		ch := string(voiceWaveGlyphs[idx])
		switch {
		case paused:
			b.WriteString(styleMuted.Render(ch))
		case s.Hot:
			b.WriteString(styleErrBadge.Render(ch))
		case lvl < 0.08:
			b.WriteString(styleDim.Render(ch))
		default:
			b.WriteString(stylePromptCaret.Render(ch))
		}
	}
	return b.String()
}

func formatVoiceClock(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	secs := int(d / time.Second)
	return fmt.Sprintf("%d:%02d", secs/60, secs%60)
}

func (m *Model) renderVoiceBar(width int, spin string) string {
	v := m.voice
	if v == nil || width <= 0 {
		return ""
	}
	v.stopX0, v.stopX1 = 0, -1
	v.sendX0, v.sendX1 = 0, -1
	v.cancelX0, v.cancelX1 = 0, -1

	var left string
	var stopPlain, sendPlain, cancelPlain string
	showWave := false
	wavePaused := false

	switch v.phase {
	case voiceRecording:
		dot := styleErrBadge.Render("●")
		if (int(v.duration/(500*time.Millisecond)))%2 == 1 {
			dot = styleDim.Render("●")
		}
		left = " " + dot + " " + styleText.Render(formatVoiceClock(v.duration))
		if v.autoSend {
			left += " " + styleWarnBadge.Render("→send")
		}
		showWave = true
		stopPlain = "Enter stop"
		if !v.autoSend {
			sendPlain = "Alt+S send"
		}
		cancelPlain = "Esc cancel"

	case voiceRecorded:
		left = " " + styleWarnBadge.Render("●") + " " + styleText.Render("Recorded "+formatVoiceClock(v.duration))
		showWave = true
		wavePaused = true
		stopPlain = "Enter transcribe"
		sendPlain = "Alt+S send"
		cancelPlain = "Esc discard"

	case voiceTranscribing:
		waitStr := formatVoiceClock(v.duration)
		left = " " + renderSpinner(spin, "voice") + " " + styleText.Render("Transcribing "+waitStr+"…")
		if v.autoSend {
			left += " " + styleDim.Render("(auto-send)")
		}
		cancelPlain = "Esc cancel"

	case voiceRetry:
		left = " " + styleErrBadge.Render("✗") + " " + styleText.Render("Transcription failed")
		stopPlain = "Enter retry"
		cancelPlain = "Esc discard"
	}

	leftW := lipgloss.Width(left)
	// Build right-side actions, gracefully dropping optional Alt+S hint on narrow terminals.
	buildActions := func(includeSend bool) (rendered string, totalW int, stopRel, sendRel, cancelRel [2]int) {
		stopRel = [2]int{0, -1}
		sendRel = [2]int{0, -1}
		cancelRel = [2]int{0, -1}
		var b strings.Builder
		cur := 0
		sep := styleDim.Render(" · ")
		add := func(plain string, st lipgloss.Style, dst *[2]int) {
			if plain == "" {
				return
			}
			if cur > 0 {
				b.WriteString(sep)
				cur += 3
			}
			w := lipgloss.Width(plain)
			dst[0] = cur
			dst[1] = cur + w - 1
			b.WriteString(st.Render(plain))
			cur += w
		}
		add(stopPlain, styleSelectName, &stopRel)
		if includeSend {
			add(sendPlain, styleMuted, &sendRel)
		}
		add(cancelPlain, styleDim, &cancelRel)
		return b.String(), cur, stopRel, sendRel, cancelRel
	}

	actions, actionsW, stopRel, sendRel, cancelRel := buildActions(true)
	minWave := 8
	if !showWave {
		minWave = 0
	}
	if sendPlain != "" && leftW+2+minWave+2+actionsW+1 > width {
		actions, actionsW, stopRel, sendRel, cancelRel = buildActions(false)
	}

	var mid string
	midW := 0
	if showWave {
		availWave := width - leftW - actionsW - 5
		if availWave >= 6 {
			bars := min(32, availWave)
			mid = "  " + renderVoiceWaveform(v.samples, bars, wavePaused)
			midW = 2 + bars
		}
	}

	gap := width - leftW - midW - actionsW - 1
	if gap < 2 {
		gap = 2
	}
	actionsStart := leftW + midW + gap
	if stopRel[1] >= stopRel[0] {
		v.stopX0 = actionsStart + stopRel[0]
		v.stopX1 = actionsStart + stopRel[1]
	}
	if sendRel[1] >= sendRel[0] {
		v.sendX0 = actionsStart + sendRel[0]
		v.sendX1 = actionsStart + sendRel[1]
	}
	if cancelRel[1] >= cancelRel[0] {
		v.cancelX0 = actionsStart + cancelRel[0]
		v.cancelX1 = actionsStart + cancelRel[1]
	}

	return clipANSIWidth(left+mid+strings.Repeat(" ", gap)+actions, width)
}
