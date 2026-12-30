package work

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	maxDetectManifestBytes = 64 << 10
	maxDetectSkillBytes    = 16 << 10
	maxDetectHelpBytes     = 12 << 10
	detectHelpTimeout      = 8 * time.Second
)

// AdminDetectResult holds a drafted IntegrationConfig produced by running an admin-supplied
// install script (e.g. `curl ... | sh`) and inspecting the resulting CLI binary and/or SKILL.md.
// Nothing is persisted or published until the admin explicitly saves/publishes the reviewed draft.
type AdminDetectResult struct {
	Integration  IntegrationConfig `json:"integration"`
	Source       string            `json:"source"` // "manifest" | "skill" | "llm" | "heuristic"
	Summary      string            `json:"summary"`
	ScriptOutput string            `json:"script_output,omitempty"`
}

type dirFileStamp struct {
	size    int64
	modNano int64
}

type detectedSkillInfo struct {
	dirName   string
	skillPath string
	skillDir  string
	changed   bool
}

type detectedBinInfo struct {
	name    string
	path    string
	changed bool
}

// DetectFromScript executes an admin-supplied setup script in the clean scrubbed environment,
// inspects newly installed (or updated) CLI binaries and SKILL.md files under the managed
// bin/skill directories, and returns a validated draft IntegrationConfig for admin review.
// It NEVER persists or publishes anything to users.
func (m *AdminManager) DetectFromScript(ctx context.Context, actorID, actorEmail, rawScript string) (AdminDetectResult, error) {
	if !m.IsAdmin(actorID, actorEmail) {
		return AdminDetectResult{}, errors.New(adminAccessRequiredErrMsg)
	}
	if !m.opMu.TryLock() {
		return AdminDetectResult{}, errors.New("another skill setup is already running; please wait for it to finish")
	}
	defer m.opMu.Unlock()

	script := strings.TrimSpace(rawScript)
	if script == "" {
		return AdminDetectResult{}, errors.New("enter an install command (e.g. curl -fsSL … | sh)")
	}
	if len(script) > maxAdminSetupScriptBytes {
		return AdminDetectResult{}, fmt.Errorf("setup script exceeds %d KB limit", maxAdminSetupScriptBytes>>10)
	}
	if strings.ContainsRune(script, '\x00') {
		return AdminDetectResult{}, errors.New("setup script contains invalid NUL byte")
	}
	sum := sha256.Sum256([]byte(script))
	scriptHash := hex.EncodeToString(sum[:])

	binDir := m.baseCfg.ManagedBinDir()
	skillDir := m.baseCfg.ManagedSkillsDir()
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return AdminDetectResult{}, fmt.Errorf("create managed bin dir: %w", err)
	}
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		return AdminDetectResult{}, fmt.Errorf("create managed skills dir: %w", err)
	}

	beforeBins := snapshotManagedBins(binDir)
	beforeSkills := snapshotManagedSkills(skillDir)

	out, err := m.runSetupScript(ctx, script)
	if err != nil {
		m.appendAudit(adminAuditRecord{
			ActorUserID:   actorID,
			ActorEmail:    actorEmail,
			Action:        "detect_skill",
			ScriptSHA256:  scriptHash,
			ScriptRan:     true,
			OK:            false,
			Error:         err.Error(),
			OutputExcerpt: excerptAudit(out),
		})
		return AdminDetectResult{ScriptOutput: out}, err
	}

	bins := diffManagedBins(binDir, beforeBins)
	skills := diffManagedSkills(skillDir, beforeSkills)
	chosenBin, chosenSkill := pickDetectedArtifacts(bins, skills, script, out)
	if chosenBin == nil && chosenSkill == nil {
		err := errors.New("setup succeeded, but no new CLI binary or SKILL.md was found in $DXH_WORK_BIN_DIR or $DXH_WORK_SKILL_DIR")
		m.appendAudit(adminAuditRecord{
			ActorUserID:   actorID,
			ActorEmail:    actorEmail,
			Action:        "detect_skill",
			ScriptSHA256:  scriptHash,
			ScriptRan:     true,
			OK:            false,
			Error:         err.Error(),
			OutputExcerpt: excerptAudit(out),
		})
		return AdminDetectResult{ScriptOutput: out}, err
	}

	// Priority 1: deterministic manifest shipped inside the installed skill folder (dxh.json / dxh-skill.json).
	if chosenSkill != nil {
		if manifestIg, ok, merr := loadSkillManifest(chosenSkill.skillDir); ok {
			if merr == nil {
				if manifestIg.Skill == "" {
					manifestIg.Skill = chosenSkill.skillPath
				}
				if manifestIg.Type == "cli" && manifestIg.Command == "" && chosenBin != nil {
					manifestIg.Command = chosenBin.name
				}
				NormalizeIntegration(skillDir, &manifestIg)
				if verr := ValidateIntegration(manifestIg); verr == nil {
					res := AdminDetectResult{
						Integration:  manifestIg,
						Source:       "manifest",
						Summary:      fmt.Sprintf("Loaded %s from skill manifest — review actions and publish.", manifestIg.Label),
						ScriptOutput: out,
					}
					m.appendAudit(adminAuditRecord{
						ActorUserID:   actorID,
						ActorEmail:    actorEmail,
						Action:        "detect_skill",
						Integration:   manifestIg.Name,
						ScriptSHA256:  scriptHash,
						ScriptRan:     true,
						OK:            true,
						OutputExcerpt: excerptAudit(out),
					})
					return res, nil
				}
			}
		}
	}

	// Priority 2: pure SKILL.md guide (no CLI binary detected).
	if chosenBin == nil && chosenSkill != nil {
		ig := draftPureSkillConfig(chosenSkill, skillDir)
		res := AdminDetectResult{
			Integration:  ig,
			Source:       "skill",
			Summary:      fmt.Sprintf("Detected guide %q (%s) — review and publish.", ig.Label, filepath.Base(chosenSkill.skillDir)),
			ScriptOutput: out,
		}
		m.appendAudit(adminAuditRecord{
			ActorUserID:   actorID,
			ActorEmail:    actorEmail,
			Action:        "detect_skill",
			Integration:   ig.Name,
			ScriptSHA256:  scriptHash,
			ScriptRan:     true,
			OK:            true,
			OutputExcerpt: excerptAudit(out),
		})
		return res, nil
	}

	// Priority 3: CLI binary detected (with optional SKILL.md) -> inspect --help + SKILL.md and draft via LLM (or heuristic fallback).
	helpOut := m.probeCLIHelp(ctx, chosenBin.path)
	skillText := ""
	var skillRefs []string
	if chosenSkill != nil {
		if raw, rerr := readCapped(chosenSkill.skillPath, maxDetectSkillBytes); rerr == nil {
			skillText = string(raw)
		}
		skillRefs = listSkillReferences(chosenSkill.skillDir)
	}

	ig, source, summary := m.draftCLIConfig(ctx, chosenBin, chosenSkill, skillText, skillRefs, helpOut, out)
	res := AdminDetectResult{
		Integration:  ig,
		Source:       source,
		Summary:      summary,
		ScriptOutput: out,
	}
	m.appendAudit(adminAuditRecord{
		ActorUserID:   actorID,
		ActorEmail:    actorEmail,
		Action:        "detect_skill",
		Integration:   ig.Name,
		ScriptSHA256:  scriptHash,
		ScriptRan:     true,
		OK:            true,
		OutputExcerpt: excerptAudit(out),
	})
	return res, nil
}

func snapshotManagedBins(binDir string) map[string]dirFileStamp {
	out := make(map[string]dirFileStamp)
	entries, err := os.ReadDir(binDir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || e.IsDir() {
			continue
		}
		st, err := os.Stat(filepath.Join(binDir, name))
		if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0o111 == 0 {
			continue
		}
		out[name] = dirFileStamp{size: st.Size(), modNano: st.ModTime().UnixNano()}
	}
	return out
}

func diffManagedBins(binDir string, before map[string]dirFileStamp) []detectedBinInfo {
	entries, err := os.ReadDir(binDir)
	if err != nil {
		return nil
	}
	var out []detectedBinInfo
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || e.IsDir() {
			continue
		}
		full := filepath.Join(binDir, name)
		st, err := os.Stat(full)
		if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0o111 == 0 {
			continue
		}
		prev, existed := before[name]
		changed := !existed || prev.size != st.Size() || prev.modNano != st.ModTime().UnixNano()
		out = append(out, detectedBinInfo{name: name, path: full, changed: changed})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].changed != out[j].changed {
			return out[i].changed
		}
		return out[i].name < out[j].name
	})
	return out
}

func snapshotManagedSkills(skillsDir string) map[string]dirFileStamp {
	out := make(map[string]dirFileStamp)
	entries, err := os.ReadDir(skillsDir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || !e.IsDir() {
			continue
		}
		sf := filepath.Join(skillsDir, name, "SKILL.md")
		st, err := os.Stat(sf)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		out[name] = dirFileStamp{size: st.Size(), modNano: st.ModTime().UnixNano()}
	}
	return out
}

func diffManagedSkills(skillsDir string, before map[string]dirFileStamp) []detectedSkillInfo {
	entries, err := os.ReadDir(skillsDir)
	if err != nil {
		return nil
	}
	var out []detectedSkillInfo
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || !e.IsDir() {
			continue
		}
		dir := filepath.Join(skillsDir, name)
		sf := filepath.Join(dir, "SKILL.md")
		st, err := os.Stat(sf)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		prev, existed := before[name]
		changed := !existed || prev.size != st.Size() || prev.modNano != st.ModTime().UnixNano()
		out = append(out, detectedSkillInfo{dirName: name, skillPath: sf, skillDir: dir, changed: changed})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].changed != out[j].changed {
			return out[i].changed
		}
		return out[i].dirName < out[j].dirName
	})
	return out
}

func pickDetectedArtifacts(bins []detectedBinInfo, skills []detectedSkillInfo, script, output string) (*detectedBinInfo, *detectedSkillInfo) {
	var pickedBin *detectedBinInfo
	var pickedSkill *detectedSkillInfo

	for i := range bins {
		if bins[i].changed {
			pickedBin = &bins[i]
			break
		}
	}
	for i := range skills {
		if skills[i].changed {
			pickedSkill = &skills[i]
			break
		}
	}

	// If one changed, pair it with a same-named counterpart even if the counterpart was already up to date.
	if pickedBin != nil && pickedSkill == nil {
		for i := range skills {
			if strings.EqualFold(skills[i].dirName, pickedBin.name) {
				pickedSkill = &skills[i]
				break
			}
		}
	}
	if pickedSkill != nil && pickedBin == nil {
		for i := range bins {
			if strings.EqualFold(bins[i].name, pickedSkill.dirName) {
				pickedBin = &bins[i]
				break
			}
		}
	}

	// Idempotent re-run fallback: if nothing changed on disk, match names explicitly mentioned in script/output.
	if pickedBin == nil && pickedSkill == nil {
		hay := strings.ToLower(script + "\n" + output)
		bestLen := 0
		for i := range bins {
			n := strings.ToLower(bins[i].name)
			if len(n) >= 2 && len(n) > bestLen && containsWordToken(hay, n) {
				bestLen = len(n)
				pickedBin = &bins[i]
			}
		}
		bestSkillLen := 0
		for i := range skills {
			n := strings.ToLower(skills[i].dirName)
			if pickedBin != nil && n == strings.ToLower(pickedBin.name) {
				pickedSkill = &skills[i]
				break
			}
			if len(n) >= 2 && len(n) > bestSkillLen && containsWordToken(hay, n) {
				bestSkillLen = len(n)
				pickedSkill = &skills[i]
			}
		}
		if pickedSkill != nil && pickedBin == nil {
			for i := range bins {
				if strings.EqualFold(bins[i].name, pickedSkill.dirName) {
					pickedBin = &bins[i]
					break
				}
			}
		}
	}

	return pickedBin, pickedSkill
}

func containsWordToken(haystack, token string) bool {
	if token == "" {
		return false
	}
	re, err := regexp.Compile(`(^|[^a-z0-9_-])` + regexp.QuoteMeta(token) + `([^a-z0-9_-]|$)`)
	if err != nil {
		return strings.Contains(haystack, token)
	}
	return re.FindStringIndex(haystack) != nil
}

func loadSkillManifest(skillDir string) (IntegrationConfig, bool, error) {
	root, err := os.OpenRoot(skillDir)
	if err != nil {
		return IntegrationConfig{}, false, err
	}
	defer root.Close()
	for _, cand := range []string{"dxh.json", "dxh-skill.json"} {
		st, err := root.Lstat(cand)
		if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() || st.Size() > maxDetectManifestBytes {
			continue
		}
		f, err := root.Open(cand)
		if err != nil {
			return IntegrationConfig{}, true, err
		}
		raw, rerr := io.ReadAll(io.LimitReader(f, maxDetectManifestBytes+1))
		_ = f.Close()
		if rerr != nil || len(raw) > maxDetectManifestBytes {
			return IntegrationConfig{}, true, errors.New("skill manifest too large")
		}
		var ig IntegrationConfig
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&ig); err != nil {
			return IntegrationConfig{}, true, err
		}
		return ig, true, nil
	}
	return IntegrationConfig{}, false, nil
}

func sanitizeSkillID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ' || r == '.':
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-_")
	if len(out) > 48 {
		out = out[:48]
	}
	if !integrationNameRe.MatchString(out) {
		return "custom-skill"
	}
	return out
}

func titleCaseLabel(slug string) string {
	parts := strings.FieldsFunc(slug, func(r rune) bool { return r == '-' || r == '_' })
	for i, p := range parts {
		if len(p) > 0 {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	if len(parts) == 0 {
		return slug
	}
	return strings.Join(parts, " ")
}

func draftPureSkillConfig(sk *detectedSkillInfo, managedSkillsDir string) IntegrationConfig {
	name := sk.dirName
	desc := ""
	if raw, err := readCapped(sk.skillPath, maxDetectSkillBytes); err == nil {
		fmName, fmDesc := parseSkillFrontmatter(string(raw))
		if fmName != "" {
			name = fmName
		}
		desc = fmDesc
	}
	id := sanitizeSkillID(name)
	ig := IntegrationConfig{
		Name:        id,
		Label:       titleCaseLabel(id),
		Description: strings.TrimSpace(desc),
		Type:        "skill",
		Skill:       sk.skillPath,
	}
	if ig.Description == "" {
		ig.Description = fmt.Sprintf("Skill guide for %s", ig.Label)
	}
	NormalizeIntegration(managedSkillsDir, &ig)
	return ig
}

func (m *AdminManager) probeCLIHelp(ctx context.Context, binPath string) string {
	runCtx, cancel := context.WithTimeout(ctx, detectHelpTimeout)
	defer cancel()

	tmpDir, err := os.MkdirTemp("", "dxh-work-probe-*")
	if err != nil {
		return ""
	}
	defer os.RemoveAll(tmpDir)

	cmd := exec.CommandContext(runCtx, binPath, "--help")
	cmd.Dir = tmpDir
	cmd.Env = []string{
		"PATH=" + prependPathEnv(m.baseCfg.ManagedBinDir(), os.Getenv("PATH")),
		"HOME=" + tmpDir,
		"XDG_CONFIG_HOME=" + tmpDir,
		"TERM=dumb",
		"NO_COLOR=1",
	}
	setAdminSetupProcGroup(cmd)
	cmd.Cancel = func() error {
		killAdminSetupProcGroup(cmd)
		return nil
	}
	cmd.WaitDelay = time.Second

	var buf limitedBuf
	buf.limit = maxDetectHelpBytes
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	_ = cmd.Run()
	return strings.TrimSpace(buf.String())
}

func (m *AdminManager) draftCLIConfig(
	ctx context.Context,
	bin *detectedBinInfo,
	sk *detectedSkillInfo,
	skillText string,
	skillRefs []string,
	helpOut string,
	scriptOut string,
) (IntegrationConfig, string, string) {
	baseID := sanitizeSkillID(bin.name)
	fmName, fmDesc := parseSkillFrontmatter(skillText)
	if fmName != "" {
		if cand := sanitizeSkillID(fmName); cand != "custom-skill" {
			baseID = cand
		}
	}

	// Try LLM-assisted drafting if a Work LLM (or test hook) is configured.
	draftFn := m.detectDraftFn
	if draftFn == nil && strings.TrimSpace(m.baseCfg.LLM.BaseURL) != "" && strings.TrimSpace(m.baseCfg.LLM.Model) != "" {
		draftFn = func(c context.Context, prompt string) (string, error) {
			text, _, err := RunBackgroundPrompt(c, m.baseCfg, prompt)
			return text, err
		}
	}
	if draftFn != nil {
		prompt := buildSkillDetectPrompt(bin.name, skillText, skillRefs, helpOut, scriptOut)
		if rawReply, err := draftFn(ctx, prompt); err == nil {
			if ig, ok := sanitizeDraftedCLIConfig(rawReply, bin, sk, baseID, fmDesc, m.baseCfg.ManagedSkillsDir()); ok {
				what := fmt.Sprintf("CLI %q", bin.name)
				if sk != nil {
					what += " + SKILL.md"
				}
				return ig, "llm", fmt.Sprintf("Detected %s (%d read-only, %d automatic actions) — review and publish.", what, len(ig.ReadOnlySubcommands), len(ig.AllowSubcommands)+len(ig.ConfirmSubcommands))
			}
		}
	}

	// Deterministic heuristic fallback if LLM is unconfigured, offline, or returned invalid JSON.
	ig := IntegrationConfig{
		Name:                baseID,
		Label:               titleCaseLabel(baseID),
		Description:         strings.TrimSpace(fmDesc),
		Type:                "cli",
		Command:             bin.name,
		ReadOnlySubcommands: []string{"version"},
	}
	if sk != nil {
		ig.Skill = sk.skillPath
	}
	if ig.Description == "" {
		ig.Description = fmt.Sprintf("Run %s commands", ig.Label)
	}
	NormalizeIntegration(m.baseCfg.ManagedSkillsDir(), &ig)
	what := fmt.Sprintf("CLI %q", bin.name)
	if sk != nil {
		what += " + SKILL.md"
	}
	return ig, "heuristic", fmt.Sprintf("Detected %s (minimal draft — expand Advanced JSON to add subcommands if needed).", what)
}

func buildSkillDetectPrompt(binName, skillText string, skillRefs []string, helpOut, scriptOut string) string {
	var b strings.Builder
	b.WriteString("You are configuring a newly installed CLI skill for DXH Work.\n")
	b.WriteString("Return ONLY a single valid JSON object (no markdown fences, no commentary) with these keys:\n")
	b.WriteString(`{"name":"...","label":"...","description":"...","read_only_subcommands":["..."],"allow_subcommands":["..."],"per_user_config":false,"env_passthrough":[]}` + "\n")
	b.WriteString("Rules:\n")
	b.WriteString("- name: lowercase [a-z0-9_-]+ (1-48 chars).\n")
	b.WriteString("- label: short display name.\n")
	b.WriteString("- description: one concise sentence for team members.\n")
	b.WriteString("- read_only_subcommands: ONLY strictly read-only subcommands (e.g. list, get, read, search, whoami, version, status, show). Never include create/update/delete/send/publish/export/login/logout.\n")
	b.WriteString("- allow_subcommands: all mutating, write, export, or side-effecting subcommands (e.g. create, update, delete, publish, share). Omit login/logout/update-self.\n")
	b.WriteString("- Each subcommand entry must be 1-4 plain words without flags, slashes, or quotes (e.g. \"requests list\", \"sheet read\").\n")
	b.WriteString("- Set per_user_config=true ONLY if users sign in with their own account for this CLI.\n")
	b.WriteString("- env_passthrough: ONLY non-secret config env vars (never tokens, keys, passwords, or secrets).\n\n")
	fmt.Fprintf(&b, "Installed executable: %s\n", binName)
	if len(skillRefs) > 0 {
		fmt.Fprintf(&b, "Skill reference files: %s\n", strings.Join(skillRefs, ", "))
	}
	if helpOut != "" {
		b.WriteString("\n--- CLI --help ---\n")
		b.WriteString(helpOut)
		b.WriteByte('\n')
	}
	if skillText != "" {
		b.WriteString("\n--- SKILL.md ---\n")
		b.WriteString(skillText)
		b.WriteByte('\n')
	}
	if excerpt := strings.TrimSpace(scriptOut); excerpt != "" {
		if len(excerpt) > 2048 {
			excerpt = excerpt[:2048]
		}
		b.WriteString("\n--- Install output ---\n")
		b.WriteString(excerpt)
		b.WriteByte('\n')
	}
	return b.String()
}

func extractJSONObject(raw string) string {
	s := strings.TrimSpace(raw)
	// Strip optional markdown code fences.
	if strings.HasPrefix(s, "```") {
		if nl := strings.IndexByte(s, '\n'); nl >= 0 {
			s = s[nl+1:]
		}
		if end := strings.LastIndex(s, "```"); end >= 0 {
			s = s[:end]
		}
		s = strings.TrimSpace(s)
	}
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start < 0 || end <= start {
		return ""
	}
	return s[start : end+1]
}

func sanitizeDraftedCLIConfig(
	rawReply string,
	bin *detectedBinInfo,
	sk *detectedSkillInfo,
	fallbackID string,
	fallbackDesc string,
	managedSkillsDir string,
) (IntegrationConfig, bool) {
	blob := extractJSONObject(rawReply)
	if blob == "" {
		return IntegrationConfig{}, false
	}
	var parsed struct {
		Name                string            `json:"name"`
		Label               string            `json:"label"`
		Description         string            `json:"description"`
		ReadOnlySubcommands []string          `json:"read_only_subcommands"`
		AllowSubcommands    []string          `json:"allow_subcommands"`
		ConfirmSubcommands  []string          `json:"confirm_subcommands"`
		PerUserConfig       bool              `json:"per_user_config"`
		DeviceAuth          *DeviceAuthConfig `json:"device_auth"`
		EnvPassthrough      []string          `json:"env_passthrough"`
		TimeoutSeconds      int               `json:"timeout_seconds"`
	}
	if err := json.Unmarshal([]byte(blob), &parsed); err != nil {
		return IntegrationConfig{}, false
	}

	name := sanitizeSkillID(parsed.Name)
	if name == "custom-skill" && fallbackID != "" {
		name = fallbackID
	}
	label := strings.TrimSpace(parsed.Label)
	if label == "" {
		label = titleCaseLabel(name)
	}
	desc := strings.TrimSpace(parsed.Description)
	if desc == "" {
		desc = strings.TrimSpace(fallbackDesc)
	}
	if desc == "" {
		desc = fmt.Sprintf("Run %s commands", label)
	}

	// Clean and deduplicate subcommands. Default all detected non-read actions to
	// allow_subcommands (selected all by default on the review screen) so the admin
	// only needs to uncheck any sensitive actions before publishing.
	filterSubs := func(in []string, seen map[string]bool) []string {
		var out []string
		for _, raw := range in {
			s := strings.Join(strings.Fields(raw), " ")
			if s == "" || !validSubcommandPattern(s) || seen[s] {
				continue
			}
			seen[s] = true
			out = append(out, s)
		}
		return out
	}
	seenAllow := make(map[string]bool)
	allowSubs := filterSubs(append(append([]string(nil), parsed.AllowSubcommands...), parsed.ConfirmSubcommands...), seenAllow)
	seenRO := make(map[string]bool)
	for k := range seenAllow {
		seenRO[k] = true
	}
	roSubs := filterSubs(parsed.ReadOnlySubcommands, seenRO)
	if len(roSubs) == 0 && len(allowSubs) == 0 {
		roSubs = []string{"version"}
	}

	var cleanEnv []string
	envSeen := make(map[string]bool)
	for _, rawEnv := range parsed.EnvPassthrough {
		e := strings.TrimSpace(rawEnv)
		if e == "" || envSeen[e] || !envVarNameRe.MatchString(e) || isSecretEnvName(e) {
			continue
		}
		envSeen[e] = true
		cleanEnv = append(cleanEnv, e)
	}

	timeout := parsed.TimeoutSeconds
	if timeout < 0 || timeout > 600 {
		timeout = 0
	}

	ig := IntegrationConfig{
		Name:                name,
		Label:               label,
		Description:         desc,
		Type:                "cli",
		Command:             bin.name, // Always pin to verified installed executable name.
		ReadOnlySubcommands: roSubs,
		AllowSubcommands:    allowSubs,
		PerUserConfig:       parsed.PerUserConfig,
		DeviceAuth:          parsed.DeviceAuth,
		EnvPassthrough:      cleanEnv,
		TimeoutSeconds:      timeout,
	}
	if sk != nil {
		ig.Skill = sk.skillPath // Always pin to verified installed SKILL.md path.
	}
	NormalizeIntegration(managedSkillsDir, &ig)
	if err := ValidateIntegration(ig); err != nil {
		// If LLM guessed an invalid device_auth block, drop device_auth and revalidate cleanly.
		if ig.DeviceAuth != nil {
			ig.DeviceAuth = nil
			NormalizeIntegration(managedSkillsDir, &ig)
			if err2 := ValidateIntegration(ig); err2 == nil {
				return ig, true
			}
		}
		return IntegrationConfig{}, false
	}
	return ig, true
}
