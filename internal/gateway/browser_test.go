package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/remote"
	"github.com/dexianta/dxh/internal/store"
)

// Seed history without starting a harness or depending on any user's transcripts.
func browserAgent(t *testing.T, p *portal, e Enrollment, owner string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "atlas")
	st, err := store.Open(filepath.Join(dir, "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for i, title := range []string{owner + "’s release plan", "API documentation", "Review the login flow"} {
		id := fmt.Sprintf("task-%s-%d", owner, i)
		at := time.Now().Add(-time.Duration(i+1) * time.Hour)
		task := core.Task{ID: id, Name: title, CustomName: true, Cwd: dir, ActiveHarness: core.HarnessCodex, ActiveRunID: "run-" + id, State: core.StateIdle, CreatedAt: at, UpdatedAt: at}
		run := core.Run{ID: task.ActiveRunID, TaskID: id, Harness: task.ActiveHarness, Cwd: dir, CreatedAt: at, UpdatedAt: at}
		if err = st.CreateTaskAndRun(task, run); err != nil {
			t.Fatal(err)
		}
		if i != 0 {
			continue
		}
		for j, line := range []struct {
			kind core.EventType
			text string
		}{
			{core.EventUserMessage, "What’s left before we ship the new dashboard?"},
			{core.EventTextDelta, "The release branch is ready. Two checks remain before launch.\n\n- Verify the activity chart on mobile.\n- Confirm the export works with the new date filter."},
			{core.EventTurnDone, ""},
			{core.EventUserMessage, "Start with the mobile layout. What should we check?"},
			{core.EventTextDelta, "I’d check the smallest screen first. At **320 px**, the date filter and chart should both fit without horizontal scrolling.\n\nThen rotate the phone and confirm the selected range stays in place."},
			{core.EventTurnDone, ""},
		} {
			if _, err = st.AppendEvent(core.Event{Type: line.kind, Text: line.text, TaskID: id, RunID: run.ID, Harness: task.ActiveHarness, Timestamp: at.Add(time.Duration(j) * time.Minute)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	m, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	a, err := remote.StartAgent(m, remote.AgentConfig{ServerURL: p.url, HostToken: e.HostSecret, DefaultTaskID: "task-" + owner + "-0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Stop)
	waitFor(t, func() bool { return a.Status().Connected })
}

// DXH_DEVICE_BROWSER=1 go test -race -run TestGatewayBrowser ./internal/gateway
// Node and the test harness exchange mail and admin events over pipes. No test
// endpoints are exposed on the portal, and the browser uses the real API.
func TestGatewayBrowser(t *testing.T) {
	if os.Getenv("DXH_DEVICE_BROWSER") != "1" {
		t.Skip("requires Playwright Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	defer cancel()
	p := setup(t, Config{GoogleClientID: "test", GoogleClientSecret: "test"})
	cmd := exec.CommandContext(ctx, "node", "../remote/testdata/gateway.cjs")
	cmd.Env = append(os.Environ(), "DXH_GATEWAY_TEST_URL="+p.url)
	t.Setenv("HOME", t.TempDir())
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		input.Close()
		if t.Failed() {
			cancel()
		}
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}()
	enroll := func(email, name string) Enrollment {
		raw, err := p.store.EnrollToken(email, name, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		res, err := http.Post(p.url+hostsPath+"/join", "application/json", strings.NewReader(fmt.Sprintf(`{"token":%q}`, raw)))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var e Enrollment
		if err = json.NewDecoder(res.Body).Decode(&e); err != nil || res.StatusCode != 200 {
			t.Fatal(res.Status, err)
		}
		return e
	}
	const bob = "bob@example.org"
	var active Enrollment
	reply := json.NewEncoder(input)
	scanner := bufio.NewScanner(output)
	for scanner.Scan() {
		var result any = true
		switch scanner.Text() {
		case "mail":
			select {
			case msg := <-p.inbox:
				code := regexp.MustCompile(`code in DXH: ([0-9]{6})`).FindStringSubmatch(msg.Text)
				link := regexp.MustCompile(`/api/gateway/auth/magic\?token=[A-Za-z0-9_-]+`).FindString(msg.Text)
				if len(code) != 2 || link == "" {
					t.Fatal("missing sign-in credentials")
				}
				result = map[string]string{"code": code[1], "link": link}
			case <-time.After(5 * time.Second):
				t.Fatal("no mail")
			}
		case "alice":
			active = enroll(alice, "Studio Mac")
			browserAgent(t, p, active, "Alice")
			enroll(alice, "Build server")
			result = active.HostID
		case "bob":
			active = enroll(bob, "Bob’s laptop")
			browserAgent(t, p, active, "Bob")
		case "drop", "revoke":
			p.mu.Lock()
			var sid string
			if h := p.online[active.HostID]; h != nil {
				for id, c := range h.clients {
					sid = c.sid
					if scanner.Text() == "drop" {
						h.detach(id, "")
					}
					break
				}
			}
			p.mu.Unlock()
			if sid == "" {
				t.Fatal("expected an attached browser")
			}
			if scanner.Text() == "revoke" {
				if err = p.RevokeSession(sid); err != nil {
					t.Fatal(err)
				}
			}
		default:
			t.Fatalf("unexpected browser command %q", scanner.Text())
		}
		if err = reply.Encode(result); err != nil {
			t.Fatal(err)
		}
	}
	if err = scanner.Err(); err != nil {
		t.Fatal(err)
	}
}
