package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
)

// TestServerRoute: `dxh server` is the session server unless it is clearly asked for the old
// relay: a relay flag, or only the relay's environment. Bare, it says what changed.
func TestServerRoute(t *testing.T) {
	noEnv := func(string) string { return "" }
	listenEnv := func(k string) string {
		if k == "DXH_SERVER_LISTEN" {
			return ":9999"
		}
		return ""
	}
	tokenEnv := func(k string) string { // a relay on the default port, set up by its other settings
		if k == "DXH_SERVER_HOST_TOKEN" {
			return "secret"
		}
		return ""
	}
	idleEnv := func(k string) string { // the session server's own setting
		if k == envServerIdle {
			return "0"
		}
		return ""
	}
	for _, c := range []struct {
		args []string
		env  func(string) string
		want serverRoute
		warn string
	}{
		{nil, noEnv, routeSession, bareServerHint},
		{nil, listenEnv, routeRelay, relayAliasWarning},
		{nil, tokenEnv, routeRelay, relayAliasWarning},
		{nil, idleEnv, routeSession, bareServerHint},
		{[]string{"status"}, listenEnv, routeControl, ""},
		{[]string{"stop", "--now"}, noEnv, routeControl, ""},
		{[]string{"restart"}, noEnv, routeControl, ""},
		{[]string{"--listen", ":8787"}, noEnv, routeRelay, relayAliasWarning},
		{[]string{"-listen=:8787", "--host-token", "auto"}, noEnv, routeRelay, relayAliasWarning},
		{[]string{"--workspace-file", "w", "--new-workspace"}, noEnv, routeRelay, relayAliasWarning},
		{[]string{"--db", "/tmp/x.db"}, listenEnv, routeSession, ""},
		{[]string{"--idle=0"}, noEnv, routeSession, ""},
		{[]string{"--spawned", "--ready-fd", "3"}, noEnv, routeSession, ""},
		{[]string{"--bogus"}, noEnv, routeSession, ""}, // the session server's parser reports it
	} {
		got, warn := routeServer(c.args, c.env)
		if got != c.want || warn != c.warn {
			t.Errorf("dxh server %q: route %d warning %q, want %d %q", c.args, got, warn, c.want, c.warn)
		}
	}

	// relayEnv is exactly what `dxh relay` reads.
	src, err := os.ReadFile("server_cli.go")
	if err != nil {
		t.Fatal(err)
	}
	var reads []string
	for _, m := range regexp.MustCompile(`Getenv\("(DXH_SERVER_[A-Z_]+)"\)`).FindAllStringSubmatch(string(src), -1) {
		reads = append(reads, m[1])
	}
	slices.Sort(reads)
	reads = slices.Compact(reads)
	if want := slices.Sorted(slices.Values(relayEnv)); !slices.Equal(reads, want) {
		t.Errorf("dxh relay reads %v; relayEnv is %v", reads, want)
	}

	// relayFlags is exactly what `dxh relay` takes.
	var out bytes.Buffer
	if err := runRelay([]string{"-h"}, &out); err == nil {
		t.Fatal("dxh relay -h didn't stop at the help")
	}
	var have []string
	for _, m := range regexp.MustCompile(`(?m)^\s+-([a-z-]+)`).FindAllStringSubmatch(out.String(), -1) {
		have = append(have, m[1])
	}
	want := slices.Clone(relayFlags)
	sort.Strings(have)
	sort.Strings(want)
	if !slices.Equal(have, want) {
		t.Fatalf("dxh relay's flags are %q; relayFlags lists %q", have, want)
	}
}

func TestCanServe(t *testing.T) {
	for v, want := range map[string]bool{core.Version: true, "0.3.0": true, "0.3.7": true, "1.0.0": true, "0.2.99": false, "garbage": false} {
		if got := canServe(v); got != want {
			t.Errorf("canServe(%q) = %v", v, got)
		}
	}
}

// TestRestartIntoAnOlderDxhStops: when the binary on disk predates the server (a rollback),
// a restart would exec something that exits at once and windows would keep starting it. The
// server stops instead, ending its windows as a stop does.
func TestRestartIntoAnOlderDxhStops(t *testing.T) {
	oldVersion, oldExec := serverBinaryVersion, execServer
	serverBinaryVersion = func(string) (string, error) { return "0.2.100", nil }
	execed := make(chan struct{}, 1)
	execServer = func(string, []string) error { execed <- struct{}{}; return errors.New("not in a test") }
	t.Cleanup(func() { serverBinaryVersion, execServer = oldVersion, oldExec })

	sock, _, ret := runTestServer(t)
	c, _, err := backend.Dial(context.Background(), sock, backend.Hello{DxhVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if _, err := backend.Control(context.Background(), sock, backend.ControlRequest{Command: backend.ControlRestart}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ret:
		if err != nil {
			t.Fatalf("the server returned %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the server never left")
	}
	select {
	case <-execed:
		t.Fatal("ran the older dxh as a server")
	default:
	}
	select {
	case <-c.Done():
		if !errors.Is(c.Err(), backend.ErrServerStopped) {
			t.Fatalf("the window ended with %v, want the stopped message", c.Err())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the window didn't end")
	}
}

// TestAnUpgradeIntoAnOlderDxhStops: a newer window asked the server to move to it, then the dxh
// on disk was rolled back past 0.3.0. When the moment comes the server stops instead of telling
// its windows to start that binary as a server, which would exit at once, again and again.
func TestAnUpgradeIntoAnOlderDxhStops(t *testing.T) {
	oldVersion := serverBinaryVersion
	serverBinaryVersion = func(string) (string, error) { return "0.2.100", nil }
	t.Cleanup(func() { serverBinaryVersion = oldVersion })

	sock, _, ret := runTestServer(t)
	c, _, err := backend.Dial(context.Background(), sock, backend.Hello{DxhVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if _, err := backend.Control(context.Background(), sock, backend.ControlRequest{Command: backend.ControlUpgrade, Version: "99.0.0"}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ret:
		if err != nil {
			t.Fatalf("the server returned %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the server never left")
	}
	select {
	case <-c.Done():
		if !errors.Is(c.Err(), backend.ErrServerStopped) {
			t.Fatalf("the window ended with %v, want the stopped message", c.Err())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the window didn't end: it was told to start the older dxh")
	}
}

// TestAReloadIntoAnOlderDxhWaitsForTheServer: a window reloading into a dxh from before 0.3.0
// (after /update to an older version) asks its server to stop once idle and waits until it has
// and its lock is free, as that dxh opens the database itself; with no server it doesn't wait.
// A dxh whose version doesn't read (a dev build) is no reason to stop the server.
func TestAReloadIntoAnOlderDxhWaitsForTheServer(t *testing.T) {
	oldVersion := serverBinaryVersion
	version := "dev"
	serverBinaryVersion = func(string) (string, error) { return version, nil }
	t.Cleanup(func() { serverBinaryVersion = oldVersion })

	sock, db, ret := runTestServer(t)
	var out bytes.Buffer
	if err := waitForServerToLeave(db, "/dev/dxh", &out); err != nil || out.Len() != 0 {
		t.Fatalf("reload into a dev build: %v, said %q", err, out.String())
	}
	ev, err := backend.Control(context.Background(), sock, backend.ControlRequest{Command: backend.ControlStatus}, nil)
	if err != nil || ev.Status.Leaving != "" {
		t.Fatalf("a reload into a dev build asked the server to leave: %+v, %v", ev.Status, err)
	}

	version = "0.2.100"
	done := make(chan error, 1)
	go func() { done <- waitForServerToLeave(db, "/old/dxh", &out) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("still waiting for an idle server asked to stop")
	}
	select {
	case <-ret:
	default:
		t.Fatal("went on before the server returned")
	}
	if !lockFree(db + ".lock") {
		t.Fatal("went on with the server's lock held")
	}
	if !strings.Contains(out.String(), "waits for the dxh server") {
		t.Fatalf("said %q", out.String())
	}

	out.Reset()
	if err := waitForServerToLeave(db, "/old/dxh", &out); err != nil || out.Len() != 0 {
		t.Fatalf("with no server: %v, said %q", err, out.String())
	}
}
