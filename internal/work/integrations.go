package work

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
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
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	maxCLIOutputBytes  = 32 << 10
	maxHTTPRespBytes   = 64 << 10
	defaultHTTPTimeout = 30 * time.Second
)

// IntegrationStatus describes one configured server integration for the UI left panel and checks.
type IntegrationStatus struct {
	Name            string   `json:"name"`
	Label           string   `json:"label"`
	Description     string   `json:"description,omitempty"`
	Type            string   `json:"type"` // "cli" | "http" | "mcp" | "skill"
	Ready           bool     `json:"ready"`
	StatusNote      string   `json:"status_note,omitempty"`
	Subcommands     []string `json:"subcommands,omitempty"`
	HasSkill        bool     `json:"has_skill,omitempty"`
	AuthSupported   bool     `json:"auth_supported,omitempty"`
	AuthType        string   `json:"auth_type,omitempty"` // "device" | "oauth"
	Connected       bool     `json:"connected,omitempty"`
	Account         string   `json:"account,omitempty"`
	AuthPendingURL  string   `json:"auth_pending_url,omitempty"`
	AuthPendingCode string   `json:"auth_pending_code,omitempty"`
}

// DeviceAuthSession describes an active browser approval flow for a per-user CLI integration.
type DeviceAuthSession struct {
	Integration string `json:"integration"`
	VerifyURL   string `json:"verify_url"`
	UserCode    string `json:"user_code"`
	ExpiresAt   int64  `json:"expires_at"`
}

type pendingDeviceAuth struct {
	verifyURL string
	userCode  string
	expiresAt time.Time
	cancel    context.CancelFunc
}

type catalogSnapshot struct {
	gen    uint64
	byName map[string]IntegrationConfig
	order  []string
	skills *SkillStore
}

// Registry manages all configured CLI, HTTP, and skill integrations for a `dxh work` server.
// The active tool/skill catalog is stored as an immutable atomic snapshot so admin updates
// hot-reload across all active user runtimes without restarting or losing per-user auth state.
type Registry struct {
	cfg                  Config
	catMu                sync.Mutex
	lastSourceGen        uint64
	cat                  atomic.Pointer[catalogSnapshot]
	catGen               atomic.Uint64
	httpClient           *http.Client
	noRedirectHTTPClient *http.Client
	mu                   sync.Mutex
	gen                  map[string]uint64
	pending              map[string]*pendingDeviceAuth
	oauthPending         map[string]*pendingOAuthState
	oauthRefreshMu       sync.Mutex
	memoryMu             sync.Mutex
	onTodosChanged       func()
	mcpSessions          map[string]*mcpSessionState
	mcpReqSeq            atomic.Int64
	closeCtx             context.Context
	closeCancel          context.CancelFunc
	wg                   sync.WaitGroup
}

func buildCatalogSnapshot(gen uint64, cfg Config) *catalogSnapshot {
	snap := &catalogSnapshot{
		gen:    gen,
		byName: make(map[string]IntegrationConfig, len(cfg.Integrations)),
		order:  make([]string, 0, len(cfg.Integrations)),
		skills: LoadSkills(cfg),
	}
	for _, ig := range cfg.Integrations {
		cp := cloneIntegration(ig)
		// Older configurations also list reads in allow_subcommands. Apply
		// the dispatcher's tie order on this copy so each command appears
		// once. Different-length prefixes still use longest-match dispatch.
		if cp.Type == "cli" {
			seen := make(map[string]bool)
			unique := func(group []string) []string {
				out := group[:0]
				for _, sub := range group {
					if !seen[sub] {
						seen[sub] = true
						out = append(out, sub)
					}
				}
				return out
			}
			cp.ConfirmSubcommands = unique(cp.ConfirmSubcommands)
			cp.ReadOnlySubcommands = unique(cp.ReadOnlySubcommands)
			cp.AllowSubcommands = unique(cp.AllowSubcommands)
		} else if cp.Type == "mcp" {
			seen := make(map[string]bool)
			unique := func(group []string) []string {
				out := group[:0]
				for _, t := range group {
					if !seen[t] {
						seen[t] = true
						out = append(out, t)
					}
				}
				return out
			}
			cp.ConfirmTools = unique(cp.ConfirmTools)
			cp.ReadOnlyTools = unique(cp.ReadOnlyTools)
			cp.AllowTools = unique(cp.AllowTools)
		}
		snap.byName[cp.Name] = cp
		snap.order = append(snap.order, cp.Name)
	}
	return snap
}

func deviceAuthEqual(a, b *DeviceAuthConfig) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

// NewRegistry builds an integration and skill registry from a validated Config.
func NewRegistry(cfg Config) *Registry {
	cctx, ccancel := context.WithCancel(context.Background())
	r := &Registry{
		cfg:          cfg,
		gen:          make(map[string]uint64),
		pending:      make(map[string]*pendingDeviceAuth),
		oauthPending: make(map[string]*pendingOAuthState),
		mcpSessions:  make(map[string]*mcpSessionState),
		closeCtx:     cctx,
		closeCancel:  ccancel,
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
		noRedirectHTTPClient: &http.Client{
			Timeout: defaultHTTPTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
	r.cat.Store(buildCatalogSnapshot(r.catGen.Add(1), cfg))
	return r
}

// CatalogGeneration returns the monotonically increasing generation of the active catalog.
func (r *Registry) CatalogGeneration() uint64 {
	if snap := r.cat.Load(); snap != nil {
		return snap.gen
	}
	return 0
}

// SetOnTodosChanged registers a listener invoked whenever an agent tool adds or updates a todo.
func (r *Registry) SetOnTodosChanged(fn func()) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.onTodosChanged = fn
	r.mu.Unlock()
}

func (r *Registry) notifyTodosChanged() {
	if r == nil {
		return
	}
	r.mu.Lock()
	fn := r.onTodosChanged
	r.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// UpdateCatalog atomically swaps the active integrations and skills while preserving this
// registry's tenant-scoped DataDir and unchanged per-user device-auth state.
func (r *Registry) UpdateCatalog(integrations []IntegrationConfig, skillsDirs []string) {
	r.UpdateCatalogVersioned(0, integrations, skillsDirs)
}

// UpdateCatalogVersioned serializes catalog publication and rejects stale source generations
// so overlapping reload calls can never regress a newer catalog back to an older version.
func (r *Registry) UpdateCatalogVersioned(sourceGen uint64, integrations []IntegrationConfig, skillsDirs []string) {
	if r == nil {
		return
	}
	r.catMu.Lock()
	defer r.catMu.Unlock()
	if sourceGen > 0 && sourceGen < r.lastSourceGen {
		return
	}
	if sourceGen > r.lastSourceGen {
		r.lastSourceGen = sourceGen
	}
	snapCfg := r.cfg
	snapCfg.Integrations = cloneIntegrations(integrations)
	if skillsDirs != nil {
		snapCfg.SkillsDirs = append([]string(nil), skillsDirs...)
	}
	next := buildCatalogSnapshot(r.catGen.Add(1), snapCfg)
	prev := r.cat.Swap(next)

	// Cancel in-flight auth flows and stale MCP sessions for removed/changed integrations.
	r.mu.Lock()
	for name, p := range r.pending {
		nextIg, ok := next.byName[name]
		var prevIg IntegrationConfig
		if prev != nil {
			prevIg = prev.byName[name]
		}
		if !ok || nextIg.Type != "cli" || nextIg.DeviceAuth == nil || !deviceAuthEqual(prevIg.DeviceAuth, nextIg.DeviceAuth) {
			r.gen[name]++
			p.cancel()
			delete(r.pending, name)
		}
	}
	for name := range r.oauthPending {
		nextIg, ok := next.byName[name]
		var prevIg IntegrationConfig
		if prev != nil {
			prevIg = prev.byName[name]
		}
		if !ok || !r.integrationUsesOAuth(nextIg) || !oauthEqual(prevIg.OAuth, nextIg.OAuth) || prevIg.MCPURL != nextIg.MCPURL {
			r.gen[name]++
			delete(r.oauthPending, name)
		}
	}
	for name := range r.mcpSessions {
		nextIg, ok := next.byName[name]
		var prevIg IntegrationConfig
		if prev != nil {
			prevIg = prev.byName[name]
		}
		if !ok || nextIg.Type != "mcp" || prevIg.MCPURL != nextIg.MCPURL || prevIg.MCPAuth != nextIg.MCPAuth || !oauthEqual(prevIg.OAuth, nextIg.OAuth) {
			delete(r.mcpSessions, name)
		}
	}
	r.mu.Unlock()
}

// Close cancels any in-flight device-auth polling goroutines cleanly.
func (r *Registry) Close() {
	if r == nil {
		return
	}
	r.closeCancel()
	r.wg.Wait()
}

func (r *Registry) Skills() *SkillStore {
	if snap := r.cat.Load(); snap != nil {
		return snap.skills
	}
	return nil
}

func lookPathWithManagedBin(managedBinDir, command string) (string, error) {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return "", errors.New("empty command")
	}
	if managedBinDir != "" && !strings.ContainsAny(cmd, "/\\") {
		cand := filepath.Join(managedBinDir, cmd)
		if st, err := os.Stat(cand); err == nil && !st.IsDir() && st.Mode().Perm()&0o111 != 0 {
			return cand, nil
		}
	}
	return exec.LookPath(cmd)
}

func (r *Registry) lookPath(command string) (string, error) {
	return lookPathWithManagedBin(r.cfg.ManagedBinDir(), command)
}

// Statuses probes each configured integration's readiness for `dxh work check` and the PWA sidebar.
func (r *Registry) Statuses() []IntegrationStatus {
	return r.statuses(r.cat.Load())
}

func (r *Registry) statuses(snap *catalogSnapshot) []IntegrationStatus {
	if snap == nil {
		return nil
	}
	out := make([]IntegrationStatus, 0, len(snap.order))
	for _, name := range snap.order {
		ig := snap.byName[name]
		st := IntegrationStatus{
			Name:        ig.Name,
			Label:       ig.Label,
			Description: ig.Description,
			Type:        ig.Type,
			HasSkill:    snap.skills.Has(ig.Name),
		}
		switch ig.Type {
		case "cli":
			if _, err := r.lookPath(ig.Command); err != nil {
				st.Ready = false
				st.StatusNote = fmt.Sprintf("command %q not found on PATH", ig.Command)
			} else {
				st.Ready = true
			}
			seenSub := make(map[string]bool)
			for _, sub := range append(append(append([]string(nil), ig.ReadOnlySubcommands...), ig.AllowSubcommands...), ig.ConfirmSubcommands...) {
				if !seenSub[sub] {
					seenSub[sub] = true
					st.Subcommands = append(st.Subcommands, sub)
				}
			}
			if ig.DeviceAuth != nil {
				st.AuthSupported = true
				st.AuthType = "device"
				if _, _, email, ok := r.readUserDeviceConfig(ig); ok {
					st.Connected = true
					st.Account = email
				} else if st.Ready {
					st.StatusNote = "Not connected"
				}
				r.mu.Lock()
				if p := r.pending[ig.Name]; p != nil && time.Now().Before(p.expiresAt) {
					st.AuthPendingURL = p.verifyURL
					st.AuthPendingCode = p.userCode
				}
				r.mu.Unlock()
			}
		case "http":
			st.Ready = true
			if ig.OAuth != nil {
				ready, note := r.oauthConfigReady(ig)
				st.Ready = ready
				if !ready {
					st.StatusNote = note
				}
				st.AuthSupported = true
				st.AuthType = "oauth"
				if tok, ok := r.readUserOAuthToken(ig.Name); ok {
					st.Connected = true
					st.Account = tok.Account
					if st.Account == "" {
						st.Account = "Signed in"
					}
				} else if st.Ready {
					st.StatusNote = "Not connected"
				}
				r.mu.Lock()
				if p := r.oauthPending[ig.Name]; p != nil && time.Now().Before(p.expiresAt) {
					st.AuthPendingURL = p.authorizeURL
				}
				r.mu.Unlock()
			} else if ig.AuthEnv != "" && strings.TrimSpace(os.Getenv(ig.AuthEnv)) == "" {
				st.Ready = false
				st.StatusNote = fmt.Sprintf("missing env %s", ig.AuthEnv)
			}
			for _, ep := range ig.Endpoints {
				st.Subcommands = append(st.Subcommands, ep.Name)
			}
		case "mcp":
			st.Ready = true
			if r.integrationUsesOAuth(ig) {
				ready, note := r.oauthConfigReady(ig)
				st.Ready = ready
				if !ready {
					st.StatusNote = note
				}
				st.AuthSupported = true
				st.AuthType = "oauth"
				if tok, ok := r.readUserOAuthToken(ig.Name); ok {
					st.Connected = true
					st.Account = tok.Account
					if st.Account == "" {
						st.Account = "Signed in"
					}
				} else if st.Ready {
					st.StatusNote = "Not connected"
				}
				r.mu.Lock()
				if p := r.oauthPending[ig.Name]; p != nil && time.Now().Before(p.expiresAt) {
					st.AuthPendingURL = p.authorizeURL
				}
				r.mu.Unlock()
			} else if ig.AuthEnv != "" && strings.TrimSpace(os.Getenv(ig.AuthEnv)) == "" {
				st.Ready = false
				st.StatusNote = fmt.Sprintf("missing env %s", ig.AuthEnv)
			}
			for _, t := range r.effectiveMCPTools(ig) {
				st.Subcommands = append(st.Subcommands, t.Name)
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
// whether user confirmation is required (for confirm_subcommands) and the exact matched pattern.
func (r *Registry) CLIConfirmationCheck(name string, args []string) (IntegrationConfig, bool, string, error) {
	_, ig, needConfirm, _, matched, err := r.CLIConfirmationCheckSnapshot(name, args)
	return ig, needConfirm, matched, err
}

// CLIConfirmationCheckSnapshot loads one immutable catalog snapshot and validates name+args
// against it, returning the catalog generation, cloned IntegrationConfig, whether confirmation
// is required, whether the matched prefix is explicitly declared read-only, and matched pattern.
func (r *Registry) CLIConfirmationCheckSnapshot(name string, args []string) (uint64, IntegrationConfig, bool, bool, string, error) {
	snap := r.cat.Load()
	var ig IntegrationConfig
	var ok bool
	if snap != nil {
		ig, ok = snap.byName[strings.ToLower(strings.TrimSpace(name))]
	}
	if !ok || ig.Type != "cli" {
		return 0, IntegrationConfig{}, false, false, "", fmt.Errorf("unknown CLI integration %q", name)
	}
	ig = cloneIntegration(ig)
	for _, a := range args {
		if strings.ContainsRune(a, 0) {
			return 0, IntegrationConfig{}, false, false, "", errors.New("invalid NUL byte in CLI argument")
		}
	}
	// Fail closed: CLI integrations must explicitly declare allowed/read-only/confirm subcommands.
	if len(ig.ReadOnlySubcommands) == 0 && len(ig.AllowSubcommands) == 0 && len(ig.ConfirmSubcommands) == 0 {
		return 0, IntegrationConfig{}, false, false, "", fmt.Errorf("integration %q has no allowed subcommands configured", ig.Name)
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "--version") {
		return snap.gen, ig, false, true, args[0], nil
	}
	roPat, roLen := matchSubcommandPrefix(args, ig.ReadOnlySubcommands)
	allowPat, allowLen := matchSubcommandPrefix(args, ig.AllowSubcommands)
	confPat, confLen := matchSubcommandPrefix(args, ig.ConfirmSubcommands)

	matched := ""
	needConfirm := false
	readOnly := false
	bestNonConf := max(roLen, allowLen)
	if confLen > 0 && confLen >= bestNonConf {
		matched = confPat
		needConfirm = true
	} else if roLen > 0 && roLen >= allowLen {
		matched = roPat
		readOnly = true
	} else if allowLen > 0 {
		matched = allowPat
	} else {
		sub := firstSubcommand(args)
		allowed := append(append(append([]string(nil), ig.ReadOnlySubcommands...), ig.AllowSubcommands...), ig.ConfirmSubcommands...)
		return 0, IntegrationConfig{}, false, false, "", fmt.Errorf("subcommand %q is not allowed for %s (must start with one of: %s)", sub, ig.Name, strings.Join(allowed, ", "))
	}
	if err := validateCLIArgs(matched, args, r.cfg.ProjectsRoot(), ""); err != nil {
		return 0, IntegrationConfig{}, false, false, "", err
	}
	return snap.gen, ig, needConfirm, readOnly, matched, nil
}

// validateCLIArgs blocks config/server override flags, parent directory traversal, and symlink
// or absolute path escapes outside the user's project workspace.
func validateCLIArgs(matchedSub string, args []string, allowedRoot, projectDir string) error {
	isAPICall := strings.HasPrefix(matchedSub, "api ")
	subTokens := len(strings.Fields(matchedSub))
	baseDir := projectDir
	if baseDir == "" {
		baseDir = allowedRoot
	}
	for i := subTokens; i < len(args); i++ {
		raw := strings.TrimSpace(args[i])
		if raw == "" {
			continue
		}
		low := strings.ToLower(raw)
		if low == "--config" || low == "-c" || low == "--server" ||
			strings.HasPrefix(low, "--config=") || strings.HasPrefix(low, "--server=") {
			return fmt.Errorf("flag %q is not allowed in work CLI mode", raw)
		}
		val := raw
		if strings.HasPrefix(raw, "-") {
			if _, after, ok := strings.Cut(raw, "="); ok {
				val = strings.TrimSpace(after)
			} else {
				continue
			}
		}
		if strings.ContainsRune(val, '\x00') {
			return fmt.Errorf("argument %q contains invalid NUL byte", raw)
		}
		if hasParentPathSegment(val) {
			return fmt.Errorf("parent directory traversal in argument %q is not allowed", raw)
		}
		if strings.HasPrefix(val, "/") || strings.HasPrefix(val, "~") {
			if isAPICall && i == subTokens && strings.HasPrefix(val, "/api/") {
				continue
			}
			if baseDir == "" || !resolvedPathWithinRoot(baseDir, val) {
				return fmt.Errorf("path argument %q must stay inside your project workspace", raw)
			}
			continue
		}
		// Validate every relative path argument against existing ancestors and symlinks inside
		// projectDir — including non-existent output files beneath symlinked directories or
		// dangling symlinks.
		if projectDir != "" {
			cand := filepath.Join(projectDir, val)
			if !resolvedPathWithinRoot(projectDir, cand) {
				return fmt.Errorf("path argument %q escapes your project workspace via symlink", raw)
			}
		}
	}
	return nil
}

func hasParentPathSegment(s string) bool {
	if s == ".." {
		return true
	}
	for _, seg := range strings.Split(strings.ReplaceAll(s, "\\", "/"), "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func resolvedPathWithinRoot(root, cand string) bool {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil || realRoot == "" {
		return false
	}
	absRoot = realRoot
	cleanCand := filepath.Clean(cand)
	if !filepath.IsAbs(cleanCand) {
		return false
	}
	// Walk up to the nearest existing ancestor via Lstat (without following the final link yet).
	// Errors such as ELOOP, EACCES, or ENOTDIR fail closed. Once an existing
	// path is found, EvalSymlinks must succeed (rejecting
	// dangling/unresolved symlinks) and the reconstructed canonical target must remain under absRoot.
	cur := cleanCand
	var tail []string
	for {
		_, err := os.Lstat(cur)
		if err == nil {
			realCur, rerr := filepath.EvalSymlinks(cur)
			if rerr != nil || realCur == "" {
				return false
			}
			resolved := realCur
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			rel, rerr := filepath.Rel(absRoot, resolved)
			return rerr == nil && rel != "" && filepath.IsLocal(rel)
		}
		if errors.Is(err, syscall.ENAMETOOLONG) {
			// A CLI argument can be an entire document. Check the first
			// component relative to the workspace so a long suffix can't
			// hide a symlink or an existing directory.
			rel, err := filepath.Rel(absRoot, cleanCand)
			if err != nil || !filepath.IsLocal(rel) {
				return false
			}
			dir, err := os.OpenRoot(absRoot)
			if err != nil {
				return false
			}
			defer dir.Close()
			first, _, _ := strings.Cut(rel, string(filepath.Separator))
			_, err = dir.Lstat(first)
			return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENAMETOOLONG)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return false
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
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
	snapGen, ig, _, _, matched, err := r.CLIConfirmationCheckSnapshot(name, args)
	if err != nil {
		return "", err
	}
	return r.RunCLISnapshot(ctx, snapGen, ig, matched, args, projectDir)
}

// RunCLISnapshot executes an already-validated IntegrationConfig snapshot ONLY if the live
// catalog generation still matches expectedGen, preventing TOCTOU catalog swaps after approval.
func (r *Registry) RunCLISnapshot(ctx context.Context, expectedGen uint64, ig IntegrationConfig, matchedSub string, args []string, projectDir string) (string, error) {
	out, short, err := r.runCLILimited(ctx, expectedGen, ig, matchedSub, args, projectDir, maxCLIOutputBytes)
	if short {
		out += "\n…(output truncated at 32 KB; narrow the query or export to a file in the workspace)"
	}
	return out, err
}

func (r *Registry) runCLILimited(ctx context.Context, expectedGen uint64, ig IntegrationConfig, matchedSub string, args []string, projectDir string, limit int) (string, bool, error) {
	cur := r.cat.Load()
	if cur == nil || cur.gen != expectedGen {
		return "", false, errors.New("integration catalog changed since validation/approval; retry with the updated configuration")
	}
	if err := validateCLIArgs(matchedSub, args, r.cfg.ProjectsRoot(), projectDir); err != nil {
		return "", false, err
	}
	if ig.DeviceAuth != nil {
		if _, _, _, ok := r.readUserDeviceConfig(ig); !ok {
			return "", false, fmt.Errorf("%s is not connected for your account yet — open Skills → %s → Connect to sign in", ig.Label, ig.Label)
		}
	}
	binPath, err := r.lookPath(ig.Command)
	if err != nil {
		return "", false, fmt.Errorf("integration %q command %q is not installed on this server", ig.Name, ig.Command)
	}
	// Recheck catalog generation and context cancellation right before spawning subprocess.
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	if cur := r.cat.Load(); cur == nil || cur.gen != expectedGen {
		return "", false, errors.New("integration catalog changed since validation/approval; retry with the updated configuration")
	}
	timeout := time.Duration(ig.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = DefaultCLITimeoutSec * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, binPath, args...)
	setAdminSetupProcGroup(cmd)
	cmd.Cancel = func() error {
		killAdminSetupProcGroup(cmd)
		return nil
	}
	cmd.WaitDelay = 2 * time.Second
	if projectDir != "" {
		cmd.Dir = projectDir
	}
	env, secrets := r.buildCLIEnv(ig, projectDir)
	cmd.Env = env

	var stdout, stderr limitedBuf
	stdout.limit = limit
	stderr.limit = 8 << 10
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	outStr := redactSecrets(strings.TrimSpace(stdout.String()), secrets)
	errStr := redactSecrets(strings.TrimSpace(stderr.String()), secrets)
	if errors.Is(ctx.Err(), context.Canceled) {
		return "", false, ctx.Err()
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", false, fmt.Errorf("%s timed out: execution deadline exceeded", ig.Name)
		}
		return "", false, fmt.Errorf("%s timed out after %ds", ig.Name, int(timeout/time.Second))
	}
	if runErr != nil {
		msg := errStr
		if msg == "" {
			msg, _ = truncateTextPreview(outStr, maxCLIOutputBytes)
		}
		if msg == "" {
			msg = runErr.Error()
		}
		return "", false, fmt.Errorf("%s failed: %s", ig.Name, msg)
	}
	if outStr == "" && !stdout.truncated && errStr != "" {
		return errStr, stderr.truncated, nil
	}
	if outStr == "" {
		return "(no output)", stdout.truncated, nil
	}
	return outStr, stdout.truncated, nil
}

func prependPathEnv(managedBinDir, existing string) string {
	dir := strings.TrimSpace(managedBinDir)
	if dir == "" {
		return existing
	}
	if existing == "" {
		return dir + string(os.PathListSeparator) + "/usr/local/bin:/usr/bin:/bin"
	}
	for _, p := range filepath.SplitList(existing) {
		if filepath.Clean(p) == filepath.Clean(dir) {
			return existing
		}
	}
	return dir + string(os.PathListSeparator) + existing
}

func (r *Registry) buildCLIEnv(ig IntegrationConfig, projectDir string) ([]string, []string) {
	managedBin := r.cfg.ManagedBinDir()
	if !ig.PerUserConfig {
		return buildIntegrationEnv(ig.EnvPassthrough, projectDir, managedBin)
	}
	cfgDir := r.cfg.UserConfigDir()
	homeDir := r.cfg.UserHomeDir()
	_ = os.MkdirAll(cfgDir, 0o700)
	_ = os.MkdirAll(homeDir, 0o700)

	var env []string
	var secrets []string
	pathVal := prependPathEnv(managedBin, os.Getenv("PATH"))
	if pathVal != "" {
		env = append(env, "PATH="+pathVal)
	}
	for _, k := range []string{"TMPDIR", "LANG", "LC_ALL", "LC_CTYPE", "TZ"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	env = append(env,
		"HOME="+homeDir,
		"XDG_CONFIG_HOME="+cfgDir,
		"XDG_CACHE_HOME="+filepath.Join(homeDir, ".cache"),
		"XDG_DATA_HOME="+filepath.Join(homeDir, ".local", "share"),
	)
	managedCfgEnv := ""
	if ig.DeviceAuth != nil && ig.DeviceAuth.ConfigEnv != "" {
		rel := filepath.Clean(filepath.FromSlash(ig.DeviceAuth.ConfigRelPath))
		if filepath.IsLocal(rel) && rel != "." {
			managedCfgEnv = ig.DeviceAuth.ConfigEnv
			env = append(env, managedCfgEnv+"="+filepath.Join(cfgDir, rel))
		}
	}
	for _, k := range ig.EnvPassthrough {
		if k == "HOME" || k == "XDG_CONFIG_HOME" || k == "XDG_CACHE_HOME" || k == "XDG_DATA_HOME" || (managedCfgEnv != "" && k == managedCfgEnv) {
			continue
		}
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
			if len(v) >= 6 && k != "PATH" && k != "TMPDIR" && !strings.HasSuffix(k, "_URL") && !strings.HasSuffix(k, "_DIR") {
				secrets = append(secrets, v)
			}
		}
	}
	if ig.DeviceAuth != nil {
		if _, tok, _, ok := r.readUserDeviceConfig(ig); ok && len(tok) >= 6 {
			secrets = append(secrets, tok)
		}
	}
	return env, secrets
}

type savedDeviceConfig struct {
	Server string `json:"server"`
	Token  string `json:"token"`
	Email  string `json:"email"`
}

type savedProfileEntry struct {
	URL     string `json:"url"`
	Session string `json:"session"`
	Email   string `json:"email,omitempty"`
}

type savedProfilesConfig struct {
	Default  string                       `json:"default"`
	Profiles map[string]savedProfileEntry `json:"profiles"`
}

func (r *Registry) readUserDeviceConfig(ig IntegrationConfig) (server, token, email string, ok bool) {
	if ig.DeviceAuth == nil || r.cfg.DataDir == "" {
		return "", "", "", false
	}
	cfgDir := r.cfg.UserConfigDir()
	root, err := os.OpenRoot(cfgDir)
	if err != nil {
		return "", "", "", false
	}
	defer root.Close()
	rel := filepath.Clean(filepath.FromSlash(ig.DeviceAuth.ConfigRelPath))
	if !filepath.IsLocal(rel) {
		return "", "", "", false
	}
	st, err := root.Lstat(rel)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
		return "", "", "", false
	}
	f, err := root.Open(rel)
	if err != nil {
		return "", "", "", false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 32<<10))
	if err != nil {
		return "", "", "", false
	}
	if ig.DeviceAuth.ConfigFormat == "profiles" {
		var saved savedProfilesConfig
		if err := json.Unmarshal(raw, &saved); err != nil {
			return "", "", "", false
		}
		profName := strings.TrimSpace(saved.Default)
		if profName == "" {
			profName = "default"
		}
		prof, exists := saved.Profiles[profName]
		if !exists || strings.TrimSpace(prof.Session) == "" {
			return "", "", "", false
		}
		em := strings.TrimSpace(prof.Email)
		if em == "" {
			em = "Signed in"
		}
		return strings.TrimSpace(prof.URL), strings.TrimSpace(prof.Session), em, true
	}
	var saved savedDeviceConfig
	if err := json.Unmarshal(raw, &saved); err != nil {
		return "", "", "", false
	}
	if strings.TrimSpace(saved.Token) == "" || strings.TrimSpace(saved.Email) == "" {
		return "", "", "", false
	}
	return strings.TrimSpace(saved.Server), strings.TrimSpace(saved.Token), strings.TrimSpace(saved.Email), true
}

func (r *Registry) saveUserDeviceConfig(ig IntegrationConfig, server, token, email string) error {
	if ig.DeviceAuth == nil || r.cfg.DataDir == "" {
		return errors.New("device auth is not configured")
	}
	cfgDir := r.cfg.UserConfigDir()
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		return fmt.Errorf("create user config dir: %w", err)
	}
	rel := filepath.Clean(filepath.FromSlash(ig.DeviceAuth.ConfigRelPath))
	if !filepath.IsLocal(rel) {
		return errors.New("invalid config relative path")
	}
	root, err := os.OpenRoot(cfgDir)
	if err != nil {
		return fmt.Errorf("open user config root: %w", err)
	}
	defer root.Close()
	if dir := filepath.Dir(rel); dir != "" && dir != "." {
		cur := ""
		for _, seg := range strings.Split(filepath.ToSlash(dir), "/") {
			if cur == "" {
				cur = seg
			} else {
				cur = filepath.Join(cur, seg)
			}
			if st, err := root.Lstat(cur); err == nil {
				if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
					return fmt.Errorf("config path %q is not a regular directory", cur)
				}
			} else if errors.Is(err, os.ErrNotExist) {
				if err := root.Mkdir(cur, 0o700); err != nil {
					return fmt.Errorf("create config subdir: %w", err)
				}
			} else {
				return err
			}
		}
	}
	if st, err := root.Lstat(rel); err == nil && st.Mode()&os.ModeSymlink != 0 {
		return errors.New("refusing to write through config symlink")
	}
	var payload []byte
	if ig.DeviceAuth.ConfigFormat == "profiles" {
		payload, err = json.Marshal(savedProfilesConfig{
			Default: "default",
			Profiles: map[string]savedProfileEntry{
				"default": {
					URL:     server,
					Session: token,
					Email:   email,
				},
			},
		})
	} else {
		payload, err = json.Marshal(savedDeviceConfig{Server: server, Token: token, Email: email})
	}
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	var randBuf [8]byte
	_, _ = rand.Read(randBuf[:])
	tmpRel := rel + ".tmp." + hex.EncodeToString(randBuf[:])
	f, err := root.OpenFile(tmpRel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("write config temp file: %w", err)
	}
	_, werr := f.Write(payload)
	cerr := f.Close()
	if werr != nil {
		_ = root.Remove(tmpRel)
		return werr
	}
	if cerr != nil {
		_ = root.Remove(tmpRel)
		return cerr
	}
	if err := root.Rename(tmpRel, rel); err != nil {
		_ = root.Remove(tmpRel)
		return err
	}
	return nil
}

func (r *Registry) removeUserDeviceConfig(ig IntegrationConfig) error {
	if ig.DeviceAuth == nil || r.cfg.DataDir == "" {
		return nil
	}
	root, err := os.OpenRoot(r.cfg.UserConfigDir())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer root.Close()
	rel := filepath.Clean(filepath.FromSlash(ig.DeviceAuth.ConfigRelPath))
	if !filepath.IsLocal(rel) {
		return errors.New("invalid config relative path")
	}
	if err := root.Remove(rel); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// StartDeviceAuth initiates a browser device-code login for a per-user CLI integration and polls
// in the background until approved, saving the credential strictly into this user's config dir.
func (r *Registry) StartDeviceAuth(ctx context.Context, name string, onChange func()) (DeviceAuthSession, error) {
	snap := r.cat.Load()
	var ig IntegrationConfig
	var ok bool
	if snap != nil {
		ig, ok = snap.byName[strings.ToLower(strings.TrimSpace(name))]
	}
	if !ok || ig.Type != "cli" || ig.DeviceAuth == nil {
		return DeviceAuthSession{}, fmt.Errorf("integration %q does not support per-user sign-in", name)
	}
	r.mu.Lock()
	r.gen[ig.Name]++
	gen := r.gen[ig.Name]
	if prev := r.pending[ig.Name]; prev != nil {
		prev.cancel()
		delete(r.pending, ig.Name)
	}
	r.mu.Unlock()

	da := ig.DeviceAuth
	startURL := da.ServerURL + da.StartPath
	reqCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, startURL, nil)
	if err != nil {
		return DeviceAuthSession{}, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := r.httpClient.Do(req)
	if err != nil {
		return DeviceAuthSession{}, fmt.Errorf("start %s sign-in: %w", ig.Label, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
	if err != nil {
		return DeviceAuthSession{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return DeviceAuthSession{}, fmt.Errorf("%s sign-in start failed (HTTP %d)", ig.Label, resp.StatusCode)
	}
	var started struct {
		DeviceCode      string `json:"device_code"`
		UserCode        string `json:"user_code"`
		Code            string `json:"code"`
		VerificationURL string `json:"verification_url"`
		ExpiresIn       int    `json:"expires_in"`
		Interval        int    `json:"interval"`
	}
	if err := json.Unmarshal(raw, &started); err != nil {
		return DeviceAuthSession{}, fmt.Errorf("%s returned an invalid device login response", ig.Label)
	}
	pollCode := strings.TrimSpace(started.DeviceCode)
	if pollCode == "" {
		pollCode = strings.TrimSpace(started.Code)
	}
	userCode := strings.TrimSpace(started.UserCode)
	if userCode == "" {
		userCode = strings.TrimSpace(started.Code)
	}
	if pollCode == "" {
		return DeviceAuthSession{}, fmt.Errorf("%s returned an invalid device login response", ig.Label)
	}
	interval := time.Duration(started.Interval) * time.Second
	if interval < 2*time.Second {
		interval = 2 * time.Second
	}
	if interval > 10*time.Second {
		interval = 10 * time.Second
	}
	ttl := time.Duration(started.ExpiresIn) * time.Second
	if ttl < 30*time.Second {
		ttl = 5 * time.Minute
	}
	if ttl > 10*time.Minute {
		ttl = 10 * time.Minute
	}
	expiresAt := time.Now().Add(ttl)
	verifyURL := ""
	if rawV := strings.TrimSpace(started.VerificationURL); rawV != "" {
		su, serr := url.Parse(da.ServerURL)
		vu, verr := url.Parse(rawV)
		if serr != nil || verr != nil || vu.User != nil || !strings.EqualFold(su.Scheme, vu.Scheme) || !strings.EqualFold(su.Host, vu.Host) {
			return DeviceAuthSession{}, fmt.Errorf("%s returned an untrusted verification URL", ig.Label)
		}
		verifyURL = rawV
	} else {
		if userCode == "" {
			return DeviceAuthSession{}, fmt.Errorf("%s returned an invalid device login response", ig.Label)
		}
		verifyURL = da.ServerURL + strings.ReplaceAll(da.VerifyPath, "{code}", url.QueryEscape(userCode))
	}

	pollCtx, pollCancel := context.WithDeadline(r.closeCtx, expiresAt)
	entry := &pendingDeviceAuth{
		verifyURL: verifyURL,
		userCode:  userCode,
		expiresAt: expiresAt,
		cancel:    pollCancel,
	}

	r.mu.Lock()
	if r.gen[ig.Name] != gen {
		r.mu.Unlock()
		pollCancel()
		return DeviceAuthSession{}, errors.New("sign-in was cancelled")
	}
	r.pending[ig.Name] = entry
	r.mu.Unlock()

	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer pollCancel()
		defer func() {
			r.mu.Lock()
			if r.pending[ig.Name] == entry {
				delete(r.pending, ig.Name)
			}
			r.mu.Unlock()
			if onChange != nil {
				onChange()
			}
		}()

		tokenURL := da.ServerURL + da.TokenPath
		pollField := da.PollField
		if pollField == "" {
			pollField = "device_code"
		}
		payload, _ := json.Marshal(map[string]string{pollField: pollCode})
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-pollCtx.Done():
				return
			case <-ticker.C:
			}
			tctx, tcancel := context.WithTimeout(pollCtx, 10*time.Second)
			treq, err := http.NewRequestWithContext(tctx, http.MethodPost, tokenURL, bytes.NewReader(payload))
			if err != nil {
				tcancel()
				return
			}
			treq.Header.Set("Content-Type", "application/json")
			treq.Header.Set("Accept", "application/json")
			tresp, err := r.httpClient.Do(treq)
			if err != nil {
				tcancel()
				if pollCtx.Err() != nil {
					return
				}
				continue
			}
			tbody, _ := io.ReadAll(io.LimitReader(tresp.Body, 16<<10))
			tresp.Body.Close()
			tcancel()

			if tresp.StatusCode == http.StatusOK {
				var approved struct {
					Token   string `json:"token"`
					Session string `json:"session"`
					User    struct {
						Email string `json:"email"`
					} `json:"user"`
					Email string `json:"email"`
				}
				if json.Unmarshal(tbody, &approved) == nil {
					tok := strings.TrimSpace(approved.Token)
					if tok == "" {
						tok = strings.TrimSpace(approved.Session)
					}
					if tok != "" {
						email := strings.TrimSpace(approved.User.Email)
						if email == "" {
							email = strings.TrimSpace(approved.Email)
						}
						if email == "" && da.UserInfoPath != "" {
							email = r.fetchDeviceUserEmail(pollCtx, da, tok)
						}
						if email != "" {
							// Guard against concurrent DisconnectIntegration invalidating this generation.
							r.mu.Lock()
							stillCurrent := r.gen[ig.Name] == gen
							var saveErr error
							if stillCurrent {
								saveErr = r.saveUserDeviceConfig(ig, da.ServerURL, tok, email)
							}
							r.mu.Unlock()
							if saveErr != nil {
								fmt.Fprintf(os.Stderr, "dxh work: failed to save %s credentials: %v\n", ig.Name, saveErr)
							}
							return
						}
					}
				}
				return
			}
			if tresp.StatusCode == http.StatusAccepted || tresp.StatusCode == http.StatusTooManyRequests || tresp.StatusCode >= 500 {
				continue
			}
			// Terminal 4xx (denied / expired / invalid code).
			return
		}
	}()

	return DeviceAuthSession{
		Integration: ig.Name,
		VerifyURL:   verifyURL,
		UserCode:    userCode,
		ExpiresAt:   expiresAt.Unix(),
	}, nil
}

func (r *Registry) fetchDeviceUserEmail(ctx context.Context, da *DeviceAuthConfig, tok string) string {
	if da == nil || da.UserInfoPath == "" || tok == "" || strings.ContainsAny(tok, "\r\n;") {
		return ""
	}
	uctx, ucancel := context.WithTimeout(ctx, 10*time.Second)
	defer ucancel()
	req, err := http.NewRequestWithContext(uctx, http.MethodGet, da.ServerURL+da.UserInfoPath, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Accept", "application/json")
	if da.UserInfoCookie != "" {
		req.Header.Set("Cookie", da.UserInfoCookie+"="+tok)
	} else {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	// Never follow redirects when sending a session cookie or Bearer token.
	resp, err := r.noRedirectHTTPClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
	if err != nil {
		return ""
	}
	var info struct {
		Email string `json:"email"`
		User  struct {
			Email string `json:"email"`
		} `json:"user"`
	}
	if json.Unmarshal(body, &info) != nil {
		return ""
	}
	if em := strings.TrimSpace(info.Email); em != "" {
		return em
	}
	return strings.TrimSpace(info.User.Email)
}

// DisconnectIntegration cancels any pending sign-in, runs optional server-side logout, and
// deletes this user's local credential file for the named integration.
func (r *Registry) DisconnectIntegration(ctx context.Context, name string) error {
	snap := r.cat.Load()
	var ig IntegrationConfig
	var ok bool
	if snap != nil {
		ig, ok = snap.byName[strings.ToLower(strings.TrimSpace(name))]
	}
	if !ok {
		return fmt.Errorf("unknown integration %q", name)
	}
	if r.integrationUsesOAuth(ig) {
		r.mu.Lock()
		r.gen[ig.Name]++
		delete(r.oauthPending, ig.Name)
		delete(r.mcpSessions, ig.Name)
		r.mu.Unlock()
		r.disconnectOAuth(ctx, ig)
		return nil
	}
	if ig.Type != "cli" || ig.DeviceAuth == nil {
		return fmt.Errorf("integration %q does not support per-user sign-in", name)
	}
	r.mu.Lock()
	r.gen[ig.Name]++
	gen := r.gen[ig.Name]
	if prev := r.pending[ig.Name]; prev != nil {
		prev.cancel()
		delete(r.pending, ig.Name)
	}
	r.mu.Unlock()

	var logoutErr error
	// Best-effort server-side token revocation via the CLI's logout command (e.g. `markfile logout`).
	if ig.DeviceAuth.LogoutCommand != "" {
		if binPath, err := r.lookPath(ig.Command); err == nil {
			runCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			cmd := exec.CommandContext(runCtx, binPath, strings.Fields(ig.DeviceAuth.LogoutCommand)...)
			cmd.Env, _ = r.buildCLIEnv(ig, "")
			if out, err := cmd.CombinedOutput(); err != nil {
				low := strings.ToLower(string(out))
				if !strings.Contains(low, "not signed in") && !strings.Contains(low, "not logged in") {
					logoutErr = fmt.Errorf("remote logout failed (local credentials removed): %w", err)
				}
			}
			cancel()
		}
	}
	r.mu.Lock()
	// Recheck generation so a concurrent reconnect that completed during logout is never deleted.
	var rmErr error
	if r.gen[ig.Name] == gen {
		rmErr = r.removeUserDeviceConfig(ig)
	}
	r.mu.Unlock()
	if rmErr != nil {
		return rmErr
	}
	return logoutErr
}

func buildIntegrationEnv(passthrough []string, projectDir, managedBinDir string) ([]string, []string) {
	var env []string
	var secrets []string
	hasCustomHome := false
	for _, k := range passthrough {
		if k == "HOME" {
			hasCustomHome = true
		}
	}
	pathVal := prependPathEnv(managedBinDir, os.Getenv("PATH"))
	if pathVal != "" {
		env = append(env, "PATH="+pathVal)
	}
	for _, k := range []string{"TMPDIR", "LANG", "LC_ALL", "LC_CTYPE", "TZ"} {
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
	_, ig, ep, needConfirm, err := r.HTTPConfirmationCheckSnapshot(name, endpoint)
	return ig, ep, needConfirm, err
}

// HTTPConfirmationCheckSnapshot loads one immutable catalog snapshot and returns its generation,
// cloned IntegrationConfig, cloned HTTPEndpointConfig, and confirmation flag.
func (r *Registry) HTTPConfirmationCheckSnapshot(name, endpoint string) (uint64, IntegrationConfig, HTTPEndpointConfig, bool, error) {
	snap := r.cat.Load()
	var ig IntegrationConfig
	var ok bool
	if snap != nil {
		ig, ok = snap.byName[strings.ToLower(strings.TrimSpace(name))]
	}
	if !ok || ig.Type != "http" {
		return 0, IntegrationConfig{}, HTTPEndpointConfig{}, false, fmt.Errorf("unknown HTTP integration %q", name)
	}
	ig = cloneIntegration(ig)
	epName := strings.ToLower(strings.TrimSpace(endpoint))
	for _, ep := range ig.Endpoints {
		if ep.Name == epName {
			return snap.gen, ig, ep, ep.Confirm, nil
		}
	}
	var names []string
	for _, ep := range ig.Endpoints {
		names = append(names, ep.Name)
	}
	return 0, IntegrationConfig{}, HTTPEndpointConfig{}, false, fmt.Errorf("unknown endpoint %q on %s (available: %s)", endpoint, ig.Name, strings.Join(names, ", "))
}

type preparedHTTPRequest struct {
	method     string
	fullURL    string
	bodyMap    map[string]any
	secrets    []string
	authHeader string
	authValue  string
}

// prepareHTTPRequest strictly validates endpoint parameters, path substitutions, origin
// containment, and server auth env availability without issuing any network call.
func (r *Registry) prepareHTTPRequest(ig IntegrationConfig, ep HTTPEndpointConfig, params map[string]any) (preparedHTTPRequest, error) {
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
				return preparedHTTPRequest{}, fmt.Errorf("missing required parameter %q", p.Name)
			}
		}
	}
	for k, v := range params {
		spec, known := paramSpecs[k]
		if !known {
			return preparedHTTPRequest{}, fmt.Errorf("undeclared parameter %q for %s.%s", k, ig.Name, ep.Name)
		}
		loc := spec.In
		switch loc {
		case "path":
			rawVal := strings.TrimSpace(fmt.Sprint(v))
			if rawVal == "" || rawVal == "." || rawVal == ".." || strings.ContainsAny(rawVal, "/\\?#%") || strings.Contains(rawVal, "..") {
				return preparedHTTPRequest{}, fmt.Errorf("invalid path parameter %q", k)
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
			return preparedHTTPRequest{}, fmt.Errorf("unsupported parameter location %q for %q", loc, k)
		}
	}
	if strings.Contains(pathStr, "{") || strings.Contains(pathStr, "}") {
		return preparedHTTPRequest{}, fmt.Errorf("missing path parameter in %s.%s", ig.Name, ep.Name)
	}

	baseU, err := url.Parse(ig.BaseURL)
	if err != nil {
		return preparedHTTPRequest{}, err
	}
	fullURL := ig.BaseURL + "/" + strings.TrimLeft(pathStr, "/")
	if len(query) > 0 {
		fullURL += "?" + query.Encode()
	}
	targetU, err := url.Parse(fullURL)
	if err != nil || !strings.EqualFold(targetU.Scheme, baseU.Scheme) || !strings.EqualFold(targetU.Host, baseU.Host) {
		return preparedHTTPRequest{}, fmt.Errorf("resolved URL escapes integration base origin for %s.%s", ig.Name, ep.Name)
	}

	out := preparedHTTPRequest{
		method:  method,
		fullURL: fullURL,
		bodyMap: bodyMap,
	}
	if ig.AuthEnv != "" {
		token := strings.TrimSpace(os.Getenv(ig.AuthEnv))
		if token == "" {
			return preparedHTTPRequest{}, fmt.Errorf("integration %q is missing server secret env %s", ig.Name, ig.AuthEnv)
		}
		if len(token) >= 6 {
			out.secrets = append(out.secrets, token)
		}
		header := ig.AuthHeader
		if header == "" {
			header = "Authorization"
		}
		prefix := ig.AuthPrefix
		if prefix == "" && strings.EqualFold(header, "Authorization") {
			prefix = "Bearer "
		}
		out.authHeader = header
		out.authValue = prefix + token
	}
	return out, nil
}

// CallHTTP invokes one configured REST endpoint on an HTTP integration with server-held auth.
func (r *Registry) CallHTTP(ctx context.Context, name, endpoint string, params map[string]any) (string, error) {
	snapGen, ig, ep, _, err := r.HTTPConfirmationCheckSnapshot(name, endpoint)
	if err != nil {
		return "", err
	}
	return r.CallHTTPSnapshot(ctx, snapGen, ig, ep, params)
}

// CallHTTPSnapshot executes an already-validated HTTP endpoint snapshot ONLY if the live
// catalog generation still matches expectedGen.
func (r *Registry) CallHTTPSnapshot(ctx context.Context, expectedGen uint64, ig IntegrationConfig, ep HTTPEndpointConfig, params map[string]any) (string, error) {
	out, short, err := r.callHTTPLimited(ctx, expectedGen, ig, ep, params, maxHTTPRespBytes)
	if short {
		out += "\n…(truncated at 64 KB)"
	}
	return out, err
}

func (r *Registry) callHTTPLimited(ctx context.Context, expectedGen uint64, ig IntegrationConfig, ep HTTPEndpointConfig, params map[string]any, limit int) (string, bool, error) {
	if cur := r.cat.Load(); cur == nil || cur.gen != expectedGen {
		return "", false, errors.New("integration catalog changed since validation/approval; retry with the updated configuration")
	}
	prep, err := r.prepareHTTPRequest(ig, ep, params)
	if err != nil {
		return "", false, err
	}
	var bodyBytes []byte
	if len(prep.bodyMap) > 0 && prep.method != http.MethodGet {
		b, err := json.Marshal(prep.bodyMap)
		if err != nil {
			return "", false, err
		}
		bodyBytes = b
	}
	timeout := time.Duration(ig.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = defaultHTTPTimeout
	}
	attempts := 1
	if ig.OAuth != nil {
		attempts = 2
	}
	for attempt := 0; attempt < attempts; attempt++ {
		secrets := append([]string(nil), prep.secrets...)
		authHeader, authVal := prep.authHeader, prep.authValue
		if ig.OAuth != nil {
			tok, osecs, oerr := r.oauthAccessToken(ctx, ig, attempt == 1)
			if oerr != nil {
				return "", false, oerr
			}
			secrets = append(secrets, osecs...)
			authHeader = ig.AuthHeader
			if authHeader == "" {
				authHeader = "Authorization"
			}
			prefix := ig.AuthPrefix
			if prefix == "" && strings.EqualFold(authHeader, "Authorization") {
				prefix = "Bearer "
			}
			authVal = prefix + tok
		}
		var bodyReader io.Reader
		if len(bodyBytes) > 0 {
			bodyReader = bytes.NewReader(bodyBytes)
		}
		reqCtx, cancel := context.WithTimeout(ctx, timeout)
		req, err := http.NewRequestWithContext(reqCtx, prep.method, prep.fullURL, bodyReader)
		if err != nil {
			cancel()
			return "", false, err
		}
		if len(bodyBytes) > 0 {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Accept", "application/json, text/plain, */*")
		if authHeader != "" {
			req.Header.Set(authHeader, authVal)
		}
		// Recheck catalog generation immediately before network dispatch.
		if cur := r.cat.Load(); cur == nil || cur.gen != expectedGen {
			cancel()
			return "", false, errors.New("integration catalog changed since validation/approval; retry with the updated configuration")
		}

		client := r.httpClient
		if prep.method != http.MethodGet || ig.OAuth != nil {
			client = r.noRedirectHTTPClient
		}
		resp, err := client.Do(req)
		if err != nil {
			cancel()
			// Sanitize *url.Error URLs so malformed redirect targets or signed query strings never leak.
			var uerr *url.Error
			if errors.As(err, &uerr) && uerr.Err != nil {
				return "", false, fmt.Errorf("%s request failed: %s", ig.Name, redactSecrets(uerr.Err.Error(), secrets))
			}
			return "", false, fmt.Errorf("%s request failed: %s", ig.Name, redactSecrets(err.Error(), secrets))
		}
		readLimit := limit
		if resp.StatusCode >= 300 {
			readLimit = maxHTTPRespBytes
		}
		raw, rerr := io.ReadAll(io.LimitReader(resp.Body, int64(readLimit)+1))
		resp.Body.Close()
		cancel()
		if rerr != nil {
			return "", false, rerr
		}
		if attempt == 0 && resp.StatusCode == http.StatusUnauthorized && ig.OAuth != nil {
			continue
		}
		truncated := len(raw) > readLimit
		if truncated {
			raw = raw[:readLimit]
		}
		text := redactSecrets(strings.TrimSpace(string(raw)), secrets)
		if resp.StatusCode >= 300 {
			errBody := text
			if resp.StatusCode < 400 {
				// Omit raw Location header so signed URLs / query tokens never leak into history.
				errBody = "unexpected redirect response (redirects disabled)"
			}
			return "", false, fmt.Errorf("%s HTTP %d: %s", ig.Name, resp.StatusCode, errBody)
		}
		if text == "" {
			return fmt.Sprintf("HTTP %d (empty body)", resp.StatusCode), truncated, nil
		}
		return text, truncated, nil
	}
	return "", false, fmt.Errorf("%s request failed", ig.Name)
}

// SystemPromptCatalog formats a compact summary of enabled integrations and skills for the LLM.
func (r *Registry) SystemPromptCatalog() string {
	var b strings.Builder
	catalog := r.cat.Load()
	if catalog == nil {
		return ""
	}
	statuses := r.statuses(catalog)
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
			if st.AuthSupported {
				if st.Connected {
					fmt.Fprintf(&b, " (signed in as %s)", st.Account)
				} else {
					fmt.Fprintf(&b, " — NOT CONNECTED for this user yet; do not run it until they tap Skills → %s → Connect to sign in with their own account", st.Label)
				}
			}
			if st.HasSkill && (!st.AuthSupported || st.Connected) {
				if refs := catalog.skills.ReferenceFiles(st.Name); len(refs) > 0 {
					fmt.Fprintf(&b, " (first print full dxh.read_skill(%q); %d reference docs available)", st.Name, len(refs))
				} else {
					fmt.Fprintf(&b, " (first print full dxh.read_skill(%q))", st.Name)
				}
			}
			if len(st.Subcommands) > 0 && (!st.AuthSupported || st.Connected) {
				ig := catalog.byName[st.Name]
				if ig.Type == "mcp" {
					writeWorkMCPOperations(&b, ig, r.effectiveMCPTools(ig))
				} else {
					writeWorkOperations(&b, ig)
				}
			}
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
	}
	// Standalone skills not already listed under an integration.
	var standalone []SkillSummary
	for _, sk := range catalog.skills.Summaries() {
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
			fmt.Fprintf(&b, " (read dxh.read_skill(%q))\n", sk.Name)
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
