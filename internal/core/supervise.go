package core

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Supervision is another agent checking a session's work after each of its turns and sending
// it back until the work is done (/supervise).
type Supervision struct {
	Phase        SupervisePhase `json:"phase,omitempty"`
	SupervisorID string         `json:"supervisor_id,omitempty"` // its session, once it has one
	Harness      Harness        `json:"harness,omitempty"`
	Model        string         `json:"model,omitempty"`
	Effort       string         `json:"effort,omitempty"`
	Instruction  string         `json:"instruction,omitempty"` // to the supervisor; "" = see that the user's request gets done
	Round        int            `json:"round,omitempty"`
	MaxRounds    int            `json:"max_rounds,omitempty"`
	Note         string         `json:"note,omitempty"` // why it needs the user, or what it waits for
	Due          bool           `json:"due,omitempty"`  // a turn ended and hasn't been checked yet
	StartedAt    time.Time      `json:"started_at,omitzero"`
}

type SupervisePhase string

const (
	SuperviseOff      SupervisePhase = ""
	SuperviseWaiting  SupervisePhase = "waiting"   // for the session to finish a turn
	SuperviseChecking SupervisePhase = "checking"  // the supervisor is at work
	SuperviseNeedsYou SupervisePhase = "needs_you" // stopped until the user says something
)

// SuperviseRequest turns supervision on. What is left empty is taken from the session's last
// supervision, else a default.
type SuperviseRequest struct {
	Harness     Harness `json:"harness,omitempty"`
	Model       string  `json:"model,omitempty"`
	Effort      string  `json:"effort,omitempty"`
	Instruction string  `json:"instruction,omitempty"`
	Again       bool    `json:"again,omitempty"` // as it was last time, instruction and model included
}

// On reports whether the session is supervised.
func (s *Supervision) On() bool { return s != nil && s.Phase != SuperviseOff }

// Busy reports whether the supervisor is checking, or about to: the session looks idle but
// isn't waiting for the user.
func (s *Supervision) Busy() bool {
	return s != nil && (s.Phase == SuperviseChecking || s.Phase == SuperviseWaiting && s.Due)
}

// NeedsYou reports whether supervision stopped to ask the user.
func (s *Supervision) NeedsYou() bool { return s != nil && s.Phase == SuperviseNeedsYou }

// Status is where supervision is, in words: "round 2 of 5 · checking the changes".
func (s *Supervision) Status() string {
	if !s.On() {
		return ""
	}
	if s.Phase == SuperviseNeedsYou {
		if s.Note == "" {
			return "needs you"
		}
		return "needs you: " + s.Note
	}
	round := fmt.Sprintf("round %d of %d", max(s.Round, 1), s.MaxRounds)
	switch {
	case s.Phase == SuperviseChecking:
		return round + " · checking the work"
	case s.Note != "":
		return round + " · " + s.Note
	}
	return round
}

// DefaultSupervisor picks who supervises a session on worker: another agent when there is one.
func DefaultSupervisor(worker Harness, available []Harness) Harness {
	for _, h := range []Harness{HarnessCodex, HarnessClaude, HarnessAgy} {
		if h != worker && slices.Contains(available, h) {
			return h
		}
	}
	return worker
}

const supervisorLabelSep = " supervisor · "

// SupervisorLabel is who a supervisor's messages are from: "codex supervisor · round 1 of 5".
// The label carries the round so that it survives in the harness's own transcript.
func SupervisorLabel(h Harness, status string) string {
	return string(h) + supervisorLabelSep + status
}

// ParseSupervisorLabel splits a SupervisorLabel.
func ParseSupervisorLabel(from string) (h Harness, status string, ok bool) {
	name, status, found := strings.Cut(from, supervisorLabelSep)
	if h = Harness(name); !found || (h != HarnessAgy && h != HarnessCodex && h != HarnessClaude) {
		return "", "", false
	}
	return h, status, true
}

// FormatSupervisorMessage is what a supervisor sends back to the session.
func FormatSupervisorMessage(h Harness, status, body string) string {
	return FormatAgentMessage(SupervisorLabel(h, status), body) + "\n\n" + agentMetaPrefix +
		` mode="supervise" — From the supervisor agent the user turned on for this session, not from the user. ` +
		"Work on it and answer here as usual; it reads your answer when you finish. It may have changed files itself. " +
		"It can't approve anything for the user: releases, pushes, deletions and questions you asked the user still need the user. " +
		"If you disagree with it, say why instead of complying.]"
}
