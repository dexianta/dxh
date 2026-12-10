package manager

import "github.com/dexianta/dxh/internal/core"

// Background-first: a claude session queues the user's new messages until its turn ends, so a
// long build or test run in the foreground keeps the user waiting. dxh asks claude to run long
// work in the background instead and end its turn, so the user can keep talking; claude is told
// when the work finishes and carries on then. On by default; /background off turns it off.
// Not for sessions another agent spawned (that agent waits on their answer), nor for codex
// (it takes new messages mid-turn) or agy (no way to add an instruction; dxh steers into its
// turns while it waits on background work).
const backgroundFirstSettingKey = "agent_background_first"

const backgroundFirstPrompt = `You're running inside dxh, a terminal app where the user can keep sending messages while you work, but their messages wait until your turn ends. So keep turns short when the work is long: run anything likely to take more than a minute or so (a build, a full test suite, a long search) in the background, then end your turn with a line saying what's running. Don't sleep or poll while it runs; you'll be told when it finishes, and can carry on then. A long investigation can go to a background agent the same way, but that uses more of the user's usage, so prefer background commands. Stay in the foreground when the next step can't go on without the result, or when the user asks you to. When a message starts with "[Message from …]", another agent sent it and is waiting for your answer: finish the work before you reply.`

// BackgroundFirst reports whether claude sessions are asked to run long work in the background.
func (m *Manager) BackgroundFirst() bool { return m.Setting(backgroundFirstSettingKey) != "off" }

// SetBackgroundFirst turns it on or off for sessions started or resumed from now on.
func (m *Manager) SetBackgroundFirst(on bool) error {
	val := ""
	if !on {
		val = "off"
	}
	return m.SaveSetting(backgroundFirstSettingKey, val)
}

// backgroundFirstFor is the instruction a session's harness process starts with ("" for none).
func (m *Manager) backgroundFirstFor(harness core.Harness, parentTaskID string) string {
	if harness != core.HarnessClaude || parentTaskID != "" || !m.BackgroundFirst() {
		return ""
	}
	return backgroundFirstPrompt
}
