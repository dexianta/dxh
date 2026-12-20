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
	"path/filepath"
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
	defCFTeam := strings.TrimSpace(os.Getenv("DXH_CF_ACCESS_TEAM"))
	defCFAud := strings.TrimSpace(os.Getenv("DXH_CF_ACCESS_AUD"))
	defAccounts := strings.TrimSpace(os.Getenv("DXH_ACCOUNTS_FILE"))
	defAuthAllow := strings.TrimSpace(os.Getenv("DXH_AUTH_ALLOW"))
	defTrustProxy := func() bool {
		v := strings.ToLower(strings.TrimSpace(os.Getenv("DXH_SERVER_TRUST_PROXY")))
		return v == "1" || v == "true" || v == "yes" || v == "on"
	}()

	listen := fs.String("listen", defListen, "TCP address to listen on (env: DXH_SERVER_LISTEN)")
	publicURL := fs.String("public-url", defPublic, "External public base URL, e.g. https://dxh.example.com (env: DXH_SERVER_PUBLIC_URL)")
	workspaces := fs.String("workspace-file", "", "Workspace verifier file, one entry per user")
	newWorkspace := fs.Bool("new-workspace", false, "Append a user to --workspace-file, print the personal setup key and exit")
	hostToken := fs.String("host-token", defToken, "Optional host auth code (pass 'auto' to generate one; env: DXH_SERVER_HOST_TOKEN)")
	cfTeam := fs.String("cf-access-team", defCFTeam, "Cloudflare Access team domain for Google/SSO browser login (env: DXH_CF_ACCESS_TEAM)")
	cfAud := fs.String("cf-access-aud", defCFAud, "Cloudflare Access application AUD tag for browser login (env: DXH_CF_ACCESS_AUD)")
	accountsFile := fs.String("accounts-file", defAccounts, "0600 JSON file storing email -> workspace key for browser login (env: DXH_ACCOUNTS_FILE)")
	authAllow := fs.String("auth-allow", defAuthAllow, "Optional comma-separated email/@domain allowlist for browser login (env: DXH_AUTH_ALLOW)")
	trustProxy := fs.Bool("trust-proxy", defTrustProxy, "Trust X-Forwarded-Host/Proto headers from a reverse proxy (env: DXH_SERVER_TRUST_PROXY)")
	if err := fs.Parse(args); err != nil {
		return err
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
		data, err := os.ReadFile(*workspaces)
		if err != nil {
			return err
		}
		auth = map[string]string{}
		seen := map[string]bool{}
		for i, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			if len(fields) != 2 {
				return fmt.Errorf("invalid workspace entry on line %d", i+1)
			}
			for _, v := range fields {
				raw, e := base64.RawURLEncoding.Strict().DecodeString(v)
				if e != nil || len(raw) != 32 || seen[v] {
					return fmt.Errorf("invalid or duplicate workspace credential on line %d", i+1)
				}
				seen[v] = true
			}
			auth[fields[0]] = fields[1]
		}
		if len(auth) == 0 {
			return fmt.Errorf("empty workspace file, use --new-workspace first")
		}
	}
	resolvedToken := strings.TrimSpace(*hostToken)
	if strings.EqualFold(resolvedToken, "auto") {
		tok, err := remote.GenerateHostToken()
		if err != nil {
			return fmt.Errorf("generate host token: %w", err)
		}
		resolvedToken = tok
	}

	var cfCfg *remote.CFAccessConfig
	if strings.TrimSpace(*cfTeam) != "" || strings.TrimSpace(*cfAud) != "" {
		acctPath := strings.TrimSpace(*accountsFile)
		if acctPath == "" && *workspaces != "" {
			acctPath = filepath.Join(filepath.Dir(*workspaces), "accounts.json")
		}
		if acctPath == "" {
			return fmt.Errorf("--accounts-file (or --workspace-file) is required when using --cf-access-team")
		}
		cfg := remote.CFAccessConfig{
			TeamDomain:   strings.TrimSpace(*cfTeam),
			Audience:     strings.TrimSpace(*cfAud),
			AccountsFile: acctPath,
			AllowedRules: remote.ParseAllowedAuthRules(*authAllow),
		}
		if err := remote.ValidateCFAccessConfig(cfg); err != nil {
			return fmt.Errorf("cloudflare access config: %w", err)
		}
		cfCfg = &cfg
	}

	srv := remote.NewServer(remote.ServerConfig{
		PublicURL:         *publicURL,
		HostToken:         resolvedToken,
		WorkspaceAuth:     auth,
		CFAccess:          cfCfg,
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
	if (len(auth) == 0 && cfCfg == nil) || resolvedToken != "" {
		printServerBanner(out, ln.Addr().String(), displayURL, resolvedToken)
	}
	if len(auth) > 0 || cfCfg != nil {
		fmt.Fprintf(out, "Workspace relay %s · %d users · listening on %s\n", displayURL, srv.WorkspaceUserCount(), ln.Addr())
	}
	if cfCfg != nil {
		allowDesc := "any verified user"
		if len(cfCfg.AllowedRules) > 0 {
			allowDesc = strings.Join(cfCfg.AllowedRules, ", ")
		}
		fmt.Fprintf(out, "Browser SSO : Cloudflare Access (%s · allow: %s)\n", cfCfg.TeamDomain, allowDesc)
		fmt.Fprintf(out, "Login flow  : /remote-server %s\n", displayURL)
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
		fmt.Fprintf(out, "\nShutting down dxh server…\n")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return httpSrv.Shutdown(ctx)
	}
}

// printServerBanner prints the startup summary, including a loud warning when the relay is
// reachable only over plain HTTP (local dxh refuses such relays unless told `insecure`).
func printServerBanner(out io.Writer, listenAddr, displayURL, token string) {
	fmt.Fprintf(out, "❯ DXH remote relay server v%s\n", strings.TrimPrefix(core.Version, "v"))
	fmt.Fprintf(out, "  Listening : %s\n", listenAddr)
	fmt.Fprintf(out, "  Public URL: %s\n", displayURL)
	fmt.Fprintf(out, "  Mobile app: https://dexianta.github.io/dxh/\n")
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
