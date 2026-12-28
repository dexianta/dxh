package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

const (
	CatalogConnectionSetting = "catalog_assistant_connection"
	BtwConnectionSetting     = "btw_connection"
)

var (
	connectionEnvName  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	connectionEffortRe = regexp.MustCompile(`^[a-z_]{1,16}$`)
)

// APIConnection describes an OpenAI-compatible endpoint configured in ~/.dxh/connections.json
// for fast background summaries, Catalog insights, and /btw side questions.
type APIConnection struct {
	Name      string `json:"name"`
	BaseURL   string `json:"base_url"`
	Model     string `json:"model"`
	APIKeyEnv string `json:"api_key_env,omitempty"`
	// ReasoningEffort is sent as the OpenAI-style reasoning_effort when set ("none", "low", …):
	// a thinking model answers background summary requests several times faster with little or no reasoning.
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	// APIKey is loaded from dxh's SQLite settings (never serialized to connections.json).
	APIKey string `json:"-"`
}

// ConnectionKeySetting is where a connection's API key is kept in dxh's database.
func ConnectionKeySetting(name string) string { return "connection_api_key:" + name }

// LLMProviderChoice selects either an installed CLI harness or a named APIConnection.
type LLMProviderChoice struct {
	Harness    core.Harness `json:"harness,omitempty"`
	Connection string       `json:"connection,omitempty"`
}

// BtwRunner matches adapter.RunBtw so callers and tests can inject a stub runner.
type BtwRunner func(context.Context, BtwOptions, string) (string, error)

// ConnectionsPath returns the path to ~/.dxh/connections.json (or $DXH_CATALOG_CONNECTIONS).
func ConnectionsPath() (string, error) {
	if path := os.Getenv("DXH_CATALOG_CONNECTIONS"); path != "" {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".dxh", "connections.json"), nil
}

// LoadConnections reads and validates ~/.dxh/connections.json.
func LoadConnections() ([]APIConnection, error) {
	path, err := ConnectionsPath()
	if err != nil {
		return nil, err
	}
	return ReadConnections(path)
}

// ReadConnections reads and validates an APIConnection JSON list from path.
func ReadConnections(path string) ([]APIConnection, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var list []APIConnection
	if err := json.NewDecoder(io.LimitReader(f, 64<<10)).Decode(&list); err != nil {
		return nil, fmt.Errorf("read connections.json: %w", err)
	}
	if err := ValidateConnections(list); err != nil {
		return nil, err
	}
	return list, nil
}

// ValidateConnections ensures every configured API connection has a unique name, valid URL, and valid fields.
func ValidateConnections(list []APIConnection) error {
	names := make(map[string]bool, len(list))
	for _, conn := range list {
		if strings.TrimSpace(conn.Name) == "" || names[conn.Name] || strings.TrimSpace(conn.Model) == "" {
			return errors.New("each connection needs a unique name and a model")
		}
		if _, err := conn.Endpoint(); err != nil {
			return fmt.Errorf("connection %q: %w", conn.Name, err)
		}
		if conn.APIKeyEnv != "" && !connectionEnvName.MatchString(conn.APIKeyEnv) {
			return fmt.Errorf("connection %q: enter an environment variable name for the API key", conn.Name)
		}
		if conn.ReasoningEffort != "" && !connectionEffortRe.MatchString(conn.ReasoningEffort) {
			return fmt.Errorf("connection %q: reasoning_effort should be a word such as none, low or high", conn.Name)
		}
		names[conn.Name] = true
	}
	return nil
}

// AddConnection validates and atomically appends conn to ~/.dxh/connections.json.
func AddConnection(conn APIConnection) ([]APIConnection, error) {
	path, err := ConnectionsPath()
	if err != nil {
		return nil, err
	}
	list, err := ReadConnections(path)
	if err != nil {
		return nil, err
	}
	list = append(list, conn)
	if err := ValidateConnections(list); err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return nil, err
	}
	if len(data) >= 64<<10 {
		return nil, errors.New("connections.json is full")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(dir, ".connections-*.json")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(append(data, '\n'))
	if err := errors.Join(writeErr, tmp.Close()); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return nil, err
	}
	return list, nil
}

// ReadLLMProviderChoice parses the saved provider choice for setting.
func ReadLLMProviderChoice(getSetting func(string) string, setting string) (LLMProviderChoice, error) {
	var choice LLMProviderChoice
	if getSetting == nil {
		return choice, nil
	}
	raw := getSetting(setting + "_choice")
	if raw == "" {
		// Earlier versions stored the API connection name directly.
		choice.Connection = getSetting(setting)
		return choice, nil
	}
	if err := json.Unmarshal([]byte(raw), &choice); err != nil {
		return LLMProviderChoice{}, fmt.Errorf("read saved LLM provider: %w", err)
	}
	return choice, nil
}

// ResolveLLMProvider resolves the user's selected harness or API connection for setting.
func ResolveLLMProvider(getSetting func(string) string, setting string) (core.Harness, APIConnection, error) {
	choice, err := ReadLLMProviderChoice(getSetting, setting)
	if err != nil {
		return "", APIConnection{}, err
	}
	if choice.Harness != "" {
		if !discover.HarnessInstalled(choice.Harness) {
			return "", APIConnection{}, fmt.Errorf("selected harness %q is unavailable", choice.Harness)
		}
		return choice.Harness, APIConnection{}, nil
	}
	if choice.Connection == "" {
		return "", APIConnection{}, nil
	}
	list, err := LoadConnections()
	if err != nil {
		return "", APIConnection{}, err
	}
	for _, conn := range list {
		if conn.Name == choice.Connection {
			if getSetting != nil {
				conn.APIKey = getSetting(ConnectionKeySetting(conn.Name))
			}
			return "", conn, nil
		}
	}
	return "", APIConnection{}, fmt.Errorf("saved connection %q is unavailable", choice.Connection)
}

func isLoopbackHostname(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

// Endpoint validates c.BaseURL and returns the chat completions URL.
func (c APIConnection) Endpoint() (string, error) {
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("base_url must be an HTTP(S) API base URL without credentials or a query")
	}
	if u.Scheme == "http" && !isLoopbackHostname(u.Hostname()) {
		return "", errors.New("base_url must use https:// for non-loopback hosts")
	}
	return strings.TrimRight(u.String(), "/") + "/chat/completions", nil
}

// Synthesize executes a single chat completion request against c.
func (c APIConnection) Synthesize(ctx context.Context, prompt string) (string, error) {
	endpoint, err := c.Endpoint()
	if err != nil {
		return "", err
	}
	request := map[string]any{
		"model":    c.Model,
		"messages": []map[string]string{{"role": "user", "content": prompt}},
	}
	if c.ReasoningEffort != "" {
		request["reasoning_effort"] = c.ReasoningEffort
	}
	body, err := json.Marshal(request)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	// An environment variable named in the file wins; otherwise the key saved in dxh.
	key := ""
	if c.APIKeyEnv != "" {
		key = os.Getenv(c.APIKeyEnv)
	}
	if key == "" {
		key = c.APIKey
	}
	if key == "" && c.APIKeyEnv != "" {
		return "", fmt.Errorf("environment variable %s is unset, and no API key is saved for %s", c.APIKeyEnv, c.Name)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if msg := readConnectionErrorMessage(resp.Body); msg != "" {
			return "", fmt.Errorf("connection returned HTTP %d: %s", resp.StatusCode, msg)
		}
		return "", fmt.Errorf("connection returned HTTP %d", resp.StatusCode)
	}
	var result struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return "", fmt.Errorf("read completion: %w", err)
	}
	if len(result.Choices) == 0 || strings.TrimSpace(result.Choices[0].Message.Content) == "" {
		return "", errors.New("connection returned no answer")
	}
	return result.Choices[0].Message.Content, nil
}

func readConnectionErrorMessage(r io.Reader) string {
	raw, err := io.ReadAll(io.LimitReader(r, 4096))
	if err != nil || len(raw) == 0 {
		return ""
	}
	var envelope struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &envelope) == nil {
		if msg := strings.TrimSpace(envelope.Error.Message); msg != "" {
			return core.OneLine(msg, 220)
		}
		if msg := strings.TrimSpace(envelope.Message); msg != "" {
			return core.OneLine(msg, 220)
		}
	}
	return core.OneLine(string(raw), 220)
}

// FallbackHarness picks the first installed CLI harness, starting with preferred.
func FallbackHarness(preferred core.Harness) core.Harness {
	for _, h := range []core.Harness{preferred, core.HarnessCodex, core.HarnessClaude, core.HarnessAgy} {
		if h != "" && discover.HarnessInstalled(h) {
			return h
		}
	}
	return ""
}

// quickModels are fast models used for background summarization when using a CLI harness.
var quickModels = map[core.Harness]string{core.HarnessClaude: "haiku"}

// RunPrivateHarness asks a harness privately (no session persistence, no tools).
// When quick is true, uses a lightweight model when available, falling back to default if refused.
func RunPrivateHarness(ctx context.Context, run BtwRunner, harness core.Harness, prompt string, quick bool) (string, string, error) {
	if harness == "" {
		return "", "", errors.New("install a harness or choose a saved connection")
	}
	if run == nil {
		run = RunBtw
	}
	dir, err := os.MkdirTemp("", "dxh-private-")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(dir)
	opts := BtwOptions{Harness: harness, Cwd: dir, TextOnly: true}
	if model := quickModels[harness]; quick && model != "" {
		opts.Model = model
		if answer, err := run(ctx, opts, prompt); err == nil || ctx.Err() != nil {
			return answer, string(harness) + " · " + model, err
		}
		opts.Model = ""
	}
	answer, err := run(ctx, opts, prompt)
	return answer, string(harness), err
}

// RunBackgroundPrompt runs a single fast private prompt using the configured Catalog LLM provider
// (falling back to /btw provider, then any installed harness on its quick model).
func RunBackgroundPrompt(ctx context.Context, run BtwRunner, getSetting func(string) string, preferred core.Harness, prompt string) (answer string, backend string, err error) {
	harness, conn, err := ResolveLLMProvider(getSetting, CatalogConnectionSetting)
	if err != nil {
		// Saved provider unavailable — try /btw choice or fallback harness.
		harness, conn, err = ResolveLLMProvider(getSetting, BtwConnectionSetting)
	}
	if err != nil {
		harness, conn, err = "", APIConnection{}, nil
	}
	if conn.Name != "" {
		ans, sErr := conn.Synthesize(ctx, prompt)
		return ans, conn.Name, sErr
	}
	if harness == "" {
		harness = FallbackHarness(preferred)
	}
	return RunPrivateHarness(ctx, run, harness, prompt, true)
}

// BackgroundProviderLabel returns a short display label for the currently configured background LLM provider.
func BackgroundProviderLabel(getSetting func(string) string, preferred core.Harness) string {
	harness, conn, err := ResolveLLMProvider(getSetting, CatalogConnectionSetting)
	if err != nil || (harness == "" && conn.Name == "") {
		harness, conn, err = ResolveLLMProvider(getSetting, BtwConnectionSetting)
	}
	if err == nil && conn.Name != "" {
		return conn.Name
	}
	if err == nil && harness != "" {
		if m := quickModels[harness]; m != "" {
			return string(harness) + " · " + m
		}
		return string(harness)
	}
	if fb := FallbackHarness(preferred); fb != "" {
		if m := quickModels[fb]; m != "" {
			return string(fb) + " · " + m
		}
		return string(fb)
	}
	return "none"
}
