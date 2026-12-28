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
	integrationNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
	envVarNameRe      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// Config defines a `dxh work` server instance loaded from JSON (secrets stay in env vars only).
type Config struct {
	Title           string              `json:"title,omitempty"`
	Listen          string              `json:"listen,omitempty"`
	DataDir         string              `json:"data_dir,omitempty"`
	PublicURL       string              `json:"public_url,omitempty"`
	LLM             LLMConfig           `json:"llm"`
	Models          []ModelSpec         `json:"models,omitempty"`
	SystemPrompt    string              `json:"system_prompt,omitempty"`
	SkillsDirs      []string            `json:"skills_dirs,omitempty"`
	Integrations    []IntegrationConfig `json:"integrations,omitempty"`
	DefaultProjects []string            `json:"default_projects,omitempty"`
	GatewayURL      string              `json:"gateway_url,omitempty"`
	GatewayTokenEnv string              `json:"gateway_token_env,omitempty"`
	AllowInsecure   bool                `json:"allow_insecure,omitempty"`

	// Runtime-resolved secrets (never serialized into config JSON).
	APIKey       string `json:"-"`
	GatewayToken string `json:"-"`
	ConfigDir    string `json:"-"`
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

// ModelSpec lists an optional selectable model on the work server.
type ModelSpec struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
}

// IntegrationConfig registers one server-wide CLI, HTTP, or pure-skill integration.
type IntegrationConfig struct {
	Name               string               `json:"name"`
	Label              string               `json:"label,omitempty"`
	Description        string               `json:"description,omitempty"`
	Type               string               `json:"type"` // "cli" | "http" | "skill"
	Command            string               `json:"command,omitempty"`
	Skill              string               `json:"skill,omitempty"`
	AllowSubcommands   []string             `json:"allow_subcommands,omitempty"`
	ConfirmSubcommands []string             `json:"confirm_subcommands,omitempty"`
	EnvPassthrough     []string             `json:"env_passthrough,omitempty"`
	TimeoutSeconds     int                  `json:"timeout_seconds,omitempty"`
	BaseURL            string               `json:"base_url,omitempty"`
	AuthHeader         string               `json:"auth_header,omitempty"`
	AuthPrefix         string               `json:"auth_prefix,omitempty"` // default "Bearer " when AuthHeader is "Authorization"
	AuthEnv            string               `json:"auth_env,omitempty"`
	Endpoints          []HTTPEndpointConfig `json:"endpoints,omitempty"`
}

// HTTPEndpointConfig declares one callable REST endpoint on an "http" integration.
type HTTPEndpointConfig struct {
	Name        string            `json:"name"`
	Method      string            `json:"method,omitempty"` // GET | POST | PUT | PATCH | DELETE
	Path        string            `json:"path"`
	Description string            `json:"description,omitempty"`
	Confirm     bool              `json:"confirm,omitempty"`
	Params      []HTTPParamConfig `json:"params,omitempty"`
}

// HTTPParamConfig describes a query or JSON body parameter for an HTTP endpoint.
type HTTPParamConfig struct {
	Name        string `json:"name"`
	In          string `json:"in,omitempty"` // "query" | "path" | "body"
	Required    bool   `json:"required,omitempty"`
	Description string `json:"description,omitempty"`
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
	c.LLM.BaseURL = strings.TrimRight(strings.TrimSpace(c.LLM.BaseURL), "/")
	c.LLM.Model = strings.TrimSpace(c.LLM.Model)
	c.LLM.APIKeyEnv = strings.TrimSpace(c.LLM.APIKeyEnv)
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
	if c.GatewayToken == "" && c.GatewayTokenEnv != "" {
		c.GatewayToken = strings.TrimSpace(os.Getenv(c.GatewayTokenEnv))
	}
	for i := range c.SkillsDirs {
		c.SkillsDirs[i] = resolveConfigPath(c.ConfigDir, c.SkillsDirs[i])
	}
	for i := range c.Integrations {
		ig := &c.Integrations[i]
		ig.Name = strings.ToLower(strings.TrimSpace(ig.Name))
		ig.Type = strings.ToLower(strings.TrimSpace(ig.Type))
		if ig.Type == "" {
			if ig.Command != "" {
				ig.Type = "cli"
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
			ig.Skill = resolveConfigPath(c.ConfigDir, ig.Skill)
		}
		if ig.TimeoutSeconds <= 0 {
			ig.TimeoutSeconds = DefaultCLITimeoutSec
		}
		ig.BaseURL = strings.TrimRight(strings.TrimSpace(ig.BaseURL), "/")
	}
	if len(c.DefaultProjects) == 0 {
		c.DefaultProjects = []string{"General"}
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
	if c.LLM.MaxSteps < 1 || c.LLM.MaxSteps > 100 {
		return fmt.Errorf("llm.max_steps must be between 1 and 100, got %d", c.LLM.MaxSteps)
	}
	if c.GatewayTokenEnv != "" && !envVarNameRe.MatchString(c.GatewayTokenEnv) {
		return fmt.Errorf("gateway_token_env must be a valid environment variable name, got %q", c.GatewayTokenEnv)
	}
	seen := make(map[string]bool, len(c.Integrations))
	for _, ig := range c.Integrations {
		if !integrationNameRe.MatchString(ig.Name) {
			return fmt.Errorf("integration name %q must match [a-z0-9][a-z0-9_-]*", ig.Name)
		}
		if seen[ig.Name] {
			return fmt.Errorf("duplicate integration name %q", ig.Name)
		}
		seen[ig.Name] = true
		switch ig.Type {
		case "cli":
			if strings.TrimSpace(ig.Command) == "" {
				return fmt.Errorf("integration %q: command is required for type=cli", ig.Name)
			}
			if len(ig.AllowSubcommands) == 0 && len(ig.ConfirmSubcommands) == 0 {
				return fmt.Errorf("integration %q: at least one allow_subcommands or confirm_subcommands entry is required", ig.Name)
			}
			for _, sub := range append(append([]string(nil), ig.AllowSubcommands...), ig.ConfirmSubcommands...) {
				s := strings.TrimSpace(sub)
				if s == "" || strings.HasPrefix(s, "-") || strings.ContainsAny(s, " \t\r\n/\\") {
					return fmt.Errorf("integration %q: invalid subcommand name %q", ig.Name, sub)
				}
			}
			for _, envName := range ig.EnvPassthrough {
				if !envVarNameRe.MatchString(envName) {
					return fmt.Errorf("integration %q: invalid env_passthrough name %q", ig.Name, envName)
				}
			}
		case "http":
			bu, err := url.Parse(ig.BaseURL)
			if err != nil || (bu.Scheme != "http" && bu.Scheme != "https") || bu.Host == "" {
				return fmt.Errorf("integration %q: valid http(s) base_url is required", ig.Name)
			}
			if ig.AuthEnv != "" && !envVarNameRe.MatchString(ig.AuthEnv) {
				return fmt.Errorf("integration %q: invalid auth_env %q", ig.Name, ig.AuthEnv)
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
			}
		case "skill":
			if strings.TrimSpace(ig.Skill) == "" {
				return fmt.Errorf("integration %q: skill path is required for type=skill", ig.Name)
			}
		default:
			return fmt.Errorf("integration %q: unsupported type %q (want cli, http, or skill)", ig.Name, ig.Type)
		}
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

// DBPath returns <DataDir>/work.db.
func (c Config) DBPath() string {
	return filepath.Join(c.DataDir, "work.db")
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

// SelectableModels returns the configured model choices, always including LLM.Model first.
func (c Config) SelectableModels() []ModelSpec {
	out := []ModelSpec{{ID: c.LLM.Model, Label: c.LLM.Model}}
	seen := map[string]bool{c.LLM.Model: true}
	for _, m := range c.Models {
		id := strings.TrimSpace(m.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		lbl := strings.TrimSpace(m.Label)
		if lbl == "" {
			lbl = id
		}
		out = append(out, ModelSpec{ID: id, Label: lbl})
	}
	return out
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
      "description": "Query and export Markfile records",
      "type": "cli",
      "command": "markfile",
      "skill": "~/dxh-work/skills/markfile/SKILL.md",
      "allow_subcommands": ["search", "list", "get", "export"],
      "confirm_subcommands": ["update", "delete"],
      "env_passthrough": ["MARKFILE_URL", "MARKFILE_TOKEN"]
    }
  ]
}
`
}
