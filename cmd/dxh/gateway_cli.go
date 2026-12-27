package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/gateway"
	"github.com/dexianta/dxh/internal/remote"
	"github.com/dexianta/dxh/internal/store"
)

const gatewayUsage = `dxh gateway serve [--config FILE] [--check] [--public-url URL] [--preview-domain DOMAIN] [--listen :8787] [--registration open|domain|invite] [--allow-domains a.com,b.com] [--allowed-origins ORIGINS|none] [--trust-proxy] [--dev-mail-log]
dxh gateway user add EMAIL [--name NAME] [--admin] [--invite]
dxh gateway user list [--json]
dxh gateway user disable|enable|revoke|rm EMAIL
dxh gateway host token EMAIL [--name LABEL] [--ttl 24h] [--public-url URL]
dxh gateway host list [EMAIL] [--json]
dxh gateway host revoke HOST_ID
dxh gateway join URL --token TOKEN [--name NAME] [--allow-insecure]

Use --db PATH for the gateway database, or the user's dxh database with join.
Set DXH_GATEWAY_CONFIG or --config for JSON settings. Supply secrets via environment only.
Configure DXH_GATEWAY_PUBLIC_URL, RESEND_API_KEY and RESEND_FROM and/or GOOGLE_CLIENT_ID and GOOGLE_CLIENT_SECRET.`

func gatewayEnv(key string) string { return strings.TrimSpace(os.Getenv("DXH_GATEWAY_" + key)) }
func gatewayBool(key string) bool {
	switch strings.ToLower(gatewayEnv(key)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func gatewaySettings(path string, out io.Writer) (gateway.Config, error) {
	var cfg gateway.Config
	if path != "" {
		var err error
		cfg, err = gateway.LoadConfigFile(path)
		if err != nil {
			return cfg, err
		}
	}
	cfg.LogWriter = out
	cfg.DBPath = cmp.Or(gatewayEnv("DB"), gatewayEnv("DB_PATH"), cfg.DBPath)
	if cfg.DBPath == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return cfg, err
		}
		cfg.DBPath = filepath.Join(home, ".dxh", "gateway.db")
	}
	cfg.PublicURL = cmp.Or(gatewayEnv("PUBLIC_URL"), cfg.PublicURL)
	cfg.ResendAPIKey = cmp.Or(gatewayEnv("RESEND_API_KEY"), os.Getenv("RESEND_API_KEY"))
	cfg.ResendFrom = cmp.Or(gatewayEnv("RESEND_FROM"), os.Getenv("RESEND_FROM"), cfg.ResendFrom)
	cfg.ResendBaseURL = gatewayEnv("RESEND_BASE_URL")
	cfg.GoogleClientID = cmp.Or(gatewayEnv("GOOGLE_CLIENT_ID"), os.Getenv("GOOGLE_CLIENT_ID"), cfg.GoogleClientID)
	cfg.GoogleClientSecret = cmp.Or(gatewayEnv("GOOGLE_CLIENT_SECRET"), os.Getenv("GOOGLE_CLIENT_SECRET"))
	cfg.GoogleAuthURL, cfg.GoogleTokenURL = gatewayEnv("GOOGLE_AUTH_URL"), gatewayEnv("GOOGLE_TOKEN_URL")
	cfg.GoogleJWKSURL, cfg.GoogleIssuer = gatewayEnv("GOOGLE_JWKS_URL"), gatewayEnv("GOOGLE_ISSUER")
	if gatewayEnv("DEV_MAIL_LOG") != "" {
		cfg.DevMailLog = gatewayBool("DEV_MAIL_LOG")
	}
	return cfg, nil
}

func gatewayOrigins(value string) []string {
	if strings.EqualFold(strings.TrimSpace(value), "none") {
		return []string{}
	}
	origins := strings.Split(value, ",")
	for i := range origins {
		origins[i] = strings.TrimSpace(origins[i])
	}
	return origins
}

// Only explicit flags override the gateway settings. In particular, relay
// defaults and DXH_SERVER_* values must never override the gateway config.
func runGatewayServe(fs *flag.FlagSet, path string, check bool, out io.Writer) error {
	if fs.NArg() != 0 {
		return errors.New(gatewayUsage)
	}
	cfg, err := gatewaySettings(path, out)
	if err != nil {
		return err
	}
	cfg.Listen = cmp.Or(gatewayEnv("LISTEN"), cfg.Listen, ":8787")
	cfg.PreviewDomain = cmp.Or(gatewayEnv("PREVIEW_DOMAIN"), strings.TrimSpace(os.Getenv("DXH_PREVIEW_DOMAIN")), cfg.PreviewDomain)
	cfg.RegistrationMode = cmp.Or(gatewayEnv("REGISTRATION"), gatewayEnv("REGISTRATION_MODE"), cfg.RegistrationMode)
	if v := cmp.Or(gatewayEnv("ALLOW_DOMAINS"), gatewayEnv("ALLOWED_DOMAINS")); v != "" {
		cfg.AllowedDomains = strings.Split(v, ",")
	}
	if v := gatewayEnv("ALLOWED_ORIGINS"); v != "" {
		cfg.AllowedOrigins = gatewayOrigins(v)
	}
	if gatewayEnv("ALLOW_PUBLIC_PWA") != "" {
		cfg.AllowPublicPWA = new(gatewayBool("ALLOW_PUBLIC_PWA"))
	}
	if gatewayEnv("TRUST_PROXY") != "" {
		cfg.TrustProxyHeaders = gatewayBool("TRUST_PROXY")
	}
	if v := gatewayEnv("SESSION_TTL"); v != "" {
		cfg.SessionTTL, err = time.ParseDuration(v)
		if err != nil || cfg.SessionTTL < time.Second {
			return errors.New("invalid DXH_GATEWAY_SESSION_TTL")
		}
	}
	fs.Visit(func(f *flag.Flag) {
		v := f.Value.String()
		switch f.Name {
		case "db":
			cfg.DBPath = v
		case "listen":
			cfg.Listen = v
		case "public-url":
			cfg.PublicURL = v
		case "preview-domain":
			cfg.PreviewDomain = v
		case "registration":
			cfg.RegistrationMode = v
		case "allow-domains":
			cfg.AllowedDomains = strings.Split(v, ",")
		case "allowed-origins":
			cfg.AllowedOrigins = gatewayOrigins(v)
		case "trust-proxy":
			cfg.TrustProxyHeaders = v == "true"
		case "dev-mail-log":
			cfg.DevMailLog = v == "true"
		}
	})
	if err := cfg.Validate(); err != nil {
		return err
	}
	if check {
		fmt.Fprintln(out, "Gateway configuration OK")
		fmt.Fprintf(out, "public_url=%s listen=%s db=%s\n", cfg.PublicURL, cfg.Listen, cfg.DBPath)
		fmt.Fprintf(out, "preview_domain=%s\n", cfg.PreviewDomain)
		fmt.Fprintf(out, "registration=%s allow_domains=%s allowed_origins=%s\n", cfg.RegistrationMode,
			strings.Join(cfg.AllowedDomains, ","), cmp.Or(strings.Join(cfg.AllowedOrigins, ","), "none"))
		fmt.Fprintf(out, "trust_proxy=%t session_ttl=%s dev_mail_log=%t email=%t google=%t\n",
			cfg.TrustProxyHeaders, cfg.SessionTTL, cfg.DevMailLog, cfg.ResendAPIKey != "" || cfg.DevMailLog, cfg.GoogleClientID != "")
		return nil
	}
	return serveGateway(cfg, out)
}

func runGateway(args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" || args[0] == "-h" {
		fmt.Fprintln(out, gatewayUsage)
		return nil
	}
	op, args := args[0], args[1:]
	if (op == "user" || op == "host") && len(args) > 0 {
		op += " " + args[0]
		args = args[1:]
	}
	if op == "join" {
		return joinGateway(args, out)
	}
	if op == "serve" {
		fs := flag.NewFlagSet("gateway serve", flag.ContinueOnError)
		fs.SetOutput(out)
		path := fs.String("config", gatewayEnv("CONFIG"), "JSON gateway settings (env DXH_GATEWAY_CONFIG)")
		check := fs.Bool("check", false, "validate configuration offline and exit")
		fs.String("public-url", "", "public gateway origin")
		fs.String("preview-domain", "", "DNS suffix for wildcard localhost previews (env DXH_GATEWAY_PREVIEW_DOMAIN or DXH_PREVIEW_DOMAIN)")
		fs.String("db", "", "gateway SQLite database")
		fs.String("listen", ":8787", "listen address")
		fs.String("registration", "open", "open, domain or invite")
		fs.String("allow-domains", "", "comma-separated email domains")
		fs.String("allowed-origins", "", "comma-separated PWA origins, or none")
		fs.Bool("trust-proxy", false, "trust X-Forwarded-For from a sanitizing reverse proxy")
		fs.Bool("dev-mail-log", false, "log login credentials locally when Resend is unset (development only)")
		if err := fs.Parse(args); err != nil {
			return err
		}
		return runGatewayServe(fs, *path, *check, out)
	}
	cfg, err := gatewaySettings("", out)
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("gateway "+op, flag.ContinueOnError)
	fs.SetOutput(out)
	fs.StringVar(&cfg.DBPath, "db", cfg.DBPath, "gateway SQLite database")
	var name string
	var admin, invite, asJSON bool
	var ttl time.Duration
	if op == "host token" || op == "user add" {
		fs.StringVar(&cfg.PublicURL, "public-url", cfg.PublicURL, "public gateway origin")
		fs.StringVar(&name, "name", "", "display name")
	}
	minArgs, maxArgs := 1, 1
	switch op {
	case "user add":
		fs.BoolVar(&admin, "admin", false, "grant admin role")
		fs.BoolVar(&invite, "invite", false, "email an invitation")
	case "host token":
		fs.DurationVar(&ttl, "ttl", 24*time.Hour, "one-time enrollment token lifetime")
	case "user list", "host list":
		minArgs = 0
		if op == "user list" {
			maxArgs = 0
		}
		fs.BoolVar(&asJSON, "json", false, "output JSON")
	case "user disable", "user enable", "user revoke", "user rm", "host revoke":
	default:
		return errors.New(gatewayUsage)
	}
	if err = fs.Parse(reorderFlags(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < minArgs || fs.NArg() > maxArgs {
		return errors.New(gatewayUsage)
	}
	db, err := gateway.OpenStore(cfg.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()
	if cfg.PublicURL == "" && (op == "host token" || invite) {
		cfg.PublicURL, err = db.PublicURL()
		if err != nil {
			return err
		}
	}
	arg := fs.Arg(0)
	switch op {
	case "user add":
		if err = db.AddUser(arg, name, admin); err != nil {
			return err
		}
		if invite {
			return cfg.Invite(context.Background(), arg)
		}
	case "user list":
		users, err := db.Users()
		if err != nil {
			return err
		}
		if asJSON {
			return writePrettyJSON(out, users)
		}
		for _, u := range users {
			hosts := fmt.Sprintf("%d hosts", u.HostCount)
			if u.HostCount == 0 {
				hosts = "0 hosts (pending setup)"
			} else if u.HostCount == 1 {
				hosts = "1 host"
			}
			fmt.Fprintf(out, "%s\t%s\t%s\t%q\t%s\tlast_login=%s\n", u.Email, u.Role, u.Status, u.Name, hosts, gatewayTime(u.LastLoginAt))
		}
	case "user disable", "user enable", "user revoke", "user rm":
		return db.ChangeUser(arg, strings.TrimPrefix(op, "user "))
	case "host token":
		base := strings.TrimRight(cfg.PublicURL, "/")
		if base != "" {
			if err = remote.CheckGatewayURL(base, false); err != nil {
				return err
			}
		} else {
			base = `"$DXH_GATEWAY_PUBLIC_URL"`
		}
		raw, err := db.EnrollToken(arg, name, ttl)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "Run once as the OS user within %s:\ndxh gateway join %s --token %s\n", ttl, base, raw)
	case "host list":
		hosts, err := db.Hosts(arg)
		if err != nil {
			return err
		}
		if asJSON {
			return writePrettyJSON(out, hosts)
		}
		for _, h := range hosts {
			status := "enrolled"
			if h.RevokedAt != 0 {
				status = "revoked"
			}
			fmt.Fprintf(out, "%s\t%s\t%s\t%q\tlast_seen=%s\n", h.ID, h.Email, status, h.Name, gatewayTime(h.LastSeen))
		}
	case "host revoke":
		return db.RevokeHost(arg)
	}
	return nil
}

func gatewayTime(unix int64) string {
	if unix == 0 {
		return "never"
	}
	return time.Unix(unix, 0).UTC().Format(time.RFC3339)
}

func gatewayHTTPServer(h http.Handler, listen string) *http.Server {
	srv := remote.NewHTTPServer(h)
	srv.Addr = listen
	return srv
}

func serveGateway(cfg gateway.Config, out io.Writer) error {
	s, err := gateway.NewServer(cfg)
	if err != nil {
		return err
	}
	defer s.Close()
	srv := gatewayHTTPServer(s, cfg.Listen)
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)
	done := make(chan error, 1)
	fmt.Fprintf(out, "DXH gateway %s listening on %s\n", cfg.PublicURL, cfg.Listen)
	go func() { done <- srv.ListenAndServe() }()
	for {
		select {
		case err := <-done:
			return err
		case sig := <-signals:
			if sig == syscall.SIGHUP {
				s.Sync()
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			return srv.Shutdown(ctx)
		}
	}
}

func joinGateway(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("gateway join", flag.ContinueOnError)
	fs.SetOutput(out)
	db := fs.String("db", "", "OS user's dxh database")
	tok := fs.String("token", "", "one-time enrollment token")
	hostname, _ := os.Hostname()
	name := fs.String("name", hostname, "host name")
	insecure := fs.Bool("allow-insecure", false, "allow plain HTTP to a non-loopback gateway")
	if err := fs.Parse(reorderFlags(fs, args)); err != nil {
		return err
	}
	if fs.NArg() != 1 || !strings.HasPrefix(*tok, "dxgj_") {
		return errors.New(gatewayUsage)
	}
	base := strings.ToLower(strings.TrimRight(fs.Arg(0), "/"))
	if err := remote.CheckGatewayURL(base, *insecure); err != nil {
		return err
	}
	dbPath, _, err := resolveDBPath(*db)
	if err != nil {
		return err
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	body, err := json.Marshal(map[string]string{"token": *tok, "host_name": *name, "dxh_version": core.Version})
	if err != nil {
		return err
	}
	req, err := http.NewRequest("POST", base+"/api/gateway/hosts/join", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("gateway join rejected (HTTP %d)", res.StatusCode)
	}
	var e gateway.Enrollment
	if json.NewDecoder(io.LimitReader(res.Body, 16384)).Decode(&e) != nil || !strings.HasPrefix(e.HostSecret, "dxgh_") || !strings.HasPrefix(e.HostID, "gw_") {
		return errors.New("invalid gateway enrollment response")
	}
	allowed := ""
	if *insecure {
		allowed = base
	}
	// Manager uses the longer key names for its persisted relay configuration.
	if err = st.SetSettings(map[string]string{
		"remote_server": base, "remote_token": e.HostSecret, "remote_autostart": "relay", "remote_gateway_mode": "1",
		"remote_server_url": base, "remote_host_token": e.HostSecret, "remote_insecure_relay": allowed,
	}); err != nil {
		return fmt.Errorf("enrolled %q but could not save credentials, revoke the host and retry: %w", e.HostID, err)
	}
	fmt.Fprintf(out, "Joined %q (%q) for %q. For systemd or launchd, keep the server running with\nDXH_SERVER_IDLE=0 dxh server --db '%s'\n", e.HostName, e.HostID, e.UserEmail, strings.ReplaceAll(dbPath, "'", "'\\''"))
	sock := serverSocketPath(dbPath)
	if _, err = os.Stat(sock); os.IsNotExist(err) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := backend.Dial(ctx, sock, backend.Hello{DxhVersion: core.Version, DB: dbPath})
	if err != nil {
		return fmt.Errorf("joined but could not notify dxh server, restart it: %w", err)
	}
	defer c.Close()
	if err = c.SetRemoteConfig(base, e.HostSecret); err != nil {
		return err
	}
	return c.RemoteStart(base, e.HostSecret, "")
}
