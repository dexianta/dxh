package tui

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

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

const (
	catalogConnectionSetting = "catalog_assistant_connection"
	btwConnectionSetting     = "btw_connection"
)

var (
	connectionEnvName  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	connectionEffortRe = regexp.MustCompile(`^[a-z_]{1,16}$`)
)

type catalogConnection struct {
	Name      string `json:"name"`
	BaseURL   string `json:"base_url"`
	Model     string `json:"model"`
	APIKeyEnv string `json:"api_key_env,omitempty"`
	// ReasoningEffort is sent as the OpenAI-style reasoning_effort when set ("none", "low", …):
	// a thinking model answers Catalog requests several times faster with little or no reasoning.
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	// apiKey is the key saved in dxh's database for this connection (never in this file).
	apiKey string
}

// connectionKeySetting is where a connection's API key is kept in dxh's database, beside the
// remote host token: entered once in the form, it works however dxh is started, unlike an
// environment variable, which only a dxh started from a shell that set it can see.
func connectionKeySetting(name string) string { return "connection_api_key:" + name }

type llmProviderChoice struct {
	Harness    core.Harness `json:"harness,omitempty"`
	Connection string       `json:"connection,omitempty"`
}

func catalogConnectionPath() (string, error) {
	if path := os.Getenv("DXH_CATALOG_CONNECTIONS"); path != "" {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".dxh", "connections.json"), nil
}

func catalogConnections() ([]catalogConnection, error) {
	path, err := catalogConnectionPath()
	if err != nil {
		return nil, err
	}
	return readCatalogConnections(path)
}

func readCatalogConnections(path string) ([]catalogConnection, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var list []catalogConnection
	if err := json.NewDecoder(io.LimitReader(f, 64<<10)).Decode(&list); err != nil {
		return nil, fmt.Errorf("read connections.json: %w", err)
	}
	if err := validateCatalogConnections(list); err != nil {
		return nil, err
	}
	return list, nil
}

func validateCatalogConnections(list []catalogConnection) error {
	names := make(map[string]bool, len(list))
	for _, conn := range list {
		if strings.TrimSpace(conn.Name) == "" || names[conn.Name] || strings.TrimSpace(conn.Model) == "" {
			return errors.New("each connection needs a unique name and a model")
		}
		if _, err := conn.endpoint(); err != nil {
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

func addCatalogConnection(conn catalogConnection) ([]catalogConnection, error) {
	path, err := catalogConnectionPath()
	if err != nil {
		return nil, err
	}
	list, err := readCatalogConnections(path)
	if err != nil {
		return nil, err
	}
	list = append(list, conn)
	if err := validateCatalogConnections(list); err != nil {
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

func (m *Model) llmProviderChoice(setting string) (llmProviderChoice, error) {
	var choice llmProviderChoice
	raw := m.local().Setting(setting + "_choice")
	if raw == "" {
		// Earlier versions stored the API connection name directly.
		choice.Connection = m.local().Setting(setting)
		return choice, nil
	}
	if err := json.Unmarshal([]byte(raw), &choice); err != nil {
		return llmProviderChoice{}, fmt.Errorf("read saved LLM provider: %w", err)
	}
	return choice, nil
}

func (m *Model) selectedLLMProvider(setting string) (core.Harness, catalogConnection, error) {
	choice, err := m.llmProviderChoice(setting)
	if err != nil {
		return "", catalogConnection{}, err
	}
	if choice.Harness != "" {
		if !discover.HarnessInstalled(choice.Harness) {
			return "", catalogConnection{}, fmt.Errorf("selected harness %q is unavailable", choice.Harness)
		}
		return choice.Harness, catalogConnection{}, nil
	}
	if choice.Connection == "" {
		return "", catalogConnection{}, nil
	}
	list, err := catalogConnections()
	if err != nil {
		return "", catalogConnection{}, err
	}
	for _, conn := range list {
		if conn.Name == choice.Connection {
			conn.apiKey = m.local().Setting(connectionKeySetting(conn.Name))
			return "", conn, nil
		}
	}
	return "", catalogConnection{}, fmt.Errorf("saved connection %q is unavailable", choice.Connection)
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

func (c catalogConnection) endpoint() (string, error) {
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("base_url must be an HTTP(S) API base URL without credentials or a query")
	}
	if u.Scheme == "http" && !isLoopbackHostname(u.Hostname()) {
		return "", errors.New("base_url must use https:// for non-loopback hosts")
	}
	return strings.TrimRight(u.String(), "/") + "/chat/completions", nil
}

func (c catalogConnection) synthesize(ctx context.Context, prompt string) (string, error) {
	endpoint, err := c.endpoint()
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
		key = c.apiKey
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
			return catalogInsightLine(msg, 220)
		}
		if msg := strings.TrimSpace(envelope.Message); msg != "" {
			return catalogInsightLine(msg, 220)
		}
	}
	return catalogInsightLine(string(raw), 220)
}

func catalogFallbackHarness(preferred core.Harness) core.Harness {
	for _, h := range []core.Harness{preferred, core.HarnessCodex, core.HarnessClaude, core.HarnessAgy} {
		if h != "" && discover.HarnessInstalled(h) {
			return h
		}
	}
	return ""
}

// quickModels are the models the Catalog's summaries (Topics, Brief, Ask) use, by harness:
// summarising needs no big model. codex (without the user's config) and agy already answer at
// low effort on their default models.
var quickModels = map[core.Harness]string{core.HarnessClaude: "haiku"}

// runPrivateHarness asks a harness privately (no session, no tools). quick: on its quick model,
// falling back to its default if the account refuses it. It returns the answer and which
// harness and model gave it.
func runPrivateHarness(ctx context.Context, run func(context.Context, adapter.BtwOptions, string) (string, error), harness core.Harness, prompt string, quick bool) (string, string, error) {
	if harness == "" {
		return "", "", errors.New("install a harness or choose a saved connection")
	}
	dir, err := os.MkdirTemp("", "dxh-private-")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(dir)
	opts := adapter.BtwOptions{Harness: harness, Cwd: dir, TextOnly: true}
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
