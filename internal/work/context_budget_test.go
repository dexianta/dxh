package work

import (
	"strings"
	"testing"
)

func TestContextBudgetPinsCurrentExchange(t *testing.T) {
	msgs := []chatMessage{{Role: "system", Content: "rules"}, {Role: "user", Content: "request"}, {Role: "assistant", ToolCalls: []openAIToolCall{{ID: "a"}, {ID: "b"}}}, {Role: "tool", ToolCallID: "a", Content: strings.Repeat("x", 50000)}, {Role: "tool", ToolCallID: "b", Content: "ok"}}
	for _, history := range [][]chatMessage{nil, {{Role: "user", Content: "older"}, {Role: "assistant", Content: "prior"}}} {
		in := append([]chatMessage{msgs[0]}, history...)
		in = append(in, msgs[1:]...)
		out, err := trimMessagesForContext(in, 8192)
		if err != nil || len(out) != 5 || out[1].Content != "request" || out[3].ToolCallID != "a" || out[4].ToolCallID != "b" {
			t.Fatalf("invalid exchange: %v (%d)", err, len(out))
		}
		n := 0
		for _, m := range out {
			n += messageBytes(m)
		}
		if n > 8192*3 || len(msgs[3].Content.(string)) != 50000 {
			t.Fatal("budget exceeded or history mutated")
		}
	}
	msgs[1].Content = strings.Repeat("x", 30000)
	if _, err := trimMessagesForContext(msgs, 8192); err == nil {
		t.Fatal("mandatory overflow ignored")
	}
}

func TestTodoSourceURL(t *testing.T) {
	for _, s := range []string{"javascript:alert(1)", "data:text/plain,x", "//example.org", "https:opaque", "file:///tmp/x", "http://"} {
		if todoSourceURL(s) != "" {
			t.Errorf("accepted %q", s)
		}
	}
	for _, s := range []string{"https://example.org/a?q=b", "http://localhost:8080/"} {
		if todoSourceURL(" "+s+" ") != s {
			t.Error(s)
		}
	}
}
