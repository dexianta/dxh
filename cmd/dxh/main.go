package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/backend"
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
	case "sessions", "ps", "read", "send", "spawn", "topics", "hq", "cron", "schedule", "mcp", "discover", "attach",
		"probe", "ls", "parked", "usage", "limits", "skill", "update", "self-update",
		"server", "relay", "gateway", "work", "_server", "peer", "doctor", "status", "tmux-status", "pixel-demo", "version", "help":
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
	case "topics", "hq":
		run := runBridgeTopics
		if os.Args[1] == "hq" {
			run = runBridgeHQ
		}
		if err := run(bridge.NewClient(""), os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "cron", "schedule":
		if err := runBridgeCron(bridge.NewClient(""), os.Args[2:], os.Stdin, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "cron error: %v\n", err)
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
	case "server", "_server":
		// `dxh server` is the session server windows attach to (and the old relay alias, see
		// server_route.go); `dxh _server` is the same for windows and restarts to run, never
		// the relay.
		args := os.Args[2:]
		route, warn := routeServer(args, os.Getenv)
		if os.Args[1] == "_server" {
			if route == routeRelay || route == routeAccountServer {
				route = routeSession
			}
			warn = ""
		}
		if warn != "" {
			fmt.Fprintln(os.Stderr, warn)
		}
		switch route {
		case routeControl:
			if err := runServerControl(args[0], args[1:], os.Stdout, os.Stderr); err != nil {
				fmt.Fprintf(os.Stderr, "dxh: %v\n", err)
				os.Exit(1)
			}
		case routeAccountServer:
			serverArgs := args
			if len(serverArgs) > 0 && strings.HasPrefix(serverArgs[0], "-") {
				serverArgs = append([]string{"serve"}, serverArgs...)
			}
			if err := runGateway(serverArgs, os.Stdout); err != nil && !errors.Is(err, flag.ErrHelp) {
				fmt.Fprintf(os.Stderr, "server error: %v\n", err)
				os.Exit(1)
			}
		case routeRelay:
			if err := runRelay(args, os.Stdout); err != nil {
				fmt.Fprintf(os.Stderr, "relay error: %v\n", err)
				os.Exit(1)
			}
		default:
			if err := runSessionServer(args, os.Stderr); err != nil {
				if errors.Is(err, errServerRunning) {
					if !slices.Contains(args, "--spawned") { // a spawned one logged it already
						fmt.Fprintf(os.Stderr, "dxh server error: %v\n", err)
					}
					os.Exit(exitServerRunning)
				}
				fmt.Fprintf(os.Stderr, "dxh server error: %v\n", err)
				os.Exit(1)
			}
		}
	case "gateway":
		if err := runGateway(os.Args[2:], os.Stdout); err != nil && !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(os.Stderr, "gateway error: %v\n", err)
			os.Exit(1)
		}
	case "work":
		if err := runWorkCLI(os.Args[2:], os.Stdout); err != nil && !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(os.Stderr, "work error: %v\n", err)
			os.Exit(1)
		}
	case "relay":
		if err := runRelay(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "relay error: %v\n", err)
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
		if len(os.Args) == 3 && (os.Args[2] == "--tmux" || os.Args[2] == "--bar") {
			runTmuxStatus(os.Stdout)
			return
		}
		if err := runServerControl(backend.ControlStatus, os.Args[2:], os.Stdout, os.Stderr); err != nil {
			fmt.Fprintf(os.Stderr, "dxh: %v\n", err)
			os.Exit(1)
		}
	case "tmux-status":
		runTmuxStatus(os.Stdout)
	case "pixel-demo":
		if err := runPixelDemo(os.Args[2:], os.Stdin, os.Stdout); err != nil && !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(os.Stderr, "pixel-demo error: %v\n", err)
			os.Exit(1)
		}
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
  dxh [--db <path>]                         Open a dxh window (on the dxh server, which it starts if none runs)
  dxh . | <path> | --dir [path]             A window showing only that folder and its worktrees
  dxh sessions [--json]                     List live sessions on the dxh server (alias: ps)
  dxh read <session> [--limit N] [--json]   Read recent turns from another dxh session
  dxh send <session> <msg...> [--no-wait]   Send a message to another session (waits by default)
  dxh spawn <harness> [prompt...] [flags]   Spawn an agy/codex/claude session (optional --topic <slug>)
  dxh topics [list|set|show|search|log|index]   Read or update project topics and ledger entries
  dxh cron [list|add|edit|enable|disable|run|history|rm]   Scheduled jobs: prompts run on a schedule (alias: schedule)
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
  dxh gateway serve|user|host|join          Run the login portal or manage user and host enrollment
  dxh work serve|check|init [flags]         Run a company/admin Work server with built-in LLM agent loop & integrations
  dxh relay [--listen :8787] [flags]        Run the self-hostable phone relay (PWA loads from GitHub Pages)
  dxh server [status|stop|restart [--now]]  The session server windows attach to (started for you); or control it
  dxh status [--db path]                    Show running dxh server status (alias for dxh server status)
  dxh tmux-status                           Print live attention badge for tmux status bar (silent when idle)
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
			// Before 0.3.0 it kept a second dxh from switching to the first one's tmux pane.
			// Windows share the server now; still accepted so scripts keep working.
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

	wb, err := attachToServer(opts)
	if err != nil {
		return err
	}

	var model *tui.Model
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
		wb.close()
	}
	defer cleanup()

	model = tui.NewModel(wb.backend)
	if wb.peerDialer != nil {
		model.SetPeerDialer(wb.peerDialer)
	}
	if opts.scopeDir != "" {
		model.SetScopeDir(opts.scopeDir)
	}
	model.SeedPixel(uint32(time.Now().UnixNano())) // each launch's /pixel scenes differ in small details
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
	// A /reload restarts this window, and when the user confirms restarting a busy server
	// (or arms wait-until-idle), execReload / this controller forwards the restart to the server.
	model.SetReloadHooks(nil, reloadOut.KeepAltScreenOnExit)
	model.SetServerController(&tui.ServerController{
		Status: func(ctx context.Context) (tui.ServerStatusSnapshot, error) {
			return queryServerStatus(ctx, opts.dbPath)
		},
		Restart: func(ctx context.Context, now bool) error {
			return requestServerRestart(ctx, opts.dbPath, now)
		},
	})

	altScreenHandedOff = true
	p := tea.NewProgram(model, tea.WithOutput(reloadOut), tea.WithAltScreen(), tea.WithMouseAllMotion(), tea.WithReportFocus())
	go func() {
		select {
		case <-wb.lost:
			p.Quit()
		case <-wb.done:
		}
	}()
	finalModel, runErr := p.Run()
	close(wb.done)
	if runErr != nil {
		reloadOut.RestoreMainScreen()
		return runErr
	}
	// A reload the window asked for goes ahead even if the server went meanwhile: after
	// /update to a dxh from before 0.3.0, the server stops so that one can open the database.
	if fm, ok := finalModel.(*tui.Model); ok {
		if req := fm.ReloadRequest(); req != nil {
			// syscall.Exec replaces the current process and skips deferred calls; flush & close everything first.
			cleanup()
			if err := execReload(req, reloadOut.KeptAltScreen(), opts.dbPath); err != nil {
				reloadOut.RestoreMainScreen()
				return err
			}
			return nil
		}
	}
	select {
	case <-wb.lost:
		reloadOut.RestoreMainScreen()
		err := wb.lostErr()
		if errors.Is(err, backend.ErrServerStopped) {
			// Stopped on purpose (`dxh server stop`): not a failure of this window.
			fmt.Fprintln(os.Stderr, "dxh: the dxh server was stopped, so this window closed. Run dxh to start it again.")
			return nil
		}
		return err
	default:
	}
	reloadOut.RestoreMainScreen()
	return nil
}

func runTmuxStatus(w io.Writer) {
	p := manager.DefaultStatusPath()
	if p == "" {
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	if s := strings.TrimSpace(string(b)); s != "" {
		fmt.Fprintln(w, s)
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

	ctx, cancel := context.WithTimeout(context.Background(), 11*time.Second)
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

		lblW := 9
		for _, ew := range extras {
			if len(ew.Label) > lblW {
				lblW = len(ew.Label)
			}
		}

		formatCLIWindow := func(label string, w *core.UsageWindow, fallback, activity string) {
			if w != nil {
				resetStr := ""
				if !w.ResetsAt.IsZero() {
					if d := w.ResetsAt.Sub(now); d > 0 {
						days := int(d / (24 * time.Hour))
						hours := int((d % (24 * time.Hour)) / time.Hour)
						mins := int((d % time.Hour) / time.Minute)
						switch {
						case days > 0:
							resetStr = fmt.Sprintf("  resets in %dd %dh (%s)", days, hours, w.ResetsAt.Local().Format("Mon Jan 02 15:04"))
						case hours > 0 && mins > 0:
							resetStr = fmt.Sprintf("  resets in %dh %dm", hours, mins)
						case hours > 0:
							resetStr = fmt.Sprintf("  resets in %dh", hours)
						default:
							resetStr = fmt.Sprintf("  resets in %dm", max(1, mins))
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
					fmt.Printf("  %-*s %s %3d%% left%s%s\n", lblW, label, bar, remInt, resetStr, actSuffix)
				} else {
					fmt.Printf("  %-*s %s%s%s\n", lblW, label, w.Status, resetStr, actSuffix)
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
			fmt.Printf("  %-*s %s\n", lblW, label, line)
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

	printCLIDailyTokens(usageMap, now)
	return nil
}

func printCLIDailyTokens(usageMap map[core.Harness]core.ProviderUsage, now time.Time) {
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	firstDay := todayStart.AddDate(0, 0, -(discover.UsageDailyDays - 1))
	type dayRow struct {
		date            string
		total, in, out  int64
		cache           int64
		codex, claude   int64
		agy             int64
		sessions        int
		cost            float64
	}
	days := make([]dayRow, discover.UsageDailyDays)
	idxByDate := make(map[string]int, discover.UsageDailyDays)
	for i := range days {
		k := firstDay.AddDate(0, 0, i).Format("2006-01-02")
		days[i].date = k
		idxByDate[k] = i
	}
	var sum14, sum7, maxDay int64
	for _, h := range []core.Harness{core.HarnessCodex, core.HarnessClaude, core.HarnessAgy} {
		for _, d := range usageMap[h].Daily {
			i, ok := idxByDate[d.Date]
			if !ok {
				continue
			}
			tot := d.TotalTokens()
			days[i].total += tot
			days[i].in += d.InputTokens
			days[i].out += d.OutputTokens
			days[i].cache += d.CacheTokens
			days[i].sessions += d.Sessions
			days[i].cost += d.CostUSD
			switch h {
			case core.HarnessCodex:
				days[i].codex += tot
			case core.HarnessClaude:
				days[i].claude += tot
			case core.HarnessAgy:
				days[i].agy += tot
			}
		}
	}
	for i, d := range days {
		sum14 += d.total
		if i >= len(days)-7 {
			sum7 += d.total
		}
		if d.total > maxDay {
			maxDay = d.total
		}
	}
	if sum14 == 0 {
		return
	}
	todayTot := days[len(days)-1].total
	fmt.Printf("\n[personal token usage · last %dd]  today %s · 7d %s · 14d %s · avg %s/d\n",
		discover.UsageDailyDays,
		core.CompactTokens(todayTot),
		core.CompactTokens(sum7),
		core.CompactTokens(sum14),
		core.CompactTokens(sum14/int64(len(days))),
	)
	const barWidth = 24
	for i, d := range days {
		t, _ := time.ParseInLocation("2006-01-02", d.date, now.Location())
		lbl := t.Format("Mon 02")
		if i == len(days)-1 {
			lbl = "Today "
		}
		filled := 0
		if maxDay > 0 && d.total > 0 {
			filled = max(1, int(math.Round(float64(d.total)/float64(maxDay)*barWidth)))
		}
		bar := strings.Repeat("█", filled) + strings.Repeat("░", barWidth-filled)
		fmt.Printf("  %-6s  %s  %7s  (codex %-6s · claude %-6s · agy %-6s)\n",
			lbl, bar, core.CompactTokens(d.total),
			core.CompactTokens(d.codex), core.CompactTokens(d.claude), core.CompactTokens(d.agy))
	}
}
