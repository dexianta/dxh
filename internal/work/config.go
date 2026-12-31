// Package work implements `dxh work`: a standalone company/admin server mode backed by a
// built-in in-process LLM agent loop (any OpenAI-compatible provider), jailed workspace file
// tools, server-wide SKILL.md discovery, and allowlisted CLI / HTTP integrations.
package work

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/dexianta/dxh/internal/core"
)

const (
	DefaultTitle         = "DXH Work"
	DefaultListen        = ":8788"
	DefaultMaxSteps      = 24
	DefaultContextWindow = 128000
	DefaultLLMTimeoutSec = 180
	DefaultCLITimeoutSec = 60
)

var (
	integrationNameRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
	envVarNameRe       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	deviceCookieNameRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	userIDDirRe        = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
)

// Config defines a `dxh work` server instance loaded from JSON (secrets stay in env vars only).
type Config struct {
	Title                string              `json:"title,omitempty"`
	Listen               string              `json:"listen,omitempty"`
	DataDir              string              `json:"data_dir,omitempty"`
	PublicURL            string              `json:"public_url,omitempty"`
	Auth                 *AuthConfig         `json:"auth,omitempty"`
	LLM                  LLMConfig           `json:"llm"`
	Models               []ModelSpec         `json:"models,omitempty"`
	SystemPrompt         string              `json:"system_prompt,omitempty"`
	SkillsDirs           []string            `json:"skills_dirs,omitempty"`
	Integrations         []IntegrationConfig `json:"integrations,omitempty"`
	DefaultProjects      []string            `json:"default_projects,omitempty"`
	ServerURL            string              `json:"server_url,omitempty"`
	ServerTokenEnv       string              `json:"server_token_env,omitempty"`
	GatewayURL           string              `json:"gateway_url,omitempty"`
	GatewayTokenEnv      string              `json:"gateway_token_env,omitempty"`
	AllowInsecure        bool                `json:"allow_insecure,omitempty"`
	BootstrapAdminUserID string              `json:"bootstrap_admin_user_id,omitempty"`
	BootstrapAdminEmail  string              `json:"bootstrap_admin_email,omitempty"`

	// Runtime-resolved secrets and server-root paths (never serialized into config JSON).
	APIKey               string   `json:"-"`
	ServerToken          string   `json:"-"`
	GatewayToken         string   `json:"-"`
	ConfigDir            string   `json:"-"`
	ServerDataDir        string   `json:"-"`
	OAuthCallbackOrigins []string `json:"-"`
}

// AuthConfig enables built-in multi-user sign-in (Google OAuth and/or email OTP) directly
// inside `dxh work serve`, isolating every signed-in user in <DataDir>/users/<user-id>/.
type AuthConfig struct {
	PublicURL             string   `json:"public_url"`
	RegistrationMode      string   `json:"registration,omitempty"` // "domain", "invite", or "open"
	AllowedDomains        []string `json:"allow_domains,omitempty"`
	AllowedOrigins        []string `json:"allowed_origins,omitempty"`
	AllowPublicPWA        *bool    `json:"allow_public_pwa,omitempty"`
	GoogleClientID        string   `json:"google_client_id,omitempty"`
	GoogleClientSecretEnv string   `json:"google_client_secret_env,omitempty"`
	ResendFrom            string   `json:"resend_from,omitempty"`
	ResendAPIKeyEnv       string   `json:"resend_api_key_env,omitempty"`
	TrustProxyHeaders     bool     `json:"trust_proxy,omitempty"`
	SessionTTL            string   `json:"session_ttl,omitempty"`
	DevMailLog            bool     `json:"dev_mail_log,omitempty"`

	// Runtime-resolved secrets (never serialized into config JSON).
	GoogleClientSecret string `json:"-"`
	ResendAPIKey       string `json:"-"`
}

// LLMConfig points the built-in agent loop at any OpenAI-compatible LLM provider API.
type LLMConfig struct {
	BaseURL         string `json:"base_url"`
	Model           string `json:"model"`
	APIKeyEnv       string `json:"api_key_env,omitempty"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	MaxTokens       int    `json:"max_tokens,omitempty"`
	MaxSteps        int    `json:"max_steps,omitempty"`
	ContextWindow   int    `json:"context_window,omitempty"`
	TimeoutSeconds  int    `json:"timeout_seconds,omitempty"`
}

// ModelSpec lists an optional selectable model on the work server. Models are served by the
// llm endpoint unless they name their own base_url, which then uses only its own api_key_env.
type ModelSpec struct {
	ID              string   `json:"id"`
	Label           string   `json:"label,omitempty"`
	BaseURL         string   `json:"base_url,omitempty"`
	APIKeyEnv       string   `json:"api_key_env,omitempty"`
	ReasoningEffort string   `json:"reasoning_effort,omitempty"`
	Efforts         []string `json:"efforts,omitempty"`
}

// IntegrationConfig registers one server-wide CLI, HTTP, MCP, or pure-skill integration.
type IntegrationConfig struct {
	Name                string               `json:"name"`
	Label               string               `json:"label,omitempty"`
	Description         string               `json:"description,omitempty"`
	Type                string               `json:"type"` // "cli" | "http" | "mcp" | "skill"
	Command             string               `json:"command,omitempty"`
	Skill               string               `json:"skill,omitempty"`
	ReadOnlySubcommands []string             `json:"read_only_subcommands,omitempty"`
	AllowSubcommands    []string             `json:"allow_subcommands,omitempty"`
	ConfirmSubcommands  []string             `json:"confirm_subcommands,omitempty"`
	EnvPassthrough      []string             `json:"env_passthrough,omitempty"`
	PerUserConfig       bool                 `json:"per_user_config,omitempty"`
	DeviceAuth          *DeviceAuthConfig    `json:"device_auth,omitempty"`
	OAuth               *OAuthConfig         `json:"oauth,omitempty"`
	TimeoutSeconds      int                  `json:"timeout_seconds,omitempty"`
	BaseURL             string               `json:"base_url,omitempty"`
	MCPURL              string               `json:"mcp_url,omitempty"`
	MCPAuth             string               `json:"mcp_auth,omitempty"` // "" (auto) | "oauth" | "header" | "none"
	ReadOnlyTools       []string             `json:"read_only_tools,omitempty"`
	AllowTools          []string             `json:"allow_tools,omitempty"`
	ConfirmTools        []string             `json:"confirm_tools,omitempty"`
	MCPTools            []MCPToolSpec        `json:"mcp_tools,omitempty"`
	AuthHeader          string               `json:"auth_header,omitempty"`
	AuthPrefix          string               `json:"auth_prefix,omitempty"` // default "Bearer " when AuthHeader is "Authorization"
	AuthEnv             string               `json:"auth_env,omitempty"`
	Endpoints           []HTTPEndpointConfig `json:"endpoints,omitempty"`
}

// OAuthConfig enables per-user OAuth 2.0 / OAuth 2.1 Authorization Code (+ PKCE) login
// for an "http" or "mcp" integration. Tokens are stored strictly per user under
// <UserConfigDir>/oauth/<integration>.json (0600) and never exposed to the browser or LLM.
type OAuthConfig struct {
	Provider          string            `json:"provider,omitempty"`
	AuthorizeURL      string            `json:"authorize_url,omitempty"`
	TokenURL          string            `json:"token_url,omitempty"`
	RevokeURL         string            `json:"revoke_url,omitempty"`
	UserInfoURL       string            `json:"userinfo_url,omitempty"`
	UserInfoField     string            `json:"userinfo_field,omitempty"`
	ClientID          string            `json:"client_id,omitempty"`
	ClientIDEnv       string            `json:"client_id_env,omitempty"`
	ClientSecretEnv   string            `json:"client_secret_env,omitempty"`
	Scopes            []string          `json:"scopes,omitempty"`
	PKCE              *bool             `json:"pkce,omitempty"`
	ExtraAuthParams   map[string]string `json:"extra_auth_params,omitempty"`
	TokenAuthMethod   string            `json:"token_auth_method,omitempty"` // "" | "client_secret_post" | "client_secret_basic" | "none"
	TokenField        string            `json:"token_field,omitempty"`       // dot-path in token JSON (default "access_token")
	RefreshTokenField string            `json:"refresh_token_field,omitempty"`
}

// MCPToolSpec stores metadata for one tool exposed by a remote MCP server.
type MCPToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema,omitempty"`
	ReadOnly    bool           `json:"read_only,omitempty"`
}

// HTTPEndpointConfig declares one callable REST endpoint on an "http" integration.
type HTTPEndpointConfig struct {
	Name        string            `json:"name"`
	Method      string            `json:"method,omitempty"` // GET | POST | PUT | PATCH | DELETE
	Path        string            `json:"path"`
	Description string            `json:"description,omitempty"`
	Confirm     bool              `json:"confirm,omitempty"`
	ReadOnly    bool              `json:"read_only,omitempty"`  // POST that changes nothing, e.g. a search
	RowsField   string            `json:"rows_field,omitempty"` // top-level response key for the returned item count
	Params      []HTTPParamConfig `json:"params,omitempty"`
}

// methodName returns the endpoint's HTTP method, defaulting to GET.
func (ep HTTPEndpointConfig) methodName() string {
	if m := strings.ToUpper(strings.TrimSpace(ep.Method)); m != "" {
		return m
	}
	return "GET"
}

// mutates reports whether calling the endpoint may change something. Anything but GET does,
// unless the admin declared it read_only; confirm always wins.
func (ep HTTPEndpointConfig) mutates() bool {
	return ep.Confirm || (ep.methodName() != "GET" && !ep.ReadOnly)
}

// HTTPParamConfig describes a query or JSON body parameter for an HTTP endpoint.
type HTTPParamConfig struct {
	Name        string `json:"name"`
	In          string `json:"in,omitempty"` // "query" | "path" | "body"
	Required    bool   `json:"required,omitempty"`
	Description string `json:"description,omitempty"`
}

// DeviceAuthConfig enables self-service browser device-code login for a per-user CLI
// integration (e.g. Markfile, Microset), storing credentials strictly inside each user's config dir.
type DeviceAuthConfig struct {
	ServerURL      string `json:"server_url"`
	StartPath      string `json:"start_path,omitempty"`
	TokenPath      string `json:"token_path,omitempty"`
	VerifyPath     string `json:"verify_path,omitempty"`
	ConfigRelPath  string `json:"config_rel_path,omitempty"`
	ConfigFormat   string `json:"config_format,omitempty"`    // "" | "flat" (default) | "profiles"
	ConfigEnv      string `json:"config_env,omitempty"`       // optional env var pointing CLI at per-user config file (e.g. "MICROSET_CONFIG")
	PollField      string `json:"poll_field,omitempty"`       // JSON key sent to TokenPath (default "device_code"; e.g. "code")
	UserInfoPath   string `json:"user_info_path,omitempty"`   // optional GET path to resolve {"email":...} when TokenPath returns token/session only
	UserInfoCookie string `json:"user_info_cookie,omitempty"` // optional cookie name for UserInfoPath; defaults to Authorization: Bearer
	LogoutCommand  string `json:"logout_command,omitempty"`
}

// LoadConfigFile parses a strict JSON config file (rejecting unknown fields and inline secrets).
func LoadConfigFile(path string) (Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read work config: %w", err)
	}
	var cfg Config
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("parse work config: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return Config{}, errors.New("parse work config: unexpected trailing content")
	}
	absPath, err := filepath.Abs(path)
	if err == nil {
		cfg.ConfigDir = filepath.Dir(absPath)
	}
	cfg.ApplyDefaults()
	return cfg, nil
}

// ApplyDefaults fills empty operational defaults and resolves relative paths against ConfigDir.
func (c *Config) ApplyDefaults() {
	c.Title = strings.TrimSpace(c.Title)
	if c.Title == "" {
		c.Title = DefaultTitle
	}
	c.Listen = strings.TrimSpace(c.Listen)
	if c.Listen == "" {
		c.Listen = DefaultListen
	}
	c.DataDir = resolveConfigPath(c.ConfigDir, c.DataDir)
	if c.DataDir == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			c.DataDir = filepath.Join(home, "dxh-work")
		} else {
			c.DataDir = filepath.Join(os.TempDir(), "dxh-work")
		}
	}
	if strings.TrimSpace(c.ServerDataDir) == "" {
		c.ServerDataDir = c.DataDir
	}
	c.BootstrapAdminUserID = strings.TrimSpace(c.BootstrapAdminUserID)
	c.BootstrapAdminEmail = strings.ToLower(strings.TrimSpace(c.BootstrapAdminEmail))
	c.LLM.BaseURL = strings.TrimRight(strings.TrimSpace(c.LLM.BaseURL), "/")
	c.LLM.Model = strings.TrimSpace(c.LLM.Model)
	c.LLM.APIKeyEnv = strings.TrimSpace(c.LLM.APIKeyEnv)
	c.LLM.ReasoningEffort = strings.ToLower(strings.TrimSpace(c.LLM.ReasoningEffort))
	for i := range c.Models {
		m := &c.Models[i]
		m.ID = strings.TrimSpace(m.ID)
		m.BaseURL = strings.TrimRight(strings.TrimSpace(m.BaseURL), "/")
		m.APIKeyEnv = strings.TrimSpace(m.APIKeyEnv)
		m.ReasoningEffort = strings.ToLower(strings.TrimSpace(m.ReasoningEffort))
		if len(m.Efforts) > 0 {
			seenEff := make(map[string]bool, len(m.Efforts))
			clean := make([]string, 0, len(m.Efforts))
			for _, raw := range m.Efforts {
				e := strings.ToLower(strings.TrimSpace(raw))
				if e == "" || seenEff[e] {
					continue
				}
				seenEff[e] = true
				clean = append(clean, e)
			}
			m.Efforts = clean
		}
	}
	if c.LLM.MaxSteps <= 0 {
		c.LLM.MaxSteps = DefaultMaxSteps
	}
	if c.LLM.ContextWindow <= 0 {
		c.LLM.ContextWindow = DefaultContextWindow
	}
	if c.LLM.TimeoutSeconds <= 0 {
		c.LLM.TimeoutSeconds = DefaultLLMTimeoutSec
	}
	if c.APIKey == "" && c.LLM.APIKeyEnv != "" {
		c.APIKey = strings.TrimSpace(os.Getenv(c.LLM.APIKeyEnv))
	}
	c.ServerURL = strings.TrimRight(strings.TrimSpace(c.ServerURL), "/")
	c.ServerTokenEnv = strings.TrimSpace(c.ServerTokenEnv)
	c.GatewayURL = strings.TrimRight(strings.TrimSpace(c.GatewayURL), "/")
	c.GatewayTokenEnv = strings.TrimSpace(c.GatewayTokenEnv)
	if c.ServerURL == "" && c.GatewayURL != "" {
		c.ServerURL = c.GatewayURL
	}
	if c.ServerToken == "" && c.ServerTokenEnv != "" {
		c.ServerToken = strings.TrimSpace(os.Getenv(c.ServerTokenEnv))
	}
	if c.GatewayToken == "" && c.GatewayTokenEnv != "" {
		c.GatewayToken = strings.TrimSpace(os.Getenv(c.GatewayTokenEnv))
	}
	if c.ServerToken == "" && c.GatewayToken != "" {
		c.ServerToken = c.GatewayToken
	}
	// Note: origin-bound disk credentials (<DataDir>/server_token) are resolved via
	// ResolveServerToken() after all env/CLI flag overrides are applied.
	if c.Auth != nil {
		a := c.Auth
		a.PublicURL = strings.TrimRight(strings.TrimSpace(a.PublicURL), "/")
		if a.PublicURL == "" && c.PublicURL != "" {
			a.PublicURL = strings.TrimRight(strings.TrimSpace(c.PublicURL), "/")
		}
		a.RegistrationMode = strings.ToLower(strings.TrimSpace(a.RegistrationMode))
		if a.RegistrationMode == "" {
			if len(a.AllowedDomains) > 0 {
				a.RegistrationMode = "domain"
			} else {
				a.RegistrationMode = "invite"
			}
		}
		a.GoogleClientID = strings.TrimSpace(a.GoogleClientID)
		a.GoogleClientSecretEnv = strings.TrimSpace(a.GoogleClientSecretEnv)
		if a.GoogleClientID != "" && a.GoogleClientSecretEnv == "" {
			a.GoogleClientSecretEnv = "GOOGLE_CLIENT_SECRET"
		}
		if a.GoogleClientSecret == "" && a.GoogleClientSecretEnv != "" {
			a.GoogleClientSecret = strings.TrimSpace(os.Getenv(a.GoogleClientSecretEnv))
		}
		a.ResendFrom = strings.TrimSpace(a.ResendFrom)
		a.ResendAPIKeyEnv = strings.TrimSpace(a.ResendAPIKeyEnv)
		if a.ResendFrom != "" && a.ResendAPIKeyEnv == "" {
			a.ResendAPIKeyEnv = "RESEND_API_KEY"
		}
		if a.ResendAPIKey == "" && a.ResendAPIKeyEnv != "" {
			a.ResendAPIKey = strings.TrimSpace(os.Getenv(a.ResendAPIKeyEnv))
		}
		a.SessionTTL = strings.TrimSpace(a.SessionTTL)
	}
	for i := range c.SkillsDirs {
		c.SkillsDirs[i] = resolveConfigPath(c.ConfigDir, c.SkillsDirs[i])
	}
	for i := range c.Integrations {
		NormalizeIntegration(c.ConfigDir, &c.Integrations[i])
	}
	if len(c.DefaultProjects) == 0 {
		c.DefaultProjects = []string{"General"}
	}
	c.OAuthCallbackOrigins = collectOAuthOrigins(*c)
}

func collectOAuthOrigins(c Config) []string {
	var raw []string
	if c.ServerURL != "" {
		raw = append(raw, c.ServerURL)
	}
	if c.PublicURL != "" {
		raw = append(raw, c.PublicURL)
	}
	if c.Auth != nil {
		if c.Auth.PublicURL != "" {
			raw = append(raw, c.Auth.PublicURL)
		}
		raw = append(raw, c.Auth.AllowedOrigins...)
	}
	seen := make(map[string]bool, len(raw))
	var out []string
	for _, s := range raw {
		u, err := url.Parse(strings.TrimSpace(s))
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			continue
		}
		origin := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
		if !seen[origin] {
			seen[origin] = true
			out = append(out, origin)
		}
	}
	return out
}

// NormalizeIntegration canonicalizes one IntegrationConfig (shared by startup config loading
// and live Admin UI tool management).
func NormalizeIntegration(baseDir string, ig *IntegrationConfig) {
	if ig == nil {
		return
	}
	ig.Name = strings.ToLower(strings.TrimSpace(ig.Name))
	ig.Label = strings.TrimSpace(ig.Label)
	ig.Description = strings.TrimSpace(ig.Description)
	ig.Command = strings.TrimSpace(ig.Command)
	ig.Type = strings.ToLower(strings.TrimSpace(ig.Type))
	if ig.Type == "" {
		if ig.Command != "" {
			ig.Type = "cli"
		} else if ig.MCPURL != "" {
			ig.Type = "mcp"
		} else if ig.BaseURL != "" {
			ig.Type = "http"
		} else {
			ig.Type = "skill"
		}
	}
	if ig.Label == "" {
		ig.Label = ig.Name
	}
	if ig.Skill != "" {
		ig.Skill = resolveConfigPath(baseDir, ig.Skill)
	}
	if ig.TimeoutSeconds <= 0 {
		ig.TimeoutSeconds = DefaultCLITimeoutSec
	}
	ig.BaseURL = strings.TrimRight(strings.TrimSpace(ig.BaseURL), "/")
	ig.MCPURL = strings.TrimSpace(ig.MCPURL)
	ig.MCPAuth = strings.ToLower(strings.TrimSpace(ig.MCPAuth))
	ig.AuthHeader = strings.TrimSpace(ig.AuthHeader)
	ig.AuthEnv = strings.TrimSpace(ig.AuthEnv)
	cleanSubs := func(in []string) []string {
		if len(in) == 0 {
			return nil
		}
		out := make([]string, 0, len(in))
		for _, sub := range in {
			s := strings.Join(strings.Fields(sub), " ")
			if s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	ig.ReadOnlySubcommands = cleanSubs(ig.ReadOnlySubcommands)
	ig.AllowSubcommands = cleanSubs(ig.AllowSubcommands)
	ig.ConfirmSubcommands = cleanSubs(ig.ConfirmSubcommands)
	cleanTools := func(in []string) []string {
		if len(in) == 0 {
			return nil
		}
		seen := make(map[string]bool, len(in))
		out := make([]string, 0, len(in))
		for _, raw := range in {
			t := strings.TrimSpace(raw)
			if t == "" || seen[t] {
				continue
			}
			seen[t] = true
			out = append(out, t)
		}
		return out
	}
	ig.ReadOnlyTools = cleanTools(ig.ReadOnlyTools)
	ig.AllowTools = cleanTools(ig.AllowTools)
	ig.ConfirmTools = cleanTools(ig.ConfirmTools)
	if ig.OAuth != nil {
		oa := ig.OAuth
		oa.Provider = strings.ToLower(strings.TrimSpace(oa.Provider))
		oa.AuthorizeURL = strings.TrimSpace(oa.AuthorizeURL)
		oa.TokenURL = strings.TrimSpace(oa.TokenURL)
		oa.RevokeURL = strings.TrimSpace(oa.RevokeURL)
		oa.UserInfoURL = strings.TrimSpace(oa.UserInfoURL)
		oa.UserInfoField = strings.TrimSpace(oa.UserInfoField)
		oa.ClientID = strings.TrimSpace(oa.ClientID)
		oa.ClientIDEnv = strings.TrimSpace(oa.ClientIDEnv)
		oa.ClientSecretEnv = strings.TrimSpace(oa.ClientSecretEnv)
		oa.TokenAuthMethod = strings.ToLower(strings.TrimSpace(oa.TokenAuthMethod))
		oa.TokenField = strings.TrimSpace(oa.TokenField)
		oa.RefreshTokenField = strings.TrimSpace(oa.RefreshTokenField)
		if len(oa.Scopes) > 0 {
			out := make([]string, 0, len(oa.Scopes))
			for _, sc := range oa.Scopes {
				sc = strings.TrimSpace(sc)
				if sc != "" {
					out = append(out, sc)
				}
			}
			oa.Scopes = out
		}
	}
	if len(ig.EnvPassthrough) > 0 {
		out := make([]string, 0, len(ig.EnvPassthrough))
		for _, envName := range ig.EnvPassthrough {
			e := strings.TrimSpace(envName)
			if e != "" {
				out = append(out, e)
			}
		}
		ig.EnvPassthrough = out
	}
	for i := range ig.Endpoints {
		ep := &ig.Endpoints[i]
		ep.Name = strings.ToLower(strings.TrimSpace(ep.Name))
		ep.Method = strings.ToUpper(strings.TrimSpace(ep.Method))
		ep.Path = strings.TrimSpace(ep.Path)
		ep.Description = strings.TrimSpace(ep.Description)
		ep.RowsField = strings.TrimSpace(ep.RowsField)
		for j := range ep.Params {
			ep.Params[j].Name = strings.TrimSpace(ep.Params[j].Name)
			ep.Params[j].In = strings.ToLower(strings.TrimSpace(ep.Params[j].In))
			ep.Params[j].Description = strings.TrimSpace(ep.Params[j].Description)
		}
	}
	if ig.DeviceAuth != nil {
		ig.PerUserConfig = true
		da := ig.DeviceAuth
		da.ServerURL = strings.TrimRight(strings.TrimSpace(da.ServerURL), "/")
		da.StartPath = strings.TrimSpace(da.StartPath)
		if da.StartPath == "" {
			da.StartPath = "/api/v1/auth/cli/start"
		}
		da.TokenPath = strings.TrimSpace(da.TokenPath)
		if da.TokenPath == "" {
			da.TokenPath = "/api/v1/auth/cli/token"
		}
		da.VerifyPath = strings.TrimSpace(da.VerifyPath)
		if da.VerifyPath == "" {
			da.VerifyPath = "/?cli={code}"
		}
		da.ConfigRelPath = filepath.ToSlash(filepath.Clean(strings.TrimSpace(da.ConfigRelPath)))
		if da.ConfigRelPath == "" || da.ConfigRelPath == "." {
			da.ConfigRelPath = ig.Name + "/config.json"
		}
		da.ConfigFormat = strings.ToLower(strings.TrimSpace(da.ConfigFormat))
		da.ConfigEnv = strings.TrimSpace(da.ConfigEnv)
		da.PollField = strings.TrimSpace(da.PollField)
		da.UserInfoPath = strings.TrimSpace(da.UserInfoPath)
		da.UserInfoCookie = strings.TrimSpace(da.UserInfoCookie)
		da.LogoutCommand = strings.Join(strings.Fields(da.LogoutCommand), " ")
	}
}

func resolveConfigPath(baseDir, raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = core.ExpandHome(s)
	if !filepath.IsAbs(s) && baseDir != "" {
		s = filepath.Join(baseDir, s)
	}
	return filepath.Clean(s)
}

// Validate checks that the LLM endpoint, paths, and every integration config are well-formed.
func (c Config) Validate() error {
	if c.DataDir == "" {
		return errors.New("data_dir is required")
	}
	if core.IsPrivateHostPath(c.DataDir) {
		return fmt.Errorf("data_dir %q cannot be inside a private host directory (such as ~/.dxh); use e.g. ~/dxh-work", c.DataDir)
	}
	if c.LLM.BaseURL == "" {
		return errors.New("llm.base_url is required")
	}
	u, err := url.Parse(c.LLM.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("llm.base_url must be an http(s) URL, got %q", c.LLM.BaseURL)
	}
	if c.LLM.Model == "" {
		return errors.New("llm.model is required")
	}
	if c.LLM.APIKeyEnv != "" && !envVarNameRe.MatchString(c.LLM.APIKeyEnv) {
		return fmt.Errorf("llm.api_key_env must be a valid environment variable name, got %q", c.LLM.APIKeyEnv)
	}
	if !isValidReasoningEffort(c.LLM.ReasoningEffort) {
		return fmt.Errorf("llm.reasoning_effort must be auto, none, minimal, low, medium, high, or xhigh (got %q)", c.LLM.ReasoningEffort)
	}
	for _, m := range c.Models {
		if !isValidReasoningEffort(m.ReasoningEffort) {
			return fmt.Errorf("model %q: unsupported reasoning_effort %q", m.ID, m.ReasoningEffort)
		}
		for _, e := range m.Efforts {
			if e == "" || !isValidReasoningEffort(e) {
				return fmt.Errorf("model %q: unsupported effort option %q", m.ID, e)
			}
		}
		if m.BaseURL == "" {
			if m.APIKeyEnv != "" {
				return fmt.Errorf("model %q: api_key_env needs a base_url", m.ID)
			}
			continue
		}
		if m.ID == c.LLM.Model {
			return fmt.Errorf("model %q is the default and is served by llm.base_url; remove its own base_url", m.ID)
		}
		u, err := url.Parse(m.BaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("model %q: base_url must be an http(s) URL, got %q", m.ID, m.BaseURL)
		}
		if m.APIKeyEnv != "" && !envVarNameRe.MatchString(m.APIKeyEnv) {
			return fmt.Errorf("model %q: api_key_env must be a valid environment variable name, got %q", m.ID, m.APIKeyEnv)
		}
	}
	if c.LLM.MaxSteps < 1 || c.LLM.MaxSteps > 100 {
		return fmt.Errorf("llm.max_steps must be between 1 and 100, got %d", c.LLM.MaxSteps)
	}
	if c.ServerTokenEnv != "" && !envVarNameRe.MatchString(c.ServerTokenEnv) {
		return fmt.Errorf("server_token_env must be a valid environment variable name, got %q", c.ServerTokenEnv)
	}
	if c.GatewayTokenEnv != "" && !envVarNameRe.MatchString(c.GatewayTokenEnv) {
		return fmt.Errorf("gateway_token_env must be a valid environment variable name, got %q", c.GatewayTokenEnv)
	}
	if c.ServerURL != "" {
		if c.Auth != nil {
			return errors.New("auth cannot be combined with server_url; connect to `dxh server` via server_url instead")
		}
		if err := c.validateServerCredential(); err != nil {
			return err
		}
	}
	if c.Auth != nil {
		if c.Auth.PublicURL == "" {
			return errors.New("auth.public_url is required")
		}
		if c.Auth.GoogleClientSecretEnv != "" && !envVarNameRe.MatchString(c.Auth.GoogleClientSecretEnv) {
			return fmt.Errorf("auth.google_client_secret_env must be a valid environment variable name, got %q", c.Auth.GoogleClientSecretEnv)
		}
		if c.Auth.ResendAPIKeyEnv != "" && !envVarNameRe.MatchString(c.Auth.ResendAPIKeyEnv) {
			return fmt.Errorf("auth.resend_api_key_env must be a valid environment variable name, got %q", c.Auth.ResendAPIKeyEnv)
		}
		if c.Auth.SessionTTL != "" {
			d, err := time.ParseDuration(c.Auth.SessionTTL)
			if err != nil || d < time.Second {
				return fmt.Errorf("auth.session_ttl must be a valid duration >= 1s, got %q", c.Auth.SessionTTL)
			}
		}
		switch c.Auth.RegistrationMode {
		case "open", "invite":
		case "domain":
			if len(c.Auth.AllowedDomains) == 0 {
				return errors.New("auth.allow_domains is required when auth.registration is domain")
			}
		default:
			return fmt.Errorf("auth.registration must be domain, invite, or open (got %q)", c.Auth.RegistrationMode)
		}
	}
	seen := make(map[string]bool, len(c.Integrations))
	for _, ig := range c.Integrations {
		if err := ValidateIntegration(ig); err != nil {
			return err
		}
		if seen[ig.Name] {
			return fmt.Errorf("duplicate integration name %q", ig.Name)
		}
		seen[ig.Name] = true
	}
	return nil
}

// ValidateIntegration checks one normalized IntegrationConfig (used by both startup validation
// and the bootstrap-admin UI setup endpoint).
func ValidateIntegration(ig IntegrationConfig) error {
	if !integrationNameRe.MatchString(ig.Name) {
		return fmt.Errorf("integration name %q must match [a-z0-9][a-z0-9_-]*", ig.Name)
	}
	if ig.TimeoutSeconds < 0 || ig.TimeoutSeconds > 600 {
		return fmt.Errorf("integration %q: timeout_seconds must be between 0 and 600", ig.Name)
	}
	switch ig.Type {
	case "cli":
		if strings.TrimSpace(ig.Command) == "" {
			return fmt.Errorf("integration %q: command is required for type=cli", ig.Name)
		}
		if strings.ContainsAny(ig.Command, " \t\r\n\x00") {
			return fmt.Errorf("integration %q: command %q must be a single executable name or path (no spaces)", ig.Name, ig.Command)
		}
		if len(ig.ReadOnlySubcommands) == 0 && len(ig.AllowSubcommands) == 0 && len(ig.ConfirmSubcommands) == 0 {
			return fmt.Errorf("integration %q: at least one read_only_subcommands, allow_subcommands, or confirm_subcommands entry is required", ig.Name)
		}
		allSubs := make([]string, 0, len(ig.ReadOnlySubcommands)+len(ig.AllowSubcommands)+len(ig.ConfirmSubcommands))
		allSubs = append(allSubs, ig.ReadOnlySubcommands...)
		allSubs = append(allSubs, ig.AllowSubcommands...)
		allSubs = append(allSubs, ig.ConfirmSubcommands...)
		for _, sub := range allSubs {
			if !validSubcommandPattern(sub) {
				return fmt.Errorf("integration %q: invalid subcommand pattern %q", ig.Name, sub)
			}
		}
		for _, envName := range ig.EnvPassthrough {
			if !envVarNameRe.MatchString(envName) {
				return fmt.Errorf("integration %q: invalid env_passthrough name %q", ig.Name, envName)
			}
			if ig.PerUserConfig && isSecretEnvName(envName) {
				return fmt.Errorf("integration %q: shared secret env_passthrough %q is forbidden when per_user_config is enabled", ig.Name, envName)
			}
		}
		if ig.DeviceAuth != nil {
			da := ig.DeviceAuth
			du, err := url.Parse(da.ServerURL)
			if err != nil || du.Host == "" || !(du.Scheme == "https" || (du.Scheme == "http" && (strings.EqualFold(du.Hostname(), "localhost") || du.Hostname() == "127.0.0.1"))) {
				return fmt.Errorf("integration %q: device_auth.server_url must be https:// (or loopback http://), got %q", ig.Name, da.ServerURL)
			}
			if !strings.HasPrefix(da.StartPath, "/") || !strings.HasPrefix(da.TokenPath, "/") || !strings.HasPrefix(da.VerifyPath, "/") {
				return fmt.Errorf("integration %q: device_auth paths must start with /", ig.Name)
			}
			if !strings.Contains(da.VerifyPath, "{code}") {
				return fmt.Errorf("integration %q: device_auth.verify_path must contain {code}", ig.Name)
			}
			cleanRel := filepath.Clean(filepath.FromSlash(da.ConfigRelPath))
			if !filepath.IsLocal(cleanRel) || cleanRel == "." || strings.HasPrefix(cleanRel, ".") {
				return fmt.Errorf("integration %q: invalid device_auth.config_rel_path %q", ig.Name, da.ConfigRelPath)
			}
			for _, seg := range strings.Split(filepath.ToSlash(cleanRel), "/") {
				if seg == "" || strings.HasPrefix(seg, ".") {
					return fmt.Errorf("integration %q: invalid device_auth.config_rel_path %q", ig.Name, da.ConfigRelPath)
				}
			}
			if da.ConfigFormat != "" && da.ConfigFormat != "flat" && da.ConfigFormat != "profiles" {
				return fmt.Errorf("integration %q: device_auth.config_format must be flat or profiles, got %q", ig.Name, da.ConfigFormat)
			}
			if da.ConfigEnv != "" {
				if !envVarNameRe.MatchString(da.ConfigEnv) || isReservedOrUnsafeConfigEnv(da.ConfigEnv) {
					return fmt.Errorf("integration %q: invalid device_auth.config_env %q", ig.Name, da.ConfigEnv)
				}
			}
			if da.PollField != "" && !envVarNameRe.MatchString(da.PollField) {
				return fmt.Errorf("integration %q: invalid device_auth.poll_field %q", ig.Name, da.PollField)
			}
			if da.UserInfoPath != "" {
				if !strings.HasPrefix(da.UserInfoPath, "/") || strings.ContainsAny(da.UserInfoPath, " \t\r\n\x00?#") || strings.Contains(da.UserInfoPath, "..") {
					return fmt.Errorf("integration %q: invalid device_auth.user_info_path %q", ig.Name, da.UserInfoPath)
				}
			}
			if da.UserInfoCookie != "" && !deviceCookieNameRe.MatchString(da.UserInfoCookie) {
				return fmt.Errorf("integration %q: invalid device_auth.user_info_cookie %q", ig.Name, da.UserInfoCookie)
			}
			if da.LogoutCommand != "" && !validSubcommandPattern(da.LogoutCommand) {
				return fmt.Errorf("integration %q: invalid device_auth.logout_command %q", ig.Name, da.LogoutCommand)
			}
		}
	case "http":
		if ig.DeviceAuth != nil {
			return fmt.Errorf("integration %q: device_auth is only supported for type=cli", ig.Name)
		}
		bu, err := url.Parse(ig.BaseURL)
		if err != nil || (bu.Scheme != "http" && bu.Scheme != "https") || bu.Host == "" {
			return fmt.Errorf("integration %q: valid http(s) base_url is required", ig.Name)
		}
		if ig.AuthEnv != "" && !envVarNameRe.MatchString(ig.AuthEnv) {
			return fmt.Errorf("integration %q: invalid auth_env %q", ig.Name, ig.AuthEnv)
		}
		if ig.OAuth != nil {
			if err := validateOAuthConfig(ig.Name, ig.OAuth, true); err != nil {
				return err
			}
		}
		if len(ig.Endpoints) == 0 {
			return fmt.Errorf("integration %q: at least one endpoint is required for type=http", ig.Name)
		}
		epSeen := make(map[string]bool, len(ig.Endpoints))
		for _, ep := range ig.Endpoints {
			if !integrationNameRe.MatchString(ep.Name) {
				return fmt.Errorf("integration %q: invalid endpoint name %q", ig.Name, ep.Name)
			}
			if epSeen[ep.Name] {
				return fmt.Errorf("integration %q: duplicate endpoint %q", ig.Name, ep.Name)
			}
			epSeen[ep.Name] = true
			if strings.TrimSpace(ep.Path) == "" {
				return fmt.Errorf("integration %q endpoint %q: path is required", ig.Name, ep.Name)
			}
			if ep.ReadOnly && ep.Confirm {
				return fmt.Errorf("integration %q endpoint %q: read_only and confirm cannot be combined", ig.Name, ep.Name)
			}
			if m := ep.methodName(); ep.ReadOnly && m != "GET" && m != "POST" {
				return fmt.Errorf("integration %q endpoint %q: read_only is only supported for GET and POST, not %s", ig.Name, ep.Name, m)
			}
		}
	case "mcp":
		if ig.DeviceAuth != nil {
			return fmt.Errorf("integration %q: device_auth is only supported for type=cli", ig.Name)
		}
		if !isHTTPSOrLoopbackURL(ig.MCPURL) {
			return fmt.Errorf("integration %q: mcp_url must be https:// (or loopback http://), got %q", ig.Name, ig.MCPURL)
		}
		switch ig.MCPAuth {
		case "", "oauth", "header", "none":
		default:
			return fmt.Errorf("integration %q: mcp_auth must be oauth, header, or none (got %q)", ig.Name, ig.MCPAuth)
		}
		if ig.AuthEnv != "" && !envVarNameRe.MatchString(ig.AuthEnv) {
			return fmt.Errorf("integration %q: invalid auth_env %q", ig.Name, ig.AuthEnv)
		}
		if ig.OAuth != nil {
			if err := validateOAuthConfig(ig.Name, ig.OAuth, false); err != nil {
				return err
			}
		}
	case "skill":
		if strings.TrimSpace(ig.Skill) == "" {
			return fmt.Errorf("integration %q: skill path is required for type=skill", ig.Name)
		}
	default:
		return fmt.Errorf("integration %q: unsupported type %q (want cli, http, mcp, or skill)", ig.Name, ig.Type)
	}
	return nil
}

func isHTTPSOrLoopbackURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	if strings.EqualFold(u.Scheme, "https") {
		return true
	}
	if strings.EqualFold(u.Scheme, "http") {
		h := strings.ToLower(u.Hostname())
		return h == "localhost" || h == "127.0.0.1" || h == "::1"
	}
	return false
}

func validateOAuthConfig(igName string, oa *OAuthConfig, requireEndpoints bool) error {
	if oa == nil {
		return nil
	}
	if oa.Provider != "" && !oauthProviderKeyRe.MatchString(oa.Provider) {
		return fmt.Errorf("integration %q: invalid oauth.provider %q", igName, oa.Provider)
	}
	if requireEndpoints {
		if !isHTTPSOrLoopbackURL(oa.AuthorizeURL) {
			return fmt.Errorf("integration %q: oauth.authorize_url must be https:// (or loopback http://)", igName)
		}
		if !isHTTPSOrLoopbackURL(oa.TokenURL) {
			return fmt.Errorf("integration %q: oauth.token_url must be https:// (or loopback http://)", igName)
		}
		if oa.ClientID == "" && oa.ClientIDEnv == "" && oa.Provider == "" {
			return fmt.Errorf("integration %q: oauth.client_id, oauth.client_id_env, or oauth.provider is required", igName)
		}
	} else {
		if oa.AuthorizeURL != "" && !isHTTPSOrLoopbackURL(oa.AuthorizeURL) {
			return fmt.Errorf("integration %q: oauth.authorize_url must be https:// (or loopback http://)", igName)
		}
		if oa.TokenURL != "" && !isHTTPSOrLoopbackURL(oa.TokenURL) {
			return fmt.Errorf("integration %q: oauth.token_url must be https:// (or loopback http://)", igName)
		}
	}
	if oa.RevokeURL != "" && !isHTTPSOrLoopbackURL(oa.RevokeURL) {
		return fmt.Errorf("integration %q: oauth.revoke_url must be https:// (or loopback http://)", igName)
	}
	if oa.UserInfoURL != "" && !isHTTPSOrLoopbackURL(oa.UserInfoURL) {
		return fmt.Errorf("integration %q: oauth.userinfo_url must be https:// (or loopback http://)", igName)
	}
	if oa.ClientIDEnv != "" && !envVarNameRe.MatchString(oa.ClientIDEnv) {
		return fmt.Errorf("integration %q: invalid oauth.client_id_env %q", igName, oa.ClientIDEnv)
	}
	if oa.ClientSecretEnv != "" && !envVarNameRe.MatchString(oa.ClientSecretEnv) {
		return fmt.Errorf("integration %q: invalid oauth.client_secret_env %q", igName, oa.ClientSecretEnv)
	}
	switch oa.TokenAuthMethod {
	case "", "client_secret_post", "client_secret_basic", "none":
	default:
		return fmt.Errorf("integration %q: unsupported oauth.token_auth_method %q", igName, oa.TokenAuthMethod)
	}
	return nil
}

// ProjectsRoot returns <DataDir>/projects where all server-managed project folders live.
func (c Config) ProjectsRoot() string {
	p := filepath.Join(c.DataDir, "projects")
	if realP, err := filepath.EvalSymlinks(p); err == nil && realP != "" {
		return realP
	}
	return p
}

// SessionsRoot returns <DataDir>/sessions where private per-thread scratch caches live
// (isolated from ProjectsRoot so raw cached reads never clutter user-facing project files).
func (c Config) SessionsRoot() string {
	if strings.TrimSpace(c.DataDir) == "" {
		return ""
	}
	p := filepath.Join(c.DataDir, "sessions")
	if realP, err := filepath.EvalSymlinks(p); err == nil && realP != "" {
		return realP
	}
	return p
}

// DBPath returns <DataDir>/work.db.
func (c Config) DBPath() string {
	return filepath.Join(c.DataDir, "work.db")
}

// UserConfigDir returns <DataDir>/config (outside projects/) for per-user CLI XDG_CONFIG_HOME.
func (c Config) UserConfigDir() string {
	return filepath.Join(c.DataDir, "config")
}

// UserOAuthDir returns <UserConfigDir>/oauth for per-user OAuth tokens (0700 dir, 0600 files).
func (c Config) UserOAuthDir() string {
	return filepath.Join(c.UserConfigDir(), "oauth")
}

// UserMemoryPath returns <DataDir>/MEMORY.md for each user's private personal memory file.
func (c Config) UserMemoryPath() string {
	return filepath.Join(c.DataDir, "MEMORY.md")
}

// ManagedMCPClientsDir returns <ServerDataDir>/mcp_clients for cached OAuth 2.1 DCR client IDs.
func (c Config) ManagedMCPClientsDir() string {
	return filepath.Join(c.serverRootDataDir(), "mcp_clients")
}

// UserHomeDir returns <DataDir>/home (outside projects/) for per-user CLI HOME isolation.
func (c Config) UserHomeDir() string {
	return filepath.Join(c.DataDir, "home")
}

// AuthDBPath returns <DataDir>/auth.db for single-process multi-user authentication.
func (c Config) AuthDBPath() string {
	return filepath.Join(c.DataDir, "auth.db")
}

// ServerTokenPath returns <DataDir>/server_token where `dxh work join` stores the dxgs_... secret.
func (c Config) ServerTokenPath() string {
	return filepath.Join(c.DataDir, "server_token")
}

// UsersRoot returns <DataDir>/users where isolated per-user workspaces live.
func (c Config) UsersRoot() string {
	return filepath.Join(c.DataDir, "users")
}

func (c Config) serverRootDataDir() string {
	if strings.TrimSpace(c.ServerDataDir) != "" {
		return c.ServerDataDir
	}
	return c.DataDir
}

// ManagedBinDir returns <ServerDataDir>/bin where admin-installed CLI binaries live.
func (c Config) ManagedBinDir() string {
	return filepath.Join(c.serverRootDataDir(), "bin")
}

// ManagedSkillsDir returns <ServerDataDir>/skills where admin-installed skills live.
func (c Config) ManagedSkillsDir() string {
	return filepath.Join(c.serverRootDataDir(), "skills")
}

// AdminStorePath returns <ServerDataDir>/managed_integrations.json (separate from work.json).
func (c Config) AdminStorePath() string {
	return filepath.Join(c.serverRootDataDir(), "managed_integrations.json")
}

// AdminAuditPath returns <ServerDataDir>/admin_setup_audit.jsonl (append-only admin audit log).
func (c Config) AdminAuditPath() string {
	return filepath.Join(c.serverRootDataDir(), "admin_setup_audit.jsonl")
}

// AdminPinPath returns <ServerDataDir>/bootstrap_admin.id (pinned user ID on first email match).
func (c Config) AdminPinPath() string {
	return filepath.Join(c.serverRootDataDir(), "bootstrap_admin.id")
}

// UserDataDir validates userID and ensures a non-symlink directory <DataDir>/users/u_<userID>.
// Prefixing with "u_" prevents base64url IDs starting with "-" from ever looking like flags.
func (c Config) UserDataDir(userID string) (string, error) {
	id := strings.TrimSpace(userID)
	if !userIDDirRe.MatchString(id) {
		return "", fmt.Errorf("invalid user ID %q", userID)
	}
	dirName := "u_" + id
	absUsers, err := filepath.Abs(c.UsersRoot())
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(absUsers, 0o700); err != nil {
		return "", fmt.Errorf("create users root: %w", err)
	}
	realUsers, err := filepath.EvalSymlinks(absUsers)
	if err != nil {
		return "", fmt.Errorf("resolve users root: %w", err)
	}
	root, err := os.OpenRoot(realUsers)
	if err != nil {
		return "", fmt.Errorf("open users root: %w", err)
	}
	defer root.Close()
	if st, err := root.Lstat(dirName); err == nil {
		if st.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("user workspace %q cannot be a symlink", dirName)
		}
		if !st.IsDir() {
			return "", fmt.Errorf("user workspace %q is not a directory", dirName)
		}
	} else if errors.Is(err, os.ErrNotExist) {
		if err := root.Mkdir(dirName, 0o700); err != nil {
			return "", fmt.Errorf("create user workspace: %w", err)
		}
	} else {
		return "", fmt.Errorf("stat user workspace: %w", err)
	}
	dir := filepath.Join(realUsers, dirName)
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("resolve user workspace: %w", err)
	}
	rel, err := filepath.Rel(realUsers, realDir)
	if err != nil || rel != dirName || !filepath.IsLocal(rel) {
		return "", errors.New("user workspace escapes users root")
	}
	return realDir, nil
}

// ForUser returns a scoped copy of Config whose DataDir (work.db + projects/) is isolated to userID.
func (c Config) ForUser(userID string) (Config, error) {
	dir, err := c.UserDataDir(userID)
	if err != nil {
		return Config{}, err
	}
	uc := c
	uc.ServerDataDir = c.serverRootDataDir()
	uc.DataDir = dir
	uc.SkillsDirs = append([]string(nil), c.SkillsDirs...)
	uc.Integrations = cloneIntegrations(c.Integrations)
	uc.DefaultProjects = append([]string(nil), c.DefaultProjects...)
	uc.Models = append([]ModelSpec(nil), c.Models...)
	uc.OAuthCallbackOrigins = append([]string(nil), c.OAuthCallbackOrigins...)
	if len(uc.OAuthCallbackOrigins) == 0 {
		uc.OAuthCallbackOrigins = collectOAuthOrigins(c)
	}
	uc.Auth = nil
	uc.ServerURL = ""
	uc.ServerToken = ""
	uc.GatewayURL = ""
	uc.GatewayToken = ""
	return uc, nil
}

func cloneIntegration(ig IntegrationConfig) IntegrationConfig {
	out := ig
	if ig.ReadOnlySubcommands != nil {
		out.ReadOnlySubcommands = append([]string(nil), ig.ReadOnlySubcommands...)
	}
	if ig.AllowSubcommands != nil {
		out.AllowSubcommands = append([]string(nil), ig.AllowSubcommands...)
	}
	if ig.ConfirmSubcommands != nil {
		out.ConfirmSubcommands = append([]string(nil), ig.ConfirmSubcommands...)
	}
	if ig.EnvPassthrough != nil {
		out.EnvPassthrough = append([]string(nil), ig.EnvPassthrough...)
	}
	if ig.DeviceAuth != nil {
		da := *ig.DeviceAuth
		out.DeviceAuth = &da
	}
	if ig.OAuth != nil {
		oa := *ig.OAuth
		if ig.OAuth.Scopes != nil {
			oa.Scopes = append([]string(nil), ig.OAuth.Scopes...)
		}
		if ig.OAuth.PKCE != nil {
			v := *ig.OAuth.PKCE
			oa.PKCE = &v
		}
		if ig.OAuth.ExtraAuthParams != nil {
			oa.ExtraAuthParams = make(map[string]string, len(ig.OAuth.ExtraAuthParams))
			for k, v := range ig.OAuth.ExtraAuthParams {
				oa.ExtraAuthParams[k] = v
			}
		}
		out.OAuth = &oa
	}
	if ig.ReadOnlyTools != nil {
		out.ReadOnlyTools = append([]string(nil), ig.ReadOnlyTools...)
	}
	if ig.AllowTools != nil {
		out.AllowTools = append([]string(nil), ig.AllowTools...)
	}
	if ig.ConfirmTools != nil {
		out.ConfirmTools = append([]string(nil), ig.ConfirmTools...)
	}
	if ig.MCPTools != nil {
		out.MCPTools = make([]MCPToolSpec, len(ig.MCPTools))
		copy(out.MCPTools, ig.MCPTools)
	}
	if ig.Endpoints != nil {
		out.Endpoints = make([]HTTPEndpointConfig, len(ig.Endpoints))
		for i, ep := range ig.Endpoints {
			out.Endpoints[i] = ep
			if ep.Params != nil {
				out.Endpoints[i].Params = append([]HTTPParamConfig(nil), ep.Params...)
			}
		}
	}
	return out
}

func cloneIntegrations(in []IntegrationConfig) []IntegrationConfig {
	if len(in) == 0 {
		return nil
	}
	out := make([]IntegrationConfig, len(in))
	for i, ig := range in {
		out[i] = cloneIntegration(ig)
	}
	return out
}

// ChatCompletionsURL resolves the OpenAI-compatible chat completions endpoint URL.
func (c LLMConfig) ChatCompletionsURL() string {
	base := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if strings.HasSuffix(base, "/chat/completions") {
		return base
	}
	if strings.HasSuffix(base, "/v1") {
		return base + "/chat/completions"
	}
	return base + "/v1/chat/completions"
}

// endpointFor returns the chat completions URL and API key that serve model.
func (c Config) endpointFor(model string) (string, string) {
	for _, m := range c.Models {
		if m.ID == model && m.BaseURL != "" {
			key := ""
			if m.APIKeyEnv != "" {
				key = strings.TrimSpace(os.Getenv(m.APIKeyEnv))
			}
			return LLMConfig{BaseURL: m.BaseURL}.ChatCompletionsURL(), key
		}
	}
	return c.LLM.ChatCompletionsURL(), c.APIKey
}

// DefaultEffortFor returns the default reasoning effort configured for modelID,
// falling back to llm.reasoning_effort.
func (c Config) DefaultEffortFor(modelID string) string {
	id := strings.TrimSpace(modelID)
	for _, m := range c.Models {
		if strings.TrimSpace(m.ID) == id && strings.TrimSpace(m.ReasoningEffort) != "" {
			return strings.ToLower(strings.TrimSpace(m.ReasoningEffort))
		}
	}
	return strings.ToLower(strings.TrimSpace(c.LLM.ReasoningEffort))
}

// SelectableModels returns the configured model choices, always including LLM.Model first.
func (c Config) SelectableModels() []ModelSpec {
	resolveEfforts := func(defaultEff string, configured []string) []string {
		if len(configured) > 0 {
			return append([]string(nil), configured...)
		}
		if defaultEff == ReasoningEffortAuto {
			return append([]string(nil), defaultAutoEfforts...)
		}
		return nil
	}
	defEff := c.DefaultEffortFor(c.LLM.Model)
	out := []ModelSpec{{
		ID:              c.LLM.Model,
		Label:           c.LLM.Model,
		ReasoningEffort: defEff,
		Efforts:         resolveEfforts(defEff, nil),
	}}
	seen := map[string]bool{c.LLM.Model: true}
	for _, m := range c.Models {
		id := strings.TrimSpace(m.ID)
		if id == c.LLM.Model {
			if strings.TrimSpace(m.Label) != "" {
				out[0].Label = strings.TrimSpace(m.Label)
			}
			eff := strings.ToLower(strings.TrimSpace(m.ReasoningEffort))
			if eff == "" {
				eff = strings.ToLower(strings.TrimSpace(c.LLM.ReasoningEffort))
			}
			out[0].ReasoningEffort = eff
			out[0].Efforts = resolveEfforts(eff, m.Efforts)
			continue
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		lbl := strings.TrimSpace(m.Label)
		if lbl == "" {
			lbl = id
		}
		eff := strings.ToLower(strings.TrimSpace(m.ReasoningEffort))
		if eff == "" {
			eff = strings.ToLower(strings.TrimSpace(c.LLM.ReasoningEffort))
		}
		out = append(out, ModelSpec{
			ID:              id,
			Label:           lbl,
			ReasoningEffort: eff,
			Efforts:         resolveEfforts(eff, m.Efforts),
		})
	}
	return out
}

// IsAllowedModel reports whether modelID is the default LLM.Model or an explicitly configured
// entry in Models.
func (c Config) IsAllowedModel(modelID string) bool {
	id := strings.TrimSpace(modelID)
	if id == "" {
		return false
	}
	if id == strings.TrimSpace(c.LLM.Model) {
		return true
	}
	for _, m := range c.Models {
		if strings.TrimSpace(m.ID) == id {
			return true
		}
	}
	return false
}

// SanitizeProjectName converts a user-entered project name into a clean, safe directory name.
func SanitizeProjectName(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("project name is required")
	}
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			lastDash = false
		case r == ' ' || r == '-' || r == '_':
			if b.Len() > 0 && !lastDash {
				if r == '_' {
					b.WriteRune('_')
				} else {
					b.WriteRune('-')
				}
				lastDash = true
			}
		}
		if b.Len() >= 48 {
			break
		}
	}
	name := strings.Trim(b.String(), "-_.")
	if name == "" || name == "." || name == ".." {
		return "", errors.New("project name must contain letters or numbers")
	}
	return name, nil
}

// EnsureProjects creates ProjectsRoot and each configured DefaultProject directory.
func (c Config) EnsureProjects() ([]string, error) {
	root := c.ProjectsRoot()
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fmt.Errorf("create projects root: %w", err)
	}
	var dirs []string
	for _, raw := range c.DefaultProjects {
		dir, err := EnsureProjectPath(root, raw)
		if err != nil {
			return nil, fmt.Errorf("create default project %q: %w", raw, err)
		}
		dirs = append(dirs, dir)
	}
	return dirs, nil
}

// ListProjects returns all non-symlink project directories currently inside ProjectsRoot.
func (c Config) ListProjects() []string {
	root := c.ProjectsRoot()
	if realRoot, err := filepath.EvalSymlinks(root); err == nil && realRoot != "" {
		root = realRoot
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var dirs []string
	for _, e := range entries {
		if e.Type()&os.ModeSymlink != 0 || !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dirs = append(dirs, filepath.Join(root, e.Name()))
	}
	return dirs
}

// SavedServerCredential binds a `dxh work join` host secret to its exact canonical server origin.
type SavedServerCredential struct {
	ServerURL  string `json:"server_url"`
	HostID     string `json:"host_id,omitempty"`
	HostSecret string `json:"host_secret"`
}

func canonicalServerOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.Path != "" || u.RawQuery != "" {
		return "", fmt.Errorf("invalid server URL %q", raw)
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host), nil
}

// ResolveServerToken loads the origin-bound credential from <DataDir>/server_token when ServerURL
// is set and no explicit env token was supplied. Must be called after all flag/env overrides.
func (c *Config) ResolveServerToken() error {
	c.ServerURL = strings.TrimRight(strings.TrimSpace(c.ServerURL), "/")
	if c.ServerURL == "" || c.ServerToken != "" {
		return nil
	}
	raw, err := os.ReadFile(c.ServerTokenPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read server_token: %w", err)
	}
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return nil
	}
	if !strings.HasPrefix(text, "{") {
		return fmt.Errorf("server_token is missing origin binding (re-run `dxh work join %s --token <dxgw_...>`)", c.ServerURL)
	}
	var saved SavedServerCredential
	if err := json.Unmarshal([]byte(text), &saved); err != nil {
		return fmt.Errorf("parse server_token: %w", err)
	}
	wantOrig, err := canonicalServerOrigin(c.ServerURL)
	if err != nil {
		return err
	}
	savedOrig, err := canonicalServerOrigin(saved.ServerURL)
	if err != nil || savedOrig != wantOrig {
		return fmt.Errorf("server_token is bound to %q, not configured server_url %q (re-run `dxh work join`)", saved.ServerURL, c.ServerURL)
	}
	c.ServerToken = strings.TrimSpace(saved.HostSecret)
	return nil
}

func (c Config) validateServerCredential() error {
	if _, err := canonicalServerOrigin(c.ServerURL); err != nil {
		return err
	}
	tok := strings.TrimSpace(c.ServerToken)
	if tok == "" {
		return fmt.Errorf("server_url %q is configured, but no host credential is present (run `dxh work join %s --token <dxgw_...>` first)", c.ServerURL, c.ServerURL)
	}
	if !strings.HasPrefix(tok, "dxgs_") && !strings.HasPrefix(tok, "dxgh_") {
		return errors.New("server host credential must start with dxgs_ (shared work host) or dxgh_ (personal host)")
	}
	return nil
}

func isSecretEnvName(name string) bool {
	up := strings.ToUpper(strings.TrimSpace(name))
	for _, suf := range []string{"_TOKEN", "_KEY", "_SECRET", "_PASSWORD", "_PASS", "_AUTH", "_COOKIE"} {
		if strings.HasSuffix(up, suf) {
			return true
		}
	}
	return false
}

func isReservedOrUnsafeConfigEnv(name string) bool {
	up := strings.ToUpper(strings.TrimSpace(name))
	switch up {
	case "HOME", "PATH", "TMPDIR", "SHELL", "USER", "LOGNAME",
		"XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "PYTHONPATH", "PYTHONHOME":
		return true
	}
	if strings.HasPrefix(up, "LD_") || strings.HasPrefix(up, "DYLD_") {
		return true
	}
	return isSecretEnvName(up)
}

// ExampleConfigJSON returns a secret-free starter configuration for `dxh work init`.
func ExampleConfigJSON() string {
	return `{
  "title": "DXH Work",
  "listen": ":8788",
  "data_dir": "~/dxh-work",
  "llm": {
    "base_url": "http://localhost:8000/v1",
    "model": "deepseek-chat",
    "api_key_env": "LLM_API_KEY",
    "max_steps": 24,
    "context_window": 128000
  },
  "default_projects": ["General"],
  "skills_dirs": [
    "~/dxh-work/skills"
  ],
  "integrations": [
    {
      "name": "markfile",
      "label": "Markfile",
      "description": "Query and update Markfile records with each user's own account",
      "type": "cli",
      "command": "markfile",
      "skill": "~/dxh-work/skills/markfile/SKILL.md",
      "per_user_config": true,
      "device_auth": {
        "server_url": "https://markfile.example.com",
        "config_rel_path": "markfile/config.json",
        "logout_command": "logout"
      },
      "read_only_subcommands": ["folders", "tags", "list", "read"],
      "allow_subcommands": ["create"],
      "confirm_subcommands": ["append", "replace", "archive"]
    }
  ]
}
`
}
