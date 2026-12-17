package main

import (
	"context"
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

func runServer(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("server", flag.ContinueOnError)
	fs.SetOutput(out)

	defListen := strings.TrimSpace(os.Getenv("DXH_SERVER_LISTEN"))
	if defListen == "" {
		defListen = ":8787"
	}
	defPublic := strings.TrimSpace(os.Getenv("DXH_SERVER_PUBLIC_URL"))
	defToken := strings.TrimSpace(os.Getenv("DXH_SERVER_HOST_TOKEN"))
	defTrustProxy := func() bool {
		v := strings.ToLower(strings.TrimSpace(os.Getenv("DXH_SERVER_TRUST_PROXY")))
		return v == "1" || v == "true" || v == "yes" || v == "on"
	}()

	listen := fs.String("listen", defListen, "TCP address to listen on (env: DXH_SERVER_LISTEN)")
	publicURL := fs.String("public-url", defPublic, "External public base URL, e.g. https://dxh.example.com (env: DXH_SERVER_PUBLIC_URL)")
	hostToken := fs.String("host-token", defToken, "Optional host auth code (pass 'auto' to generate one; env: DXH_SERVER_HOST_TOKEN)")
	trustProxy := fs.Bool("trust-proxy", defTrustProxy, "Trust X-Forwarded-Host/Proto headers from a reverse proxy (env: DXH_SERVER_TRUST_PROXY)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	resolvedToken := strings.TrimSpace(*hostToken)
	if strings.EqualFold(resolvedToken, "auto") {
		tok, err := remote.GenerateHostToken()
		if err != nil {
			return fmt.Errorf("generate host token: %w", err)
		}
		resolvedToken = tok
	}

	srv := remote.NewServer(remote.ServerConfig{
		PublicURL:         *publicURL,
		HostToken:         resolvedToken,
		TrustProxyHeaders: *trustProxy,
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
	printServerBanner(out, ln.Addr().String(), displayURL, resolvedToken)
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
		fmt.Fprintf(out, "\nShutting down dxh server…\n")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return httpSrv.Shutdown(ctx)
	}
}

// printServerBanner prints the startup summary, including a loud warning when the relay is
// reachable only over plain HTTP (local dxh refuses such relays unless told `insecure`).
func printServerBanner(out io.Writer, listenAddr, displayURL, token string) {
	fmt.Fprintf(out, "◈ dxh remote relay server v%s\n", strings.TrimPrefix(core.Version, "v"))
	fmt.Fprintf(out, "  Listening : %s\n", listenAddr)
	fmt.Fprintf(out, "  Public URL: %s\n", displayURL)
	insecureArg := ""
	if remote.CheckRelayURL(displayURL, false) != nil {
		insecureArg = " insecure"
		fmt.Fprintf(out, "  ⚠ No TLS  : phone link secrets and the host code would cross the network in cleartext.\n")
		fmt.Fprintf(out, "              Put this behind an HTTPS reverse proxy (--public-url https://…) or reach it only over Tailscale.\n")
		fmt.Fprintf(out, "              Local dxh refuses plain-HTTP relays unless you add `insecure` to /remote-server.\n")
	}
	if token != "" {
		fmt.Fprintf(out, "  Host code : %s\n", token)
		fmt.Fprintf(out, "  Peer hub  : enabled (hosts sharing this code auto-discover & tunnel /fork and /peer)\n")
		fmt.Fprintf(out, "\nConfigure local dxh once, then run /remote-control:\n  /remote-server %s:%s%s\n", displayURL, token, insecureArg)
	} else {
		fmt.Fprintf(out, "  Host auth : open (use --host-token auto or <code> to enable peer hub & protect public relays)\n")
		fmt.Fprintf(out, "\nConfigure local dxh once, then run /remote-control:\n  /remote-server %s%s\n", displayURL, insecureArg)
	}
}
