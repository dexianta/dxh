package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/dexianta/dxh/internal/peer"
	"github.com/dexianta/dxh/internal/store"
)

// runPeerCLI provides read-only peer inspection directly from SQLite (never over bridge.sock,
// so launched agent sessions cannot mint invites or mutate peer registrations).
func runPeerCLI(args []string, out io.Writer) error {
	sub := "list"
	if len(args) > 0 {
		sub = strings.ToLower(strings.TrimSpace(args[0]))
	}
	switch sub {
	case "list", "ls":
		dbPath, err := store.DefaultDBPath()
		if err != nil {
			return err
		}
		st, err := store.Open(dbPath)
		if err != nil {
			return err
		}
		defer st.Close()
		peers, err := st.ListPeers()
		if err != nil {
			return err
		}
		if len(peers) == 0 {
			fmt.Fprintln(out, "No registered peers. Inside dxh TUI, run /peer share on one machine and /peer add <uri> on the other.")
			return nil
		}
		fmt.Fprintf(out, "%-16s %-34s %-10s %s\n", "NAME", "URL", "MAX PERM", "LAST SEEN")
		for _, p := range peers {
			seen := "never"
			if !p.LastSeenAt.IsZero() {
				seen = p.LastSeenAt.Format("2006-01-02 15:04")
			}
			u := p.URL
			if u == "" {
				u = "(inbound only)"
			}
			perm := string(p.MaxPermission)
			if perm == "" {
				perm = "default"
			}
			fmt.Fprintf(out, "%-16s %-34s %-10s %s\n", p.Name, u, perm, seen)
		}
		return nil

	case "ping":
		dbPath, err := store.DefaultDBPath()
		if err != nil {
			return err
		}
		st, err := store.Open(dbPath)
		if err != nil {
			return err
		}
		defer st.Close()

		name := ""
		if len(args) > 1 {
			name = args[1]
		}
		results, err := peer.PingPeers(st, name)
		if err != nil {
			return err
		}
		if len(results) == 0 {
			fmt.Fprintln(out, "No registered peers to ping.")
			return nil
		}
		for _, r := range results {
			switch {
			case r.InboundOnly():
				fmt.Fprintf(out, "  %-14s inbound-only (no outbound URL)\n", r.Peer.Name)
			case r.Err != nil:
				fmt.Fprintf(out, "  ✗ %-14s %v\n", r.Peer.Name, r.Err)
			default:
				fmt.Fprintf(out, "  ✓ %-14s v%s (%s, %v)\n", r.Peer.Name, r.Version, r.Peer.URL, r.Latency)
			}
		}
		return nil

	default:
		fmt.Fprintln(out, "Usage: dxh peer [list|ping [name]]")
		fmt.Fprintln(out, "Note: peer pairing & invites (/peer share, /peer add, /peer remove) run interactively inside the dxh TUI.")
		return nil
	}
}
