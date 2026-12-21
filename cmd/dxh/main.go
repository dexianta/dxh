package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/bridge"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
	"github.com/dexianta/dxh/internal/tui"
)

func isGlobalFlag(arg string) bool {
	switch arg {
	case "-h", "--help", "-v", "--version":
		return true
	}
	return false
}

func isKnownSubcommand(arg string) bool {
	switch arg {
	case "sessions", "ps", "read", "send", "spawn", "mcp", "discover", "attach",
		"probe", "ls", "parked", "usage", "limits", "skill", "update", "self-update",
		"server", "peer", "doctor", "status", "version", "help":
		return true
	}
	return false
}

func isTUILaunchArg(arg string) bool {
	if strings.HasPrefix(arg, "-") {
		return !isGlobalFlag(arg)
	}
	if isKnownSubcommand(arg) {
		return false
	}
	if arg == "." || arg == ".." || strings.HasPrefix(arg, "/") || strings.HasPrefix(arg, "~") ||
		strings.HasPrefix(arg, "./") || strings.HasPrefix(arg, "../") {
		return true
	}
	if st, err := os.Stat(arg); err == nil && st.IsDir() {
		return true
	}
	return false
}

func main() {
	core.InitDefaultLog()
	if len(os.Args) < 2 || isTUILaunchArg(os.Args[1]) {
		if err := runTUI(os.Args[1:]); err != nil {
			fmt.Fprintf(os.Stderr, "dxh error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	switch os.Args[1] {
	case "sessions", "ps":
		if err := runBridgeSessions(bridge.NewClient(""), os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "sessions error: %v\n", err)
			os.Exit(1)
		}
	case "read":
		if err := runBridgeRead(bridge.NewClient(""), os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "read error: %v\n", err)
			os.Exit(1)
		}
	case "send":
		if err := runBridgeSend(bridge.NewClient(""), os.Args[2:], os.Stdin, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "send error: %v\n", err)
			os.Exit(1)
		}
	case "spawn":
		if err := runBridgeSpawn(bridge.NewClient(""), os.Args[2:], os.Stdin, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "spawn error: %v\n", err)
			os.Exit(1)
		}
	case "mcp":
		if err := bridge.ServeMCPStdio(os.Stdin, os.Stdout, bridge.DefaultSocketPath()); err != nil {
			fmt.Fprintf(os.Stderr, "mcp error: %v\n", err)
			os.Exit(1)
		}
	case "discover":
		if err := runDiscover(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "discover error: %v\n", err)
			os.Exit(1)
		}
	case "attach":
		if err := runAttach(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "attach error: %v\n", err)
			os.Exit(1)
		}
	case "probe":
		if err := runProbe(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "probe error: %v\n", err)
			os.Exit(1)
		}
	case "ls":
		if err := runList(); err != nil {
			fmt.Fprintf(os.Stderr, "ls error: %v\n", err)
			os.Exit(1)
		}
	case "parked":
		if err := runParked(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "parked error: %v\n", err)
			os.Exit(1)
		}
	case "usage", "limits":
		if err := runUsage(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "usage error: %v\n", err)
			os.Exit(1)
		}
	case "skill":
		if err := runSkill(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "skill error: %v\n", err)
			os.Exit(1)
		}
	case "update", "self-update":
		if err := runUpdate(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "update error: %v\n", err)
			os.Exit(1)
		}
	case "server":
		if err := runServer(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "server error: %v\n", err)
			os.Exit(1)
		}
	case "peer":
		if err := runPeerCLI(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "peer error: %v\n", err)
			os.Exit(1)
		}
	case "doctor":
		if err := runDoctor(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "doctor error: %v\n", err)
			os.Exit(1)
		}
	case "status":
		runStatus()
	case "version", "-v", "--version":
		fmt.Printf("dxh v%s\n", strings.TrimPrefix(core.Version, "v"))
	case "-h", "--help", "help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", os.Args[1])
		printUsage()
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Println(`dxh — Dexian Harness (unified prose-first TUI for agy, codex, and claude)

Usage:
  dxh [--db <path>] [--no-attach]           Launch the interactive TUI (attaches to existing tmux dxh if running)
  dxh . | <path> | --dir [path]             Standalone folder-scoped TUI (scans only that folder/worktrees, isolated state)
  dxh sessions [--json]                     List live sessions in the running dxh TUI (alias: ps)
  dxh read <session> [--limit N] [--json]   Read recent turns from another dxh session
  dxh send <session> <msg...> [--no-wait]   Send a message to another session (waits by default)
  dxh spawn <harness> [prompt...] [flags]   Spawn a new agy/codex/claude session in the running TUI
  dxh discover [flags]                      List all sessions across agy, codex, and claude
  dxh attach <agy|codex|claude> <id>        Import an existing native session into dxh
  dxh mcp                                   Run the cross-harness MCP bridge over stdio
  dxh probe <agy|codex|claude> [flags]      Smoke-test a headless harness adapter
  dxh ls                                    List saved sessions from ~/.dxh/dxh.db
  dxh parked [id|title]                     List or print self-contained /park Markdown briefs
  dxh usage [--json]                        Show weekly & 5h usage limits across agy, codex, claude
  dxh doctor [--json]                       Check agy, codex & claude: version, install method, update command, background calls
  dxh skill install|show|path               Install or inspect the bundled dxh agent skill
  dxh update [--check] [--version <tag>]    Update dxh from GitHub Releases (with SHA-256 verification)
  dxh server [--listen :8787] [flags]       Run the self-hostable remote relay server (PWA loads from GitHub Pages)
  dxh status                                Print live attention summary (for tmux status bar)
  dxh version                               Print the dxh version

Discover flags:
  --by string            Group by: provider, status, or folder (default: provider)
  --harness string       Filter to one provider (agy|codex|claude)
  --cwd string           Filter to folders matching substring
  --limit int            Max sessions per provider (default: 20)

TUI shortcuts:
  Startup                                   Opens unified Catalog (auto-scans agy, codex, claude)
  g / 0-3 / / / Ctrl+R                      Group (provider/folder/status) · Filter · Search · Refresh
  ← (empty input) / <- / Esc                Return to Catalog from chat
  Ctrl+A (empty input) / Alt+A              Jump to next session needing attention
  Ctrl+Y                                    Toggle permission mode (auto-approve vs ask)
  y / a / n                                 Allow once / Allow always / Deny (in ask mode)
  Ctrl+O                                    Pop out to native harness CLI (returns to dxh on exit)
  Ctrl+T                                    Toggle full thinking prose
  Ctrl+C                                    Cancel active turn (or quit when idle)
  Ctrl+Q                                    Quit dxh

Probe flags:
  --prompt string        Prompt to send (default: "Reply with just the word PONG.")
  --resume string        Existing native session ID to resume instead of starting new
  --cwd string           Working directory (default: current directory)
  --model string         Optional model override
  --auto-approve         Automatically approve permission requests during probe
  --raw                  Print raw JSON wire traffic to stderr
  --timeout duration     Overall timeout (default: 60s)`)
}

type tuiOptions struct {
	dbPath   string
	scopeDir string
	noAttach bool
}

func resolveScopeDir(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = "."
	}
	expanded := core.ExpandHome(raw)
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return "", fmt.Errorf("resolve directory %q: %w", raw, err)
	}
	abs = filepath.Clean(abs)
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("directory %q: %w", raw, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%q is not a directory", raw)
	}
	return abs, nil
}

func scopedDBPath(defaultDBPath, scopeDir string) string {
	base := filepath.Base(scopeDir)
	var slug strings.Builder
	for _, r := range strings.ToLower(base) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			slug.WriteRune(r)
		default:
			slug.WriteByte('-')
		}
	}
	name := strings.Trim(slug.String(), "-")
	if name == "" {
		name = "dir"
	}
	if len(name) > 24 {
		name = name[:24]
	}
	sum := sha256.Sum256([]byte(filepath.Clean(scopeDir)))
	dirName := name + "-" + hex.EncodeToString(sum[:4])
	return filepath.Join(filepath.Dir(defaultDBPath), "scoped", dirName, "dxh.db")
}

func parseTUIFlags(args []string) (tuiOptions, error) {
	var opts tuiOptions
	var rawDir string
	hasDirFlag := false
	var positional []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			positional = append(positional, args[i+1:]...)
			i = len(args)
		case arg == "--no-attach" || arg == "-no-attach":
			opts.noAttach = true
		case arg == "--db" || arg == "-db":
			if i+1 >= len(args) {
				return opts, fmt.Errorf("flag %s requires a path", arg)
			}
			i++
			opts.dbPath = args[i]
		case strings.HasPrefix(arg, "--db="):
			opts.dbPath = strings.TrimPrefix(arg, "--db=")
		case strings.HasPrefix(arg, "-db="):
			opts.dbPath = strings.TrimPrefix(arg, "-db=")
		case arg == "--dir" || arg == "-dir" || arg == "-C":
			if hasDirFlag {
				return opts, fmt.Errorf("duplicate %s flag", arg)
			}
			hasDirFlag = true
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				rawDir = args[i]
			} else {
				rawDir = "."
			}
		case strings.HasPrefix(arg, "--dir="):
			if hasDirFlag {
				return opts, fmt.Errorf("duplicate --dir flag")
			}
			hasDirFlag = true
			rawDir = strings.TrimPrefix(arg, "--dir=")
			if strings.TrimSpace(rawDir) == "" {
				rawDir = "."
			}
		case strings.HasPrefix(arg, "-dir="):
			if hasDirFlag {
				return opts, fmt.Errorf("duplicate -dir flag")
			}
			hasDirFlag = true
			rawDir = strings.TrimPrefix(arg, "-dir=")
			if strings.TrimSpace(rawDir) == "" {
				rawDir = "."
			}
		case strings.HasPrefix(arg, "-C="):
			if hasDirFlag {
				return opts, fmt.Errorf("duplicate -C flag")
			}
			hasDirFlag = true
			rawDir = strings.TrimPrefix(arg, "-C=")
			if strings.TrimSpace(rawDir) == "" {
				rawDir = "."
			}
		case strings.HasPrefix(arg, "-"):
			return opts, fmt.Errorf("flag provided but not defined: %s (run `dxh --help` for usage)", arg)
		default:
			positional = append(positional, arg)
		}
	}

	if len(positional) > 1 {
		return opts, fmt.Errorf("unexpected argument %q (run `dxh --help` for usage)", positional[1])
	}
	if len(positional) == 1 {
		if hasDirFlag {
			return opts, fmt.Errorf("cannot combine --dir with positional directory %q", positional[0])
		}
		rawDir = positional[0]
		hasDirFlag = true
	}

	opts.dbPath = strings.TrimSpace(opts.dbPath)
	if hasDirFlag {
		dir, err := resolveScopeDir(rawDir)
		if err != nil {
			return opts, err
		}
		opts.scopeDir = dir
	}
	return opts, nil
}

func runTUI(args []string) error {
	opts, err := parseTUIFlags(args)
	if err != nil {
		return err
	}
	inheritedAltScreen := os.Getenv(tui.EnvReloadAltScreen) == "1"
	if inheritedAltScreen {
		_ = os.Unsetenv(tui.EnvReloadAltScreen)
	}
	// If startup fails before Bubble Tea takes over an inherited alt-screen,
	// leave alt-screen cleanly so the user's terminal isn't stuck.
	altScreenHandedOff := false
	defer func() {
		if inheritedAltScreen && !altScreenHandedOff {
			_, _ = io.WriteString(os.Stdout, seqExitAltScreen+seqShowCursor)
		}
	}()

	defaultDBPath, err := store.DefaultDBPath()
	if err != nil {
		return err
	}
	dbPath := defaultDBPath
	isolatedInstance := false
	if opts.dbPath != "" {
		dbPath, err = filepath.Abs(opts.dbPath)
		if err != nil {
			return err
		}
		isolatedInstance = filepath.Clean(dbPath) != filepath.Clean(defaultDBPath)
	} else if opts.scopeDir != "" {
		dbPath = scopedDBPath(defaultDBPath, opts.scopeDir)
		isolatedInstance = true
	}

	releaseLock, sole, confirmedLock, lockOwner := acquireExclusiveTUILock(dbPath)
	if !sole && inheritedAltScreen {
		// Brief grace window right after /reload in case the exec'd predecessor's fd is still closing.
		deadline := time.Now().Add(500 * time.Millisecond)
		for !sole && time.Now().Before(deadline) {
			time.Sleep(25 * time.Millisecond)
			releaseLock, sole, confirmedLock, lockOwner = acquireExclusiveTUILock(dbPath)
		}
	}
	if !sole {
		if !opts.noAttach && tryAttachExistingTmux(lockOwner) {
			return nil
		}
		return errors.New(formatAlreadyRunningMessage(dbPath, lockOwner))
	}

	st, err := store.Open(dbPath)
	if err != nil {
		releaseLock()
		return err
	}

	statusPath := manager.DefaultStatusPath()
	sockPath := bridge.DefaultSocketPath()
	if isolatedInstance {
		statusPath = ""
		sockPath = filepath.Join(filepath.Dir(dbPath), "bridge.sock")
	}

	mgr, err := manager.New(st, statusPath)
	if err != nil {
		_ = st.Close()
		releaseLock()
		return err
	}

	// Start the local cross-harness bridge socket (~/.dxh/bridge.sock) used by
	// both `dxh sessions/read/send/spawn` CLI commands and `dxh mcp`.
	srv, bridgeNotice := startBridge(mgr, sockPath)

	var model *tui.Model
	var stopSlowOnce sync.Once
	stopSlow := func() {
		stopSlowOnce.Do(func() {
			if srv != nil {
				_ = srv.Close()
			}
			mgr.Close()
		})
	}
	cleaned := false
	cleanup := func() {
		if cleaned {
			return
		}
		cleaned = true
		tui.ResetPointerShape()
		if model != nil {
			model.Close()
		}
		stopSlow()
		_ = st.Close()
		releaseLock()
	}
	defer cleanup()

	if sole {
		// Pick back up whatever the previous run was doing when it died without shutting down
		// (crash, kill, closed terminal). Only the TUI that owns the database may: a second TUI
		// or a CLI command would mistake the live one's in-flight journal for a crash.
		mgr.RecoverInFlightWork()
		// Archive sub-agents idle past subagent_gc_hours (startup, then every 10 minutes).
		mgr.StartSubagentGC()
	}
	model = tui.NewModel(mgr)
	if opts.scopeDir != "" {
		model.SetScopeDir(opts.scopeDir)
	}
	model.SetExclusiveLock(confirmedLock)
	model.SeedPixel(uint32(time.Now().UnixNano())) // each launch's /pixel scenes differ in small details
	if bridgeNotice != "" {
		model.SetStartupNotice(bridgeNotice)
	}
	model.SetUpdateRunner(runTUIUpdate)
	if home, err := os.UserHomeDir(); err == nil {
		// Notice above the composer when codex or claude has a newer release.
		checker := discover.NewUpdateChecker(filepath.Join(home, ".dxh", "harness-updates.json"))
		model.SetHarnessUpdateChecker(checker)
	}
	if exePath, err := defaultExecutablePath(); err == nil {
		// Flag "→ vX · /reload" in the header when the binary is replaced while we run.
		model.WatchExecutable(exePath)
	}

	reloadOut := newReloadOutput(os.Stdout, inheritedAltScreen)
	model.SetReloadHooks(stopSlow, reloadOut.KeepAltScreenOnExit)

	altScreenHandedOff = true
	p := tea.NewProgram(model, tea.WithOutput(reloadOut), tea.WithAltScreen(), tea.WithMouseAllMotion(), tea.WithReportFocus())
	// Bubble Tea turns SIGTERM (kill, logout, shutdown) into an ordinary quit; catch it too so
	// the work it stops is picked back up on the next start, as after a crash.
	termSig := make(chan os.Signal, 1)
	signal.Notify(termSig, syscall.SIGTERM)
	defer signal.Stop(termSig)
	finalModel, runErr := p.Run()
	select {
	case <-termSig:
		mgr.MarkUncleanExit()
	default:
	}
	if runErr != nil {
		// Not a deliberate quit (the TUI panicked or was killed): resume its work next start.
		mgr.MarkUncleanExit()
		reloadOut.RestoreMainScreen()
		return runErr
	}

	if fm, ok := finalModel.(*tui.Model); ok {
		if req := fm.ReloadRequest(); req != nil {
			// syscall.Exec replaces the current process and skips deferred calls; flush & close everything first.
			cleanup()
			if err := execReload(req, reloadOut.KeptAltScreen()); err != nil {
				reloadOut.RestoreMainScreen()
				return err
			}
			return nil
		}
	}
	reloadOut.RestoreMainScreen()
	return nil
}

// startBridge starts the bridge on sockPath. When another live dxh already owns that
// path (a second TUI, or dxh run inside a dxh session, which inherits DXH_BRIDGE_SOCK),
// it never steals it: it falls back to a per-process socket so this instance's own
// sessions can still use the bridge, and returns a notice for the TUI.
func startBridge(mgr *manager.Manager, sockPath string) (*bridge.Server, string) {
	s, err := bridge.Start(mgr, sockPath)
	if err == nil {
		mgr.SetBridgeSocketPath(s.SocketPath())
		return s, ""
	}
	if errors.Is(err, bridge.ErrBridgeInUse) {
		private := bridge.PrivateSocketPath(sockPath, os.Getpid())
		if ps, perr := bridge.Start(mgr, private); perr == nil {
			mgr.SetBridgeSocketPath(ps.SocketPath())
			return ps, "Another dxh owns " + shortHomeDir(sockPath) + "; this instance's bridge is " + shortHomeDir(private)
		}
		return nil, "Another dxh owns " + shortHomeDir(sockPath) + "; cross-session bridge disabled here"
	}
	return nil, "Cross-session bridge disabled: " + err.Error()
}

func runStatus() {
	p := manager.DefaultStatusPath()
	if p == "" {
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	if s := strings.TrimSpace(string(b)); s != "" {
		fmt.Println(s)
	}
}

func runProbe(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: dxh probe <agy|codex|claude> [flags]")
	}
	h, ok := core.ParseHarness(args[0])
	if !ok {
		return fmt.Errorf("unknown harness %q (expected agy, codex, or claude)", args[0])
	}

	fs := flag.NewFlagSet("probe", flag.ContinueOnError)
	prompt := fs.String("prompt", "Reply with just the word PONG.", "Prompt to send")
	resumeID := fs.String("resume", "", "Existing native session ID to resume")
	cwd := fs.String("cwd", "", "Working directory")
	model := fs.String("model", "", "Model override")
	autoApprove := fs.Bool("auto-approve", false, "Automatically allow permission requests")
	raw := fs.Bool("raw", false, "Print raw JSON wire traffic to stderr")
	timeout := fs.Duration("timeout", 60*time.Second, "Timeout for probe turn")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}

	if *cwd == "" {
		wd, err := os.Getwd()
		if err != nil {
			return err
		}
		*cwd = wd
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()

	ad, err := adapter.New(h)
	if err != nil {
		return err
	}
	defer ad.Close()

	opts := adapter.StartOptions{Cwd: *cwd, Model: *model}
	if *raw {
		opts.RawLog = os.Stderr
	}
	var sid string
	if *resumeID != "" {
		fmt.Printf("[%s] resuming session %s in %s...\n", h, *resumeID, *cwd)
		if err := ad.Resume(ctx, *resumeID, opts); err != nil {
			return err
		}
		sid = *resumeID
	} else {
		fmt.Printf("[%s] starting new session in %s...\n", h, *cwd)
		sid, err = ad.Start(ctx, opts)
		if err != nil {
			return err
		}
	}
	fmt.Printf("[%s] session ready: %s\n", h, sid)
	fmt.Printf("[%s] prompt: %s\n---\n", h, *prompt)

	startPrompt := time.Now()
	if err := ad.Prompt(ctx, *prompt); err != nil {
		return err
	}

	var deltaCount int
	var firstDelta time.Duration
	stdinReader := bufio.NewReader(os.Stdin)
	for {
		select {
		case <-ctx.Done():
			_ = ad.Cancel(context.Background())
			return ctx.Err()
		case ev, ok := <-ad.Events():
			if !ok {
				fmt.Println("\n--- [stream closed]")
				return nil
			}
			switch ev.Type {
			case core.EventSessionReady:
				if ev.SessionID != "" && ev.SessionID != sid {
					sid = ev.SessionID
					fmt.Fprintf(os.Stderr, "\n[session_id=%s]\n", sid)
				}
			case core.EventTextDelta:
				if deltaCount == 0 {
					firstDelta = time.Since(startPrompt)
				}
				deltaCount++
				fmt.Print(ev.Text)
			case core.EventToolActivity:
				fmt.Fprintf(os.Stderr, "\n[tool %s] %s %s\n", ev.ToolState, ev.ToolName, ev.ToolInfo)
			case core.EventInputRequest:
				req := ev.InputReq
				fmt.Fprintf(os.Stderr, "\n▲ [%s] %s: %s\n", req.Kind, req.Title, req.Details)
				dec := core.InputDecision{RequestID: req.ID, Action: "deny"}
				if *autoApprove {
					dec.Action = "allow_once"
					fmt.Fprintf(os.Stderr, "  -> auto-approving\n")
				} else {
					fmt.Fprintf(os.Stderr, "  [y] allow once / [a] allow always / [n] deny: ")
					line, _ := stdinReader.ReadString('\n')
					switch strings.ToLower(strings.TrimSpace(line)) {
					case "y", "yes":
						dec.Action = "allow_once"
					case "a", "always":
						dec.Action = "allow_always"
					default:
						dec.Action = "deny"
					}
				}
				if err := ad.Respond(ctx, dec); err != nil {
					fmt.Fprintf(os.Stderr, "  respond error: %v\n", err)
				}
			case core.EventError:
				fmt.Fprintf(os.Stderr, "\n[error] %s\n", ev.Error)
			case core.EventTurnDone:
				fmt.Printf("\n---\n[%s] turn complete (session=%s, chunks=%d, ttft=%s, total=%s)\n",
					h, sid, deltaCount, firstDelta.Round(time.Millisecond), time.Since(startPrompt).Round(time.Millisecond))
				if ev.Error != "" {
					return fmt.Errorf("turn failed: %s", ev.Error)
				}
				return nil
			}
		}
	}
}

func runList() error {
	dbPath, err := store.DefaultDBPath()
	if err != nil {
		return err
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	tasks, err := st.ListTasks(false)
	if err != nil {
		return err
	}
	if len(tasks) == 0 {
		fmt.Println("No saved tasks yet.")
		return nil
	}
	for _, t := range tasks {
		fmt.Printf("%-12s %-8s %-24s %s\n", t.State, t.ActiveHarness, t.Name, t.Cwd)
	}
	return nil
}

func runDiscover(args []string) error {
	fs := flag.NewFlagSet("discover", flag.ContinueOnError)
	by := fs.String("by", "provider", "Group by: provider, status, or folder")
	harnessFlag := fs.String("harness", "", "Filter to one harness (agy, codex, claude)")
	cwdFilter := fs.String("cwd", "", "Filter to folders containing substring")
	limit := fs.Int("limit", 20, "Max sessions per provider")
	if err := fs.Parse(args); err != nil {
		return err
	}

	var harnesses []core.Harness
	if *harnessFlag != "" {
		h, ok := core.ParseHarness(*harnessFlag)
		if !ok {
			return fmt.Errorf("unknown harness %q", *harnessFlag)
		}
		harnesses = []core.Harness{h}
	}

	groupKey := discover.GroupByProvider
	switch strings.ToLower(*by) {
	case "server":
		if err := runServer(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "server error: %v\n", err)
			os.Exit(1)
		}
	case "peer":
		if err := runPeerCLI(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "peer error: %v\n", err)
			os.Exit(1)
		}
	case "status":
		groupKey = discover.GroupByStatus
	case "folder", "dir", "cwd":
		groupKey = discover.GroupByFolder
	case "provider", "harness":
		groupKey = discover.GroupByProvider
	default:
		return fmt.Errorf("unknown --by %q (expected provider, status, or folder)", *by)
	}

	dbPath, err := store.DefaultDBPath()
	if err != nil {
		return err
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	mgr, err := manager.New(st, "")
	if err != nil {
		return err
	}
	defer mgr.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	res := mgr.Discover(ctx, discover.Options{
		Harnesses:    harnesses,
		CwdFilter:    *cwdFilter,
		LimitPerProv: *limit,
	})

	groups := discover.Organize(res.Sessions, groupKey)
	if len(groups) == 0 {
		fmt.Println("No sessions discovered.")
	}
	home, _ := os.UserHomeDir()
	shortDir := func(p string) string {
		if p == "" {
			return "-"
		}
		if home != "" && strings.HasPrefix(p, home) {
			return "~" + strings.TrimPrefix(p, home)
		}
		return p
	}

	for _, g := range groups {
		label := g.Label
		if groupKey == discover.GroupByFolder && label != "(no folder)" {
			label = shortDir(label)
		}
		fmt.Printf("\n=== %s (%d) ===\n", strings.ToUpper(label), len(g.Sessions))
		for _, s := range g.Sessions {
			mark := " "
			if s.Imported {
				mark = "*"
			}
			age := "-"
			if !s.UpdatedAt.IsZero() {
				d := time.Since(s.UpdatedAt)
				switch {
				case d < time.Minute:
					age = "now"
				case d < time.Hour:
					age = fmt.Sprintf("%dm", int(d.Minutes()))
				case d < 24*time.Hour:
					age = fmt.Sprintf("%dh", int(d.Hours()))
				default:
					age = fmt.Sprintf("%dd", int(d.Hours()/24))
				}
			}
			sid := s.SessionID
			if len(sid) > 12 {
				sid = sid[:12]
			}
			title := s.Title
			if len([]rune(title)) > 42 {
				title = string([]rune(title)[:41]) + "…"
			}
			fmt.Printf(" %s %-7s %-11s %-4s %-42s  %-12s  %s\n",
				mark, s.Harness, s.Status, age, title, sid, shortDir(s.Cwd))
		}
	}

	for _, h := range []core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude} {
		if e, ok := res.Errors[h]; ok && e != "" {
			fmt.Fprintf(os.Stderr, "\n[warn] %s discovery: %s\n", h, e)
		}
	}
	return nil
}

func runAttach(args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: dxh attach <agy|codex|claude> <session-id> [--name ...] [--cwd ...]")
	}
	h, ok := core.ParseHarness(args[0])
	if !ok {
		return fmt.Errorf("unknown harness %q", args[0])
	}
	sessionID := args[1]

	fs := flag.NewFlagSet("attach", flag.ContinueOnError)
	name := fs.String("name", "", "Custom session name in dxh")
	cwd := fs.String("cwd", "", "Working directory")
	if err := fs.Parse(args[2:]); err != nil {
		return err
	}

	dbPath, err := store.DefaultDBPath()
	if err != nil {
		return err
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	mgr, err := manager.New(st, "")
	if err != nil {
		return err
	}
	defer mgr.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	t, err := mgr.ImportSession(ctx, discover.Session{
		Harness:   h,
		SessionID: sessionID,
		Cwd:       *cwd,
		Title:     *name,
	}, *name)
	if err != nil {
		return err
	}
	fmt.Printf("Attached %s session %s as %q (cwd: %s)\n", t.ActiveHarness, sessionID, t.Name, t.Cwd)
	return nil
}

func runParked(args []string) error {
	dbPath, err := store.DefaultDBPath()
	if err != nil {
		return err
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	items, err := st.ListParkedItems()
	if err != nil {
		return err
	}
	if len(args) > 0 {
		q := strings.TrimSpace(strings.Join(args, " "))
		qLow := strings.ToLower(q)
		for _, p := range items {
			if p.ID == q || strings.HasPrefix(strings.ToLower(p.ID), qLow) || strings.EqualFold(p.Title, q) || strings.Contains(strings.ToLower(p.Title), qLow) {
				fmt.Println(strings.TrimSpace(p.Content))
				return nil
			}
		}
		return fmt.Errorf("no parked discussion matching %q", q)
	}
	if len(items) == 0 {
		fmt.Println("No parked discussions yet. Run /park [topic] inside a dxh chat to create one.")
		return nil
	}
	for _, p := range items {
		src := string(p.SourceHarness)
		if src == "" {
			src = "-"
		}
		fmt.Printf("%-14s  [%-6s]  %-36s  %s\n", p.ID, src, p.Title, p.FilePath)
	}
	return nil
}

func runUsage(args []string) error {
	fs := flag.NewFlagSet("usage", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "Output usage & weekly limits as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	var persisted map[core.Harness]core.ProviderUsage
	if dbPath, err := store.DefaultDBPath(); err == nil {
		if st, err := store.Open(dbPath); err == nil {
			persisted, _ = st.ListProviderUsage()
			_ = st.Close()
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	usageMap := discover.FetchAllUsage(ctx, persisted)

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(usageMap)
	}

	now := time.Now()
	fmt.Println("dxh usage & limits (remaining)")
	for _, h := range []core.Harness{core.HarnessCodex, core.HarnessClaude, core.HarnessAgy} {
		u := usageMap[h]
		wins := discover.MergeUsageWindows(u.Windows, nil, now)
		header := fmt.Sprintf("\n[%s]", h)
		if u.Plan != "" {
			header += " " + u.Plan
		}
		if u.ResetCredits > 0 {
			header += fmt.Sprintf(" (%d reset credits)", u.ResetCredits)
		}
		if len(wins) == 0 {
			switch h {
			case core.HarnessAgy:
				header += "  (exact 5h/weekly % in native agy /usage)"
			case core.HarnessClaude:
				header += "  (live 5h/weekly % updates during Claude turns)"
			}
		}
		fmt.Println(header)

		var win5h, winWeekly *core.UsageWindow
		var extras []core.UsageWindow
		for _, w := range wins {
			wCopy := w
			switch {
			case win5h == nil && w.IsFiveHour():
				win5h = &wCopy
			case winWeekly == nil && w.IsWeekly():
				winWeekly = &wCopy
			default:
				extras = append(extras, wCopy)
			}
		}

		formatCLIWindow := func(label string, w *core.UsageWindow, fallback, activity string) {
			if w != nil {
				resetStr := ""
				if !w.ResetsAt.IsZero() {
					if d := w.ResetsAt.Sub(now); d > 0 {
						days := int(d / (24 * time.Hour))
						hours := int((d % (24 * time.Hour)) / time.Hour)
						if days > 0 {
							resetStr = fmt.Sprintf("  resets in %dd %dh (%s)", days, hours, w.ResetsAt.Local().Format("Mon Jan 02 15:04"))
						} else {
							mins := int((d % time.Hour) / time.Minute)
							resetStr = fmt.Sprintf("  resets in %dh %dm", hours, mins)
						}
					}
				}
				actSuffix := ""
				if activity != "" {
					actSuffix = "  ·  " + activity
				}
				if w.HasPercent {
					rem := max(0.0, min(100.0, 100.0-w.UsedPercent))
					if w.Status == "rejected" {
						rem = 0
					}
					remInt := int(math.Round(rem))
					filled := min(16, max(0, int(math.Round(rem/100.0*16))))
					bar := strings.Repeat("█", filled) + strings.Repeat("░", 16-filled)
					fmt.Printf("  %-9s %s %3d%% left%s%s\n", label, bar, remInt, resetStr, actSuffix)
				} else {
					fmt.Printf("  %-9s %s%s%s\n", label, w.Status, resetStr, actSuffix)
				}
				return
			}
			line := fallback
			if activity != "" {
				if line != "" {
					line += "  ·  " + activity
				} else {
					line = activity
				}
			}
			if line == "" {
				line = "—"
			}
			fmt.Printf("  %-9s %s\n", label, line)
		}

		tok5h := u.Local5h.InputTokens + u.Local5h.OutputTokens + u.Local5h.CacheTokens
		tok7d := u.Local7d.InputTokens + u.Local7d.OutputTokens + u.Local7d.CacheTokens
		act5h := ""
		if tok5h > 0 || u.Local5h.Sessions > 0 {
			act5h = fmt.Sprintf("%s tok · %d sess", core.CompactTokens(tok5h), u.Local5h.Sessions)
		}
		act7d := ""
		if tok7d > 0 || u.Local7d.Sessions > 0 || u.Local7d.CostUSD >= 0.01 {
			act7d = fmt.Sprintf("%s tok · %d sess", core.CompactTokens(tok7d), u.Local7d.Sessions)
			if u.Local7d.CostUSD >= 0.01 {
				act7d += fmt.Sprintf(" · $%.2f", u.Local7d.CostUSD)
			}
		}
		fb5h := "—"
		if h == core.HarnessCodex && winWeekly != nil && win5h == nil && u.Plan != "" {
			fb5h = "no 5h cap on " + u.Plan
		}
		formatCLIWindow("5h", win5h, fb5h, act5h)
		formatCLIWindow("Weekly", winWeekly, "—", act7d)
		for i := range extras {
			ew := extras[i]
			formatCLIWindow(ew.Label, &ew, "", "")
		}
	}
	return nil
}
