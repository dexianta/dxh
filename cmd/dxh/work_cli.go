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
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/gateway"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/remote"
	"github.com/dexianta/dxh/internal/store"
	"github.com/dexianta/dxh/internal/work"
)

const workUsage = `dxh work — company/admin agent host (built-in LLM loop, isolated per-user workspaces, integrations & skills)

Usage:
  dxh work serve [--config FILE] [--check] [--server-url URL] [--server-token-env ENV]
                 [--listen :8788] [--data-dir DIR] [--title NAME]
                 [--llm-url URL] [--llm-model MODEL] [--llm-key-env ENV] [--allow-insecure]
  dxh work join  URL --token TOKEN [--name NAME] [--config FILE] [--data-dir DIR] [--allow-insecure]
  dxh work check [--config FILE] [same overrides as serve]
  dxh work init  [--out work.json] [--force]

Environment overrides:
  DXH_WORK_CONFIG, DXH_WORK_SERVER_URL, DXH_WORK_SERVER_TOKEN, DXH_WORK_LISTEN,
  DXH_WORK_DATA_DIR, DXH_WORK_TITLE, DXH_WORK_LLM_URL, DXH_WORK_LLM_MODEL, DXH_WORK_LLM_API_KEY
`

func workEnv(key string) string { return strings.TrimSpace(os.Getenv("DXH_WORK_" + key)) }

func runWorkCLI(args []string, out io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(out, workUsage)
		return errors.New("subcommand required (serve, join, check, or init)")
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprint(out, workUsage)
		return nil
	case "init":
		return runWorkInit(args[1:], out)
	case "join":
		return runWorkJoin(args[1:], out)
	case "check":
		return runWorkServeOrCheck(args[1:], true, out)
	case "serve":
		return runWorkServeOrCheck(args[1:], false, out)
	case "user":
		return runWorkUserCLI(args[1:], out)
	default:
		return fmt.Errorf("unknown work subcommand %q (expected serve, join, check, or init)", args[0])
	}
}

func runWorkJoin(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("work join", flag.ContinueOnError)
	fs.SetOutput(out)
	cfgPath := fs.String("config", workEnv("CONFIG"), "path to work.json config file")
	dataDir := fs.String("data-dir", "", "work data directory (stores server_token)")
	token := fs.String("token", "", "one-time shared enrollment token (dxgw_...) from `dxh server host token --shared`")
	name := fs.String("name", "", "display name for this work host")
	allowInsecure := fs.Bool("allow-insecure", false, "allow plain http:// server URL on non-loopback hosts")
	if err := fs.Parse(reorderFlags(fs, args)); err != nil {
		return err
	}
	if fs.NArg() != 1 || strings.TrimSpace(*token) == "" {
		return errors.New("usage: dxh work join URL --token TOKEN [--name NAME] [--config FILE]")
	}
	serverURL := strings.TrimRight(strings.TrimSpace(fs.Arg(0)), "/")
	if err := remote.CheckGatewayURL(serverURL, *allowInsecure); err != nil {
		return err
	}
	var cfg work.Config
	if p := strings.TrimSpace(*cfgPath); p != "" {
		var err error
		cfg, err = work.LoadConfigFile(core.ExpandHome(p))
		if err != nil {
			return err
		}
	}
	if d := strings.TrimSpace(*dataDir); d != "" {
		cfg.DataDir = core.ExpandHome(d)
	}
	if cfg.DataDir == "" {
		cfg.DataDir = core.ExpandHome(workEnv("DATA_DIR"))
	}
	cfg.ApplyDefaults()

	hostName := strings.TrimSpace(*name)
	if hostName == "" {
		hostName = cfg.Title
	}
	body, _ := json.Marshal(map[string]string{
		"token":       strings.TrimSpace(*token),
		"host_name":   hostName,
		"dxh_version": core.Version,
	})
	req, err := http.NewRequest(http.MethodPost, serverURL+"/api/gateway/hosts/join", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("connect to %s: %w", serverURL, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("enrollment rejected by %s (HTTP %d)", serverURL, res.StatusCode)
	}
	var enr gateway.Enrollment
	if err := json.NewDecoder(io.LimitReader(res.Body, 16<<10)).Decode(&enr); err != nil || !strings.HasPrefix(enr.HostSecret, "dxgs_") {
		return errors.New("unexpected enrollment response (expected shared dxgs_ host secret; mint token with `dxh server host token --shared`)")
	}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return fmt.Errorf("create work data dir: %w", err)
	}
	savedBytes, err := json.Marshal(work.SavedServerCredential{
		ServerURL:  serverURL,
		HostID:     enr.HostID,
		HostSecret: enr.HostSecret,
	})
	if err != nil {
		return err
	}
	savedBytes = append(savedBytes, '\n')
	tokPath := cfg.ServerTokenPath()
	tmpPath := tokPath + ".tmp"
	if err := os.WriteFile(tmpPath, savedBytes, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, tokPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	fmt.Fprintf(out, "Enrolled shared work host %q (%s) with %s\n", enr.HostName, enr.HostID, serverURL)
	fmt.Fprintf(out, "Saved origin-bound host credential to %s (mode 0600)\n", tokPath)
	return nil
}

func runWorkInit(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("work init", flag.ContinueOnError)
	fs.SetOutput(out)
	outPath := fs.String("out", "work.json", "output config file path")
	force := fs.Bool("force", false, "overwrite existing config file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: dxh work init [--out work.json] [--force]")
	}
	target := core.ExpandHome(strings.TrimSpace(*outPath))
	if target == "" {
		target = "work.json"
	}
	if !*force {
		if _, err := os.Stat(target); err == nil {
			return fmt.Errorf("%s already exists (pass --force to overwrite)", target)
		}
	}
	if dir := filepath.Dir(target); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if err := os.WriteFile(target, []byte(work.ExampleConfigJSON()), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(out, "Wrote starter DXH Work config to %s\n", target)
	fmt.Fprintf(out, "Next steps:\n")
	fmt.Fprintf(out, "  1. Edit %s to set your LLM provider URL/model and integrations.\n", target)
	fmt.Fprintf(out, "  2. Validate: dxh work check --config %s\n", target)
	fmt.Fprintf(out, "  3. Start:    dxh work serve --config %s\n", target)
	return nil
}

func loadWorkConfigFromFlags(args []string, forceCheck bool, out io.Writer) (work.Config, bool, error) {
	fs := flag.NewFlagSet("work serve", flag.ContinueOnError)
	fs.SetOutput(out)
	cfgPath := fs.String("config", workEnv("CONFIG"), "path to work.json config file")
	checkOnly := fs.Bool("check", forceCheck, "validate config and probe integrations, then exit")
	listen := fs.String("listen", "", "local HTTP listen address (e.g. :8788)")
	dataDir := fs.String("data-dir", "", "data directory for projects and work.db")
	title := fs.String("title", "", "workspace display title")
	llmURL := fs.String("llm-url", "", "OpenAI-compatible LLM base URL")
	llmModel := fs.String("llm-model", "", "default LLM model ID")
	llmKeyEnv := fs.String("llm-key-env", "", "environment variable holding the LLM API key")
	srvURL := fs.String("server-url", "", "dxh server URL to connect outbound to (shared multi-user mode)")
	srvTokenEnv := fs.String("server-token-env", "", "environment variable holding the shared dxgs_ host token")
	gwURL := fs.String("gateway-url", "", "deprecated alias for --server-url")
	gwTokenEnv := fs.String("gateway-token-env", "", "deprecated alias for --server-token-env")
	allowInsecure := fs.Bool("allow-insecure", false, "allow plain http:// server URL on non-loopback hosts")
	if err := fs.Parse(args); err != nil {
		return work.Config{}, false, err
	}
	if fs.NArg() != 0 {
		return work.Config{}, false, errors.New(workUsage)
	}

	var cfg work.Config
	var err error
	if p := strings.TrimSpace(*cfgPath); p != "" {
		cfg, err = work.LoadConfigFile(core.ExpandHome(p))
		if err != nil {
			return work.Config{}, false, err
		}
	}

	// Environment overrides (before explicit CLI flags).
	if workEnv("HARNESS") != "" {
		return work.Config{}, false, errors.New("unset DXH_WORK_HARNESS and review integration approvals before starting Work with native tools")
	}
	cfg.Listen = cmp.Or(workEnv("LISTEN"), cfg.Listen)
	cfg.DataDir = cmp.Or(workEnv("DATA_DIR"), cfg.DataDir)
	cfg.Title = cmp.Or(workEnv("TITLE"), cfg.Title)
	cfg.LLM.BaseURL = cmp.Or(workEnv("LLM_URL"), cfg.LLM.BaseURL)
	cfg.LLM.Model = cmp.Or(workEnv("LLM_MODEL"), cfg.LLM.Model)
	if v := workEnv("LLM_API_KEY"); v != "" {
		cfg.APIKey = v
	}
	cfg.ServerURL = cmp.Or(workEnv("SERVER_URL"), workEnv("GATEWAY_URL"), cfg.ServerURL, cfg.GatewayURL)
	if v := cmp.Or(workEnv("SERVER_TOKEN"), workEnv("GATEWAY_TOKEN")); v != "" {
		cfg.ServerToken = v
	}
	if cfg.Auth != nil {
		cfg.Auth.GoogleClientID = cmp.Or(workEnv("GOOGLE_CLIENT_ID"), strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_ID")), cfg.Auth.GoogleClientID)
		if v := cmp.Or(workEnv("GOOGLE_CLIENT_SECRET"), strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_SECRET"))); v != "" {
			cfg.Auth.GoogleClientSecret = v
		}
		cfg.Auth.ResendFrom = cmp.Or(workEnv("RESEND_FROM"), strings.TrimSpace(os.Getenv("RESEND_FROM")), cfg.Auth.ResendFrom)
		if v := cmp.Or(workEnv("RESEND_API_KEY"), strings.TrimSpace(os.Getenv("RESEND_API_KEY"))); v != "" {
			cfg.Auth.ResendAPIKey = v
		}
	}

	// Explicit CLI flags win over both file and env.
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "listen":
			cfg.Listen = *listen
		case "data-dir":
			cfg.DataDir = *dataDir
		case "title":
			cfg.Title = *title
		case "llm-url":
			cfg.LLM.BaseURL = *llmURL
		case "llm-model":
			cfg.LLM.Model = *llmModel
		case "llm-key-env":
			cfg.LLM.APIKeyEnv = *llmKeyEnv
			cfg.APIKey = ""
		case "server-url":
			cfg.ServerURL = *srvURL
		case "server-token-env":
			cfg.ServerTokenEnv = *srvTokenEnv
			cfg.ServerToken = ""
		case "gateway-url":
			cfg.ServerURL = *gwURL
			cfg.GatewayURL = *gwURL
		case "gateway-token-env":
			cfg.ServerTokenEnv = *gwTokenEnv
			cfg.ServerToken = ""
			cfg.GatewayTokenEnv = *gwTokenEnv
			cfg.GatewayToken = ""
		case "allow-insecure":
			cfg.AllowInsecure = *allowInsecure
		}
	})

	cfg.ApplyDefaults()
	if err := cfg.ResolveServerToken(); err != nil {
		return work.Config{}, false, err
	}
	if err := cfg.Validate(); err != nil {
		return work.Config{}, false, err
	}
	return cfg, forceCheck || *checkOnly, nil
}

func runWorkServeOrCheck(args []string, forceCheck bool, out io.Writer) error {
	cfg, checkOnly, err := loadWorkConfigFromFlags(args, forceCheck, out)
	if err != nil {
		return err
	}
	adminMgr, err := work.NewAdminManager(cfg)
	if err != nil {
		return err
	}
	effCfg := adminMgr.EffectiveConfig()
	reg := work.NewRegistry(effCfg)
	if effCfg.Auth != nil {
		gwCfg, err := buildWorkGatewayConfig(effCfg, nil, out)
		if err != nil {
			return err
		}
		if checkOnly {
			if err := gwCfg.Validate(); err != nil {
				return err
			}
			printWorkCheck(effCfg, reg, out)
			return nil
		}
		return serveWorkAuth(effCfg, adminMgr, reg, out)
	}
	if effCfg.ServerURL != "" {
		if !strings.HasPrefix(effCfg.ServerToken, "dxgs_") && !strings.HasPrefix(effCfg.ServerToken, "dxgh_") {
			return fmt.Errorf("server_url %q requires a valid dxgs_ or dxgh_ host credential", effCfg.ServerURL)
		}
		if checkOnly {
			printWorkCheck(effCfg, reg, out)
			return nil
		}
		if strings.HasPrefix(effCfg.ServerToken, "dxgs_") {
			return serveWorkConnected(effCfg, adminMgr, reg, out)
		}
	}
	if checkOnly {
		printWorkCheck(effCfg, reg, out)
		return nil
	}

	rt, err := startWorkRuntime(effCfg, reg, false)
	if err != nil {
		return err
	}
	defer rt.Close()

	// Wait briefly for the local or gateway ShareURL to populate before printing the banner.
	deadline := time.Now().Add(3 * time.Second)
	st := rt.agent.Status()
	for st.ShareURL == "" && st.GatewayURL == "" && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		st = rt.agent.Status()
	}

	printWorkBanner(effCfg, reg, st, out)

	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	<-sigCtx.Done()
	fmt.Fprintln(out, "\nShutting down DXH Work server…")
	return nil
}

func runWorkUserCLI(args []string, out io.Writer) error {
	// Resolve --config FILE to --db <DataDir>/auth.db and delegate to gateway user management.
	var forwarded []string
	var cfgPath string
	hasDB := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--db" || strings.HasPrefix(a, "--db=") {
			hasDB = true
			forwarded = append(forwarded, a)
			continue
		}
		if a == "--config" && i+1 < len(args) {
			cfgPath = args[i+1]
			i++
			continue
		}
		if v, ok := strings.CutPrefix(a, "--config="); ok {
			cfgPath = v
			continue
		}
		forwarded = append(forwarded, a)
	}
	if !hasDB {
		if cfgPath == "" {
			cfgPath = workEnv("CONFIG")
		}
		var cfg work.Config
		if cfgPath != "" {
			var err error
			cfg, err = work.LoadConfigFile(core.ExpandHome(cfgPath))
			if err != nil {
				return err
			}
		} else {
			cfg.DataDir = workEnv("DATA_DIR")
			cfg.ApplyDefaults()
		}
		forwarded = append(forwarded, "--db", cfg.AuthDBPath())
	}
	return runGateway(append([]string{"user"}, forwarded...), out)
}

func workDirectHostID(title string) string {
	slug, err := work.SanitizeProjectName(title)
	if err != nil || slug == "" {
		return "dxh-work"
	}
	return strings.ToLower(slug)
}

func buildWorkGatewayConfig(cfg work.Config, handleClient func(gateway.DirectClient), out io.Writer) (gateway.Config, error) {
	a := cfg.Auth
	if a == nil {
		return gateway.Config{}, errors.New("auth configuration missing")
	}
	if handleClient == nil {
		handleClient = func(gateway.DirectClient) {}
	}
	gwCfg := gateway.Config{
		Listen:             cfg.Listen,
		PublicURL:          a.PublicURL,
		DBPath:             cfg.AuthDBPath(),
		RegistrationMode:   a.RegistrationMode,
		AllowedDomains:     append([]string(nil), a.AllowedDomains...),
		AllowedOrigins:     a.AllowedOrigins,
		AllowPublicPWA:     a.AllowPublicPWA,
		ResendAPIKey:       a.ResendAPIKey,
		ResendFrom:         a.ResendFrom,
		GoogleClientID:     a.GoogleClientID,
		GoogleClientSecret: a.GoogleClientSecret,
		DevMailLog:         a.DevMailLog,
		TrustProxyHeaders:  a.TrustProxyHeaders,
		LogWriter:          out,
		DirectHost: &gateway.DirectHostConfig{
			HostID:       workDirectHostID(cfg.Title),
			Name:         cfg.Title,
			Harnesses:    []core.Harness{core.HarnessWork},
			HandleClient: handleClient,
		},
	}
	if a.SessionTTL != "" {
		d, err := time.ParseDuration(a.SessionTTL)
		if err != nil || d < time.Second {
			return gateway.Config{}, fmt.Errorf("invalid auth.session_ttl %q", a.SessionTTL)
		}
		gwCfg.SessionTTL = d
	}
	return gwCfg, nil
}

type pendingCloseEntry struct {
	uid  string
	rt   *workRuntime
	done chan struct{}
}

// workUserPool lazily starts and owns one isolated workRuntime (DB + projects/ + Manager + Agent)
// per authenticated user ID. Per-user startup and shutdown are strictly serialized via inFlight
// and closing barriers so at most one Manager/cron scheduler ever touches a tenant's database,
// and cron is started only after winning ownership and revalidating authorization.
type workUserPool struct {
	baseCfg     work.Config
	adminMgr    *work.AdminManager
	reg         *work.Registry
	logOut      io.Writer
	requireAuth bool

	mu            sync.Mutex
	closed        bool
	users         map[string]*workRuntime
	userEmails    map[string]string
	inFlight      map[string]chan struct{}
	closing       map[string]chan struct{}
	catalogGen    uint64
	authKnown     bool
	authGen       uint64
	authorized    map[string]bool
	lastActiveSig string
	pendingClose  []pendingCloseEntry
	pendingWarm   bool
	reconcileCh   chan struct{}
	reconcileDone chan struct{}
	reloadMu      sync.Mutex
	warmMu        sync.Mutex
	warmedTotal   atomic.Int32
}

func newWorkUserPool(cfg work.Config, reg *work.Registry, out io.Writer) *workUserPool {
	return newWorkUserPoolWithAdmin(cfg, nil, reg, out, false)
}

func newWorkUserPoolWithAuth(cfg work.Config, reg *work.Registry, out io.Writer, requireAuth bool) *workUserPool {
	return newWorkUserPoolWithAdmin(cfg, nil, reg, out, requireAuth)
}

func newWorkUserPoolWithAdmin(cfg work.Config, adminMgr *work.AdminManager, reg *work.Registry, out io.Writer, requireAuth bool) *workUserPool {
	var initCatGen uint64
	if adminMgr == nil {
		if m, err := work.NewAdminManager(cfg); err == nil {
			adminMgr = m
		}
	}
	if adminMgr != nil {
		cfg, initCatGen = adminMgr.EffectiveConfigVersioned()
		if reg != nil {
			reg.UpdateCatalogVersioned(initCatGen, cfg.Integrations, cfg.SkillsDirs)
		}
	}
	p := &workUserPool{
		baseCfg:       cfg,
		adminMgr:      adminMgr,
		reg:           reg,
		logOut:        out,
		requireAuth:   requireAuth,
		catalogGen:    initCatGen,
		users:         make(map[string]*workRuntime),
		userEmails:    make(map[string]string),
		inFlight:      make(map[string]chan struct{}),
		closing:       make(map[string]chan struct{}),
		reconcileCh:   make(chan struct{}, 1),
		reconcileDone: make(chan struct{}),
	}
	go p.reconcileLoop()
	return p
}

func (p *workUserPool) recordUserEmail(userID, userEmail string) {
	uid := strings.TrimSpace(userID)
	email := strings.TrimSpace(userEmail)
	if uid == "" || email == "" {
		return
	}
	p.mu.Lock()
	p.userEmails[uid] = email
	p.mu.Unlock()
}

func (p *workUserPool) userEmail(userID string) string {
	p.mu.Lock()
	email := p.userEmails[strings.TrimSpace(userID)]
	p.mu.Unlock()
	return email
}

// ReloadCatalog serializes and atomically hot-reloads the effective integration & skill
// catalog across all running per-user runtimes without regressing under overlapping updates.
func (p *workUserPool) ReloadCatalog() {
	if p == nil || p.adminMgr == nil {
		return
	}
	p.reloadMu.Lock()
	defer p.reloadMu.Unlock()

	effCfg, srcGen := p.adminMgr.EffectiveConfigVersioned()
	if p.reg != nil {
		p.reg.UpdateCatalogVersioned(srcGen, effCfg.Integrations, effCfg.SkillsDirs)
	}
	p.mu.Lock()
	if srcGen >= p.catalogGen {
		p.baseCfg = effCfg
		p.catalogGen = srcGen
	}
	appliedCfg := p.baseCfg
	appliedGen := p.catalogGen
	rts := make([]*workRuntime, 0, len(p.users))
	for _, rt := range p.users {
		rts = append(rts, rt)
	}
	p.mu.Unlock()
	for _, rt := range rts {
		if rt.reg != nil {
			rt.reg.UpdateCatalogVersioned(appliedGen, appliedCfg.Integrations, appliedCfg.SkillsDirs)
		}
		if rt.agent != nil {
			rt.agent.BroadcastFullState()
		}
	}
}

// AuthorizeUser records a user whose active status was just verified directly by the in-process
// gateway (direct mode only).
func (p *workUserPool) AuthorizeUser(userID string) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	if p.authorized == nil {
		p.authorized = make(map[string]bool)
	}
	p.authorized[userID] = true
	p.authKnown = true
}

// IsUserStopped reports true only when userID has no running, initializing, queued-to-close,
// or actively closing runtime (i.e. rt.Close() and stopCron() have finished).
func (p *workUserPool) IsUserStopped(userID string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.users[userID] != nil || p.inFlight[userID] != nil || p.closing[userID] != nil {
		return false
	}
	for _, pc := range p.pendingClose {
		if pc.uid == userID {
			return false
		}
	}
	return true
}

// Idle reports true only when every user runtime has completely finished shutting down.
func (p *workUserPool) Idle() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.users) == 0 && len(p.inFlight) == 0 && len(p.closing) == 0 && len(p.pendingClose) == 0
}

func (p *workUserPool) GetOrStart(userID string) (*workRuntime, error) {
	rt, _, err := p.ensureUserRuntime(userID, false, 0)
	return rt, err
}

func (p *workUserPool) GetOrStartWithEmail(userID, userEmail string) (*workRuntime, error) {
	p.recordUserEmail(userID, userEmail)
	rt, _, err := p.ensureUserRuntime(userID, false, 0)
	return rt, err
}

func (p *workUserPool) runtimeAdminHooks(userID string) *workRuntimeAdminHooks {
	if p.adminMgr == nil {
		return nil
	}
	uid := strings.TrimSpace(userID)
	isAdmin := func() bool {
		return p.adminMgr.IsAdmin(uid, p.userEmail(uid))
	}
	return &workRuntimeAdminHooks{
		adminMgr: p.adminMgr,
		isAdmin:  isAdmin,
		saveIntegration: func(ctx context.Context, rawJSON json.RawMessage, setupScript string, runSetup *bool, oauthClientID, oauthClientSecret string) (string, error) {
			if !isAdmin() {
				return "", errors.New("admin access required")
			}
			var ig work.IntegrationConfig
			dec := json.NewDecoder(bytes.NewReader(rawJSON))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&ig); err != nil {
				return "", fmt.Errorf("invalid tool configuration: %w", err)
			}
			res, err := p.adminMgr.SaveAndInstall(ctx, uid, p.userEmail(uid), work.AdminIntegrationInput{
				Integration:       ig,
				SetupScript:       setupScript,
				RunSetup:          runSetup,
				OAuthClientID:     oauthClientID,
				OAuthClientSecret: oauthClientSecret,
			})
			if err != nil {
				return res.ScriptOutput, err
			}
			p.ReloadCatalog()
			return res.ScriptOutput, nil
		},
		detectSkill: func(ctx context.Context, setupScript string) (json.RawMessage, string, string, string, error) {
			if !isAdmin() {
				return nil, "", "", "", errors.New("admin access required")
			}
			res, err := p.adminMgr.DetectFromScript(ctx, uid, p.userEmail(uid), setupScript)
			if err != nil {
				return nil, "", "", res.ScriptOutput, err
			}
			rawIg, merr := json.Marshal(res.Integration)
			if merr != nil {
				return nil, "", "", res.ScriptOutput, merr
			}
			return rawIg, res.Source, res.Summary, res.ScriptOutput, nil
		},
		discoverMCP: func(ctx context.Context, rawURL, authHeader, authEnv string) (json.RawMessage, string, error) {
			if !isAdmin() {
				return nil, "", errors.New("admin access required")
			}
			res, err := p.adminMgr.DiscoverMCP(ctx, uid, p.userEmail(uid), rawURL, authHeader, authEnv)
			if err != nil {
				return nil, "", err
			}
			rawIg, merr := json.Marshal(res.Integration)
			if merr != nil {
				return nil, "", merr
			}
			return rawIg, res.Note, nil
		},
		deleteIntegration: func(_ context.Context, name string) error {
			if !isAdmin() {
				return errors.New("admin access required")
			}
			if err := p.adminMgr.DeleteIntegration(uid, p.userEmail(uid), name); err != nil {
				return err
			}
			p.ReloadCatalog()
			return nil
		},
	}
}

func (p *workUserPool) ensureUserRuntime(userID string, requireGen bool, expectedGen uint64) (*workRuntime, bool, error) {
	for {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return nil, false, errors.New("work server is shutting down")
		}
		if requireGen && p.authGen != expectedGen {
			p.mu.Unlock()
			return nil, false, errors.New("stale authorization generation")
		}
		if (p.requireAuth || p.authKnown) && !p.authorized[userID] {
			p.mu.Unlock()
			return nil, false, errors.New("user is not authorized")
		}
		if rt := p.users[userID]; rt != nil {
			p.mu.Unlock()
			return rt, false, nil
		}
		// Serialize concurrent start/close for this tenant: share in-progress init and never
		// start a replacement while a previous runtime is still closing.
		if waitCh := p.inFlight[userID]; waitCh != nil {
			p.mu.Unlock()
			<-waitCh
			continue
		}
		if waitCh := p.closing[userID]; waitCh != nil {
			p.mu.Unlock()
			<-waitCh
			continue
		}
		gen := p.authGen
		startCatGen := p.catalogGen
		baseCfg := p.baseCfg
		initDone := make(chan struct{})
		p.inFlight[userID] = initDone
		p.mu.Unlock()

		userCfg, err := baseCfg.ForUser(userID)
		var rt *workRuntime
		if err == nil {
			// Build without starting cron until ownership + authorization are revalidated.
			rt, err = buildWorkRuntimeWithAdmin(userCfg, nil, true, false, p.runtimeAdminHooks(userID))
		}
		if err != nil {
			p.mu.Lock()
			delete(p.inFlight, userID)
			close(initDone)
			p.mu.Unlock()
			return nil, false, err
		}

		// Revalidate authorization and synchronize latest catalog BEFORE starting cron.
		appliedCatGen := startCatGen
		for {
			p.mu.Lock()
			stillAllowed := !p.closed &&
				!((p.requireAuth || p.authKnown) && !p.authorized[userID]) &&
				!(p.authKnown && p.authGen != gen) &&
				!(requireGen && p.authGen != expectedGen)
			if !stillAllowed {
				closeDone := make(chan struct{})
				p.closing[userID] = closeDone
				delete(p.inFlight, userID)
				close(initDone)
				p.mu.Unlock()

				rt.Close()

				p.mu.Lock()
				delete(p.closing, userID)
				close(closeDone)
				p.mu.Unlock()
				return nil, false, errors.New("user authorization changed")
			}
			if p.catalogGen != appliedCatGen && rt.reg != nil {
				latestCfg := p.baseCfg
				targetGen := p.catalogGen
				p.mu.Unlock()
				rt.reg.UpdateCatalogVersioned(targetGen, latestCfg.Integrations, latestCfg.SkillsDirs)
				appliedCatGen = targetGen
				continue
			}
			p.mu.Unlock()
			break
		}

		// We hold exclusive inFlight[userID] ownership (no other manager can exist for this tenant),
		// catalog is synced, and authorization is valid: start the cron scheduler now.
		rt.StartCron()

		// Ensure the newly initialized runtime still has the latest catalog BEFORE exposing it in p.users.
		for {
			p.mu.Lock()
			stillAllowed := !p.closed &&
				!((p.requireAuth || p.authKnown) && !p.authorized[userID]) &&
				!(p.authKnown && p.authGen != gen) &&
				!(requireGen && p.authGen != expectedGen)
			if !stillAllowed {
				closeDone := make(chan struct{})
				p.closing[userID] = closeDone
				delete(p.inFlight, userID)
				close(initDone)
				p.mu.Unlock()

				rt.Close()

				p.mu.Lock()
				delete(p.closing, userID)
				close(closeDone)
				p.mu.Unlock()
				return nil, false, errors.New("user authorization changed")
			}
			if p.catalogGen != appliedCatGen && rt.reg != nil {
				latestCfg := p.baseCfg
				targetGen := p.catalogGen
				p.mu.Unlock()
				rt.reg.UpdateCatalogVersioned(targetGen, latestCfg.Integrations, latestCfg.SkillsDirs)
				appliedCatGen = targetGen
				continue
			}
			p.users[userID] = rt
			delete(p.inFlight, userID)
			close(initDone)
			p.mu.Unlock()
			return rt, true, nil
		}
	}
}

func (p *workUserPool) HandleClient(dc gateway.DirectClient) {
	p.AuthorizeUser(dc.User.ID)
	rt, err := p.GetOrStartWithEmail(dc.User.ID, dc.User.Email)
	if err != nil {
		if p.logOut != nil {
			fmt.Fprintf(p.logOut, "work user workspace error (%s): %v\n", dc.User.Email, err)
		}
		b, _ := json.Marshal(remote.ClientEnvelope{Type: "error", Error: "failed to open user workspace"})
		wctx, cancel := context.WithTimeout(dc.Ctx, 2*time.Second)
		_ = dc.Conn.Write(wctx, websocket.MessageText, b)
		_ = dc.Conn.Close(websocket.StatusInternalError, "workspace error")
		cancel()
		return
	}
	rt.agent.ServeDirectConn(dc.Ctx, dc.Conn, dc.RevokeCh)
}

// WarmCronUsers wakes up active users' workspaces that have enabled scheduled jobs so their
// schedules continue running across restarts. Fails closed if authDBPath is unreadable or empty.
func (p *workUserPool) WarmCronUsers(authDBPath string) int {
	if strings.TrimSpace(authDBPath) == "" {
		return 0
	}
	authStore, err := gateway.OpenStore(authDBPath)
	if err != nil {
		return 0
	}
	users, err := authStore.Users()
	_ = authStore.Close()
	if err != nil {
		return 0
	}
	var active []string
	for _, u := range users {
		if u.Status == "active" {
			active = append(active, u.ID)
		}
	}
	return p.SyncActiveUsers(active)
}

func (p *workUserPool) applyActiveUsersLocked(activeUIDs []string) (gen uint64, allowed map[string]bool, toClose []pendingCloseEntry, needWarm bool) {
	if p.closed {
		return 0, nil, nil, false
	}
	allowed = make(map[string]bool, len(activeUIDs))
	sorted := make([]string, 0, len(activeUIDs))
	for _, id := range activeUIDs {
		id = strings.TrimSpace(id)
		if id != "" && !allowed[id] {
			allowed[id] = true
			sorted = append(sorted, id)
		}
	}
	slices.Sort(sorted)
	sig := strings.Join(sorted, ",")

	unchanged := p.authKnown && sig == p.lastActiveSig
	p.authKnown = true
	p.authorized = allowed
	if !unchanged {
		p.lastActiveSig = sig
		p.authGen++
	}
	gen = p.authGen
	for uid, rt := range p.users {
		if !allowed[uid] {
			closeDone := make(chan struct{})
			p.closing[uid] = closeDone
			toClose = append(toClose, pendingCloseEntry{uid: uid, rt: rt, done: closeDone})
			delete(p.users, uid)
		}
	}
	return gen, allowed, toClose, !unchanged && len(allowed) > 0
}

func (p *workUserPool) finishCloseEntries(entries []pendingCloseEntry) {
	for _, entry := range entries {
		entry.rt.Close()
		p.mu.Lock()
		if p.closing[entry.uid] == entry.done {
			delete(p.closing, entry.uid)
		}
		close(entry.done)
		p.mu.Unlock()
	}
}

// SubmitActiveUsers applies authoritative membership immediately in strict arrival order and
// schedules teardown + cron warmup on the pool's single serialized reconciler goroutine.
func (p *workUserPool) SubmitActiveUsers(activeUIDs []string) {
	p.mu.Lock()
	_, _, toClose, needWarm := p.applyActiveUsersLocked(activeUIDs)
	if len(toClose) > 0 {
		p.pendingClose = append(p.pendingClose, toClose...)
	}
	if needWarm {
		p.pendingWarm = true
	}
	notify := len(toClose) > 0 || needWarm
	p.mu.Unlock()
	if notify {
		select {
		case p.reconcileCh <- struct{}{}:
		default:
		}
	}
}

func (p *workUserPool) reconcileLoop() {
	defer close(p.reconcileDone)
	for range p.reconcileCh {
		for {
			p.mu.Lock()
			closed := p.closed
			toClose := p.pendingClose
			p.pendingClose = nil
			doWarm := p.pendingWarm && !closed
			p.pendingWarm = false
			gen := p.authGen
			var allowed map[string]bool
			if doWarm {
				allowed = make(map[string]bool, len(p.authorized))
				for k, v := range p.authorized {
					allowed[k] = v
				}
			}
			p.mu.Unlock()

			p.finishCloseEntries(toClose)
			if closed {
				return
			}
			if doWarm {
				if n := p.warmCronUsersForGen(gen, allowed); n > 0 {
					p.warmedTotal.Add(int32(n))
				}
			}

			p.mu.Lock()
			more := p.closed || len(p.pendingClose) > 0 || p.pendingWarm
			p.mu.Unlock()
			if !more {
				break
			}
		}
	}
}

// SyncActiveUsers synchronously reconciles running per-user runtimes against the server's
// authoritative active user list: immediately stops any disabled/removed user's runtime (including
// cron jobs) and warms only active users who have enabled scheduled jobs.
func (p *workUserPool) SyncActiveUsers(activeUIDs []string) int {
	p.mu.Lock()
	gen, allowed, toClose, needWarm := p.applyActiveUsersLocked(activeUIDs)
	p.mu.Unlock()
	p.finishCloseEntries(toClose)
	if !needWarm {
		return 0
	}
	return p.warmCronUsersForGen(gen, allowed)
}

func (p *workUserPool) warmCronUsersForGen(gen uint64, allowed map[string]bool) int {
	if len(allowed) == 0 {
		return 0
	}
	p.warmMu.Lock()
	defer p.warmMu.Unlock()

	p.mu.Lock()
	usersRoot := p.baseCfg.UsersRoot()
	p.mu.Unlock()
	entries, err := os.ReadDir(usersRoot)
	if err != nil {
		return 0
	}
	warmed := 0
	for _, e := range entries {
		p.mu.Lock()
		stale := p.closed || p.authGen != gen
		p.mu.Unlock()
		if stale {
			return warmed
		}
		if e.Type()&os.ModeSymlink != 0 || !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dirName := e.Name()
		uid, ok := strings.CutPrefix(dirName, "u_")
		if !ok || !allowed[uid] {
			continue
		}
		p.mu.Lock()
		skip := p.closed || p.authGen != gen || !p.authorized[uid] || p.users[uid] != nil || p.inFlight[uid] != nil
		p.mu.Unlock()
		if skip {
			continue
		}
		dbPath := filepath.Join(usersRoot, dirName, "work.db")
		if _, err := os.Stat(dbPath); err != nil {
			continue
		}
		st, err := store.Open(dbPath)
		if err != nil {
			continue
		}
		n, err := st.CountEnabledCronJobs()
		_ = st.Close()
		if err != nil || n == 0 {
			continue
		}
		if _, newlyStarted, err := p.ensureUserRuntime(uid, true, gen); err == nil && newlyStarted {
			warmed++
		}
	}
	return warmed
}

func (p *workUserPool) Close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	p.pendingWarm = false
	close(p.reconcileCh)
	p.mu.Unlock()

	// Wait for reconcileLoop to drain pendingClose and exit.
	<-p.reconcileDone

	// Wait for any concurrent GetOrStart/closing barriers to complete cleanly.
	for {
		p.mu.Lock()
		var waitCh chan struct{}
		for _, ch := range p.inFlight {
			waitCh = ch
			break
		}
		if waitCh == nil {
			for _, ch := range p.closing {
				waitCh = ch
				break
			}
		}
		if waitCh == nil {
			rts := make([]*workRuntime, 0, len(p.users))
			for id, rt := range p.users {
				rts = append(rts, rt)
				delete(p.users, id)
			}
			p.mu.Unlock()
			for _, rt := range rts {
				rt.Close()
			}
			return
		}
		p.mu.Unlock()
		<-waitCh
	}
}

func serveWorkConnected(cfg work.Config, adminMgr *work.AdminManager, reg *work.Registry, out io.Writer) error {
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return fmt.Errorf("create work data dir: %w", err)
	}
	pool := newWorkUserPoolWithAdmin(cfg, adminMgr, reg, out, true)
	defer pool.Close()

	// Fail closed on startup: wait for central `dxh server` to deliver the authoritative active
	// user list on registration before warming any user's scheduled jobs.
	relayClient, err := remote.StartWorkRelay(remote.WorkRelayConfig{
		ServerURL:     cfg.ServerURL,
		HostToken:     cfg.ServerToken,
		HostName:      cfg.Title,
		AllowInsecure: cfg.AllowInsecure,
		AgentForUser: func(userID, userEmail string) (*remote.Agent, error) {
			rt, err := pool.GetOrStartWithEmail(userID, userEmail)
			if err != nil {
				return nil, err
			}
			return rt.agent, nil
		},
		OnActiveUsers: func(activeUIDs []string) {
			pool.SubmitActiveUsers(activeUIDs)
		},
		LogWriter: out,
	})
	if err != nil {
		return fmt.Errorf("connect to dxh server: %w", err)
	}
	defer relayClient.Close()

	deadline := time.Now().Add(3 * time.Second)
	for !relayClient.Status().Connected && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	st := relayClient.Status()
	fmt.Fprintf(out, "%s is running (connected to dxh server)\n", cfg.Title)
	fmt.Fprintf(out, "  DXH Server:    %s", cfg.ServerURL)
	if st.Connected {
		fmt.Fprintf(out, " (connected · %s)\n", st.TunnelID)
	} else {
		fmt.Fprintf(out, " (connecting…)\n")
	}
	fmt.Fprintf(out, "  LLM:           %s (%s)\n", cfg.LLM.Model, cfg.LLM.ChatCompletionsURL())
	fmt.Fprintf(out, "  User spaces:   %s", cfg.UsersRoot())
	if w := pool.warmedTotal.Load(); w > 0 {
		fmt.Fprintf(out, " (%d scheduled workspace(s) resumed)", w)
	}
	fmt.Fprintln(out)
	printWorkIntegrationsAndSkills(reg, out)

	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	<-sigCtx.Done()
	fmt.Fprintln(out, "\nShutting down DXH Work…")
	return nil
}

func serveWorkAuth(cfg work.Config, adminMgr *work.AdminManager, reg *work.Registry, out io.Writer) error {
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return fmt.Errorf("create work data dir: %w", err)
	}
	pool := newWorkUserPoolWithAdmin(cfg, adminMgr, reg, out, false)
	defer pool.Close()

	gwCfg, err := buildWorkGatewayConfig(cfg, pool.HandleClient, out)
	if err != nil {
		return err
	}
	gw, err := gateway.NewServer(gwCfg)
	if err != nil {
		return err
	}
	defer gw.Close()

	warmed := pool.WarmCronUsers(cfg.AuthDBPath())

	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.Listen, err)
	}
	httpSrv := remote.NewHTTPServer(gw.Handler())
	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	printWorkAuthBanner(cfg, reg, ln.Addr().String(), warmed, out)

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigCh)
	for {
		select {
		case err := <-errCh:
			return err
		case sig := <-sigCh:
			if sig == syscall.SIGHUP {
				gw.Sync()
				continue
			}
			fmt.Fprintln(out, "\nShutting down DXH Work server…")
			shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = httpSrv.Shutdown(shutCtx)
			cancel()
			return nil
		}
	}
}

type workRuntime struct {
	cfg   work.Config
	reg   *work.Registry
	store *store.Store
	mgr   *manager.Manager
	agent *remote.Agent
}

func (rt *workRuntime) Close() {
	if rt.agent != nil {
		rt.agent.StopKeepingLink()
	}
	if rt.reg != nil {
		rt.reg.Close()
	}
	if rt.mgr != nil {
		rt.mgr.Close()
	}
	if rt.store != nil {
		_ = rt.store.Close()
	}
}

func (rt *workRuntime) StartCron() {
	if rt.mgr != nil {
		rt.mgr.StartCron()
	}
}

type workRuntimeAdminHooks struct {
	adminMgr          *work.AdminManager
	isAdmin           func() bool
	saveIntegration   func(ctx context.Context, integrationJSON json.RawMessage, setupScript string, runSetup *bool, oauthClientID, oauthClientSecret string) (string, error)
	detectSkill       func(ctx context.Context, setupScript string) (json.RawMessage, string, string, string, error)
	discoverMCP       func(ctx context.Context, rawURL, authHeader, authEnv string) (json.RawMessage, string, error)
	deleteIntegration func(ctx context.Context, name string) error
}

func startWorkRuntime(cfg work.Config, reg *work.Registry, directOnly bool) (*workRuntime, error) {
	return buildWorkRuntimeWithAdmin(cfg, reg, directOnly, true, nil)
}

func buildWorkRuntime(cfg work.Config, reg *work.Registry, directOnly, startCron bool) (*workRuntime, error) {
	return buildWorkRuntimeWithAdmin(cfg, reg, directOnly, startCron, nil)
}

func buildWorkRuntimeWithAdmin(cfg work.Config, reg *work.Registry, directOnly, startCron bool, adminHooks *workRuntimeAdminHooks) (*workRuntime, error) {
	if reg == nil {
		reg = work.NewRegistry(cfg)
	}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create work data dir: %w", err)
	}
	defaultProjects, err := cfg.EnsureProjects()
	if err != nil {
		return nil, err
	}
	work.PruneThreadCaches(cfg.SessionsRoot(), 0)
	defaultCwd := ""
	if len(defaultProjects) > 0 {
		defaultCwd = defaultProjects[0]
	} else if existing := cfg.ListProjects(); len(existing) > 0 {
		defaultCwd = existing[0]
	}

	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return nil, fmt.Errorf("open work db: %w", err)
	}
	mgr, err := manager.New(st, "")
	if err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("init work manager: %w", err)
	}
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		if h != core.HarnessWork {
			return nil, fmt.Errorf("dxh work only runs the built-in work agent (got %q)", h)
		}
		return work.NewAgent(cfg, reg, st), nil
	})
	mgr.SetTopicMonitorRunner(func(ctx context.Context, _ core.Harness, prompt string) (string, string, error) {
		return work.RunBackgroundPrompt(ctx, cfg, prompt)
	})
	if startCron {
		mgr.StartCron()
	}

	models := workModelOptions(cfg)
	var agPtr atomic.Pointer[remote.Agent]
	reg.SetOnTodosChanged(func() {
		if a := agPtr.Load(); a != nil {
			a.BroadcastFullState()
		}
	})
	agentCfg := remote.AgentConfig{
		DirectOnly:       directOnly,
		HostName:         cfg.Title,
		DefaultCwd:       defaultCwd,
		WorkProjectsRoot: cfg.ProjectsRoot(),
		WorkListProjects: cfg.ListProjects,
		WorkCreateProject: func(name string) (string, error) {
			return work.EnsureProjectPath(cfg.ProjectsRoot(), name)
		},
		WorkConnectIntegration: func(ctx context.Context, name, redirectURI string) (string, string, string, error) {
			if reg.IntegrationAuthType(name) == "oauth" {
				res, err := reg.StartOAuth(ctx, name, redirectURI)
				if err != nil {
					return "", "", "", err
				}
				return res.AuthorizeURL, "", "oauth", nil
			}
			sess, err := reg.StartDeviceAuth(ctx, name, func() {
				if a := agPtr.Load(); a != nil {
					a.BroadcastFullState()
				}
			})
			if err != nil {
				return "", "", "", err
			}
			return sess.VerifyURL, sess.UserCode, "device", nil
		},
		WorkCompleteOAuth: func(ctx context.Context, name, code, state string) (string, string, error) {
			return reg.CompleteOAuth(ctx, name, code, state)
		},
		WorkDisconnectIntegration: func(ctx context.Context, name string) error {
			return reg.DisconnectIntegration(ctx, name)
		},
		WorkGetMemory: func(_ context.Context) (string, error) {
			return reg.ReadMemory()
		},
		WorkSaveMemory: func(_ context.Context, content string) error {
			return reg.SaveMemory(content)
		},
		WorkListTodos: func(_ context.Context) ([]core.WorkTodo, error) {
			return visibleWorkTodos(st)
		},
		WorkCreateTodo: func(_ context.Context, title, detail, priority, dueAt string) (core.WorkTodo, error) {
			td, _, err := st.UpsertWorkTodo(core.WorkTodo{
				Title:    title,
				Detail:   detail,
				Priority: priority,
				DueAt:    dueAt,
				Source:   "manual",
				Status:   core.TodoStatusOpen,
			})
			return td, err
		},
		WorkUpdateTodo: func(_ context.Context, id, status, taskID string) (core.WorkTodo, error) {
			return st.UpdateWorkTodoStatus(id, status, taskID)
		},
		WorkScanTodos: func(_ context.Context) (string, error) {
			return triggerWorkTodoScan(mgr, reg, defaultCwd)
		},
		WorkDoTodo: func(_ context.Context, id, cwd string) (string, core.WorkTodo, error) {
			return startWorkTodoSession(mgr, st, id, cwd, defaultCwd)
		},
		WorkModels: models,
		WorkMode: func() *remote.WorkModeView {
			var admin *work.AdminManager
			isAdm := false
			if adminHooks != nil && adminHooks.isAdmin != nil {
				admin = adminHooks.adminMgr
				isAdm = adminHooks.isAdmin()
			}
			return buildWorkModeView(cfg, reg, st, mgr, defaultCwd, admin, isAdm)
		},
	}
	if adminHooks != nil {
		agentCfg.WorkAdminSaveIntegration = adminHooks.saveIntegration
		agentCfg.WorkAdminDetectSkill = adminHooks.detectSkill
		agentCfg.WorkAdminDiscoverMCP = adminHooks.discoverMCP
		agentCfg.WorkAdminDeleteIntegration = adminHooks.deleteIntegration
	}

	if directOnly {
		// Authenticated WebSockets are attached directly via ServeDirectConn.
	} else if cfg.ServerURL != "" {
		if !strings.HasPrefix(cfg.ServerToken, "dxgh_") {
			mgr.Close()
			_ = st.Close()
			return nil, fmt.Errorf("server_url %q requires a personal dxgh_ or shared dxgs_ credential", cfg.ServerURL)
		}
		agentCfg.ServerURL = cfg.ServerURL
		agentCfg.HostToken = cfg.ServerToken
		agentCfg.GatewayMode = true
		agentCfg.AllowInsecure = cfg.AllowInsecure
	} else {
		agentCfg.LocalListenAddr = cfg.Listen
		idPath := filepath.Join(cfg.DataDir, "remote_identity.json")
		if id, ok := loadWorkIdentity(idPath); ok {
			agentCfg.Identity = id
		}
		agentCfg.OnIdentity = func(id remote.Identity) error {
			return saveWorkIdentity(idPath, id)
		}
	}

	ag, err := remote.StartAgent(mgr, agentCfg)
	if err != nil {
		reg.Close()
		mgr.Close()
		_ = st.Close()
		return nil, fmt.Errorf("start work remote agent: %w", err)
	}
	agPtr.Store(ag)
	return &workRuntime{
		cfg:   cfg,
		reg:   reg,
		store: st,
		mgr:   mgr,
		agent: ag,
	}, nil
}

func workModelOptions(cfg work.Config) []discover.ModelOption {
	specs := cfg.SelectableModels()
	out := make([]discover.ModelOption, 0, len(specs))
	for i, m := range specs {
		out = append(out, discover.ModelOption{
			ID:            m.ID,
			Label:         m.Label,
			DefaultEffort: m.ReasoningEffort,
			Efforts:       append([]string(nil), m.Efforts...),
			IsDefault:     i == 0,
		})
	}
	return out
}

func visibleWorkTodos(st *store.Store) ([]core.WorkTodo, error) {
	if st == nil {
		return nil, nil
	}
	all, err := st.ListWorkTodos(true, 120)
	if err != nil {
		return nil, err
	}
	var out []core.WorkTodo
	doneCount := 0
	for _, td := range all {
		if td.Status == core.TodoStatusDismissed {
			continue
		}
		if td.Status == core.TodoStatusDone {
			if doneCount >= 20 {
				continue
			}
			doneCount++
		}
		out = append(out, td)
	}
	return out, nil
}

const todoScanTaskTitle = "Todo scan"

func runningTodoScanTaskID(mgr *manager.Manager) string {
	if mgr == nil {
		return ""
	}
	for _, t := range mgr.AllTaskMeta() {
		if !t.Archived && t.Name == todoScanTaskTitle && t.State == core.StateRunning {
			return t.ID
		}
	}
	return ""
}

func triggerWorkTodoScan(mgr *manager.Manager, reg *work.Registry, defaultCwd string) (string, error) {
	if mgr == nil {
		return "", errors.New("manager unavailable")
	}
	if runningID := runningTodoScanTaskID(mgr); runningID != "" {
		return runningID, nil
	}
	var reuseID string
	for _, t := range mgr.AllTaskMeta() {
		if !t.Archived && t.Name == todoScanTaskTitle {
			reuseID = t.ID
			break
		}
	}
	if reuseID == "" {
		created, err := mgr.CreateTask(todoScanTaskTitle, core.HarnessWork, defaultCwd)
		if err != nil {
			return "", err
		}
		reuseID = created.ID
	}
	prompt := work.BuildTodoScanPrompt(reg)
	if err := mgr.SendPrompt(reuseID, prompt); err != nil {
		return "", err
	}
	return reuseID, nil
}

func startWorkTodoSession(mgr *manager.Manager, st *store.Store, id, cwd, defaultCwd string) (string, core.WorkTodo, error) {
	if mgr == nil || st == nil {
		return "", core.WorkTodo{}, errors.New("todo runtime unavailable")
	}
	td, ok, err := st.GetWorkTodo(id)
	if err != nil {
		return "", core.WorkTodo{}, err
	}
	if !ok {
		return "", core.WorkTodo{}, fmt.Errorf("todo %q not found", id)
	}
	if strings.TrimSpace(cwd) == "" {
		cwd = defaultCwd
	}
	prompt := strings.TrimSpace(td.SuggestedPrompt)
	if prompt == "" {
		prompt = td.Title
		if td.Detail != "" {
			prompt += "\n\nContext: " + td.Detail
		}
	}
	prompt += fmt.Sprintf("\n\n(Tracking todo %s — call update_todo with id=%q and status=\"done\" once finished.)", td.ID, td.ID)
	task, err := mgr.CreateTask(td.Title, core.HarnessWork, cwd)
	if err != nil {
		return "", core.WorkTodo{}, err
	}
	if err := mgr.SendPrompt(task.ID, prompt); err != nil {
		return "", core.WorkTodo{}, err
	}
	updated, err := st.UpdateWorkTodoStatus(td.ID, core.TodoStatusOpen, task.ID)
	if err != nil {
		return task.ID, td, nil
	}
	return task.ID, updated, nil
}

func buildWorkModeView(cfg work.Config, reg *work.Registry, st *store.Store, mgr *manager.Manager, defaultProject string, adminMgr *work.AdminManager, isAdmin bool) *remote.WorkModeView {
	statuses := reg.Statuses()
	igs := make([]remote.WorkIntegrationView, 0, len(statuses))
	for _, s := range statuses {
		igs = append(igs, remote.WorkIntegrationView{
			Name:            s.Name,
			Label:           s.Label,
			Description:     s.Description,
			Type:            s.Type,
			Ready:           s.Ready,
			StatusNote:      s.StatusNote,
			Subcommands:     append([]string(nil), s.Subcommands...),
			HasSkill:        s.HasSkill,
			AuthSupported:   s.AuthSupported,
			AuthType:        s.AuthType,
			Connected:       s.Connected,
			Account:         s.Account,
			AuthPendingURL:  s.AuthPendingURL,
			AuthPendingCode: s.AuthPendingCode,
		})
	}
	skillSums := reg.Skills().Summaries()
	skills := make([]remote.WorkSkillView, 0, len(skillSums))
	for _, sk := range skillSums {
		skills = append(skills, remote.WorkSkillView{
			Name:        sk.Name,
			Description: sk.Description,
			Integration: sk.Integration,
		})
	}
	todos, _ := visibleWorkTodos(st)
	wm := &remote.WorkModeView{
		Enabled:        true,
		Title:          cfg.Title,
		ProjectsRoot:   cfg.ProjectsRoot(),
		DefaultProject: defaultProject,
		DefaultModel:   cfg.LLM.Model,
		Integrations:   igs,
		Skills:         skills,
		Todos:          todos,
		TodoScanTaskID: runningTodoScanTaskID(mgr),
		TodoScanPrompt: work.BuildTodoScanPrompt(reg),
	}
	if isAdmin && adminMgr != nil {
		wm.IsAdmin = true
		wm.AdminIntegrations = adminMgr.EffectiveRecords()
		wm.AdminOAuthProviders = adminMgr.OAuthProviderStatuses()
	}
	return wm
}

func loadWorkIdentity(path string) (remote.Identity, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return remote.Identity{}, false
	}
	var id remote.Identity
	if err := json.Unmarshal(raw, &id); err != nil {
		return remote.Identity{}, false
	}
	return id, id.ClientSecret != "" && id.ReconnectSecret != ""
}

func saveWorkIdentity(path string, id remote.Identity) error {
	raw, err := json.MarshalIndent(id, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func printWorkCheck(cfg work.Config, reg *work.Registry, out io.Writer) {
	fmt.Fprintf(out, "%s — configuration OK\n", cfg.Title)
	fmt.Fprintf(out, "  LLM endpoint:  %s (model: %s)\n", cfg.LLM.ChatCompletionsURL(), cfg.LLM.Model)
	if cfg.LLM.APIKeyEnv != "" {
		state := "set"
		if cfg.APIKey == "" {
			state = "NOT SET (optional if local server requires no key)"
		}
		fmt.Fprintf(out, "  API key env:   %s (%s)\n", cfg.LLM.APIKeyEnv, state)
	}
	for _, m := range cfg.Models {
		if m.BaseURL == "" {
			continue
		}
		key := "no key"
		if m.APIKeyEnv != "" {
			key = m.APIKeyEnv + " set"
			if strings.TrimSpace(os.Getenv(m.APIKeyEnv)) == "" {
				key = m.APIKeyEnv + " NOT SET"
			}
		}
		fmt.Fprintf(out, "  Own server:    %s at %s (%s)\n", cmp.Or(m.Label, m.ID), m.BaseURL, key)
	}
	fmt.Fprintf(out, "  Data dir:      %s\n", cfg.DataDir)
	if cfg.BootstrapAdminUserID != "" {
		fmt.Fprintf(out, "  Admin user ID: %s\n", cfg.BootstrapAdminUserID)
	} else if cfg.BootstrapAdminEmail != "" {
		fmt.Fprintf(out, "  Admin email:   %s (pins on first sign-in)\n", cfg.BootstrapAdminEmail)
	}
	if cfg.Auth != nil {
		fmt.Fprintf(out, "  Users root:    %s (isolated per user)\n", cfg.UsersRoot())
		fmt.Fprintf(out, "  Mode:          Multi-user Auth (%s on %s)\n", cfg.Auth.PublicURL, cfg.Listen)
		fmt.Fprintf(out, "  Registration:  %s", cfg.Auth.RegistrationMode)
		if len(cfg.Auth.AllowedDomains) > 0 {
			fmt.Fprintf(out, " (%s)", strings.Join(cfg.Auth.AllowedDomains, ", "))
		}
		fmt.Fprintln(out)
		fmt.Fprintf(out, "  Providers:     %s\n", workAuthProvidersSummary(cfg.Auth))
	} else if cfg.ServerURL != "" {
		if strings.HasPrefix(cfg.ServerToken, "dxgs_") {
			fmt.Fprintf(out, "  Users root:    %s (isolated per user)\n", cfg.UsersRoot())
			fmt.Fprintf(out, "  Mode:          Connected to dxh server (%s · shared multi-user)\n", cfg.ServerURL)
		} else {
			fmt.Fprintf(out, "  Projects root: %s\n", cfg.ProjectsRoot())
			fmt.Fprintf(out, "  Mode:          Connected to dxh server (%s)\n", cfg.ServerURL)
		}
	} else {
		fmt.Fprintf(out, "  Projects root: %s\n", cfg.ProjectsRoot())
		fmt.Fprintf(out, "  Mode:          Local HTTP (%s)\n", cfg.Listen)
	}
	printWorkIntegrationsAndSkills(reg, out)
}

func workAuthProvidersSummary(a *work.AuthConfig) string {
	var parts []string
	if a.GoogleClientID != "" {
		if a.GoogleClientSecret != "" {
			parts = append(parts, "Google OAuth (ready)")
		} else {
			parts = append(parts, "Google Sign-In (GIS / client ID)")
		}
	}
	if a.ResendAPIKey != "" || a.DevMailLog {
		if a.DevMailLog && a.ResendAPIKey == "" {
			parts = append(parts, "Email OTP (dev log)")
		} else {
			parts = append(parts, "Email OTP (Resend)")
		}
	}
	if len(parts) == 0 {
		return "none configured"
	}
	return strings.Join(parts, ", ")
}

func printWorkAuthBanner(cfg work.Config, reg *work.Registry, listenAddr string, warmedCron int, out io.Writer) {
	fmt.Fprintf(out, "%s is running (single-process multi-user Work server)\n", cfg.Title)
	fmt.Fprintf(out, "  Public URL:    %s (listening on %s)\n", cfg.Auth.PublicURL, listenAddr)
	fmt.Fprintf(out, "  Auth:          %s", cfg.Auth.RegistrationMode)
	if len(cfg.Auth.AllowedDomains) > 0 {
		fmt.Fprintf(out, " [%s]", strings.Join(cfg.Auth.AllowedDomains, ", "))
	}
	fmt.Fprintf(out, " · %s\n", workAuthProvidersSummary(cfg.Auth))
	fmt.Fprintf(out, "  LLM:           %s (%s)\n", cfg.LLM.Model, cfg.LLM.ChatCompletionsURL())
	fmt.Fprintf(out, "  User spaces:   %s", cfg.UsersRoot())
	if warmedCron > 0 {
		fmt.Fprintf(out, " (%d scheduled workspace(s) resumed)", warmedCron)
	}
	fmt.Fprintln(out)
	printWorkIntegrationsAndSkills(reg, out)
}

func printWorkBanner(cfg work.Config, reg *work.Registry, st remote.AgentStatus, out io.Writer) {
	fmt.Fprintf(out, "%s is running (built-in LLM agent loop)\n", cfg.Title)
	fmt.Fprintf(out, "  LLM:           %s (%s)\n", cfg.LLM.Model, cfg.LLM.ChatCompletionsURL())
	fmt.Fprintf(out, "  Projects:      %s\n", cfg.ProjectsRoot())
	if st.ShareURL != "" {
		fmt.Fprintf(out, "  Open in browser:\n    %s\n", st.ShareURL)
	} else if st.GatewayURL != "" {
		fmt.Fprintf(out, "  Gateway:       %s\n", st.GatewayURL)
	} else if st.ServerURL != "" {
		fmt.Fprintf(out, "  Server URL:    %s\n", st.ServerURL)
	}
	if st.Warning != "" {
		fmt.Fprintf(out, "  Note:          %s\n", st.Warning)
	}
	printWorkIntegrationsAndSkills(reg, out)
}

func printWorkIntegrationsAndSkills(reg *work.Registry, out io.Writer) {
	statuses := reg.Statuses()
	if len(statuses) > 0 {
		fmt.Fprintf(out, "  Integrations (%d):\n", len(statuses))
		for _, s := range statuses {
			mark := "● ready"
			if !s.Ready {
				mark = "○ unavailable"
				if s.StatusNote != "" {
					mark += " (" + s.StatusNote + ")"
				}
			} else if s.AuthSupported {
				if s.Connected {
					mark = "● connected (" + s.Account + ")"
				} else {
					mark = "● ready (per-user sign-in)"
				}
			}
			fmt.Fprintf(out, "    %-16s [%-5s] %s\n", s.Label, s.Type, mark)
		}
	}
	skills := reg.Skills().Summaries()
	if len(skills) > 0 {
		fmt.Fprintf(out, "  Skills (%d):\n", len(skills))
		for _, sk := range skills {
			if sk.Description != "" {
				fmt.Fprintf(out, "    %-16s %s\n", sk.Name, sk.Description)
			} else {
				fmt.Fprintf(out, "    %s\n", sk.Name)
			}
		}
	}
}
