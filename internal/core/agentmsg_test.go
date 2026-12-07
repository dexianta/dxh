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
}
