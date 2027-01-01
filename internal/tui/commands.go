package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

type slashArgOption struct {
	Value string // subcommand / argument token completed on Tab/Enter
	Desc  string // concise explanation of this option
}

type slashCommand struct {
	Name            string           // without leading "/"
	Args            string           // optional arg hint, e.g. "<name>"
	Desc            string           // one-line summary in command list
	Details         string           // extended usage / tip shown after Tab or space
	Options         []slashArgOption // selectable subcommand options shown after "/cmd "
	NeedsArgs       bool             // if true and invoked without args via Enter, autocomplete instead of executing
	HiddenWhenEmpty bool             // hide pure aliases on bare "/" while still matching when typed
}

// Window commands affect the viewing terminal regardless of which host owns
// the session. Both menus use the same definitions, options and handlers.
var windowCommands = map[string]func(*Model, string){
	"pixel":    (*Model).setPixelCommand,
	"spinner":  (*Model).setSpinnerCommand,
	"icon":     (*Model).setSpinnerCommand,
	"sidebar":  func(m *Model, _ string) { m.toggleHQSide() },
	"expand":   func(m *Model, _ string) { m.expandTools = !m.expandTools },
	"thinking": func(m *Model, _ string) { m.showThinking = !m.showThinking },
	"sticky": func(m *Model, args string) {
		arg := strings.ToLower(strings.TrimSpace(args))
		switch arg {
		case "on", "show":
			m.hideStickyPrompt = false
		case "off", "hide":
			m.hideStickyPrompt = true
		default:
			m.hideStickyPrompt = !m.hideStickyPrompt
		}
		if m.hideStickyPrompt {
			m.stickyPromptY = -1
			m.olderHistoryBannerY = -1
			m.setToast("Sticky question header OFF (/sticky to re-enable)")
		} else {
			m.setToast("Sticky question header ON")
		}
	},
}

var slashCommands = []slashCommand{
	{
		Name:    "new",
		Args:    "[agy|codex|claude] [name]",
		Desc:    "Create a new session",
		Details: "No arg opens the new-session modal; pass a harness and optional name to create immediately.",
		Options: []slashArgOption{
			{Value: "agy", Desc: "Start a new Antigravity session in this folder"},
			{Value: "codex", Desc: "Start a new Codex session in this folder"},
			{Value: "claude", Desc: "Start a new Claude Code session in this folder"},
		},
	},
	{
		Name:    "fork",
		Args:    "[@peer [--isolated]] [agy|codex|claude] [-w|--shared] [--auto|--ask] [--no-context] [prompt] | pull @peer <id> | gc",
		Desc:    "Fork this session: here, onto another harness, or to a peer (smart worktree)",
		Details: "No arg opens the fork modal. Smart worktree default: shares this folder when clean, creates an isolated worktree when local changes exist (confirms before forking unless -w or --shared is passed). Same-harness shared forks keep full native history; empty sessions switch harness in-place.",
		Options: []slashArgOption{
			{Value: "", Desc: "Choose the harness, folder and more in a dialog"}, // first, so Enter on a bare "/fork " never forks by accident
			{Value: "agy", Desc: "Fork onto Antigravity"},
			{Value: "codex", Desc: "Fork onto Codex"},
			{Value: "claude", Desc: "Fork onto Claude Code"},
			{Value: "-w", Desc: "Explicitly create an isolated git worktree (skip confirmation)"},
			{Value: "--shared", Desc: "Explicitly share the current folder without a worktree (skip confirmation)"},
			{Value: "--isolated", Desc: "With @peer: use an isolated mirror even if the peer has a clone"},
			{Value: "--no-context", Desc: "Start with a fresh conversation (no carried context)"},
			{Value: "--auto", Desc: "Start forked session in auto-approve mode"},
			{Value: "--ask", Desc: "Start forked session in ask permission mode"},
			{Value: "pull", Desc: "Pull commits/WIP back from a remote fork (@peer <task_id>)"},
			{Value: "gc", Desc: "Clean up orphaned fork worktrees (add --force for dirty ones)"},
		},
	},
	{
		Name:    "peer",
		Args:    "[view <name>|list|listen [addr|off]|share|add <uri>|ping [name]|tasks <name>|update <name>|remove <name>]",
		Desc:    "Register, stream, update, and manage peer dxh instances",
		Details: "Peer-to-peer pairing over Tailscale or HTTPS. Use /peer view <name> to swap your TUI onto a peer's live sessions (Ctrl+C returns to local).",
		Options: []slashArgOption{
			{Value: "view", Desc: "Swap your TUI lens onto a peer's live sessions (Ctrl+C back to local)"},
			{Value: "share", Desc: "Start peer listener and mint a 10m one-time dxh-peer:// invite URI"},
			{Value: "add", Desc: "Pair with another dxh peer using its dxh-peer:// invite URI"},
			{Value: "list", Desc: "List registered peers and local peer listener status"},
			{Value: "listen", Desc: "Start (or stop with 'off') the dedicated peer HTTP listener"},
			{Value: "ping", Desc: "Check peer connectivity, version, and installed harnesses"},
			{Value: "tasks", Desc: "List your forked sessions running on a remote peer"},
			{Value: "update", Desc: "Update a remote peer to the latest verified GitHub Release & reload it"},
			{Value: "remove", Desc: "Remove a peer and immediately revoke its inbound token"},
		},
	},
	{
		Name:    "note",
		Args:    "[idea / note]",
		Desc:    "Save a quick note linked to this folder & context",
		Details: "Stashes a note without sending a prompt. No arg opens Notes & Parked.",
	},
	{
		Name:    "park",
		Args:    "[topic / note]",
		Desc:    "Open parked list below input, or park a topic",
		Details: "Parks a self-contained topic brief for later. No arg opens the Parked list.",
	},
	{
		Name:    "btw",
		Args:    "[side question|copy|connection]",
		Desc:    "Ask an ephemeral side question without polluting chat history",
		Details: "Runs a quick side query in a floating card; history of this session stays untouched.",
		Options: []slashArgOption{
			{Value: "copy", Desc: "Copy the latest /btw answer to clipboard"},
			{Value: "connection", Desc: "Choose a harness or API provider for side questions"},
		},
	},
	{
		Name:    "model",
		Args:    "[model-id] [effort]",
		Desc:    "View or change the active model and reasoning effort",
		Details: "No arg opens the interactive model & effort picker. Example: /model gpt-5.4 high",
	},
	{
		Name:    "brief",
		Args:    "[focus|copy|connection|close]",
		Desc:    "Summarize what's latest in this session without polluting chat history",
		Details: "Shows a quick catch-up card (latest status, done, open/next) below the input box.",
		Options: []slashArgOption{
			{Value: "copy", Desc: "Copy the latest /brief summary to clipboard"},
			{Value: "connection", Desc: "Choose the LLM connection used for briefs"},
			{Value: "close", Desc: "Hide the /brief card"},
		},
	},
	{
		Name:    "review",
		Args:    "[agy|codex|claude...] [focus]",
		Desc:    "Spawn one read-only reviewer sub-agent per installed harness",
		Details: "Carries this session's implementation idea + git context into 1 sub-agent per available harness (agy, codex, claude). Pass harness names to subset or add a focus prompt.",
		Options: []slashArgOption{
			{Value: "agy", Desc: "Review with Antigravity"},
			{Value: "codex", Desc: "Review with Codex"},
			{Value: "claude", Desc: "Review with Claude Code"},
		},
	},
	{
		Name:    "supervise",
		Args:    "[instruction] | off | on",
		Desc:    "Have another agent check each turn and keep this session going until it's done",
		Details: "Then pick the agent and its model. After every turn the supervisor looks at the work, may fix things itself, and sends this session back, says it's done, or asks you. Without an instruction it sees that your last request gets done.",
		Options: []slashArgOption{
			{Value: "", Desc: "See that my last request gets done"},
			{Value: "off", Desc: "Turn supervision off"},
			{Value: "on", Desc: "Turn it back on as it was"},
		},
	},
	{
		Name:    "sub",
		Args:    "[agy|codex|claude] <prompt>",
		Desc:    "Spin off a task into a parallel sub-agent without distracting this thread (Ctrl+G)",
		Details: "Starts working immediately in a child session shown in the Chat sub-agent dock; leaves the main thread untouched. Alias: /side.",
		Options: []slashArgOption{
			{Value: "agy", Desc: "Run the side task with Antigravity"},
			{Value: "codex", Desc: "Run the side task with Codex"},
			{Value: "claude", Desc: "Run the side task with Claude Code"},
		},
	},
	{
		Name:    "permission",
		Args:    "[agy|codex|claude|auto|ask]",
		Desc:    "Tune per-provider permissions, sandbox & safety guard",
		Details: "No arg opens the full per-provider permissions & safety panel.",
		Options: []slashArgOption{
			{Value: "auto", Desc: "Auto-approve safe tools (with destructive-command guard)"},
			{Value: "ask", Desc: "Require confirmation before every tool call"},
			{Value: "agy", Desc: "Open Antigravity permission & sandbox settings"},
			{Value: "codex", Desc: "Open Codex permission & sandbox settings"},
			{Value: "claude", Desc: "Open Claude Code permission & sandbox settings"},
		},
	},
	{Name: "usage", Desc: "View weekly & 5h usage limits across harnesses", Details: "Shows live quota and rate-limit windows across agy, codex, and claude."},
	{
		Name:    "skills",
		Args:    "[query|agy|codex|claude|project]",
		Desc:    "Browse & insert skills across project and harnesses",
		Details: "Pass a scope below or type any search query to filter skills.",
		Options: []slashArgOption{
			{Value: "project", Desc: "Show skills defined in this repository"},
			{Value: "agy", Desc: "Show Antigravity skills"},
			{Value: "codex", Desc: "Show Codex skills"},
			{Value: "claude", Desc: "Show Claude Code skills"},
		},
	},
	{
		Name:    "theme",
		Args:    "[midnight|tokyo|synthwave|catppuccin|ember|emerald]",
		Desc:    "Switch color theme with live preview",
		Details: "No arg opens the interactive theme picker with live preview (saved across restarts).",
		Options: []slashArgOption{
			{Value: "midnight", Desc: "Crisp slate, sky blue & soft lavender (default)"},
			{Value: "tokyo", Desc: "Luminous indigo-blue, violet & soft sakura"},
			{Value: "synthwave", Desc: "Electric cyan, neon orchid & solar gold pop"},
			{Value: "catppuccin", Desc: "Mocha pastel mauve, sapphire, peach & mint"},
			{Value: "ember", Desc: "Warm sunset coral, molten gold & rose"},
			{Value: "emerald", Desc: "Fresh mint, electric jade & crisp aqua"},
		},
	},
	spinnerSlashCommand("spinner"),
	spinnerSlashCommand("icon"),
	{
		Name:    "voice",
		Args:    "[send]",
		Desc:    "Dictate into the composer using local Whisper (Alt+M)",
		Details: "Records from your default mic (ffmpeg + whisper-cli + ~/.dxh/models/whisper.bin). Enter stops & inserts text; Alt+S (or /voice send) sends immediately; Esc cancels.",
		Options: []slashArgOption{
			{Value: "send", Desc: "Dictate and send immediately when you stop"},
		},
	},
	{
		Name:            "mic",
		Args:            "[send]",
		Desc:            "Alias for /voice (dictate into the composer)",
		HiddenWhenEmpty: true,
	},
	{Name: "diff", Desc: "Inspect git working-tree changes & file diffs inline", Details: "Browse modified & untracked files in this repo and view unified diffs inline."},
	{
		Name: "clear", Args: "[--fresh]", Desc: "Hide completed work in this window",
		Details: "Use /restore to reveal hidden work. Use /clear --fresh to start an empty thread and carry unfinished agents forward.",
		Options: []slashArgOption{{Value: "--fresh", Desc: "Archive finished work and start an empty thread"}},
	},
	{Name: "restore", Desc: "Show work hidden by /clear"},
	{Name: "compact", Args: "[focus]", Desc: "Compact context into a fresh thread on this harness", Details: "Summarizes the conversation into a fresh thread. Optional focus guides what to preserve."},
	{
		Name:    "notify",
		Args:    "[on|off]",
		Desc:    "Toggle unfocused desktop/bell alerts on finish or prompt",
		Details: "No arg toggles notifications on/off when the terminal window is unfocused.",
		Options: []slashArgOption{
			{Value: "on", Desc: "Enable desktop & bell alerts when unfocused"},
			{Value: "off", Desc: "Mute desktop & bell alerts"},
		},
	},
	{
		Name:    "copy",
		Args:    "[code|N]",
		Desc:    "Copy last assistant reply (or code block #N) to clipboard",
		Details: "No arg copies the full last assistant reply; pass a number N to copy code block #N.",
		Options: []slashArgOption{
			{Value: "code", Desc: "Copy the latest fenced code block from the last reply"},
		},
	},
	{Name: "find", Args: "[query]", Desc: "Alias for /grep (search this chat)", Details: "Alias for /grep.", HiddenWhenEmpty: true},
	{Name: "grep", Args: "[query]", Desc: "Search this chat", Details: "Finds your words in any order, and close spellings when nothing matches exactly. Enter or ↑ goes to older matches, ↓ to newer ones; Esc closes and stays there. Ctrl+F opens it too."},
	topicsSlashCommand("topics"),
	cronSlashCommand("cron"),
	cronSlashCommand("schedule"),
	{Name: "agents", Desc: "Open Topics & Agents or return from a sub-agent to Main"},
	topicsSlashCommand("hq"),
	{Name: "sessions", Desc: "Back to the Catalog (session list; also ← or Esc on empty input)", Details: "Returns to the multi-project Catalog inbox."},
	{Name: "rename", Args: "<new-name>", Desc: "Rename the current session", Details: "Updates the display name in Catalog, sidebar, and mobile. Example: /rename auth refactor"},
	{Name: "auto", Desc: "Enable auto-approve permissions (with side-effect guard)", Details: "Shortcut for /permission auto on the active task.", HiddenWhenEmpty: true},
	{Name: "ask", Desc: "Require confirmation before every tool call", Details: "Shortcut for /permission ask on the active task.", HiddenWhenEmpty: true},
	{Name: "send", Args: "<session> <message>", Desc: "Send a message to another session", Details: "Relays a prompt to a sibling session by name. Example: /send backend check tests", NeedsArgs: true},
	{Name: "sidebar", Desc: "Show or hide the right panel (Ctrl+\\)"},
	{
		Name:    "tips",
		Args:    "[on|off]",
		Desc:    "Show or hide the ✦ tip card in Chat (remembered)",
		Details: "No arg toggles tip cards on/off (persisted across restarts).",
		Options: []slashArgOption{
			{Value: "on", Desc: "Show the ✦ tip card in the top-right of Chat"},
			{Value: "off", Desc: "Hide tip cards (remembered across restarts)"},
		},
	},
	{
		Name:    "pixel",
		Args:    "[<scene>|color|mono|trivia|on|off]",
		Desc:    "Toggle the ambient pixel scene behind the chat (remembered)",
		Details: "Your typing powers the scene; Enter fires a little flourish. Click the corner HUD to cycle.",
		Options: []slashArgOption{
			{Value: "embers", Desc: "A bonfire — typing feeds the flames; Enter: a gust blows embers downwind"},
			{Value: "blackhole", Desc: "Centered black hole fed by a companion star, an orbiting world & slingshot encounters"},
			{Value: "icefish", Desc: "Ice fishing beside an igloo on an Arctic night — typing blows the snow; Enter: a catch"},
			{Value: "pond", Desc: "Rain on a still pond at night — rings spread; Enter: a carp rises"},
			{Value: "shore", Desc: "A night shore — typing raises the surf, Enter lights the breakers blue"},
			{Value: "aurora", Desc: "Northern lights rippling across the sky"},
			{Value: "rain", Desc: "A rainstorm — type harder for a downpour, Enter for lightning"},
			{Value: "fireflies", Desc: "Soft lights wandering and blinking; typing stirs them up"},
			{Value: "snow", Desc: "Snowfall that piles up — type fast for a blizzard"},
			{Value: "vending", Desc: "A red vending machine at night — rain, snow or cherry blossom, by the day; Enter buys a drink"},
			{Value: "train", Desc: "A green local train running through the snow past far-off mountains — typing drives it faster; Enter: a burst of speed"},
			{Value: "steam", Desc: "An old coal-fired steam locomotive on the same snowy line — typing drives it faster; Enter: the whistle"},
			{Value: "abyss", Desc: "The deep sea: jellyfish, glowing wakes; Enter trips a burglar alarm"},
			{Value: "jupiter", Desc: "Jupiter and three of its moons — typing turns it faster; Enter: a comet strikes"},
			{Value: "chickens", Desc: "Hens and a rooster in a yard at night — typing drops them a grain; Enter: a handful of corn"},
			{Value: "sheep", Desc: "Sheep grazing on a hillside at night, and their dog — typing sends it round them; Enter: it gathers them"},
			{Value: "sparrows", Desc: "Sparrows on a wire at night — typing stirs the wire; Enter: a clap, and off they fly"},
			{Value: "ducks", Desc: "Ducks and ducklings on dark water — typing drops them an oat; Enter: a handful"},
			{Value: "claw", Desc: "A claw machine full of soft toys, new ones each day, and a cat watching — typing brings petals down; Enter: a play"},
			{Value: "diner", Desc: "A corner diner late at night, after Hopper — typing brings a car by; Enter: a coffee"},
			{Value: "color", Desc: "Full colour palette (default)"},
			{Value: "mono", Desc: "Minimal greys with only your harness colour"},
			{Value: "trivia", Desc: "Show or hide notes on what the scene is showing"},
			{Value: "on", Desc: "Show the ambient pixel scene behind the chat"},
			{Value: "off", Desc: "Hide the pixel scene (remembered across restarts)"},
		},
	},
	{Name: "log", Desc: "Show recent messages and errors (toasts you may have missed)", Details: "Opens the scrollable toast & error log sheet."},
	{
		Name:    "background",
		Args:    "[on|off]",
		Desc:    "Ask claude to run long work in the background so you can keep talking",
		Details: "With it on (the default), claude runs builds, test suites and long searches in the background and ends its turn, so your next message goes straight in; it carries on when the work finishes. Applies to claude sessions started or resumed from now on.",
		Options: []slashArgOption{
			{Value: "on", Desc: "Long work in the background, so you can keep talking (default)"},
			{Value: "off", Desc: "Let claude work in the foreground; new messages wait for its turn"},
		},
	},
	{
		Name:    "subagents",
		Args:    "gc [<hours>|off]",
		Desc:    "Archive sub-agents left idle (default after 24h; off keeps them)",
		Details: "Sub-agents (sessions another session started) idle longer than this are killed & archived like x in the Catalog: never one that's working, needs you, is pinned, is open, or has an active sub-agent of its own. Transcripts and worktrees stay on disk.",
		Options: []slashArgOption{
			{Value: "gc", Desc: "Hours idle before archiving (gc 24, the default) or gc off"},
		},
	},
	{
		Name:    "sticky",
		Args:    "[on|off]",
		Desc:    "Toggle sticky question header while scrolling long answers",
		Details: "Pins your current turn's prompt at the top of the viewport while scrolled down.",
		Options: []slashArgOption{
			{Value: "on", Desc: "Pin the current prompt at the top while scrolling"},
			{Value: "off", Desc: "Hide the sticky question header"},
		},
	},
	{Name: "expand", Desc: "Toggle grouped vs. expanded raw tool calls", Details: "Expands collapsed Explored/Edited file summaries into individual tool rows."},
	{Name: "thinking", Desc: "Toggle compact vs. full thinking prose", Details: "Shows full reasoning traces inline instead of a compact summary."},
	{Name: "history", Desc: "Reload this chat's history from the native store (Ctrl+R; not /reload)", Details: "Re-syncs transcript events from disk without restarting dxh."},
	{Name: "native", Desc: "Pop out to the native harness CLI (Ctrl+O)", Details: "Hands control to the underlying agy / codex / claude CLI in this terminal."},
	{Name: "term", Desc: "A terminal for this session that keeps running (Ctrl+] back to the chat)", Details: "Your shell in this session's folder, full screen. Ctrl+] returns to the chat while it keeps running; /term goes back to it. Ends with the session."},
	{Name: "cancel", Desc: "Cancel the currently running turn", Details: "Interrupts the active agent turn cleanly."},
	{Name: "kill", Desc: "Kill & archive the current session", Details: "Stops any running process and removes this session from the active list."},
	{
		Name:    "remote",
		Args:    "[<host>[:code]|off|rotate|copy|local|clear]",
		Desc:    "Remote phone control — connect to a relay & show QR code",
		Details: "No arg opens the live QR panel. Pass a relay host (e.g. /remote dxh.fdry.dev) to save, connect, and show its QR in one step.",
		Options: []slashArgOption{
			{Value: "on", Desc: "Start remote control & show share URL + QR code"},
			{Value: "off", Desc: "Stop remote control and revoke phone link"},
			{Value: "rotate", Desc: "Mint a fresh secret URL, kicking existing phones"},
			{Value: "copy", Desc: "Copy the active remote share URL to clipboard"},
			{Value: "local", Desc: "Bind on local LAN / Tailscale instead of a relay"},
			{Value: "clear", Desc: "Clear saved relay server and use local mode"},
		},
	},
	{
		Name:    "update",
		Args:    "[check|vX.Y.Z|force|reload|codex|claude]",
		Desc:    "Download latest release and reload dxh in-place",
		Details: "No arg downloads and applies the latest GitHub release; or pass a specific tag like v0.2.23. /update codex or /update claude fills in the ! command that updates that harness as installed here, for you to run with Enter.",
		Options: []slashArgOption{
			{Value: "check", Desc: "Check GitHub Releases for a newer version"},
			{Value: "force", Desc: "Re-download the latest release even if already up to date"},
			{Value: "reload", Desc: "Apply a downloaded update in-place"},
			{Value: "codex", Desc: "Fill in the command that updates codex (Enter runs it)"},
			{Value: "claude", Desc: "Fill in the command that updates claude (Enter runs it)"},
		},
	},
	{
		Name:    "reload",
		Desc:    "Restart the dxh app in-place (to reload history use Ctrl+R)",
		Details: "Re-execs the dxh binary in-place, keeping sessions & remote control. Work in progress is paused and picked back up once dxh is back — along with any background work a quit left stopped.",
	},
	{Name: "quit", Desc: "Exit dxh cleanly", Details: "Shuts down adapters and exits the TUI cleanly."},
	{Name: "exit", Desc: "Exit dxh cleanly (alias for /quit)", Details: "Alias for /quit.", HiddenWhenEmpty: true},
}

// slashDropdownState returns (active, prefix, matches) when the composer is typing a /command
// strictly at the beginning of the input (mid-sentence /tokens do not count).
func slashDropdownState(input string) (bool, string, []slashCommand) {
	return slashDropdownStateIn(input, slashCommands)
}

// slashDropdownStateIn is slashDropdownState over cmds (the remote view offers fewer commands).
func slashDropdownStateIn(input string, cmds []slashCommand) (bool, string, []slashCommand) {
	if !strings.HasPrefix(input, "/") || strings.Contains(input, "\n") || strings.Contains(input, " ") {
		return false, "", nil
	}
	prefix := strings.ToLower(strings.TrimPrefix(input, "/"))
	var prefixMatches, subMatches []slashCommand
	for _, cmd := range cmds {
		if prefix == "" {
			if cmd.HiddenWhenEmpty {
				continue
			}
			prefixMatches = append(prefixMatches, cmd)
			continue
		}
		if strings.HasPrefix(cmd.Name, prefix) {
			prefixMatches = append(prefixMatches, cmd)
		} else if strings.Contains(cmd.Name, prefix) {
			subMatches = append(subMatches, cmd)
		}
	}
	return true, prefix, append(prefixMatches, subMatches...)
}

func topicsSlashCommand(name string) slashCommand {
	return slashCommand{
		Name: name, HiddenWhenEmpty: name == "hq", Args: "[history [query] | add <slug> [title] | auto [on|off|now]]",
		Desc:    "Open Topics & Agents",
		Details: "Search Topics & History, add a topic, or control the background Topic Monitor.",
		Options: []slashArgOption{
			{Value: "history", Desc: "Search topics and historical work"},
			{Value: "add", Desc: "Add or update a topic linked to this session"},
			{Value: "auto", Desc: "Background Topic Monitor: auto [on|off|now]"},
			{Value: "refresh", Desc: "Summarize this project's topics in the background now"},
			{Value: "clear", Desc: "Hide completed work in this window"},
			{Value: "clear --fresh", Desc: "Archive finished work and start an empty thread"},
			{Value: "restore", Desc: "Show hidden work again"},
		},
	}
}

func cronSlashCommand(name string) slashCommand {
	return slashCommand{
		Name: name, HiddenWhenEmpty: name == "schedule", Args: "[<prompt> | add [prompt] | run|pause|enable|rm <name>]",
		Desc:    "Ask agent to draft a cron job, or manage scheduled jobs",
		Details: "Say it plainly: /cron every weekday at 9am Madrid time check CI (agent inspects the repo first and asks you to confirm). Use /cron add [prompt] to open the form directly.",
		Options: []slashArgOption{
			{Value: "", Desc: "Show this project's scheduled jobs"},
			{Value: "add", Desc: "Open the form directly: add [when and what to do]"},
			{Value: "run", Desc: "Run a job now: run <name or id>"},
			{Value: "pause", Desc: "Stop a job's schedule: pause <name or id>"},
			{Value: "enable", Desc: "Turn a job back on: enable <name or id>"},
			{Value: "rm", Desc: "Delete a job and its history: rm <name or id>"},
		},
	}
}

// slashArgDropdownState activates after a complete "/<cmd> " (e.g. after pressing Tab)
// to show detailed command info and filter selectable subcommand options.
func slashArgDropdownState(input string) (active bool, cmd slashCommand, argQuery string, opts []slashArgOption) {
	return slashArgDropdownStateIn(input, slashCommands)
}

// slashArgDropdownStateIn is slashArgDropdownState over cmds.
func slashArgDropdownStateIn(input string, cmds []slashCommand) (active bool, cmd slashCommand, argQuery string, opts []slashArgOption) {
	if !strings.HasPrefix(input, "/") || strings.Contains(input, "\n") {
		return false, slashCommand{}, "", nil
	}
	spIdx := strings.IndexByte(input, ' ')
	if spIdx <= 1 {
		return false, slashCommand{}, "", nil
	}
	name := strings.ToLower(strings.TrimSpace(input[1:spIdx]))
	found := false
	for _, c := range cmds {
		if c.Name == name {
			cmd = c
			found = true
			break
		}
	}
	if !found {
		return false, slashCommand{}, "", nil
	}
	if name == "spinner" || name == "icon" {
		cmd.Options = spinnerArgOptions() // the packs can change while dxh runs
	}
	rest := input[spIdx+1:]
	// Show selectable options only while editing the first argument token (no second space).
	if len(cmd.Options) > 0 && !strings.Contains(rest, " ") {
		q := strings.ToLower(rest)
		for _, opt := range cmd.Options {
			if q == "" || strings.HasPrefix(strings.ToLower(opt.Value), q) || strings.Contains(strings.ToLower(opt.Value), q) {
				opts = append(opts, opt)
			}
		}
	}
	if len(opts) == 0 && cmd.Args == "" && cmd.Details == "" {
		return false, slashCommand{}, "", nil
	}
	return true, cmd, rest, opts
}

// slashCommandTokenLen returns the rune length of a valid leading /command token ONLY when
// "/" is at index 0 of runes (never mid-sentence) and matches a built-in command (or active
// command prefix while typing without spaces). File paths like "/Users/..." return 0.
func slashCommandTokenLen(runes []rune) int {
	if len(runes) == 0 || runes[0] != '/' {
		return 0
	}
	end := len(runes)
	hasDelim := false
	for i, r := range runes {
		if r == ' ' || r == '\t' || r == '\n' {
			end = i
			hasDelim = true
			break
		}
	}
	if end <= 1 {
		return end // bare "/" while opening the command dropdown
	}
	token := strings.ToLower(string(runes[1:end]))
	if hasDelim {
		if isBuiltinSlashCommand(token) {
			return end
		}
		return 0
	}
	if isBuiltinSlashCommand(token) {
		return end
	}
	for _, c := range slashCommands {
		if strings.HasPrefix(c.Name, token) {
			return end
		}
	}
	return 0
}

func renderSlashDropdown(prefix string, matches []slashCommand, cursor int, harnessName string, width int) []string {
	const maxVisible = 7

	var rows []string
	if len(matches) == 0 {
		msg := fmt.Sprintf("  No dxh command matching /%s — Enter sends it to %s", prefix, harnessName)
		rows = append(rows, styleDim.Render(truncateDisplay(msg, max(12, width-2))))
		return rows
	}

	start := 0
	if cursor >= maxVisible {
		start = cursor - maxVisible + 1
	}
	if start+maxVisible > len(matches) {
		start = max(0, len(matches)-maxVisible)
	}
	end := min(len(matches), start+maxVisible)

	// Measure clean command + arg column width so args never collide with descriptions.
	nameW := 10
	argsW := 0
	showArgs := width >= 72
	for i := start; i < end; i++ {
		if n := len(matches[i].Name) + 1; n > nameW {
			nameW = n
		}
		if showArgs && len(matches[i].Args) > argsW {
			argsW = len(matches[i].Args)
		}
	}
	maxArgsW := min(32, max(22, width/3))
	if argsW > maxArgsW {
		argsW = maxArgsW
	}

	for i := start; i < end; i++ {
		c := matches[i]
		selected := i == cursor
		bg := func(st lipgloss.Style) lipgloss.Style {
			if selected {
				return st.Background(colorSelectBg)
			}
			return st
		}
		sp := func(n int) string {
			if n <= 0 {
				return ""
			}
			s := strings.Repeat(" ", n)
			if selected {
				return bg(lipgloss.NewStyle()).Render(s)
			}
			return s
		}

		bar := sp(1)
		nameStyle := styleSlashCmd
		descStyle := styleDim
		if selected {
			bar = bg(styleSelectBar).Render("▌")
			nameStyle = styleSlashCmdBold
			descStyle = styleMuted
		}

		cmdStr := padRightDisplay("/"+c.Name, nameW)
		left := sp(1) + bar + sp(1) + bg(nameStyle).Render(cmdStr)
		if showArgs && argsW > 0 {
			argStr := padRightDisplay(c.Args, argsW)
			left += sp(2) + bg(styleDim).Render(argStr)
		}
		descAvail := width - lipgloss.Width(left) - 4
		if descAvail >= 8 {
			left += sp(3) + bg(descStyle).Render(truncateDisplay(c.Desc, descAvail))
		}
		if rem := width - lipgloss.Width(left); rem > 0 {
			left += sp(rem)
		}
		rows = append(rows, left)
	}

	hint := "  ↑/↓ navigate · Tab details/complete · Enter run · Esc close"
	if len(matches) > maxVisible {
		hint = fmt.Sprintf("  ↑/↓ navigate · Tab details/complete · Enter run · Esc close  (%d/%d)", cursor+1, len(matches))
	}
	rows = append(rows, styleDim.Render(truncateDisplay(hint, max(12, width-2))))
	return rows
}

func renderSlashArgDropdown(cmd slashCommand, argQuery string, opts []slashArgOption, cursor int, width int, spinTick int) []string {
	const maxVisible = 6
	var rows []string

	// Header row: full untruncated "/cmd <args>" + summary description.
	head := "  " + styleSlashCmdBold.Render("/"+cmd.Name)
	if cmd.Args != "" {
		head += " " + stylePromptCaret.Render(cmd.Args)
	}
	if avail := width - lipgloss.Width(head) - 4; avail >= 12 {
		head += "  " + styleMuted.Render(truncateDisplay(cmd.Desc, avail))
	}
	rows = append(rows, truncateDisplay(head, max(12, width-1)))

	// Extended detail / usage line.
	if cmd.Details != "" {
		rows = append(rows, "  "+styleDim.Render(truncateDisplay(cmd.Details, max(12, width-4))))
	}

	if len(opts) > 0 {
		start := 0
		if cursor >= maxVisible {
			start = cursor - maxVisible + 1
		}
		if start+maxVisible > len(opts) {
			start = max(0, len(opts)-maxVisible)
		}
		end := min(len(opts), start+maxVisible)

		valW := 8
		for i := start; i < end; i++ {
			if n := len(opts[i].Value); n > valW {
				valW = n
			}
		}

		isSpinnerCmd := cmd.Name == "spinner" || cmd.Name == "icon"

		for i := start; i < end; i++ {
			opt := opts[i]
			selected := i == cursor
			bg := func(st lipgloss.Style) lipgloss.Style {
				if selected {
					return st.Background(colorSelectBg)
				}
				return st
			}
			sp := func(n int) string {
				if n <= 0 {
					return ""
				}
				s := strings.Repeat(" ", n)
				if selected {
					return bg(lipgloss.NewStyle()).Render(s)
				}
				return s
			}
			bar := sp(1)
			valStyle := styleSlashCmd
			descStyle := styleDim
			if selected {
				bar = bg(styleSelectBar).Render("▌")
				valStyle = styleSelectName
				descStyle = styleMuted
			}
			val := opt.Value
			if val == "" {
				val = "…"
			}
			valStr := padRightDisplay(val, valW)
			left := sp(1) + bar + sp(1)
			mark := ""
			if isSpinnerCmd {
				if st, ok := spinnerByID(opt.Value); ok {
					left += st.render(spinTick, "", spinnerSelectBg(selected)) + sp(2)
					if st.ID == activeSpinner.ID {
						mark = sp(2) + bg(styleToolOK).Render("✓")
					}
				} else {
					left += sp(pixelSpinWidth + 2)
				}
			}
			left += bg(valStyle).Render(valStr)
			markW := lipgloss.Width(mark)
			descAvail := width - lipgloss.Width(left) - markW - 4
			if descAvail >= 8 {
				left += sp(2) + bg(descStyle).Render(truncateDisplay(opt.Desc, descAvail))
			}
			if mark != "" && lipgloss.Width(left)+markW <= width {
				left += mark
			}
			if rem := width - lipgloss.Width(left); rem > 0 {
				left += sp(rem)
			}
			rows = append(rows, left)
		}

		chosen := opts[min(max(0, cursor), len(opts)-1)]
		hint := fmt.Sprintf("  ↑/↓ select · Tab complete · Enter run %s · Esc close", strings.TrimSpace("/"+cmd.Name+" "+chosen.Value))
		rows = append(rows, styleDim.Render(truncateDisplay(hint, max(12, width-2))))
		return rows
	}

	if argQuery != "" && len(cmd.Options) > 0 && !strings.Contains(argQuery, " ") {
		rows = append(rows, styleDim.Render(truncateDisplay(
			fmt.Sprintf("  Enter runs /%s %s · Esc close", cmd.Name, argQuery), max(12, width-2),
		)))
	} else {
		rows = append(rows, styleDim.Render(truncateDisplay("  Enter run · Esc close", max(12, width-2))))
	}
	return rows
}
