package work

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	maxAdminSetupScriptBytes  = 64 << 10
	maxAdminSetupOutputBytes  = 32 << 10
	defaultAdminSetupTimeout  = 120 * time.Second
	adminStoreSchemaVersion   = 1
	adminAccessRequiredErrMsg = "admin access required"
)

// AdminIntegrationInput is the payload accepted from the bootstrap admin UI to install or update
// a server-wide integration or skill. SetupScript is stored exclusively in admin-only
// managed_integrations.json (never on IntegrationConfig, never sent to non-admins, and never
// exposed to the LLM). When RunSetup is nil, a non-empty SetupScript executes (backwards
// compatible); when explicitly false, SetupScript is saved without executing.
type AdminIntegrationInput struct {
	Integration       IntegrationConfig `json:"integration"`
	SetupScript       string            `json:"setup_script,omitempty"`
	RunSetup          *bool             `json:"run_setup,omitempty"`
	OAuthClientID     string            `json:"-"`
	OAuthClientSecret string            `json:"-"`
}

// AdminIntegrationRecord pairs an effective IntegrationConfig with its provenance and admin-only
// saved setup script for Admin UI display.
type AdminIntegrationRecord struct {
	Config      IntegrationConfig `json:"config"`
	Managed     bool              `json:"managed,omitempty"`
	Base        bool              `json:"base,omitempty"`
	SetupScript string            `json:"setup_script,omitempty"`
}

// AdminSetupResult summarizes one completed SaveAndInstall run.
type AdminSetupResult struct {
	Integration  IntegrationConfig `json:"integration"`
	ScriptRan    bool              `json:"script_ran,omitempty"`
	ScriptOutput string            `json:"script_output,omitempty"`
}

type adminStoreFile struct {
	Version      int                 `json:"version"`
	Integrations []IntegrationConfig `json:"integrations,omitempty"`
	RemovedBase  []string            `json:"removed_base,omitempty"`
	SetupScripts map[string]string   `json:"setup_scripts,omitempty"`
}

type adminAuditRecord struct {
	Timestamp     string `json:"ts"`
	ActorUserID   string `json:"actor_user_id,omitempty"`
	ActorEmail    string `json:"actor_email,omitempty"`
	Action        string `json:"action"` // "save_integration" | "delete_integration"
	Integration   string `json:"integration"`
	ScriptSHA256  string `json:"script_sha256,omitempty"`
	ScriptRan     bool   `json:"script_ran,omitempty"`
	OK            bool   `json:"ok"`
	Error         string `json:"error,omitempty"`
	OutputExcerpt string `json:"output_excerpt,omitempty"`
}

// AdminManager manages bootstrap-admin authorization, one-time setup script execution, persistent
// managed_integrations.json storage (separate from startup work.json), and append-only audit logs.
type AdminManager struct {
	baseCfg       Config
	setupTimeout  time.Duration
	detectDraftFn func(ctx context.Context, prompt string) (string, error) // optional test hook for DetectFromScript

	opMu sync.Mutex // single-flight lock: at most one admin setup/delete runs at a time

	mu            sync.RWMutex
	pinnedAdminID string
	store         adminStoreFile
	storeGen      uint64
}

// NewAdminManager initializes the admin manager from baseCfg, loading any existing
// managed_integrations.json and pinned bootstrap_admin.id from ServerDataDir.
func NewAdminManager(baseCfg Config) (*AdminManager, error) {
	baseCfg.ApplyDefaults()
	m := &AdminManager{
		baseCfg:      baseCfg,
		setupTimeout: defaultAdminSetupTimeout,
		store:        adminStoreFile{Version: adminStoreSchemaVersion},
		storeGen:     1,
	}
	if err := m.loadStore(); err != nil {
		return nil, err
	}
	m.loadPinnedAdmin()
	return m, nil
}

// HasBootstrapAdmin reports whether a bootstrap admin is configured on this work server.
func (m *AdminManager) HasBootstrapAdmin() bool {
	if m == nil {
		return false
	}
	return m.baseCfg.BootstrapAdminUserID != "" || m.baseCfg.BootstrapAdminEmail != ""
}

// IsAdmin checks whether (userID, userEmail) is the configured bootstrap admin.
// Fails closed when no bootstrap admin is configured. When only bootstrap_admin_email is set,
// the first authenticated user matching that email is pinned to <ServerDataDir>/bootstrap_admin.id
// so subsequent checks strictly require that exact user ID.
func (m *AdminManager) IsAdmin(userID, userEmail string) bool {
	if m == nil {
		return false
	}
	uid := strings.TrimSpace(userID)
	email := strings.ToLower(strings.TrimSpace(userEmail))
	if uid == "" {
		return false
	}
	if m.baseCfg.BootstrapAdminUserID != "" {
		return uid == m.baseCfg.BootstrapAdminUserID
	}
	if m.baseCfg.BootstrapAdminEmail == "" {
		return false
	}
	m.mu.RLock()
	pinned := m.pinnedAdminID
	m.mu.RUnlock()
	if pinned != "" {
		return uid == pinned
	}
	if email == "" || email != m.baseCfg.BootstrapAdminEmail {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pinnedAdminID != "" {
		return uid == m.pinnedAdminID
	}
	if err := m.persistPinnedAdminLocked(uid); err != nil {
		return false
	}
	m.pinnedAdminID = uid
	return true
}

func (m *AdminManager) loadPinnedAdmin() {
	if m.baseCfg.BootstrapAdminUserID != "" || m.baseCfg.BootstrapAdminEmail == "" {
		return
	}
	raw, err := os.ReadFile(m.baseCfg.AdminPinPath())
	if err != nil {
		return
	}
	if id := strings.TrimSpace(string(raw)); id != "" {
		m.pinnedAdminID = id
	}
}

func (m *AdminManager) persistPinnedAdminLocked(uid string) error {
	dir := filepath.Dir(m.baseCfg.AdminPinPath())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return writeFileAtomic(m.baseCfg.AdminPinPath(), []byte(uid+"\n"), 0o600)
}

func (m *AdminManager) loadStore() error {
	raw, err := os.ReadFile(m.baseCfg.AdminStorePath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read managed integrations: %w", err)
	}
	if len(bytesTrimSpace(raw)) == 0 {
		return nil
	}
	var sf adminStoreFile
	if err := json.Unmarshal(raw, &sf); err != nil {
		return fmt.Errorf("parse managed integrations: %w", err)
	}
	if sf.Version == 0 {
		sf.Version = adminStoreSchemaVersion
	}
	seen := make(map[string]bool, len(sf.Integrations))
	valid := make([]IntegrationConfig, 0, len(sf.Integrations))
	for i := range sf.Integrations {
		NormalizeIntegration(m.baseCfg.ManagedSkillsDir(), &sf.Integrations[i])
		if err := ValidateIntegration(sf.Integrations[i]); err != nil {
			return fmt.Errorf("invalid managed integration %q: %w", sf.Integrations[i].Name, err)
		}
		if seen[sf.Integrations[i].Name] {
			continue
		}
		seen[sf.Integrations[i].Name] = true
		valid = append(valid, sf.Integrations[i])
	}
	sf.Integrations = valid
	var cleanRemoved []string
	remSeen := make(map[string]bool, len(sf.RemovedBase))
	for _, r := range sf.RemovedBase {
		name := strings.ToLower(strings.TrimSpace(r))
		if name != "" && !remSeen[name] && !seen[name] {
			remSeen[name] = true
			cleanRemoved = append(cleanRemoved, name)
		}
	}
	sf.RemovedBase = cleanRemoved
	if len(sf.SetupScripts) > 0 {
		cleanScripts := make(map[string]string, len(sf.SetupScripts))
		for rawName, rawScript := range sf.SetupScripts {
			name := strings.ToLower(strings.TrimSpace(rawName))
			script := strings.TrimSpace(rawScript)
			if name == "" || script == "" || !integrationNameRe.MatchString(name) || remSeen[name] {
				continue
			}
			if len(script) > maxAdminSetupScriptBytes || strings.ContainsRune(script, '\x00') {
				continue
			}
			cleanScripts[name] = script
		}
		if len(cleanScripts) > 0 {
			sf.SetupScripts = cleanScripts
		} else {
			sf.SetupScripts = nil
		}
	}
	m.store = sf
	return nil
}

func bytesTrimSpace(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

// EffectiveConfig returns a copy of baseCfg merged with managed_integrations.json overrides.
func (m *AdminManager) EffectiveConfig() Config {
	cfg, _ := m.EffectiveConfigVersioned()
	return cfg
}

// EffectiveConfigVersioned atomically returns the effective merged Config along with its
// monotonic store generation so overlapping catalog reloads never regress.
func (m *AdminManager) EffectiveConfigVersioned() (Config, uint64) {
	cfg := m.baseCfg
	cfg.SkillsDirs = append([]string(nil), m.baseCfg.SkillsDirs...)
	cfg.DefaultProjects = append([]string(nil), m.baseCfg.DefaultProjects...)
	cfg.Models = append([]ModelSpec(nil), m.baseCfg.Models...)
	if m == nil {
		cfg.Integrations = cloneIntegrations(m.baseCfg.Integrations)
		return cfg, 0
	}
	m.mu.RLock()
	gen := m.storeGen
	records := m.effectiveRecordsLocked()
	m.mu.RUnlock()
	cfg.Integrations = make([]IntegrationConfig, len(records))
	for i, rec := range records {
		cfg.Integrations[i] = cloneIntegration(rec.Config)
	}
	return cfg, gen
}

// EffectiveRecords returns all active integrations in deterministic display order with provenance.
func (m *AdminManager) EffectiveRecords() []AdminIntegrationRecord {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.effectiveRecordsLocked()
}

func (m *AdminManager) effectiveRecordsLocked() []AdminIntegrationRecord {

	removed := make(map[string]bool, len(m.store.RemovedBase))
	for _, name := range m.store.RemovedBase {
		removed[name] = true
	}
	managedByName := make(map[string]IntegrationConfig, len(m.store.Integrations))
	for _, ig := range m.store.Integrations {
		managedByName[ig.Name] = ig
	}
	baseByName := make(map[string]bool, len(m.baseCfg.Integrations))
	out := make([]AdminIntegrationRecord, 0, len(m.baseCfg.Integrations)+len(m.store.Integrations))
	emitted := make(map[string]bool)

	for _, baseIg := range m.baseCfg.Integrations {
		baseByName[baseIg.Name] = true
		if removed[baseIg.Name] {
			continue
		}
		if override, ok := managedByName[baseIg.Name]; ok {
			out = append(out, AdminIntegrationRecord{
				Config:      cloneIntegration(override),
				Managed:     true,
				Base:        true,
				SetupScript: m.store.SetupScripts[baseIg.Name],
			})
		} else {
			out = append(out, AdminIntegrationRecord{
				Config:      cloneIntegration(baseIg),
				Managed:     false,
				Base:        true,
				SetupScript: m.store.SetupScripts[baseIg.Name],
			})
		}
		emitted[baseIg.Name] = true
	}
	for _, mg := range m.store.Integrations {
		if emitted[mg.Name] {
			continue
		}
		out = append(out, AdminIntegrationRecord{
			Config:      cloneIntegration(mg),
			Managed:     true,
			Base:        baseByName[mg.Name],
			SetupScript: m.store.SetupScripts[mg.Name],
		})
	}
	return out
}

// SaveAndInstall validates an integration, optionally runs a one-time setup script under clean
// scrubbed-env hygiene, verifies the resulting CLI/skill exists, and atomically persists it.
// On any failure, nothing is persisted or published.
func (m *AdminManager) SaveAndInstall(ctx context.Context, actorID, actorEmail string, in AdminIntegrationInput) (AdminSetupResult, error) {
	if !m.IsAdmin(actorID, actorEmail) {
		return AdminSetupResult{}, errors.New(adminAccessRequiredErrMsg)
	}
	if !m.opMu.TryLock() {
		return AdminSetupResult{}, errors.New("another skill setup is already running; please wait for it to finish")
	}
	defer m.opMu.Unlock()

	script := strings.TrimSpace(in.SetupScript)
	if len(script) > maxAdminSetupScriptBytes {
		return AdminSetupResult{}, fmt.Errorf("setup script exceeds %d KB limit", maxAdminSetupScriptBytes>>10)
	}
	if strings.ContainsRune(script, '\x00') {
		return AdminSetupResult{}, errors.New("setup script contains invalid NUL byte")
	}
	scriptHash := ""
	if script != "" {
		sum := sha256.Sum256([]byte(script))
		scriptHash = hex.EncodeToString(sum[:])
	}

	ig := cloneIntegration(in.Integration)
	NormalizeIntegration(m.baseCfg.ManagedSkillsDir(), &ig)
	if err := ValidateIntegration(ig); err != nil {
		m.appendAudit(adminAuditRecord{
			ActorUserID:  actorID,
			ActorEmail:   actorEmail,
			Action:       "save_integration",
			Integration:  ig.Name,
			ScriptSHA256: scriptHash,
			OK:           false,
			Error:        err.Error(),
		})
		return AdminSetupResult{}, err
	}

	if ig.OAuth != nil && (strings.TrimSpace(in.OAuthClientID) != "" || strings.TrimSpace(in.OAuthClientSecret) != "") {
		secretKey := ig.OAuth.Provider
		if secretKey == "" {
			secretKey = ig.Name
		}
		if err := saveStoredOAuthClient(m.baseCfg.serverRootDataDir(), secretKey, in.OAuthClientID, in.OAuthClientSecret); err != nil {
			return AdminSetupResult{}, fmt.Errorf("save OAuth credentials: %w", err)
		}
	}
	if ig.Type == "http" && ig.OAuth != nil {
		probe := NewRegistry(m.baseCfg)
		_, _, _, _, credErr := probe.resolveOAuthClientCredentials(ig.Name, ig.OAuth)
		probe.Close()
		if credErr != nil {
			return AdminSetupResult{}, credErr
		}
	}

	if err := os.MkdirAll(m.baseCfg.ManagedBinDir(), 0o755); err != nil {
		return AdminSetupResult{}, fmt.Errorf("create managed bin dir: %w", err)
	}
	if err := os.MkdirAll(m.baseCfg.ManagedSkillsDir(), 0o755); err != nil {
		return AdminSetupResult{}, fmt.Errorf("create managed skills dir: %w", err)
	}

	res := AdminSetupResult{Integration: ig}
	shouldRun := script != "" && (in.RunSetup == nil || *in.RunSetup)
	if shouldRun {
		res.ScriptRan = true
		out, err := m.runSetupScript(ctx, script)
		res.ScriptOutput = out
		if err != nil {
			m.appendAudit(adminAuditRecord{
				ActorUserID:   actorID,
				ActorEmail:    actorEmail,
				Action:        "save_integration",
				Integration:   ig.Name,
				ScriptSHA256:  scriptHash,
				ScriptRan:     true,
				OK:            false,
				Error:         err.Error(),
				OutputExcerpt: excerptAudit(out),
			})
			return res, err
		}
	}

	// Auto-discover a managed skill placed at $DXH_WORK_SKILL_DIR/<name>/SKILL.md when none was specified.
	if ig.Skill == "" {
		cand := filepath.Join(m.baseCfg.ManagedSkillsDir(), ig.Name, "SKILL.md")
		if st, err := os.Stat(cand); err == nil && st.Mode().IsRegular() {
			ig.Skill = cand
		}
	}

	// Verify the installed artifact BEFORE publishing anything.
	if err := m.verifyIntegrationInstalled(ig); err != nil {
		m.appendAudit(adminAuditRecord{
			ActorUserID:   actorID,
			ActorEmail:    actorEmail,
			Action:        "save_integration",
			Integration:   ig.Name,
			ScriptSHA256:  scriptHash,
			ScriptRan:     res.ScriptRan,
			OK:            false,
			Error:         err.Error(),
			OutputExcerpt: excerptAudit(res.ScriptOutput),
		})
		return res, err
	}

	if err := m.persistUpsert(ig, script); err != nil {
		m.appendAudit(adminAuditRecord{
			ActorUserID:   actorID,
			ActorEmail:    actorEmail,
			Action:        "save_integration",
			Integration:   ig.Name,
			ScriptSHA256:  scriptHash,
			ScriptRan:     res.ScriptRan,
			OK:            false,
			Error:         err.Error(),
			OutputExcerpt: excerptAudit(res.ScriptOutput),
		})
		return res, err
	}
	res.Integration = ig
	m.appendAudit(adminAuditRecord{
		ActorUserID:   actorID,
		ActorEmail:    actorEmail,
		Action:        "save_integration",
		Integration:   ig.Name,
		ScriptSHA256:  scriptHash,
		ScriptRan:     res.ScriptRan,
		OK:            true,
		OutputExcerpt: excerptAudit(res.ScriptOutput),
	})
	return res, nil
}

// DeleteIntegration removes a configured integration (either UI-managed or hiding a work.json base
// entry via RemovedBase) without touching startup work.json.
func (m *AdminManager) DeleteIntegration(actorID, actorEmail, rawName string) error {
	if !m.IsAdmin(actorID, actorEmail) {
		return errors.New(adminAccessRequiredErrMsg)
	}
	if !m.opMu.TryLock() {
		return errors.New("another skill setup is already running; please wait for it to finish")
	}
	defer m.opMu.Unlock()

	name := strings.ToLower(strings.TrimSpace(rawName))
	if !integrationNameRe.MatchString(name) {
		return fmt.Errorf("invalid integration name %q", rawName)
	}
	if err := m.persistDelete(name); err != nil {
		m.appendAudit(adminAuditRecord{
			ActorUserID: actorID,
			ActorEmail:  actorEmail,
			Action:      "delete_integration",
			Integration: name,
			OK:          false,
			Error:       err.Error(),
		})
		return err
	}
	m.appendAudit(adminAuditRecord{
		ActorUserID: actorID,
		ActorEmail:  actorEmail,
		Action:      "delete_integration",
		Integration: name,
		OK:          true,
	})
	return nil
}

func (m *AdminManager) verifyIntegrationInstalled(ig IntegrationConfig) error {
	switch ig.Type {
	case "cli":
		if _, err := lookPathWithManagedBin(m.baseCfg.ManagedBinDir(), ig.Command); err != nil {
			return fmt.Errorf("command %q was not found after setup (install it into $DXH_WORK_BIN_DIR or PATH)", ig.Command)
		}
	case "skill":
		if !skillTargetExists(ig.Skill) {
			return fmt.Errorf("skill file %q was not found", ig.Skill)
		}
	}
	if ig.Skill != "" && !skillTargetExists(ig.Skill) {
		return fmt.Errorf("skill file %q was not found", ig.Skill)
	}
	return nil
}

func skillTargetExists(path string) bool {
	p := strings.TrimSpace(path)
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	if err != nil {
		return false
	}
	if st.IsDir() {
		st, err = os.Stat(filepath.Join(p, "SKILL.md"))
		return err == nil && st.Mode().IsRegular()
	}
	return st.Mode().IsRegular()
}

func (m *AdminManager) runSetupScript(ctx context.Context, script string) (string, error) {
	timeout := m.setupTimeout
	if timeout <= 0 {
		timeout = defaultAdminSetupTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	tmpDir, err := os.MkdirTemp("", "dxh-work-setup-*")
	if err != nil {
		return "", fmt.Errorf("create setup temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Dir = tmpDir
	cmd.Env = m.buildScrubbedSetupEnv(tmpDir)
	setAdminSetupProcGroup(cmd)

	var out limitedBuf
	out.limit = maxAdminSetupOutputBytes
	cmd.Stdout = &out
	cmd.Stderr = &out

	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("start setup script: %w", err)
	}

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	var waitErr error
	timedOut := false
	select {
	case waitErr = <-waitCh:
	case <-runCtx.Done():
		timedOut = runCtx.Err() == context.DeadlineExceeded
		killAdminSetupProcGroup(cmd)
		waitErr = <-waitCh
	}

	text := strings.TrimSpace(out.String())
	if out.truncated {
		text += "\n…(output truncated at 32 KB)"
	}
	if timedOut {
		return text, fmt.Errorf("setup script timed out after %s", timeout.Round(time.Second))
	}
	if runCtx.Err() != nil {
		return text, fmt.Errorf("setup script cancelled: %w", runCtx.Err())
	}
	if waitErr != nil {
		return text, fmt.Errorf("setup script failed: %w", waitErr)
	}
	return text, nil
}

// buildScrubbedSetupEnv constructs a minimal allowlisted environment for admin setup scripts
// so server secrets (LLM_API_KEY, DXH_WORK_*, *_TOKEN, *_SECRET, etc.) are never exposed.
func (m *AdminManager) buildScrubbedSetupEnv(tmpDir string) []string {
	managedBin := m.baseCfg.ManagedBinDir()
	managedSkills := m.baseCfg.ManagedSkillsDir()
	env := []string{
		"PATH=" + prependPathEnv(managedBin, os.Getenv("PATH")),
		"TERM=dumb",
		"TMPDIR=" + tmpDir,
		"DXH_WORK_BIN_DIR=" + managedBin,
		"DXH_WORK_SKILL_DIR=" + managedSkills,
		"MARKFILE_BIN_DIR=" + managedBin,
		"MARKFILE_SKILL_DIR=" + filepath.Join(managedSkills, "markfile"),
		"BINDIR=" + managedBin,
		"PREFIX=" + m.baseCfg.serverRootDataDir(),
	}
	allowKeys := []string{
		"HOME", "USER", "LOGNAME", "SHELL",
		"LANG", "LC_ALL", "LC_CTYPE", "TZ",
		"SSL_CERT_FILE", "SSL_CERT_DIR",
		"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY",
		"http_proxy", "https_proxy", "no_proxy",
	}
	for _, k := range allowKeys {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func cloneSetupScripts(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func (m *AdminManager) persistUpsert(ig IntegrationConfig, setupScript string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	next := adminStoreFile{
		Version:      adminStoreSchemaVersion,
		Integrations: cloneIntegrations(m.store.Integrations),
		RemovedBase:  append([]string(nil), m.store.RemovedBase...),
		SetupScripts: cloneSetupScripts(m.store.SetupScripts),
	}
	next.RemovedBase = slices.DeleteFunc(next.RemovedBase, func(s string) bool { return s == ig.Name })
	replaced := false
	for i := range next.Integrations {
		if next.Integrations[i].Name == ig.Name {
			next.Integrations[i] = cloneIntegration(ig)
			replaced = true
			break
		}
	}
	if !replaced {
		next.Integrations = append(next.Integrations, cloneIntegration(ig))
	}
	if setupScript != "" {
		if next.SetupScripts == nil {
			next.SetupScripts = make(map[string]string)
		}
		next.SetupScripts[ig.Name] = setupScript
	} else if next.SetupScripts != nil {
		delete(next.SetupScripts, ig.Name)
		if len(next.SetupScripts) == 0 {
			next.SetupScripts = nil
		}
	}
	if err := m.writeStoreLocked(next); err != nil {
		return err
	}
	m.store = next
	m.storeGen++
	return nil
}

func (m *AdminManager) persistDelete(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	inBase := false
	for _, b := range m.baseCfg.Integrations {
		if b.Name == name {
			inBase = true
			break
		}
	}
	inManaged := false
	for _, mg := range m.store.Integrations {
		if mg.Name == name {
			inManaged = true
			break
		}
	}
	alreadyRemoved := slices.Contains(m.store.RemovedBase, name)
	if (!inBase || alreadyRemoved) && !inManaged {
		return fmt.Errorf("integration %q not found", name)
	}

	next := adminStoreFile{
		Version:      adminStoreSchemaVersion,
		Integrations: slices.DeleteFunc(cloneIntegrations(m.store.Integrations), func(ig IntegrationConfig) bool { return ig.Name == name }),
		RemovedBase:  append([]string(nil), m.store.RemovedBase...),
		SetupScripts: cloneSetupScripts(m.store.SetupScripts),
	}
	if next.SetupScripts != nil {
		delete(next.SetupScripts, name)
		if len(next.SetupScripts) == 0 {
			next.SetupScripts = nil
		}
	}
	if inBase && !slices.Contains(next.RemovedBase, name) {
		next.RemovedBase = append(next.RemovedBase, name)
	}
	if err := m.writeStoreLocked(next); err != nil {
		return err
	}
	m.store = next
	m.storeGen++
	return nil
}

func (m *AdminManager) writeStoreLocked(sf adminStoreFile) error {
	raw, err := json.MarshalIndent(sf, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	path := m.baseCfg.AdminStorePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create admin store dir: %w", err)
	}
	return writeFileAtomic(path, raw, 0o600)
}

func (m *AdminManager) appendAudit(rec adminAuditRecord) {
	rec.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	line, err := json.Marshal(rec)
	if err != nil {
		return
	}
	line = append(line, '\n')
	path := m.baseCfg.AdminAuditPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(line)
	_ = f.Close()
}

func excerptAudit(out string) string {
	s := strings.TrimSpace(out)
	if len(s) <= 512 {
		return s
	}
	return s[:512] + "…"
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	var randBuf [8]byte
	_, _ = rand.Read(randBuf[:])
	tmp := base + ".tmp." + hex.EncodeToString(randBuf[:])
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr != nil {
		_ = root.Remove(tmp)
		return werr
	}
	if cerr != nil {
		_ = root.Remove(tmp)
		return cerr
	}
	if err := root.Rename(tmp, base); err != nil {
		_ = root.Remove(tmp)
		return err
	}
	return nil
}
