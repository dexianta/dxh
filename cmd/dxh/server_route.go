package main

import (
	"slices"
	"strings"
)

// From 0.3.0 `dxh server` is the session server windows attach to (docs/server.md §2). Before,
// it was the phone relay, now `dxh relay`; `dxh server` still runs the relay, with a warning,
// when it is clearly asked for one: a relay flag, or only the relay's environment.

type serverRoute int

const (
	routeSession       serverRoute = iota // the session server, in the foreground
	routeControl                          // status, stop or restart of the running one
	routeRelay                            // the phone relay, through the deprecated alias
	routeAccountServer                    // unified dxh server (PWA + auth + relay for dxh & dxh work)
)

// relayFlags are `dxh relay`'s flags (runRelay); TestServerRoute checks the list against it.
var relayFlags = []string{"gateway-config", "listen", "public-url", "preview-domain", "device-file", "workspace-file", "new-workspace", "host-token",
	"open-relay", "peer-hub", "isolate-hosts", "trust-proxy"}

// relayEnv are the environment variables `dxh relay` reads (runRelay); TestServerRoute checks the
// list against it. Any of them, with no arguments, is a relay set up before 0.3.0 (a systemd
// unit, say), even on the default port with no DXH_SERVER_LISTEN.
var relayEnv = []string{"DXH_SERVER_LISTEN", "DXH_SERVER_PUBLIC_URL", "DXH_SERVER_HOST_TOKEN",
	"DXH_SERVER_OPEN_RELAY", "DXH_SERVER_PEER_HUB", "DXH_SERVER_ISOLATE_HOSTS", "DXH_SERVER_TRUST_PROXY"}

// sessionFlags are the session server's own flags (runSessionServer).
var sessionFlags = []string{"spawned", "db", "idle", "ready-fd"}

const relayAliasWarning = "dxh: `dxh server` with relay flags or DXH_SERVER_* settings is the old name for `dxh relay`, " +
	"which this alias runs for now; use `dxh relay` (it goes away in a later release)."

// bareServerHint is for `dxh server` run by hand with nothing else: before 0.3.0 that started
// the relay on :8787, which a launchd or systemd unit may still expect.
const bareServerHint = "dxh: `dxh server` now runs the session server that dxh windows attach to. " +
	"The phone relay is `dxh relay` (before 0.3.0, a bare `dxh server` ran it on :8787)."

// routeServer decides what `dxh server <args>` runs, and what to warn about first.
func routeServer(args []string, getenv func(string) string) (serverRoute, string) {
	if len(args) > 0 && slices.Contains([]string{"status", "stop", "restart"}, args[0]) {
		return routeControl, ""
	}
	if len(args) > 0 && slices.Contains([]string{"serve", "user", "host", "join"}, args[0]) {
		return routeAccountServer, ""
	}
	relay := false
	for _, a := range args {
		name, ok := flagName(a)
		if !ok {
			continue
		}
		if name == "config" {
			return routeAccountServer, ""
		}
		if slices.Contains(sessionFlags, name) {
			return routeSession, ""
		}
		if slices.Contains(relayFlags, name) {
			relay = true
		}
	}
	if relay {
		return routeRelay, relayAliasWarning
	}
	if len(args) == 0 {
		for _, k := range relayEnv {
			if strings.TrimSpace(getenv(k)) != "" {
				return routeRelay, relayAliasWarning
			}
		}
		return routeSession, bareServerHint
	}
	return routeSession, ""
}

// flagName is the name of a -flag, --flag or --flag=value argument.
func flagName(arg string) (string, bool) {
	if !strings.HasPrefix(arg, "-") || arg == "-" || arg == "--" {
		return "", false
	}
	name := strings.TrimLeft(arg, "-")
	name, _, _ = strings.Cut(name, "=")
	return name, name != ""
}
