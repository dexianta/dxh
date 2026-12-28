package main

import (
	"context"
	"encoding/base64"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/remote"
)

// runRelay is `dxh relay`, the self-hostable phone/PWA relay (`dxh server --listen …` before
// 0.3.0, when `dxh server` became the session server; docs/server.md §4).
func runRelay(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("relay", flag.ContinueOnError)
	fs.SetOutput(out)

	defListen := strings.TrimSpace(os.Getenv("DXH_SERVER_LISTEN"))
	if defListen == "" {
		defListen = ":8787"
	}
	defPublic := strings.TrimSpace(os.Getenv("DXH_SERVER_PUBLIC_URL"))
	defToken := strings.TrimSpace(os.Getenv("DXH_SERVER_HOST_TOKEN"))
	defOpenRelay := func() bool {
		v := strings.ToLower(strings.TrimSpace(os.Getenv("DXH_SERVER_OPEN_RELAY")))
		return v == "1" || v == "true" || v == "yes" || v == "on"
	}()
	defPeerHub := func() bool {
		v := strings.ToLower(strings.TrimSpace(os.Getenv("DXH_SERVER_PEER_HUB")))
		return v == "1" || v == "true" || v == "yes" || v == "on"
	}()
	defIsolate := func() bool {
		v := strings.ToLower(strings.TrimSpace(os.Getenv("DXH_SERVER_ISOLATE_HOSTS")))
		return v == "1" || v == "true" || v == "yes" || v == "on"
	}()
	defTrustProxy := func() bool {
		v := strings.ToLower(strings.TrimSpace(os.Getenv("DXH_SERVER_TRUST_PROXY")))
		return v == "1" || v == "true" || v == "yes" || v == "on"
	}()

	gatewayConfig := gatewayEnv("CONFIG")
	fs.Func("gateway-config", "Run the account gateway using a JSON file (env DXH_GATEWAY_CONFIG)", func(path string) error {
		if strings.TrimSpace(path) == "" {
			return fmt.Errorf("--gateway-config requires a path")
		}
		gatewayConfig = path
		return nil
	})
	listen := fs.String("listen", defListen, "TCP address to listen on (env: DXH_SERVER_LISTEN)")
	publicURL := fs.String("public-url", defPublic, "External public base URL, e.g. https://dxh.example.com (env: DXH_SERVER_PUBLIC_URL)")
	previewDomain := fs.String("preview-domain", strings.TrimSpace(os.Getenv("DXH_PREVIEW_DOMAIN")), "DNS suffix for wildcard localhost previews (env: DXH_PREVIEW_DOMAIN)")
	deviceFile := fs.String("device-file", "", "Private persistent directory for phone-approved computers on an open relay")
	workspaces := fs.String("workspace-file", "", "Workspace verifier file, one entry per user")
	newWorkspace := fs.Bool("new-workspace", false, "Append a user to --workspace-file, print the personal setup key and exit")
	hostToken := fs.String("host-token", defToken, "Optional relay admission code ('auto' to generate, 'open' for public open relay; env: DXH_SERVER_HOST_TOKEN)")
	openRelay := fs.Bool("open-relay", defOpenRelay, "Allow unauthenticated isolated hosts even alongside --workspace-file (per-IP caps & rate-limiting active; env: DXH_SERVER_OPEN_RELAY)")
	peerHub := fs.Bool("peer-hub", defPeerHub, "Allow hosts sharing --host-token to discover/bridge each other via /peer (off by default; env: DXH_SERVER_PEER_HUB)")
	isolateHosts := fs.Bool("isolate-hosts", defIsolate, "Disable Peer Hub for all hosts including --workspace-file (env: DXH_SERVER_ISOLATE_HOSTS)")
	trustProxy := fs.Bool("trust-proxy", defTrustProxy, "Trust X-Forwarded-Host/Proto headers from a reverse proxy (env: DXH_SERVER_TRUST_PROXY)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if gatewayConfig != "" {
		var conflict string
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "gateway-config", "listen", "public-url", "preview-domain", "trust-proxy":
			default:
				conflict = f.Name
			}
		})
		if conflict != "" {
			return fmt.Errorf("--%s is incompatible with --gateway-config or DXH_GATEWAY_CONFIG", conflict)
		}
		return runGatewayServe(fs, gatewayConfig, false, out)
	}

	if *newWorkspace {
		if *workspaces == "" {
			return fmt.Errorf("--new-workspace requires --workspace-file")
		}
		key, line, err := remote.NewWorkspaceKey()
		if err != nil {
			return err
		}
		f, err := os.OpenFile(*workspaces, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		if _, err = fmt.Fprintln(f, line); err != nil {
			f.Close()
			return err
		}
		if err = f.Close(); err != nil {
			return err
		}
		fmt.Fprintf(out, "Personal setup key (keep private, shown once)\n%s\n", key)
		return nil
	}
	var auth map[string]string
	if *workspaces != "" {
		var err error
		auth, err = loadWorkspaceAuth(*workspaces)
		if err != nil {
			return err
		}
	}
	resolvedToken := strings.TrimSpace(*hostToken)
	resolvedOpen := *openRelay
	if strings.EqualFold(resolvedToken, "open") || strings.EqualFold(resolvedToken, "none") {
		resolvedOpen = true
		resolvedToken = ""
	} else if strings.EqualFold(resolvedToken, "auto") {
		tok, err := remote.GenerateHostToken()
		if err != nil {
			return fmt.Errorf("generate host token: %w", err)
		}
		resolvedToken = tok
	}

	var devices *remote.DeviceDirectory
	if *deviceFile != "" {
		if *isolateHosts || (*peerHub && resolvedToken != "") || (!resolvedOpen && (len(auth) > 0 || resolvedToken != "")) {
			return fmt.Errorf("--device-file requires open host admission without --isolate-hosts or a shared peer hub")
		}
		var err error
		devices, err = remote.OpenDeviceDirectory(*deviceFile)
		if err != nil {
			return fmt.Errorf("device directory: %w", err)
		}
	}
	domain, err := remote.ValidatePreviewDomain(*previewDomain, *publicURL)
	if err != nil {
		return err
	}
	srv := remote.NewServer(remote.ServerConfig{
		Devices:           devices,
		PublicURL:         *publicURL,
		PreviewDomain:     domain,
		HostToken:         resolvedToken,
		WorkspaceAuth:     auth,
		OpenRelay:         resolvedOpen,
		EnablePeerHub:     *peerHub && !*isolateHosts,
		IsolateHosts:      *isolateHosts,
		TrustProxyHeaders: *trustProxy,
		ServePWA:          true,
	})
	defer srv.Close()

	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", *listen, err)
	}

	httpSrv := remote.NewHTTPServer(srv.Handler())

	displayURL := strings.TrimRight(strings.TrimSpace(*publicURL), "/")
	if displayURL == "" {
		displayURL = "http://" + ln.Addr().String()
	}
	if len(auth) == 0 || resolvedToken != "" || resolvedOpen {
		printServerBanner(out, ln.Addr().String(), displayURL, resolvedToken, *peerHub && !*isolateHosts)
	}
	if devices != nil {
		fmt.Fprintln(out, "  Devices   : phone-approved workspaces enabled")
	}
	if len(auth) > 0 {
		fmt.Fprintf(out, "Workspace relay %s · %d users · listening on %s\n", displayURL, len(auth), ln.Addr())
	}
	fmt.Fprintf(out, "\nPress Ctrl+C to stop.\n")

	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
		close(errCh)
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	select {
	case err := <-errCh:
		return err
	case <-sigCh:
		fmt.Fprintf(out, "\nShutting down dxh relay…\n")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return httpSrv.Shutdown(ctx)
	}
}

func loadWorkspaceAuth(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	auth := map[string]string{}
	seen := map[string]bool{}
	for i, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if len(fields) != 2 {
			return nil, fmt.Errorf("invalid workspace entry on line %d", i+1)
		}
		for _, v := range fields {
			raw, e := base64.RawURLEncoding.Strict().DecodeString(v)
			if e != nil || len(raw) != 32 || seen[v] {
				return nil, fmt.Errorf("invalid or duplicate workspace credential on line %d", i+1)
			}
			seen[v] = true
		}
		auth[fields[0]] = fields[1]
	}
	if len(auth) == 0 {
		return nil, fmt.Errorf("empty workspace file, use --new-workspace first")
	}
	return auth, nil
}

// printServerBanner prints the startup summary, including a loud warning when the relay is
// reachable only over plain HTTP (local dxh refuses such relays unless told `insecure`).
func printServerBanner(out io.Writer, listenAddr, displayURL, token string, peerHubEnabled bool) {
	fmt.Fprintf(out, "❯ DXH remote relay server v%s\n", strings.TrimPrefix(core.Version, "v"))
	fmt.Fprintf(out, "  Listening : %s\n", listenAddr)
	fmt.Fprintf(out, "  Public URL: %s\n", displayURL)
	fmt.Fprintf(out, "  Mobile app: %s\n", displayURL)
	insecureArg := ""
	if remote.CheckRelayURL(displayURL, false) != nil {
		insecureArg = " insecure"
		fmt.Fprintf(out, "  ⚠ No TLS  : phone link secrets and the host code would cross the network in cleartext.\n")
		fmt.Fprintf(out, "              Put this behind an HTTPS reverse proxy (--public-url https://…) or reach it only over Tailscale.\n")
		fmt.Fprintf(out, "              Local dxh refuses plain-HTTP relays unless you add `insecure` to /remote.\n")
	}
	if token != "" {
		fmt.Fprintf(out, "  Host code : %s\n", token)
		if peerHubEnabled {
			fmt.Fprintf(out, "  Peer hub  : enabled (--peer-hub · hosts sharing this code can /peer and /fork)\n")
		} else {
			fmt.Fprintf(out, "  Peer hub  : disabled (isolated by default · each machine protected by its own QR; pass --peer-hub to enable)\n")
		}
		fmt.Fprintf(out, "\nConnect from local dxh in one step:\n  /remote %s:%s%s\n", displayURL, token, insecureArg)
	} else {
		fmt.Fprintf(out, "  Host auth : open (isolated by QR · per-IP tunnel & rate limits active)\n")
		fmt.Fprintf(out, "\nConnect from local dxh in one step:\n  /remote %s%s\n", displayURL, insecureArg)
	}
}
