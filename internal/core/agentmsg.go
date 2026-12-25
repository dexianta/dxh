package core

import (
	"fmt"
	"strings"
)

const (
	agentMsgPrefix   = "[Message from "
	agentReplyPrefix = "[Reply from "
	agentMetaPrefix  = "[dxh-meta:"
)

// AgentMessageMode describes how a cross-session agent message was delivered so the
// receiving agent knows whether the sender is blocked waiting or expects an async reply.
type AgentMessageMode string

const (
	AgentMsgSync  AgentMessageMode = "sync"
	AgentMsgAsync AgentMessageMode = "async"
	AgentMsgReply AgentMessageMode = "reply"
)

// AgentMessageOptions controls how a cross-session message is wrapped for delivery.
type AgentMessageOptions struct {
	FromName string
	FromID   string // sender's exact dxh task ID; when empty no routing meta footer is appended
	Body     string
	Mode     AgentMessageMode
}

// FormatAgentMessage wraps a cross-session message for delivery to the target harness:
// "[Message from <sender>]: <body>". The sender label is cleaned first (see
// CleanAgentLabel), so labels never nest.
func FormatAgentMessage(from, body string) string {
	return FormatAgentMessageWithOptions(AgentMessageOptions{
		FromName: from,
		Body:     body,
	})
}

// FormatAgentMessageWithOptions wraps a cross-session message with optional sender ID and
// mode-aware routing guidance so the target agent knows whether to reply directly or via
// `dxh send <id> "..." --no-wait`.
func FormatAgentMessageWithOptions(opts AgentMessageOptions) string {
	from := CleanAgentLabel(opts.FromName)
	prefix := agentMsgPrefix
	if opts.Mode == AgentMsgReply {
		prefix = agentReplyPrefix
	}
	header := opts.Body
	if from != "" {
		header = prefix + from + "]: " + opts.Body
	}
	fromID := strings.TrimSpace(opts.FromID)
	if fromID == "" || from == "" {
		return header
	}
	var guidance string
	switch opts.Mode {
	case AgentMsgSync:
		guidance = fmt.Sprintf(
			"Sender is waiting synchronously for this turn. Reply directly in your response; dxh will return it to %s automatically. Do not call `dxh send %s` during this turn.",
			from, fromID,
		)
	case AgentMsgAsync:
		guidance = fmt.Sprintf(
			"Sender is not blocked waiting. To reply or ask a follow-up, run `dxh send %s \"<reply>\" --no-wait` (skip empty acknowledgments). If you finish without messaging %s, dxh will forward your final reply once.",
			fromID, from,
		)
	case AgentMsgReply:
		guidance = fmt.Sprintf(
			"Automatic reply from %s. Continue with the user or follow up via `dxh send %s \"<msg>\" --no-wait` if needed (do not send empty acknowledgments).",
			from, fromID,
		)
	default:
		return header
	}
	return fmt.Sprintf("%s\n\n%s from=%q id=%q mode=%q — %s]", header, agentMetaPrefix, from, fromID, opts.Mode, guidance)
}

// StripAgentMessageMeta removes any trailing "[dxh-meta: ...]" routing block appended by
// FormatAgentMessageWithOptions so UI timelines and previews show only the clean message.
func StripAgentMessageMeta(text string) string {
	trimmed := strings.TrimRight(text, " \t\r\n")
	if !strings.HasSuffix(trimmed, "]") {
		return text
	}
	idx := strings.LastIndex(trimmed, "\n"+agentMetaPrefix)
	if idx < 0 {
		if strings.HasPrefix(trimmed, agentMetaPrefix) {
			return ""
		}
		return text
	}
	return strings.TrimRight(trimmed[:idx], " \t\r\n")
}

// ParseAgentMessage splits "[Message from <sender>]: <body>" or "[Reply from <sender>]: <body>"
// into sender and body, stripping any trailing "[dxh-meta: ...]" routing footer.
func ParseAgentMessage(text string) (from, body string, ok bool) {
	from, body, _, ok = ParseAgentMessageDetailed(text)
	return from, body, ok
}

// ParseAgentMessageDetailed splits an agent message envelope and reports whether it was
// an automatic one-shot reply ("[Reply from ...]:") rather than a normal message.
func ParseAgentMessageDetailed(text string) (from, body string, isReply, ok bool) {
	s := strings.TrimLeft(StripAgentMessageMeta(StripTopicsPromptPrefix(text)), " \t\r\n")
	prefix := ""
	switch {
	case strings.HasPrefix(s, agentMsgPrefix):
		prefix = agentMsgPrefix
	case strings.HasPrefix(s, agentReplyPrefix):
		prefix = agentReplyPrefix
		isReply = true
	default:
		return "", "", false, false
	}
	depth := 1
	for i := len(prefix); i < len(s); i++ {
		switch s[i] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				rest := s[i+1:]
				if !strings.HasPrefix(rest, ":") {
					return "", "", false, false
				}
				from = CleanAgentLabel(s[len(prefix):i])
				if from == "" {
					return "", "", false, false
				}
				return from, strings.TrimLeft(rest[1:], " "), isReply, true
			}
		}
	}
	return "", "", false, false
}

// CleanAgentLabel strips "[Message from …]: " / "[Reply from …]: " envelopes from a sender
// label or session name, e.g. a session auto-titled from a first prompt that was itself an
// agent message.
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
