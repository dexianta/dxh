package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

// doctorCheck is swapped in tests.
var doctorCheck = discover.Doctor

// runDoctor checks every harness CLI dxh drives: installed or not, how, which version, how
// to update it, and whether dxh's background calls (session listing, model list) work.
func runDoctor(args []string, out io.Writer) error {
	asJSON := false
	for _, a := range args {
		switch a {
		case "--json":
			asJSON = true
		default:
			return fmt.Errorf("unknown flag %q (usage: dxh doctor [--json])", a)
		}
	}
	harnesses := []core.Harness{core.HarnessCodex, core.HarnessClaude, core.HarnessAgy}
	checks := make([]discover.HarnessCheck, len(harnesses))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i, h := range harnesses {
		wg.Add(1)
		go func() {
			defer wg.Done()
			checks[i] = doctorCheck(ctx, h)
		}()
	}
	wg.Wait()

	if asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(map[string]any{"dxh": core.Version, "harnesses": checks})
	}
	fmt.Fprintf(out, "dxh doctor · dxh v%s\n", strings.TrimPrefix(core.Version, "v"))
	for _, c := range checks {
		fmt.Fprintln(out)
		writeDoctorCheck(out, c)
	}
	return nil
}

func writeDoctorCheck(out io.Writer, c discover.HarnessCheck) {
	name := fmt.Sprintf("%-7s", c.Harness)
	if !c.Installed {
		fmt.Fprintf(out, "%s ✗ not installed (no `%s` command found)\n", name, c.Harness)
		return
	}
	pad := strings.Repeat(" ", 8)
	version := c.Version
	if version == "" {
		version = "version unknown"
	}
	how := c.Method
	if c.Method == discover.MethodNPM {
		how = "npm (a Node launcher that runs the real binary)"
	}
	fmt.Fprintf(out, "%s ✓ %s · %s · %s\n", name, version, how, c.Path)
	if c.RealPath != "" && c.RealPath != c.Path {
		fmt.Fprintf(out, "%s  → %s\n", pad, c.RealPath)
	}
	took := fmt.Sprintf("%.1f s", float64(c.ListMS)/1000)
	if c.ListOK {
		fmt.Fprintf(out, "%s ✓ session listing answered in %s (%d recent)\n", pad, took, c.Sessions)
	} else {
		fmt.Fprintf(out, "%s ✗ session listing failed after %s: %s\n", pad, took, c.ListErr)
	}
	switch {
	case c.ModelLive && len(c.Models) > 0:
		shown := c.Models
		more := ""
		if len(shown) > 5 {
			shown, more = shown[:5], fmt.Sprintf(" (+%d more)", len(c.Models)-5)
		}
		fmt.Fprintf(out, "%s ✓ models from %s: %s%s\n", pad, c.Harness, strings.Join(shown, ", "), more)
	case c.Harness == core.HarnessClaude:
		fmt.Fprintf(out, "%s ✗ claude didn't report its models; dxh falls back to its aliases (opus, fable, sonnet, haiku)\n", pad)
	default:
		fmt.Fprintf(out, "%s ✗ %s didn't report its models; dxh falls back to a built-in list\n", pad, c.Harness)
	}
	if c.UpdateCmd != "" {
		fmt.Fprintf(out, "%s · update: %s\n", pad, c.UpdateCmd)
	}
}
