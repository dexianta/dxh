package work

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

// ReasoningEffortAuto enables automatic per-turn monotonic reasoning effort
// escalation ("low" -> "medium" -> "high"). Literal "auto" is never sent on the wire.
const ReasoningEffortAuto = "auto"

var (
	autoReasoningBand  = []string{"low", "medium", "high"}
	defaultAutoEfforts = []string{"auto", "low", "medium", "high"}
)

const (
	autoFailureThreshold       = 2
	autoHighFailureThreshold   = 3
	autoHighFailureRounds      = 2
	autoRepeatThreshold        = 1
	autoHighRepeatThreshold    = 2
	autoLowStepCeiling         = 8
	autoMediumStepCeiling      = 10
)

func isValidReasoningEffort(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "auto", "none", "minimal", "low", "medium", "high", "xhigh":
		return true
	default:
		return false
	}
}

// resolveSingleShotEffort maps "auto" to a concrete low-latency effort for
// single-shot background calls (such as topic summaries or skill detection).
func resolveSingleShotEffort(effort string) string {
	e := strings.ToLower(strings.TrimSpace(effort))
	if e == ReasoningEffortAuto {
		return "low"
	}
	return e
}

// autoReasoningRescueOnly reports whether mid-turn effort changes should be
// restricted to hard failure/loop signals because the endpoint bills full
// uncached prompt writes when reasoning_effort changes mid-turn.
func autoReasoningRescueOnly(endpoint string) bool {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case host == "api.openai.com",
		host == "api.anthropic.com",
		strings.HasSuffix(host, ".openai.azure.com"),
		strings.HasPrefix(host, "bedrock-runtime."),
		strings.HasSuffix(host, "-aiplatform.googleapis.com"),
		host == "aiplatform.googleapis.com":
		return true
	default:
		return false
	}
}

// rejectedReasoningEffort reports whether an OpenAI-compatible server rejected
// the request specifically because of reasoning_effort so the agent can retry
// once without that field.
func rejectedReasoningEffort(status int, body []byte, sentEffort bool) bool {
	if !sentEffort {
		return false
	}
	if status != http.StatusBadRequest && status != http.StatusUnprocessableEntity {
		return false
	}
	return strings.Contains(strings.ToLower(string(body)), "reasoning_effort")
}

type toolStepOutcome struct {
	name   string
	args   string
	failed bool
}

type autoReasoningState struct {
	rescueOnly        bool
	tierIndex         int
	tierSteps         int
	tierFailures      int
	tierFailureRounds int
	tierRepeats       int
	seenCalls         map[string]int
}

func newAutoReasoning(endpoint string, hasAttachments bool) *autoReasoningState {
	start := 0
	if hasAttachments {
		start = 1
	}
	return &autoReasoningState{
		rescueOnly: autoReasoningRescueOnly(endpoint),
		tierIndex:  start,
		seenCalls:  make(map[string]int),
	}
}

func (ar *autoReasoningState) current() string {
	if ar == nil {
		return ""
	}
	if ar.tierIndex < 0 {
		return autoReasoningBand[0]
	}
	if ar.tierIndex >= len(autoReasoningBand) {
		return autoReasoningBand[len(autoReasoningBand)-1]
	}
	return autoReasoningBand[ar.tierIndex]
}

func normalizeToolCallSig(name, rawArgs string) string {
	trimmed := strings.TrimSpace(rawArgs)
	if trimmed != "" {
		var buf bytes.Buffer
		if json.Compact(&buf, []byte(trimmed)) == nil {
			trimmed = buf.String()
		}
	}
	return name + "\x00" + trimmed
}

func (ar *autoReasoningState) observeRound(outcomes []toolStepOutcome) bool {
	if ar == nil {
		return false
	}
	ar.tierSteps++
	roundFailures := 0
	for _, o := range outcomes {
		if o.failed {
			roundFailures++
		}
		sig := normalizeToolCallSig(o.name, o.args)
		ar.seenCalls[sig]++
		if ar.seenCalls[sig] >= 2 {
			ar.tierRepeats++
		}
	}
	if roundFailures > 0 {
		ar.tierFailures += roundFailures
		ar.tierFailureRounds++
	}
	return ar.maybeEscalate()
}

func (ar *autoReasoningState) maybeEscalate() bool {
	if ar == nil || ar.tierIndex >= len(autoReasoningBand)-1 {
		return false
	}
	secondJump := ar.tierIndex >= 1
	failThreshold := autoFailureThreshold
	repeatThreshold := autoRepeatThreshold
	stepCeiling := autoLowStepCeiling
	if secondJump {
		failThreshold = autoHighFailureThreshold
		repeatThreshold = autoHighRepeatThreshold
		stepCeiling = autoMediumStepCeiling
	}

	escalate := false
	switch {
	case ar.rescueOnly:
		if ar.tierFailures >= failThreshold && ar.tierFailureRounds >= autoHighFailureRounds {
			escalate = true
		} else if ar.tierRepeats >= autoHighRepeatThreshold {
			escalate = true
		}
	case ar.tierFailures >= failThreshold && (!secondJump || ar.tierFailureRounds >= autoHighFailureRounds):
		escalate = true
	case ar.tierRepeats >= repeatThreshold:
		escalate = true
	case ar.tierSteps >= stepCeiling:
		escalate = true
	}
	if !escalate {
		return false
	}
	ar.tierIndex++
	ar.tierSteps = 0
	ar.tierFailures = 0
	ar.tierFailureRounds = 0
	ar.tierRepeats = 0
	return true
}
