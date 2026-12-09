package discover

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// HarnessCheck is one harness CLI's health as `dxh doctor` reports it: whether it is
// installed, how, which version, and whether dxh's background calls to it work.
type HarnessCheck struct {
	Harness   core.Harness `json:"harness"`
	Installed bool         `json:"installed"`
	Path      string       `json:"path,omitempty"`     // the command dxh runs
	RealPath  string       `json:"realPath,omitempty"` // after following symlinks
	Method    string       `json:"method,omitempty"`   // "npm", "homebrew" or "binary"
	Version   string       `json:"version,omitempty"`
	UpdateCmd string       `json:"updateCmd,omitempty"` // how to update it, for this install method

	ListOK    bool     `json:"listOK"` // dxh's session listing answered
	ListMS    int64    `json:"listMs"` // how long it took
	ListErr   string   `json:"listError,omitempty"`
	Sessions  int      `json:"sessions"`
	ModelLive bool     `json:"modelsLive"` // the harness reported its own model list
	Models    []string `json:"models,omitempty"`
}

// install methods
const (
	MethodNPM      = "npm"
	MethodHomebrew = "homebrew"
	MethodBinary   = "binary"
)

// Doctor checks one harness CLI. It runs the same background calls the Catalog and the
// model picker make, each bounded by ctx.
func Doctor(ctx context.Context, h core.Harness) HarnessCheck {
	c := HarnessCheck{Harness: h}
	bin := resolveBin(string(h))
	if bin == string(h) {
		return c
	}
	c.Installed, c.Path = true, bin
	c.RealPath = bin
	if real, err := filepath.EvalSymlinks(bin); err == nil {
		c.RealPath = real
	}
	c.Method = installMethod(c.RealPath)
	c.UpdateCmd = updateCommand(h, c.Method)

	vctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	if out, err := harnessCmd(vctx, bin, "--version").Output(); err == nil {
		c.Version = firstLine(string(out))
	}
	cancel()

	lctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	start := time.Now()
	list, err := One(lctx, h, Options{LimitPerProv: 5})
	c.ListMS = time.Since(start).Milliseconds()
	cancel()
	if err != nil {
		c.ListErr = err.Error()
	} else {
		c.ListOK, c.Sessions = true, len(list)
	}

	pm := FetchModels(ctx, h)
	c.ModelLive = pm.Live
	for _, m := range pm.Models {
		if m.ID != "" {
			c.Models = append(c.Models, m.ID)
		}
	}
	return c
}

// installMethod tells how a harness CLI was installed from where its command really lives:
// an npm global package (a Node launcher that runs the real binary as a child), Homebrew,
// or a plain binary.
func installMethod(realPath string) string {
	p := filepath.ToSlash(realPath)
	switch {
	case strings.Contains(p, "/node_modules/"):
		return MethodNPM
	case strings.Contains(p, "/Cellar/") || strings.Contains(p, "/Caskroom/") || strings.Contains(p, "/homebrew/"):
		return MethodHomebrew
	case isNodeScript(realPath):
		return MethodNPM
	}
	return MethodBinary
}

// isNodeScript reports a script whose shebang runs node.
func isNodeScript(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	line, _ := bufio.NewReader(f).ReadString('\n')
	return strings.HasPrefix(line, "#!") && strings.Contains(line, "node")
}

// updateCommand is how to update harness h installed by method ("" when dxh doesn't know).
func updateCommand(h core.Harness, method string) string {
	switch h {
	case core.HarnessCodex:
		switch method {
		case MethodNPM:
			return "npm install -g @openai/codex@latest"
		case MethodHomebrew:
			return "brew upgrade codex"
		}
	case core.HarnessClaude:
		switch method {
		case MethodNPM:
			return "npm install -g @anthropic-ai/claude-code@latest"
		case MethodHomebrew:
			return "brew upgrade claude-code"
		default:
			return "claude update"
		}
	}
	return ""
}

func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}
