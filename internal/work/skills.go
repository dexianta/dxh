package work

import (
	"context"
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
	Name          string `json:"name"`
	Description   string `json:"description,omitempty"`
	Integration   string `json:"integration,omitempty"`
	MainFile      string `json:"main_file,omitempty"`
	HasReferences bool   `json:"has_references,omitempty"`
}

// SkillSearchMatch represents one bounded line match inside a skill's guide or reference docs.
type SkillSearchMatch struct {
	Skill   string
	Path    string
	Line    int
	Snippet string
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
		hasRefs := false
		if st, err := os.Stat(filepath.Join(sk.Dir, "references")); err == nil && st.IsDir() {
			hasRefs = true
		}
		out = append(out, SkillSummary{
			Name:          sk.Name,
			Description:   sk.Description,
			Integration:   sk.Integration,
			MainFile:      sk.MainFile,
			HasReferences: hasRefs,
		})
	}
	return out
}

// Has reports whether a skill with name is registered.
func (s *SkillStore) Has(name string) bool {
	if s == nil {
		return false
	}
	_, ok := s.byName[strings.ToLower(strings.TrimSpace(name))]
	return ok
}

// ListEntries lists non-hidden, non-symlink files inside a registered skill's directory
// (or a relative subfolder inside it) via os.OpenRoot.
func (s *SkillStore) ListEntries(name, subPath string) ([]WorkspaceEntry, bool, error) {
	if s == nil {
		return nil, false, errors.New("no skills configured")
	}
	sk, ok := s.byName[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return nil, false, fmt.Errorf("unknown skill %q (available: %s)", name, strings.Join(s.order, ", "))
	}
	rel := "."
	if trimmed := strings.TrimSpace(subPath); trimmed != "" && trimmed != "." {
		clean := filepath.Clean(filepath.FromSlash(trimmed))
		if !filepath.IsLocal(clean) {
			return nil, false, errors.New("skill path must stay inside the skill directory")
		}
		for _, seg := range strings.Split(filepath.ToSlash(clean), "/") {
			if strings.HasPrefix(seg, ".") {
				return nil, false, fmt.Errorf("hidden skill path %q is not accessible", seg)
			}
		}
		rel = clean
	}
	root, err := os.OpenRoot(sk.Dir)
	if err != nil {
		return nil, false, fmt.Errorf("open skill directory: %w", err)
	}
	defer root.Close()
	lst, err := root.Lstat(rel)
	if err != nil {
		return nil, false, fmt.Errorf("list skill %q: %w", name, err)
	}
	if lst.Mode()&os.ModeSymlink != 0 || !lst.IsDir() {
		return nil, false, fmt.Errorf("skill path %q is not a directory", filepath.ToSlash(rel))
	}

	var out []WorkspaceEntry
	truncated := false
	type node struct {
		rel   string
		depth int
	}
	queue := []node{{rel: rel, depth: 0}}
	for len(queue) > 0 && len(out) < maxToolListEntries {
		cur := queue[0]
		queue = queue[1:]
		f, err := root.Open(cur.rel)
		if err != nil {
			if cur.depth == 0 {
				return nil, false, fmt.Errorf("list skill %q: %w", name, err)
			}
			continue
		}
		entries, err := f.ReadDir(maxToolListEntries + 1)
		_ = f.Close()
		if err != nil && !errors.Is(err, io.EOF) {
			continue
		}
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].IsDir() != entries[j].IsDir() {
				return entries[i].IsDir()
			}
			return entries[i].Name() < entries[j].Name()
		})
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") || e.Type()&os.ModeSymlink != 0 {
				continue
			}
			child := e.Name()
			if cur.rel != "." {
				child = filepath.Join(cur.rel, e.Name())
			}
			if len(out) >= maxToolListEntries {
				truncated = true
				break
			}
			var sz int64
			if !e.IsDir() {
				if info, err := root.Lstat(child); err == nil && info.Mode().IsRegular() {
					sz = info.Size()
				}
			}
			out = append(out, WorkspaceEntry{Path: filepath.ToSlash(child), IsDir: e.IsDir(), Size: sz})
			if e.IsDir() && cur.depth+1 < 2 {
				queue = append(queue, node{rel: child, depth: cur.depth + 1})
			}
		}
	}
	return out, truncated, nil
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
	return string(data), nil
}

// Search performs a bounded, case-insensitive text search across registered skills' guides
// and reference files (strictly confined via os.OpenRoot, skipping hidden entries and symlinks).
// When skillName is empty, all registered skills are searched; otherwise only skillName (and
// optional subPath inside it) is searched.
func (s *SkillStore) Search(skillName, subPath, query string, maxMatches int) ([]SkillSearchMatch, bool, error) {
	return s.SearchContext(context.Background(), skillName, subPath, query, maxMatches)
}

// SearchContext performs Search while honoring context cancellation promptly.
func (s *SkillStore) SearchContext(ctx context.Context, skillName, subPath, query string, maxMatches int) ([]SkillSearchMatch, bool, error) {
	if s == nil {
		return nil, false, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, false, errors.New("search query is required")
	}
	if maxMatches <= 0 {
		maxMatches = 80
	}
	needle := strings.ToLower(q)

	var targets []string
	if name := strings.ToLower(strings.TrimSpace(skillName)); name != "" {
		if _, ok := s.byName[name]; !ok {
			return nil, false, fmt.Errorf("unknown skill %q (available: %s)", skillName, strings.Join(s.order, ", "))
		}
		targets = []string{name}
	} else {
		targets = append([]string(nil), s.order...)
	}

	var out []SkillSearchMatch
	capped := false
	for _, name := range targets {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		if len(out) >= maxMatches {
			capped = true
			break
		}
		entries, listTrunc, err := s.ListEntries(name, subPath)
		if err != nil {
			if skillName != "" {
				return nil, false, err
			}
			continue
		}
		if listTrunc {
			capped = true
		}
		for _, e := range entries {
			if err := ctx.Err(); err != nil {
				return nil, false, err
			}
			if e.IsDir || e.Size > maxSkillReadBytes {
				continue
			}
			body, err := s.Read(name, e.Path)
			if err != nil {
				continue
			}
			lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
			for i, ln := range lines {
				if i&255 == 0 {
					if err := ctx.Err(); err != nil {
						return nil, false, err
					}
				}
				if !strings.Contains(strings.ToLower(ln), needle) {
					continue
				}
				if len(out) >= maxMatches {
					capped = true
					break
				}
				snip := strings.TrimSpace(ln)
				if len(snip) > 180 {
					snip, _ = truncateTextPreview(snip, 180)
					snip += "…"
				}
				out = append(out, SkillSearchMatch{
					Skill:   name,
					Path:    e.Path,
					Line:    i + 1,
					Snippet: snip,
				})
			}
			if capped {
				break
			}
		}
	}
	return out, capped, nil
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
