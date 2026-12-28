package work

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	maxCLIOutputBytes  = 32 << 10
	maxHTTPRespBytes   = 64 << 10
	defaultHTTPTimeout = 30 * time.Second
)

// IntegrationStatus describes one configured server integration for the UI left panel and checks.
type IntegrationStatus struct {
	Name        string   `json:"name"`
	Label       string   `json:"label"`
	Description string   `json:"description,omitempty"`
	Type        string   `json:"type"` // "cli" | "http" | "skill"
	Ready       bool     `json:"ready"`
	StatusNote  string   `json:"status_note,omitempty"`
	Subcommands []string `json:"subcommands,omitempty"`
	HasSkill    bool     `json:"has_skill,omitempty"`
}

// Registry manages all configured CLI, HTTP, and skill integrations for a `dxh work` server.
type Registry struct {
	cfg        Config
	skills     *SkillStore
	byName     map[string]IntegrationConfig
	order      []string
	httpClient *http.Client
}

// NewRegistry builds an integration and skill registry from a validated Config.
func NewRegistry(cfg Config) *Registry {
	r := &Registry{
		cfg:    cfg,
		skills: LoadSkills(cfg),
		byName: make(map[string]IntegrationConfig, len(cfg.Integrations)),
		httpClient: &http.Client{
			Timeout: defaultHTTPTimeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 3 {
					return errors.New("too many redirects")
				}
				orig := via[0].URL
				if !strings.EqualFold(req.URL.Scheme, orig.Scheme) || !strings.EqualFold(req.URL.Host, orig.Host) {
					return errors.New("cross-origin redirects are blocked for HTTP integrations")
				}
				return nil
			},
		},
	}
	for _, ig := range cfg.Integrations {
		r.byName[ig.Name] = ig
		r.order = append(r.order, ig.Name)
	}
	return r
}

func (r *Registry) Skills() *SkillStore { return r.skills }

func (r *Registry) HasCLIIntegrations() bool {
	for _, name := range r.order {
		if r.byName[name].Type == "cli" {
			return true
		}
	}
	return false
}

func (r *Registry) HasHTTPIntegrations() bool {
	for _, name := range r.order {
		if r.byName[name].Type == "http" {
			return true
		}
	}
	return false
}

// Statuses probes each configured integration's readiness for `dxh work check` and the PWA sidebar.
func (r *Registry) Statuses() []IntegrationStatus {
	out := make([]IntegrationStatus, 0, len(r.order))
	for _, name := range r.order {
		ig := r.byName[name]
		st := IntegrationStatus{
			Name:        ig.Name,
			Label:       ig.Label,
			Description: ig.Description,
			Type:        ig.Type,
			HasSkill:    r.skills.Has(ig.Name),
		}
		switch ig.Type {
		case "cli":
			if _, err := exec.LookPath(ig.Command); err != nil {
				st.Ready = false
				st.StatusNote = fmt.Sprintf("command %q not found on PATH", ig.Command)
			} else {
				st.Ready = true
			}
			st.Subcommands = append(append([]string(nil), ig.AllowSubcommands...), ig.ConfirmSubcommands...)
		case "http":
			st.Ready = true
			if ig.AuthEnv != "" && strings.TrimSpace(os.Getenv(ig.AuthEnv)) == "" {
				st.Ready = false
				st.StatusNote = fmt.Sprintf("missing env %s", ig.AuthEnv)
			}
			for _, ep := range ig.Endpoints {
				st.Subcommands = append(st.Subcommands, ep.Name)
			}
		case "skill":
			st.Ready = st.HasSkill
			if !st.Ready {
				st.StatusNote = "skill file not found"
			}
		}
		out = append(out, st)
	}
	return out
}

// CLIConfirmationCheck validates an integration + argv list before execution and reports
// whether user confirmation is required (for confirm_subcommands).
// Leading tokens must match an allowlisted/confirm-gated single- or multi-word subcommand
// prefix (no leading flag smuggling). When both allow and confirm patterns match, the more
// specific (longer) prefix wins; equal-length ties require confirmation.
func (r *Registry) CLIConfirmationCheck(name string, args []string) (IntegrationConfig, bool, error) {
	ig, ok := r.byName[strings.ToLower(strings.TrimSpace(name))]
	if !ok || ig.Type != "cli" {
		return IntegrationConfig{}, false, fmt.Errorf("unknown CLI integration %q", name)
	}
	for _, a := range args {
		if strings.ContainsRune(a, 0) {
			return IntegrationConfig{}, false, errors.New("invalid NUL byte in CLI argument")
		}
	}
	// Fail closed: CLI integrations must explicitly allow or confirm-gate subcommands.
	if len(ig.AllowSubcommands) == 0 && len(ig.ConfirmSubcommands) == 0 {
		return IntegrationConfig{}, false, fmt.Errorf("integration %q has no allowed subcommands configured", ig.Name)
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "--version") {
		return ig, false, nil
	}
	_, allowLen := matchSubcommandPrefix(args, ig.AllowSubcommands)
	_, confLen := matchSubcommandPrefix(args, ig.ConfirmSubcommands)
	if confLen > 0 && confLen >= allowLen {
		return ig, true, nil
	}
	if allowLen > 0 {
		return ig, false, nil
	}
	sub := firstSubcommand(args)
	allowed := append(append([]string(nil), ig.AllowSubcommands...), ig.ConfirmSubcommands...)
	return IntegrationConfig{}, false, fmt.Errorf("subcommand %q is not allowed for %s (must start with one of: %s)", sub, ig.Name, strings.Join(allowed, ", "))
}

func validSubcommandPattern(raw string) bool {
	if strings.ContainsAny(raw, "\t\r\n") {
		return false
	}
	toks := strings.Fields(raw)
	if len(toks) == 0 || len(toks) > 4 {
		return false
	}
	for _, tok := range toks {
		if tok == "" || strings.HasPrefix(tok, "-") || strings.ContainsAny(tok, "/\\\x00") {
			return false
		}
	}
	return true
}

func matchSubcommandPrefix(args []string, patterns []string) (string, int) {
	if len(args) == 0 || strings.HasPrefix(strings.TrimSpace(args[0]), "-") {
		return "", 0
	}
	bestPat := ""
	bestLen := 0
	for _, pat := range patterns {
		toks := strings.Fields(pat)
		if len(toks) == 0 || len(args) < len(toks) || len(toks) <= bestLen {
			continue
		}
		matched := true
		for i, want := range toks {
			got := strings.TrimSpace(args[i])
			if got != want || strings.HasPrefix(got, "-") {
				matched = false
				break
			}
		}
		if matched {
			bestPat = pat
			bestLen = len(toks)
		}
	}
	return bestPat, bestLen
}

// firstSubcommand returns a safe summary of the leading non-flag tokens for error messages.
func firstSubcommand(args []string) string {
	if len(args) == 0 {
		return ""
	}
	var parts []string
	for i := 0; i < len(args) && i < 3; i++ {
		a := strings.TrimSpace(args[i])
		if a == "" || strings.HasPrefix(a, "-") {
			break
		}
		parts = append(parts, a)
	}
	return strings.Join(parts, " ")
}

// RunCLI executes an allowlisted CLI integration directly via exec.CommandContext (never a shell),
// locked to projectDir with a minimal isolated environment + explicit env_passthrough keys.
func (r *Registry) RunCLI(ctx context.Context, name string, args []string, projectDir string) (string, error) {
	ig, _, err := r.CLIConfirmationCheck(name, args)
	if err != nil {
		return "", err
	}
	binPath, err := exec.LookPath(ig.Command)
	if err != nil {
		return "", fmt.Errorf("integration %q command %q is not installed on this server", ig.Name, ig.Command)
	}
	timeout := time.Duration(ig.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = DefaultCLITimeoutSec * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, binPath, args...)
	if projectDir != "" {
		cmd.Dir = projectDir
	}
	env, secrets := buildIntegrationEnv(ig.EnvPassthrough, projectDir)
	cmd.Env = env

	var stdout, stderr limitedBuf
	stdout.limit = maxCLIOutputBytes
	stderr.limit = 8 << 10
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	outStr := redactSecrets(strings.TrimSpace(stdout.String()), secrets)
	errStr := redactSecrets(strings.TrimSpace(stderr.String()), secrets)
	if runCtx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("%s timed out after %ds", ig.Name, ig.TimeoutSeconds)
	}
	if runErr != nil {
		msg := errStr
		if msg == "" {
			msg = outStr
		}
		if msg == "" {
			msg = runErr.Error()
		}
		return "", fmt.Errorf("%s failed: %s", ig.Name, msg)
	}
	if stdout.truncated {
		outStr += "\n…(output truncated at 32 KB; narrow the query or export to a file in the workspace)"
	}
	if outStr == "" && errStr != "" {
		return errStr, nil
	}
	if outStr == "" {
		return "(no output)", nil
	}
	return outStr, nil
}

func buildIntegrationEnv(passthrough []string, projectDir string) ([]string, []string) {
	var env []string
	var secrets []string
	hasCustomHome := false
	for _, k := range passthrough {
		if k == "HOME" {
			hasCustomHome = true
		}
	}
	for _, k := range []string{"PATH", "TMPDIR", "LANG", "LC_ALL", "LC_CTYPE", "TZ"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	if !hasCustomHome {
		homeDir := projectDir
		if homeDir == "" {
			homeDir = os.TempDir()
		}
		env = append(env, "HOME="+homeDir)
	}
	for _, k := range passthrough {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
			if len(v) >= 6 && k != "PATH" && k != "HOME" && k != "TMPDIR" && !strings.HasSuffix(k, "_URL") {
				secrets = append(secrets, v)
			}
		}
	}
	return env, secrets
}

func redactSecrets(text string, secrets []string) string {
	if text == "" || len(secrets) == 0 {
		return text
	}
	out := text
	for _, s := range secrets {
		if s != "" {
			out = strings.ReplaceAll(out, s, "[REDACTED]")
		}
	}
	return out
}

// FormatHTTPConfirmation builds a sanitized human-readable request summary for approval cards.
func (r *Registry) FormatHTTPConfirmation(ig IntegrationConfig, ep HTTPEndpointConfig, params map[string]any) string {
	method := strings.ToUpper(strings.TrimSpace(ep.Method))
	if method == "" {
		method = http.MethodGet
	}
	summary := fmt.Sprintf("%s %s (%s)", method, ep.Path, ep.Name)
	if len(params) == 0 {
		return summary
	}
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var parts []string
	for _, k := range keys {
		low := strings.ToLower(k)
		val := fmt.Sprint(params[k])
		if strings.Contains(low, "secret") || strings.Contains(low, "token") || strings.Contains(low, "password") || strings.Contains(low, "key") || strings.Contains(low, "auth") {
			val = "[REDACTED]"
		} else if len(val) > 80 {
			val = val[:80] + "…"
		}
		parts = append(parts, k+"="+val)
	}
	return summary + " · " + strings.Join(parts, ", ")
}

// HTTPConfirmationCheck locates a configured HTTP endpoint and reports if confirmation is required.
func (r *Registry) HTTPConfirmationCheck(name, endpoint string) (IntegrationConfig, HTTPEndpointConfig, bool, error) {
	ig, ok := r.byName[strings.ToLower(strings.TrimSpace(name))]
	if !ok || ig.Type != "http" {
		return IntegrationConfig{}, HTTPEndpointConfig{}, false, fmt.Errorf("unknown HTTP integration %q", name)
	}
	epName := strings.ToLower(strings.TrimSpace(endpoint))
	for _, ep := range ig.Endpoints {
		if ep.Name == epName {
			return ig, ep, ep.Confirm, nil
		}
	}
	var names []string
	for _, ep := range ig.Endpoints {
		names = append(names, ep.Name)
	}
	return IntegrationConfig{}, HTTPEndpointConfig{}, false, fmt.Errorf("unknown endpoint %q on %s (available: %s)", endpoint, ig.Name, strings.Join(names, ", "))
}

// CallHTTP invokes one configured REST endpoint on an HTTP integration with server-held auth.
func (r *Registry) CallHTTP(ctx context.Context, name, endpoint string, params map[string]any) (string, error) {
	ig, ep, _, err := r.HTTPConfirmationCheck(name, endpoint)
	if err != nil {
		return "", err
	}
	method := strings.ToUpper(strings.TrimSpace(ep.Method))
	if method == "" {
		method = http.MethodGet
	}
	pathStr := ep.Path
	query := url.Values{}
	bodyMap := map[string]any{}

	paramSpecs := make(map[string]HTTPParamConfig, len(ep.Params))
	for _, p := range ep.Params {
		paramSpecs[p.Name] = p
		if p.Required {
			if _, ok := params[p.Name]; !ok {
				return "", fmt.Errorf("missing required parameter %q", p.Name)
			}
		}
	}
	for k, v := range params {
		spec, known := paramSpecs[k]
		if !known {
			return "", fmt.Errorf("undeclared parameter %q for %s.%s", k, ig.Name, ep.Name)
		}
		loc := spec.In
		switch loc {
		case "path":
			rawVal := strings.TrimSpace(fmt.Sprint(v))
			if rawVal == "" || rawVal == "." || rawVal == ".." || strings.ContainsAny(rawVal, "/\\?#%") || strings.Contains(rawVal, "..") {
				return "", fmt.Errorf("invalid path parameter %q", k)
			}
			pathStr = strings.ReplaceAll(pathStr, "{"+k+"}", url.PathEscape(rawVal))
		case "query", "":
			if method == http.MethodGet || method == http.MethodDelete || loc == "query" {
				query.Set(k, fmt.Sprint(v))
			} else {
				bodyMap[k] = v
			}
		case "body":
			bodyMap[k] = v
		default:
			return "", fmt.Errorf("unsupported parameter location %q for %q", loc, k)
		}
	}
	if strings.Contains(pathStr, "{") || strings.Contains(pathStr, "}") {
		return "", fmt.Errorf("missing path parameter in %s.%s", ig.Name, ep.Name)
	}

	baseU, err := url.Parse(ig.BaseURL)
	if err != nil {
		return "", err
	}
	fullURL := ig.BaseURL + "/" + strings.TrimLeft(pathStr, "/")
	if len(query) > 0 {
		fullURL += "?" + query.Encode()
	}
	targetU, err := url.Parse(fullURL)
	if err != nil || !strings.EqualFold(targetU.Scheme, baseU.Scheme) || !strings.EqualFold(targetU.Host, baseU.Host) {
		return "", fmt.Errorf("resolved URL escapes integration base origin for %s.%s", ig.Name, ep.Name)
	}
	var bodyReader io.Reader
	if len(bodyMap) > 0 && method != http.MethodGet {
		b, err := json.Marshal(bodyMap)
		if err != nil {
			return "", err
		}
		bodyReader = bytes.NewReader(b)
	}
	timeout := time.Duration(ig.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = defaultHTTPTimeout
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, method, fullURL, bodyReader)
	if err != nil {
		return "", err
	}
	if bodyReader != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json, text/plain, */*")
	var secrets []string
	if ig.AuthEnv != "" {
		token := strings.TrimSpace(os.Getenv(ig.AuthEnv))
		if token == "" {
			return "", fmt.Errorf("integration %q is missing server secret env %s", ig.Name, ig.AuthEnv)
		}
		if len(token) >= 6 {
			secrets = append(secrets, token)
		}
		header := ig.AuthHeader
		if header == "" {
			header = "Authorization"
		}
		prefix := ig.AuthPrefix
		if prefix == "" && strings.EqualFold(header, "Authorization") {
			prefix = "Bearer "
		}
		req.Header.Set(header, prefix+token)
	}

	resp, err := r.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("%s request failed: %s", ig.Name, redactSecrets(err.Error(), secrets))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxHTTPRespBytes+1))
	if err != nil {
		return "", err
	}
	truncated := len(raw) > maxHTTPRespBytes
	if truncated {
		raw = raw[:maxHTTPRespBytes]
	}
	text := redactSecrets(strings.TrimSpace(string(raw)), secrets)
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("%s HTTP %d: %s", ig.Name, resp.StatusCode, text)
	}
	if truncated {
		text += "\n…(truncated at 64 KB)"
	}
	if text == "" {
		return fmt.Sprintf("HTTP %d (empty body)", resp.StatusCode), nil
	}
	return text, nil
}

// SystemPromptCatalog formats a compact summary of enabled integrations and skills for the LLM.
func (r *Registry) SystemPromptCatalog() string {
	var b strings.Builder
	statuses := r.Statuses()
	if len(statuses) > 0 {
		b.WriteString("## Configured Integrations\n")
		for _, st := range statuses {
			if !st.Ready {
				continue
			}
			fmt.Fprintf(&b, "- **%s** (`%s`, type=%s)", st.Label, st.Name, st.Type)
			if st.Description != "" {
				fmt.Fprintf(&b, ": %s", st.Description)
			}
			if len(st.Subcommands) > 0 {
				fmt.Fprintf(&b, " — allowed: `%s`", strings.Join(st.Subcommands, "`, `"))
			}
			if st.HasSkill {
				fmt.Fprintf(&b, " (call `read_skill` with name `%s` before first use)", st.Name)
			}
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
	}
	// Standalone skills not already listed under an integration.
	var standalone []SkillSummary
	for _, sk := range r.skills.Summaries() {
		if sk.Integration == "" {
			standalone = append(standalone, sk)
		}
	}
	if len(standalone) > 0 {
		b.WriteString("## Available Server Skills\n")
		for _, sk := range standalone {
			fmt.Fprintf(&b, "- **%s**", sk.Name)
			if sk.Description != "" {
				fmt.Fprintf(&b, ": %s", sk.Description)
			}
			fmt.Fprintf(&b, " (load via `read_skill` with name `%s`)\n", sk.Name)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

type limitedBuf struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (l *limitedBuf) Write(p []byte) (int, error) {
	rem := l.limit - l.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			l.buf.Write(p[:rem])
			l.truncated = true
		} else {
			l.buf.Write(p)
		}
	} else {
		l.truncated = true
	}
	return len(p), nil
}

func (l *limitedBuf) String() string { return l.buf.String() }

// EnsureProjectPath validates rawName, ensures a non-symlink project directory exists inside
// projectsRoot using os.OpenRoot, and returns its canonical path.
func EnsureProjectPath(projectsRoot, rawName string) (string, error) {
	cleanName, err := SanitizeProjectName(rawName)
	if err != nil {
		return "", err
	}
	absRoot, err := filepath.Abs(projectsRoot)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(absRoot, 0o755); err != nil {
		return "", fmt.Errorf("create projects root: %w", err)
	}
	root, err := os.OpenRoot(absRoot)
	if err != nil {
		return "", fmt.Errorf("open projects root: %w", err)
	}
	defer root.Close()
	if st, err := root.Lstat(cleanName); err == nil {
		if st.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("project %q cannot be a symlink", cleanName)
		}
		if !st.IsDir() {
			return "", fmt.Errorf("project %q is not a directory", cleanName)
		}
	} else if errors.Is(err, os.ErrNotExist) {
		if err := root.Mkdir(cleanName, 0o755); err != nil {
			return "", fmt.Errorf("create project folder: %w", err)
		}
	} else {
		return "", fmt.Errorf("stat project folder: %w", err)
	}
	return ValidateExistingProjectDir(absRoot, filepath.Join(absRoot, cleanName))
}

// ValidateExistingProjectDir verifies that cand is an existing, non-symlink project directory
// strictly inside projectsRoot, failing closed on any symlink or canonicalization error.
func ValidateExistingProjectDir(projectsRoot, cand string) (string, error) {
	absRoot, err := filepath.Abs(strings.TrimSpace(projectsRoot))
	if err != nil {
		return "", err
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", fmt.Errorf("resolve projects root: %w", err)
	}
	cleanCand := filepath.Clean(strings.TrimSpace(cand))
	if cleanCand == "" || cleanCand == "." {
		return "", errors.New("project path is required")
	}
	if !filepath.IsAbs(cleanCand) {
		cleanCand = filepath.Join(absRoot, cleanCand)
	}
	rel, err := filepath.Rel(absRoot, cleanCand)
	if err != nil || rel == "" || rel == "." || !filepath.IsLocal(rel) {
		// Also try relative to canonical root (e.g. /var -> /private/var on macOS).
		rel, err = filepath.Rel(realRoot, cleanCand)
		if err != nil || rel == "" || rel == "." || !filepath.IsLocal(rel) {
			return "", errors.New("project folder must stay inside the work workspace")
		}
	}
	if strings.ContainsRune(rel, filepath.Separator) || strings.HasPrefix(rel, ".") {
		return "", errors.New("project folder must be a direct visible project inside the work workspace")
	}
	root, err := os.OpenRoot(realRoot)
	if err != nil {
		return "", fmt.Errorf("open projects root: %w", err)
	}
	defer root.Close()
	st, err := root.Lstat(rel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("project folder does not exist: %s", rel)
		}
		return "", err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("project folder %q cannot be a symlink", rel)
	}
	if !st.IsDir() {
		return "", fmt.Errorf("project path %q is not a folder", rel)
	}
	target := filepath.Join(realRoot, rel)
	realTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", fmt.Errorf("resolve project folder: %w", err)
	}
	realRel, err := filepath.Rel(realRoot, realTarget)
	if err != nil || realRel == "" || realRel == "." || !filepath.IsLocal(realRel) || strings.ContainsRune(realRel, filepath.Separator) {
		return "", errors.New("project folder escapes the work workspace")
	}
	return realTarget, nil
}
