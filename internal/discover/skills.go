package discover

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dexianta/dxh/internal/core"
)

// SkillScope distinguishes project-local skills from user-level skills.
type SkillScope string

const (
	SkillScopeProject SkillScope = "project"
	SkillScopeUser    SkillScope = "user"
)

// SkillSource records one directory location where a skill was discovered.
type SkillSource struct {
	Label   string     // "agents", "claude", "codex", "agy"
	Scope   SkillScope // "project" or "user"
	Path    string     // absolute path to SKILL.md
	Harness string     // "agy", "claude", "codex", or "" for cross-harness "agents"
}

// Skill represents a discovered agent skill merged across project and harness directories.
type Skill struct {
	Name        string
	Description string
	Path        string // primary SKILL.md path (project preferred over user)
	Scope       SkillScope
	Sources     []SkillSource
	Harnesses   []core.Harness // harnesses that natively see this skill
}

// HasHarness reports whether the given harness natively discovers this skill.
func (s Skill) HasHarness(h core.Harness) bool {
	for _, cand := range s.Harnesses {
		if cand == h {
			return true
		}
	}
	return false
}

// PathForHarness returns the most appropriate SKILL.md path for the given harness:
// project-local first, then a source matching the harness, then the primary path.
func (s Skill) PathForHarness(h core.Harness) string {
	for _, src := range s.Sources {
		if src.Scope == SkillScopeProject && (src.Harness == "" || src.Harness == string(h)) {
			return src.Path
		}
	}
	for _, src := range s.Sources {
		if src.Scope == SkillScopeProject {
			return src.Path
		}
	}
	for _, src := range s.Sources {
		if src.Harness == string(h) {
			return src.Path
		}
	}
	for _, src := range s.Sources {
		if src.Harness == "" {
			return src.Path
		}
	}
	return s.Path
}

type skillRoot struct {
	dir       string
	label     string
	scope     SkillScope
	harness   string // "" for shared agents dir
	harnesses []core.Harness
	priority  int // lower = preferred primary path
}

// DiscoverSkills scans project-local (cwd + git root) and user-level skill directories
// (~/.agents/skills, ~/.claude/skills, ~/.codex/skills, ~/.gemini/skills) and returns
// a deduplicated, sorted list of skills.
func DiscoverSkills(cwd string) []Skill {
	home, _ := os.UserHomeDir()
	return DiscoverSkillsIn(cwd, home)
}

// DiscoverSkillsIn is the testable entrypoint with explicit cwd and homeDir.
func DiscoverSkillsIn(cwd, homeDir string) []Skill {
	roots := collectSkillRoots(cwd, homeDir)

	type merged struct {
		skill      Skill
		bestPrio   int
		seenSource map[string]bool
		seenHar    map[core.Harness]bool
	}
	byKey := make(map[string]*merged)

	for _, root := range roots {
		entries, err := os.ReadDir(root.dir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			name := ent.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			fullDir := filepath.Join(root.dir, name)
			// Follow symlinks: DirEntry.IsDir is false for symlinks to directories.
			fi, err := os.Stat(fullDir)
			if err != nil || !fi.IsDir() {
				continue
			}
			skillFile := findSkillMarkdown(fullDir)
			if skillFile == "" {
				continue
			}
			metaName, metaDesc := parseSkillFrontmatter(skillFile)
			if metaName == "" {
				metaName = name
			}
			key := strings.ToLower(strings.TrimSpace(metaName))
			if key == "" {
				continue
			}

			src := SkillSource{
				Label:   root.label,
				Scope:   root.scope,
				Path:    skillFile,
				Harness: root.harness,
			}
			srcKey := string(root.scope) + ":" + root.label

			cur, exists := byKey[key]
			if !exists {
				cur = &merged{
					skill: Skill{
						Name:        metaName,
						Description: metaDesc,
						Path:        skillFile,
						Scope:       root.scope,
					},
					bestPrio:   root.priority,
					seenSource: make(map[string]bool),
					seenHar:    make(map[core.Harness]bool),
				}
				byKey[key] = cur
			} else {
				if root.scope == SkillScopeProject {
					cur.skill.Scope = SkillScopeProject
				}
				if root.priority < cur.bestPrio {
					cur.bestPrio = root.priority
					cur.skill.Path = skillFile
					cur.skill.Name = metaName
					if metaDesc != "" {
						cur.skill.Description = metaDesc
					}
				} else if cur.skill.Description == "" && metaDesc != "" {
					cur.skill.Description = metaDesc
				}
			}

			if !cur.seenSource[srcKey] {
				cur.seenSource[srcKey] = true
				cur.skill.Sources = append(cur.skill.Sources, src)
			}
			for _, h := range root.harnesses {
				cur.seenHar[h] = true
			}
		}
	}

	canonicalOrder := []core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude}
	out := make([]Skill, 0, len(byKey))
	for _, m := range byKey {
		for _, h := range canonicalOrder {
			if m.seenHar[h] {
				m.skill.Harnesses = append(m.skill.Harnesses, h)
			}
		}
		out = append(out, m.skill)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Scope != out[j].Scope {
			return out[i].Scope == SkillScopeProject
		}
		li, lj := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if li != lj {
			return li < lj
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func collectSkillRoots(cwd, homeDir string) []skillRoot {
	allH := []core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude}
	var roots []skillRoot
	seenDir := make(map[string]bool)

	addRoot := func(dir, label string, scope SkillScope, harness string, harnesses []core.Harness, prio int) {
		if strings.TrimSpace(dir) == "" {
			return
		}
		clean := filepath.Clean(dir)
		if seenDir[clean] {
			return
		}
		seenDir[clean] = true
		roots = append(roots, skillRoot{
			dir:       clean,
			label:     label,
			scope:     scope,
			harness:   harness,
			harnesses: harnesses,
			priority:  prio,
		})
	}

	// 1. Project-local directories: cwd first, then git repo root if different.
	var projectDirs []string
	if c := strings.TrimSpace(cwd); c != "" {
		cleanCwd := filepath.Clean(c)
		projectDirs = append(projectDirs, cleanCwd)
		if root := gitToplevelQuick(cleanCwd); root != "" && filepath.Clean(root) != cleanCwd {
			projectDirs = append(projectDirs, filepath.Clean(root))
		}
	}
	for i, base := range projectDirs {
		offset := i * 10
		addRoot(filepath.Join(base, ".agents", "skills"), "agents", SkillScopeProject, "", allH, 1+offset)
		addRoot(filepath.Join(base, ".claude", "skills"), "claude", SkillScopeProject, string(core.HarnessClaude), []core.Harness{core.HarnessClaude}, 2+offset)
		addRoot(filepath.Join(base, ".codex", "skills"), "codex", SkillScopeProject, string(core.HarnessCodex), []core.Harness{core.HarnessCodex}, 3+offset)
		addRoot(filepath.Join(base, ".gemini", "skills"), "agy", SkillScopeProject, string(core.HarnessAgy), []core.Harness{core.HarnessAgy}, 4+offset)
	}

	// 2. User-level directories.
	if h := strings.TrimSpace(homeDir); h != "" {
		cleanHome := filepath.Clean(h)
		addRoot(filepath.Join(cleanHome, ".agents", "skills"), "agents", SkillScopeUser, "", allH, 100)
		addRoot(filepath.Join(cleanHome, ".claude", "skills"), "claude", SkillScopeUser, string(core.HarnessClaude), []core.Harness{core.HarnessClaude}, 101)
		addRoot(filepath.Join(cleanHome, ".codex", "skills"), "codex", SkillScopeUser, string(core.HarnessCodex), []core.Harness{core.HarnessCodex}, 102)
		addRoot(filepath.Join(cleanHome, ".gemini", "skills"), "agy", SkillScopeUser, string(core.HarnessAgy), []core.Harness{core.HarnessAgy}, 103)
		addRoot(filepath.Join(cleanHome, ".gemini", "antigravity", "skills"), "agy", SkillScopeUser, string(core.HarnessAgy), []core.Harness{core.HarnessAgy}, 104)
	}

	return roots
}

func gitToplevelQuick(dir string) string {
	cmd := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return ""
	}
	return strings.TrimSpace(out.String())
}

func findSkillMarkdown(dir string) string {
	for _, fname := range []string{"SKILL.md", "skill.md"} {
		p := filepath.Join(dir, fname)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	return ""
}

// parseSkillFrontmatter extracts name and description from YAML frontmatter (--- ... ---),
// supporting single-line values, quoted strings, and folded/literal block scalars (>, >-, |, |-).
func parseSkillFrontmatter(path string) (name, desc string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()

	buf := make([]byte, 16*1024)
	n, _ := f.Read(buf)
	if n == 0 {
		return "", ""
	}
	text := strings.ReplaceAll(string(buf[:n]), "\r\n", "\n")
	lines := strings.Split(text, "\n")

	bodyStart := 0
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		endIdx := -1
		for i := 1; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "---" {
				endIdx = i
				break
			}
		}
		if endIdx > 0 {
			bodyStart = endIdx + 1
			for i := 1; i < endIdx; i++ {
				ln := lines[i]
				trimmed := strings.TrimSpace(ln)
				if trimmed == "" || strings.HasPrefix(trimmed, "#") {
					continue
				}
				// Top-level YAML key (not indented).
				if ln[0] == ' ' || ln[0] == '\t' {
					continue
				}
				colon := strings.IndexByte(ln, ':')
				if colon <= 0 {
					continue
				}
				key := strings.ToLower(strings.TrimSpace(ln[:colon]))
				val := strings.TrimSpace(ln[colon+1:])

				switch key {
				case "name":
					name = unquoteYAML(val)
				case "description":
					if isYAMLBlockScalar(val) {
						var block []string
						for j := i + 1; j < endIdx; j++ {
							bl := lines[j]
							if strings.TrimSpace(bl) == "" {
								continue
							}
							if bl[0] != ' ' && bl[0] != '\t' {
								break
							}
							block = append(block, strings.TrimSpace(bl))
							i = j
						}
						desc = normalizeSpaces(strings.Join(block, " "))
					} else {
						desc = normalizeSpaces(unquoteYAML(val))
					}
				}
			}
		}
	}

	// Fallback if description wasn't in frontmatter: first plain prose line of body.
	if desc == "" {
		for i := bodyStart; i < len(lines); i++ {
			t := strings.TrimSpace(lines[i])
			if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "```") || strings.HasPrefix(t, "---") {
				continue
			}
			desc = normalizeSpaces(t)
			break
		}
	}

	return strings.TrimSpace(name), desc
}

func isYAMLBlockScalar(v string) bool {
	switch v {
	case ">", ">-", ">+", "|", "|-", "|+":
		return true
	default:
		return false
	}
}

func unquoteYAML(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 {
		if (v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'') {
			return strings.TrimSpace(v[1 : len(v)-1])
		}
	}
	return v
}

func normalizeSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
