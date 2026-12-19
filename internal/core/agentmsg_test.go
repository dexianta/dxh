package core

import "testing"

func TestParseAgentMessage(t *testing.T) {
	for _, tc := range []struct {
		in, from, body string
		ok             bool
	}{
		{"[Message from rssb pipeline]: Second-pass audit", "rssb pipeline", "Second-pass audit", true},
		// An older nested label (a sender session auto-named from an agent message).
		{"[Message from [Message from rssb pipeline]: You are perfo…]: Second-pass audit", "You are perfo…", "Second-pass audit", true},
		{"[Message from a]:\nline1\nline2", "a", "\nline1\nline2", true},
		{"hello [Message from a]: x", "", "", false},
		{"[Message from a] no colon", "", "", false},
		{"[Message from ]: x", "", "", false},
	} {
		from, body, ok := ParseAgentMessage(tc.in)
		if ok != tc.ok || from != tc.from || (ok && body != tc.body) {
			t.Errorf("ParseAgentMessage(%q) = %q, %q, %v; want %q, %q, %v", tc.in, from, body, ok, tc.from, tc.body, tc.ok)
		}
	}
	if got := FormatAgentMessage("[Message from x]: child task", "hi"); got != "[Message from child task]: hi" {
		t.Fatalf("FormatAgentMessage must not nest labels: %q", got)
	}

	asyncMsg := FormatAgentMessageWithOptions(AgentMessageOptions{
		FromName: "planner",
		FromID:   "task-123",
		Body:     "Check auth.go",
		Mode:     AgentMsgAsync,
	})
	if from, body, isReply, ok := ParseAgentMessageDetailed(asyncMsg); !ok || isReply || from != "planner" || body != "Check auth.go" {
		t.Fatalf("ParseAgentMessageDetailed(async) = (%q, %q, %v, %v)", from, body, isReply, ok)
	}

	replyMsg := FormatAgentMessageWithOptions(AgentMessageOptions{
		FromName: "reviewer",
		FromID:   "task-456",
		Body:     "Looks good.",
		Mode:     AgentMsgReply,
	})
	if from, body, isReply, ok := ParseAgentMessageDetailed(replyMsg); !ok || !isReply || from != "reviewer" || body != "Looks good." {
		t.Fatalf("ParseAgentMessageDetailed(reply) = (%q, %q, %v, %v)", from, body, isReply, ok)
	}
}
