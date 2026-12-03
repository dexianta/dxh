package main

import (
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/dexianta/dxh/skills"
)

type skillTarget struct {
	name string
	dir  string
}

func defaultSkillTargets(home string) []skillTarget {
	return []skillTarget{
		{name: "agents", dir: filepath.Join(home, ".agents", "skills", "dxh")},
		{name: "claude", dir: filepath.Join(home, ".claude", "skills", "dxh")},
		{name: "codex", dir: filepath.Join(home, ".codex", "skills", "dxh")},
	}
}

func runSkill(args []string, stdout io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		printSkillUsage(stdout)
		return nil
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "show", "cat":
		data, err := skills.FS.ReadFile("dxh/SKILL.md")
		if err != nil {
			return err
		}
		_, err = stdout.Write(data)
		return err
	case "path", "status":
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		return printSkillPaths(home, stdout)
	case "install":
		return runSkillInstall(rest, "", stdout)
	default:
		return fmt.Errorf("unknown skill subcommand %q (expected install, show, or path)", sub)
	}
}

func printSkillUsage(w io.Writer) {
	fmt.Fprintln(w, `Usage:
  dxh skill install [--target all|agents|claude|codex] [--dir <path>] [--force]
  dxh skill show    Print the bundled dxh SKILL.md
  dxh skill path    Show dxh skill install status across agy, claude, and codex`)
}

func printSkillPaths(home string, w io.Writer) error {
	for _, t := range defaultSkillTargets(home) {
		status := "not installed"
		if fi, err := os.Lstat(t.dir); err == nil {
			if fi.Mode()&os.ModeSymlink != 0 {
				if link, lerr := os.Readlink(t.dir); lerr == nil {
					status = "linked -> " + link
				} else {
					status = "linked"
				}
			} else if _, serr := os.Stat(filepath.Join(t.dir, "SKILL.md")); serr == nil {
				status = "installed"
			} else {
				status = "directory exists (missing SKILL.md)"
			}
		}
		fmt.Fprintf(w, "%-7s %s (%s)\n", t.name+":", t.dir, status)
	}
	return nil
}

func runSkillInstall(args []string, homeOverride string, stdout io.Writer) error {
	flagSet := flag.NewFlagSet("skill install", flag.ContinueOnError)
	flagSet.SetOutput(io.Discard)
	target := flagSet.String("target", "all", "Target harness: all, agents, claude, or codex")
	customDir := flagSet.String("dir", "", "Install directly into a custom directory (overrides --target)")
	force := flagSet.Bool("force", false, "Overwrite existing symlinks with embedded skill files")
	if err := flagSet.Parse(args); err != nil {
		return err
	}

	var dests []skillTarget
	if d := strings.TrimSpace(*customDir); d != "" {
		dests = []skillTarget{{name: "custom", dir: d}}
	} else {
		home := homeOverride
		if home == "" {
			var err error
			home, err = os.UserHomeDir()
			if err != nil {
				return err
			}
		}
		all := defaultSkillTargets(home)
		want := strings.ToLower(strings.TrimSpace(*target))
		if want == "" || want == "all" {
			dests = all
		} else {
			for _, t := range all {
				if t.name == want || (want == "agy" && t.name == "agents") {
					dests = append(dests, t)
				}
			}
			if len(dests) == 0 {
				return fmt.Errorf("unknown --target %q (expected all, agents/agy, claude, or codex)", *target)
			}
		}
	}

	for _, d := range dests {
		status, err := installEmbeddedSkill(d.dir, *force)
		if err != nil {
			return fmt.Errorf("install %s (%s): %w", d.name, d.dir, err)
		}
		fmt.Fprintf(stdout, "%-7s %s (%s)\n", d.name+":", d.dir, status)
	}
	return nil
}

func installEmbeddedSkill(destDir string, force bool) (string, error) {
	if fi, err := os.Lstat(destDir); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		if !force {
			link, _ := os.Readlink(destDir)
			if link != "" {
				return "kept symlink -> " + link, nil
			}
			return "kept symlink", nil
		}
		if err := os.Remove(destDir); err != nil {
			return "", err
		}
	}

	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", err
	}

	written := 0
	err := fs.WalkDir(skills.FS, "dxh", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(path, "dxh")
		rel = strings.TrimPrefix(rel, "/")
		if rel == "" {
			return nil
		}
		targetPath := filepath.Join(destDir, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(targetPath, 0o755)
		}
		data, err := skills.FS.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(targetPath, data, 0o644); err != nil {
			return err
		}
		written++
		return nil
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("installed %d files", written), nil
}
