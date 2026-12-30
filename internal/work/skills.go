package work

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const maxSkillReadBytes = 128 << 10

// Skill holds a discovered server-wide SKILL.md entry (from skills_dirs or an integration).
type Skill struct {
	Name        string
	Description string
	Dir         string
	MainFile    string
	Integration string // non-empty if attached to a specific integration
}

// SkillSummary is the lightweight metadata shared with the system prompt and PWA UI.
type SkillSummary struct {
	Name          string   `json:"name"`
	Description   string   `json:"description,omitempty"`
	Integration   string   `json:"integration,omitempty"`
	MainFile      string   `json:"main_file,omitempty"`
	HasReferences bool     `json:"has_references,omitempty"`
	References    []string `json:"references,omitempty"`
}

// SkillStore indexes and safely reads server-wide SKILL.md directories.
type SkillStore struct {
	byName map[string]Skill
	order  []string
}

// LoadSkills scans skills_dirs and integration-attached skill files.
func LoadSkills(cfg Config) *SkillStore {
	ss := &SkillStore{byName: make(map[string]Skill)}
	add := func(skillFile, forcedName, fallbackName, fallbackDesc, integration string) {
		st, err := os.Stat(skillFile)
		if err != nil {
			return
		}
		if st.IsDir() {
			skillFile = filepath.Join(skillFile, "SKILL.md")
			st, err = os.Stat(skillFile)
			if err != nil || !st.Mode().IsRegular() {
				return
			}
		} else if !st.Mode().IsRegular() {
			return
		}
		raw, err := readCapped(skillFile, maxSkillReadBytes)
		if err != nil {
			return
		}
		name, desc := parseSkillFrontmatter(string(raw))
		if forcedName != "" {
			name = forcedName
		}
		if name == "" {
			name = fallbackName
		}
		if name == "" {
			name = filepath.Base(filepath.Dir(skillFile))
		}
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" {
			return
		}
		if desc == "" {
			desc = fallbackDesc
		}
		if existing, exists := ss.byName[name]; exists {
			// Integration-attached skills take precedence over same-named directory copies;
			// standalone collisions keep the first discovered skill rather than silently overwriting.
			if integration == "" || existing.Integration != "" {
				return
			}
		} else {
			ss.order = append(ss.order, name)
		}
		ss.byName[name] = Skill{
			Name:        name,
			Description: desc,
			Dir:         filepath.Dir(skillFile),
			MainFile:    filepath.Base(skillFile),
			Integration: integration,
		}
	}

	seenDirs := make(map[string]bool, len(cfg.SkillsDirs)+1)
	scanDirs := make([]string, 0, len(cfg.SkillsDirs)+1)
	for _, dir := range cfg.SkillsDirs {
		clean := filepath.Clean(strings.TrimSpace(dir))
		if clean == "" || clean == "." || seenDirs[clean] {
			continue
		}
		seenDirs[clean] = true
		scanDirs = append(scanDirs, clean)
	}
	if managedDir := strings.TrimSpace(cfg.ManagedSkillsDir()); managedDir != "" {
		clean := filepath.Clean(managedDir)
		if !seenDirs[clean] {
			seenDirs[clean] = true
			scanDirs = append(scanDirs, clean)
		}
	}

	for _, dir := range scanDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			full := filepath.Join(dir, e.Name())
			if e.IsDir() {
				add(filepath.Join(full, "SKILL.md"), "", e.Name(), "", "")
			} else if strings.EqualFold(e.Name(), "SKILL.md") {
				add(full, "", filepath.Base(dir), "", "")
			}
		}
	}

	// Integration-attached skills always register under the exact integration name alias
	// so read_skill("<integration>") works regardless of frontmatter naming.
	for _, ig := range cfg.Integrations {
		if ig.Skill == "" {
			continue
		}
		add(ig.Skill, ig.Name, ig.Name, ig.Description, ig.Name)
	}

	sort.Strings(ss.order)
	return ss
}

// Summaries returns all indexed skills in deterministic order.
func (s *SkillStore) Summaries() []SkillSummary {
	if s == nil {
		return nil
	}
	out := make([]SkillSummary, 0, len(s.order))
	for _, name := range s.order {
		sk := s.byName[name]
		refs := listSkillReferences(sk.Dir)
		out = append(out, SkillSummary{
			Name:          sk.Name,
			Description:   sk.Description,
			Integration:   sk.Integration,
			MainFile:      sk.MainFile,
			HasReferences: len(refs) > 0,
			References:    refs,
		})
	}
	return out
}

// ReferenceFiles returns relative paths (e.g. "references/doc-formatting.md") for a skill.
func (s *SkillStore) ReferenceFiles(name string) []string {
	if s == nil {
		return nil
	}
	sk, ok := s.byName[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return nil
	}
	return listSkillReferences(sk.Dir)
}

func listSkillReferences(skillDir string) []string {
	if strings.TrimSpace(skillDir) == "" {
		return nil
	}
	root, err := os.OpenRoot(skillDir)
	if err != nil {
		return nil
	}
	defer root.Close()
	st, err := root.Lstat("references")
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		return nil
	}
	refRoot, err := os.OpenRoot(filepath.Join(skillDir, "references"))
	if err != nil {
		return nil
	}
	defer refRoot.Close()
	entries, err := os.ReadDir(filepath.Join(skillDir, "references"))
	if err != nil {
		return nil
	}
	const maxSkillRefList = 32
	var refs []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		est, err := refRoot.Lstat(name)
		if err != nil || est.Mode()&os.ModeSymlink != 0 || !est.Mode().IsRegular() {
			continue
		}
		low := strings.ToLower(name)
		if !strings.HasSuffix(low, ".md") && !strings.HasSuffix(low, ".txt") {
			continue
		}
		refs = append(refs, "references/"+name)
	}
	sort.Strings(refs)
	if len(refs) > maxSkillRefList {
		refs = refs[:maxSkillRefList]
	}
	return refs
}

// Has reports whether a skill with name is registered.
func (s *SkillStore) Has(name string) bool {
	if s == nil {
		return false
	}
	_, ok := s.byName[strings.ToLower(strings.TrimSpace(name))]
	return ok
}

// Read returns SKILL.md (when relFile == "") or a relative reference file strictly within the
// skill's directory via os.OpenRoot (preventing symlink or path traversal escapes).
func (s *SkillStore) Read(name, relFile string) (string, error) {
	if s == nil {
		return "", errors.New("no skills configured")
	}
	sk, ok := s.byName[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return "", fmt.Errorf("unknown skill %q (available: %s)", name, strings.Join(s.order, ", "))
	}
	target := strings.TrimSpace(relFile)
	if target == "" {
		target = sk.MainFile
	}
	target = filepath.Clean(filepath.FromSlash(target))
	if !filepath.IsLocal(target) {
		return "", errors.New("skill file path must stay inside the skill directory")
	}
	for _, seg := range strings.Split(filepath.ToSlash(target), "/") {
		if strings.HasPrefix(seg, ".") {
			return "", fmt.Errorf("hidden skill resource %q is not accessible", seg)
		}
	}
	root, err := os.OpenRoot(sk.Dir)
	if err != nil {
		return "", fmt.Errorf("open skill directory: %w", err)
	}
	defer root.Close()
	lst, err := root.Lstat(target)
	if err != nil {
		return "", fmt.Errorf("read skill file %q: %w", target, err)
	}
	if lst.Mode()&os.ModeSymlink != 0 || !lst.Mode().IsRegular() {
		return "", fmt.Errorf("skill target %q is not a regular file", target)
	}
	f, err := root.Open(target)
	if err != nil {
		return "", fmt.Errorf("read skill file %q: %w", target, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxSkillReadBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxSkillReadBytes {
		return string(data[:maxSkillReadBytes]) + "\n…(truncated)", nil
	}
	body := string(data)
	if strings.TrimSpace(relFile) == "" {
		if refs := listSkillReferences(sk.Dir); len(refs) > 0 {
			var b strings.Builder
			b.WriteString(strings.TrimRight(body, "\n"))
			b.WriteString("\n\n---\nAvailable reference docs (read with dxh.read_skill(\"")
			b.WriteString(sk.Name)
			b.WriteString("\", \"<file>\")):\n")
			for _, ref := range refs {
				b.WriteString("- ")
				b.WriteString(ref)
				b.WriteByte('\n')
			}
			return b.String(), nil
		}
	}
	return body, nil
}

func readCapped(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}

// parseSkillFrontmatter extracts simple YAML frontmatter name/description fields without external deps.
func parseSkillFrontmatter(text string) (name, description string) {
	norm := strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.HasPrefix(norm, "---\n") {
		return "", ""
	}
	rest := norm[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", ""
	}
	lines := strings.Split(rest[:end], "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		val := strings.TrimSpace(v)
		if val == ">" || val == ">-" || val == "|" || val == "|-" {
			var parts []string
			for i+1 < len(lines) && (strings.HasPrefix(lines[i+1], " ") || strings.HasPrefix(lines[i+1], "\t")) {
				i++
				parts = append(parts, strings.TrimSpace(lines[i]))
			}
			val = strings.Join(parts, " ")
		} else {
			val = strings.Trim(val, `"'`)
		}
		switch key {
		case "name":
			name = val
		case "description":
			description = val
		}
	}
	return name, description
}
