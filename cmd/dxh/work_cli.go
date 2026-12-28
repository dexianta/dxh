package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/remote"
	"github.com/dexianta/dxh/internal/store"
	"github.com/dexianta/dxh/internal/work"
)

const workUsage = `dxh work — company/admin agent server (built-in LLM loop, jailed projects, integrations & skills)

Usage:
  dxh work serve [--config FILE] [--check] [--listen :8788] [--data-dir DIR] [--title NAME]
                 [--llm-url URL] [--llm-model MODEL] [--llm-key-env ENV]
                 [--gateway-url URL] [--gateway-token-env ENV] [--allow-insecure]
  dxh work check [--config FILE] [same overrides as serve]
  dxh work init  [--out work.json] [--force]

Environment overrides:
  DXH_WORK_CONFIG, DXH_WORK_LISTEN, DXH_WORK_DATA_DIR, DXH_WORK_TITLE,
  DXH_WORK_LLM_URL, DXH_WORK_LLM_MODEL, DXH_WORK_LLM_API_KEY,
  DXH_WORK_GATEWAY_URL, DXH_WORK_GATEWAY_TOKEN
`

func workEnv(key string) string { return strings.TrimSpace(os.Getenv("DXH_WORK_" + key)) }

func runWorkCLI(args []string, out io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(out, workUsage)
		return errors.New("subcommand required (serve, check, or init)")
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprint(out, workUsage)
		return nil
	case "init":
		return runWorkInit(args[1:], out)
	case "check":
		return runWorkServeOrCheck(args[1:], true, out)
	case "serve":
		return runWorkServeOrCheck(args[1:], false, out)
	default:
		return fmt.Errorf("unknown work subcommand %q (expected serve, check, or init)", args[0])
	}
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
	gwURL := fs.String("gateway-url", "", "optional dxh gateway URL to register with")
	gwTokenEnv := fs.String("gateway-token-env", "", "environment variable holding the gateway host token")
	allowInsecure := fs.Bool("allow-insecure", false, "allow plain http:// gateway URL on non-loopback hosts")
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
	cfg.Listen = cmp.Or(workEnv("LISTEN"), cfg.Listen)
	cfg.DataDir = cmp.Or(workEnv("DATA_DIR"), cfg.DataDir)
	cfg.Title = cmp.Or(workEnv("TITLE"), cfg.Title)
	cfg.LLM.BaseURL = cmp.Or(workEnv("LLM_URL"), cfg.LLM.BaseURL)
	cfg.LLM.Model = cmp.Or(workEnv("LLM_MODEL"), cfg.LLM.Model)
	if v := workEnv("LLM_API_KEY"); v != "" {
		cfg.APIKey = v
	}
	cfg.GatewayURL = cmp.Or(workEnv("GATEWAY_URL"), cfg.GatewayURL)
	if v := workEnv("GATEWAY_TOKEN"); v != "" {
		cfg.GatewayToken = v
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
		case "gateway-url":
			cfg.GatewayURL = *gwURL
		case "gateway-token-env":
			cfg.GatewayTokenEnv = *gwTokenEnv
			cfg.GatewayToken = ""
		case "allow-insecure":
			cfg.AllowInsecure = *allowInsecure
		}
	})

	cfg.ApplyDefaults()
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
	reg := work.NewRegistry(cfg)
	if checkOnly {
		printWorkCheck(cfg, reg, out)
		return nil
	}

	rt, err := startWorkRuntime(cfg, reg)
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

	printWorkBanner(cfg, reg, st, out)

	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	<-sigCtx.Done()
	fmt.Fprintln(out, "\nShutting down DXH Work server…")
	return nil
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
	if rt.mgr != nil {
		rt.mgr.Close()
	}
	if rt.store != nil {
		_ = rt.store.Close()
	}
}

func startWorkRuntime(cfg work.Config, reg *work.Registry) (*workRuntime, error) {
	if reg == nil {
		reg = work.NewRegistry(cfg)
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create work data dir: %w", err)
	}
	defaultProjects, err := cfg.EnsureProjects()
	if err != nil {
		return nil, err
	}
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
	mgr.StartCron()

	models := workModelOptions(cfg)
	agentCfg := remote.AgentConfig{
		DefaultCwd:       defaultCwd,
		WorkProjectsRoot: cfg.ProjectsRoot(),
		WorkListProjects: cfg.ListProjects,
		WorkCreateProject: func(name string) (string, error) {
			return work.EnsureProjectPath(cfg.ProjectsRoot(), name)
		},
		WorkModels: models,
		WorkMode: func() *remote.WorkModeView {
			return buildWorkModeView(cfg, reg, defaultCwd)
		},
	}

	if cfg.GatewayURL != "" {
		agentCfg.ServerURL = cfg.GatewayURL
		agentCfg.HostToken = cfg.GatewayToken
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
		mgr.Close()
		_ = st.Close()
		return nil, fmt.Errorf("start work remote agent: %w", err)
	}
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
			ID:        m.ID,
			Label:     m.Label,
			IsDefault: i == 0,
		})
	}
	return out
}

func buildWorkModeView(cfg work.Config, reg *work.Registry, defaultProject string) *remote.WorkModeView {
	statuses := reg.Statuses()
	igs := make([]remote.WorkIntegrationView, 0, len(statuses))
	for _, st := range statuses {
		igs = append(igs, remote.WorkIntegrationView{
			Name:        st.Name,
			Label:       st.Label,
			Description: st.Description,
			Type:        st.Type,
			Ready:       st.Ready,
			StatusNote:  st.StatusNote,
			Subcommands: append([]string(nil), st.Subcommands...),
			HasSkill:    st.HasSkill,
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
	return &remote.WorkModeView{
		Enabled:        true,
		Title:          cfg.Title,
		ProjectsRoot:   cfg.ProjectsRoot(),
		DefaultProject: defaultProject,
		DefaultModel:   cfg.LLM.Model,
		Integrations:   igs,
		Skills:         skills,
	}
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
	fmt.Fprintf(out, "  Data dir:      %s\n", cfg.DataDir)
	fmt.Fprintf(out, "  Projects root: %s\n", cfg.ProjectsRoot())
	if cfg.GatewayURL != "" {
		fmt.Fprintf(out, "  Mode:          Gateway (%s)\n", cfg.GatewayURL)
	} else {
		fmt.Fprintf(out, "  Mode:          Local HTTP (%s)\n", cfg.Listen)
	}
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
