package core

import "strings"

const agentMsgPrefix = "[Message from "

// FormatAgentMessage wraps a cross-session message for delivery to the target harness:
// "[Message from <sender>]: <body>". The sender label is cleaned first (see
// CleanAgentLabel), so labels never nest.
func FormatAgentMessage(from, body string) string {
	return agentMsgPrefix + CleanAgentLabel(from) + "]: " + body
}

// ParseAgentMessage splits "[Message from <sender>]: <body>" into sender and body. Brackets
// inside the sender are matched, so an older nested label like
// "[Message from [Message from a]: hi]: body" still parses. ok=false for anything else.
func ParseAgentMessage(text string) (from, body string, ok bool) {
	s := strings.TrimLeft(text, " \t\r\n")
	if !strings.HasPrefix(s, agentMsgPrefix) {
		return "", "", false
	}
	depth := 1
	for i := len(agentMsgPrefix); i < len(s); i++ {
		switch s[i] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				rest := s[i+1:]
				if !strings.HasPrefix(rest, ":") {
					return "", "", false
				}
				from = CleanAgentLabel(s[len(agentMsgPrefix):i])
				if from == "" {
					return "", "", false
				}
				return from, strings.TrimLeft(rest[1:], " "), true
			}
		}
	}
	return "", "", false
}

// CleanAgentLabel strips "[Message from …]: " envelopes from a sender label or session
// name, e.g. a session auto-titled from a first prompt that was itself an agent message.
func CleanAgentLabel(label string) string {
	label = strings.TrimSpace(label)
	for {
		_, body, ok := ParseAgentMessage(label)
		if !ok {
			return label
		}
		label = strings.TrimSpace(body)
	}
}
