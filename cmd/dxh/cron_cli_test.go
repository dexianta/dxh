package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/bridge"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestCronCLI(t *testing.T) {
	if !isKnownSubcommand("cron") || !isKnownSubcommand("schedule") {
		t.Fatal("cron and schedule must take precedence over directories of the same name")
	}
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &cliEchoAdapter{h: h, events: make(chan core.Event, 16)}, nil
	})
	client := bridge.NewClientWithHTTP(&http.Client{Transport: cliRoundTripper{h: bridge.NewHandler(mgr)}})
	dir := t.TempDir()
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := runBridgeCron(client, args, strings.NewReader("from stdin\n"), &out)
		return out.String(), err
	}
	expect := func(want string, args ...string) string {
		t.Helper()
		out, err := run(args...)
		if err != nil || !strings.Contains(out, want) {
			t.Fatalf("cron %q: %v, want %q in:\n%s", args, err, want, out)
		}
		return out
	}

	expect("No scheduled jobs", "--project", dir)
	expect("Added Morning", "add", "0 9 * * 1-5", "Review", "the", "diff", "--harness", "claude", "--name", "Morning", "--cwd", dir, "--tz", "Europe/Berlin", "--topic", "reviews")
	jobs := mgr.CronList("")
	if len(jobs) != 1 || jobs[0].Prompt != "Review the diff" || jobs[0].Timezone != "Europe/Berlin" || jobs[0].TopicSlug != "reviews" || jobs[0].Cwd != dir {
		t.Fatalf("added %+v", jobs)
	}
	id := jobs[0].ID
	expect("Weekdays at 09:00", "list", "--project", dir)
	expect(id, "--all")
	expect("Every 30m", "edit", "Morning", "--schedule", "every 30m", "--prompt", "-", "--session", "reuse", "--overlap", "queue", "--permission", "ask")
	if got, _ := mgr.CronGet(id); got.Prompt != "from stdin" || got.SessionMode != core.CronSessionReuse || got.OverlapPolicy != core.CronOverlapQueue ||
		got.Permission != core.PermAsk || got.Name != "Morning" || got.Cwd != dir {
		t.Fatalf("edited %+v", got)
	}
	expect("next run: off", "disable", id)
	expect("Turned on", "enable", id)
	expect("Started in session t_", "run", id)
	expect("manual", "history", id, "--limit", "5")
	var history bridge.CronHistoryResponse
	if err := json.Unmarshal([]byte(expect(id, "history", id, "--json")), &history); err != nil || len(history.Runs) != 1 {
		t.Fatal(history, err)
	}
	expect("Deleted Morning", "rm", id)
	expect("[]", "list", "--all", "--json")
	expect("next run: off", "add", "@daily", "later", "--harness", "codex", "--cwd", dir, "--disabled", "--once")
	expect("Schedules (quote them)", "--help")
	expect("Schedules (quote them)", "add", "--help")

	for _, args := range [][]string{
		{"frobnicate"}, {"add", "@daily"}, {"add", "@daily", "x", "--cwd", dir}, {"add", "soon", "x", "--harness", "claude"},
		{"add", "@daily", "x", "--harness", "gpt"}, {"edit", id}, {"edit", "later"}, {"rm"}, {"run", "nothing"}, {"list", "--all", "--project", dir},
	} {
		if out, err := run(args...); err == nil {
			t.Errorf("cron %q accepted:\n%s", args, out)
		}
	}
}
