package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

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

		var targets []store.PeerRecord
		if len(args) > 1 {
			p, err := st.GetPeerByName(args[1])
			if err != nil {
				return fmt.Errorf("peer %q not found", args[1])
			}
			targets = append(targets, *p)
		} else {
			peers, err := st.ListPeers()
			if err != nil {
				return err
			}
			targets = peers
		}
		if len(targets) == 0 {
			fmt.Fprintln(out, "No registered peers to ping.")
			return nil
		}
		cl := peer.NewClient()
		for _, p := range targets {
			if p.URL == "" {
				fmt.Fprintf(out, "  %-14s inbound-only (no outbound URL)\n", p.Name)
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			t0 := time.Now()
			info, err := cl.Info(ctx, p)
			cancel()
			if err != nil {
				fmt.Fprintf(out, "  ✗ %-14s %v\n", p.Name, err)
			} else {
				fmt.Fprintf(out, "  ✓ %-14s v%s (%s, %v)\n", p.Name, strings.TrimPrefix(info.DXHVersion, "v"), p.URL, time.Since(t0).Round(time.Millisecond))
			}
		}
		return nil

	default:
		fmt.Fprintln(out, "Usage: dxh peer [list|ping [name]]")
		fmt.Fprintln(out, "Note: peer pairing & invites (/peer share, /peer add, /peer remove) run interactively inside the dxh TUI.")
		return nil
	}
}
