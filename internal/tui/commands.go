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
	Name      string           // without leading "/"
	Args      string           // optional arg hint, e.g. "<name>"
	Desc      string           // one-line summary in command list
	Details   string           // extended usage / tip shown after Tab or space
	Options   []slashArgOption // selectable subcommand options shown after "/cmd "
	NeedsArgs bool             // if true and invoked without args via Enter, autocomplete instead of executing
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
		Args:    "[@peer [--isolated]] [--harness agy|codex|claude] [--auto|--ask] [--no-context] [--shared] [prompt] | pull @peer <id> | gc",
		Desc:    "Fork this session locally or to a registered peer (context + worktree snapshot)",
		Details: "No arg opens the fork modal. Leaves your original checkout and session untouched. @peer forks into a worktree of the peer's own clone when it has one (fetching what it lacks), else into an isolated mirror.",
		Options: []slashArgOption{
			{Value: "--harness", Desc: "Fork onto another harness (agy, codex, or claude)"},
			{Value: "--shared", Desc: "Share the current folder instead of creating a new worktree"},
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
	{Name: "diff", Desc: "Inspect git working-tree changes & file diffs inline", Details: "Browse modified & untracked files in this repo and view unified diffs inline."},
	{Name: "clear", Desc: "Start a fresh conversation and keep the previous one in Catalog", Details: "Opens a clean session in the same folder without deleting your previous transcript."},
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
	{Name: "find", Args: "[query]", Desc: "Search messages in this chat", Details: "Highlights matches in the timeline; press n / N to jump between matches."},
	{Name: "sessions", Desc: "Back to the Catalog (session list; also ← or Esc on empty input)", Details: "Returns to the multi-project Catalog inbox."},
	{Name: "rename", Args: "<new-name>", Desc: "Rename the current session", Details: "Updates the display name in Catalog, sidebar, and mobile. Example: /rename auth refactor"},
	{
		Name:    "switch",
		Args:    "[agy|codex|claude] [force]",
		Desc:    "Switch harness on this task (with handoff; force stops background work)",
		Details: "Transfers context cleanly to another harness. No arg opens the switcher.",
		Options: []slashArgOption{
			{Value: "agy", Desc: "Switch this task to Antigravity"},
			{Value: "codex", Desc: "Switch this task to Codex"},
			{Value: "claude", Desc: "Switch this task to Claude Code"},
			{Value: "force", Desc: "Stop background work and switch immediately"},
		},
	},
	{Name: "auto", Desc: "Enable auto-approve permissions (with side-effect guard)", Details: "Shortcut for /permission auto on the active task."},
	{Name: "ask", Desc: "Require confirmation before every tool call", Details: "Shortcut for /permission ask on the active task."},
	{Name: "send", Args: "<session> <message>", Desc: "Send a message to another session", Details: "Relays a prompt to a sibling session by name. Example: /send backend check tests", NeedsArgs: true},
	{Name: "sidebar", Desc: "Show/hide the floating sessions box in Chat (Ctrl+\\)", Details: "Toggles the top-right Sessions & Notes floating panel."},
	{
		Name:    "tips",
		Args:    "[on|off]",
		Desc:    "Show or hide the ✦ tip card in Chat (remembered)",
		Details: "No arg toggles tip cards on/off (persisted across restarts).",
		Options: []slashArgOption{
			{Value: "on", Desc: "Show the ✦ tip card below the floating sessions box"},
			{Value: "off", Desc: "Hide tip cards (remembered across restarts)"},
		},
	},
	{
		Name:    "pixel",
		Args:    "[on|off|color|mono|trivia|<scene>]",
		Desc:    "Toggle the ambient pixel scene behind the chat (remembered)",
		Details: "Your typing powers the scene; Enter fires a little flourish. Click the corner HUD to cycle.",
		Options: []slashArgOption{
			{Value: "on", Desc: "Show the ambient pixel scene behind the chat"},
			{Value: "off", Desc: "Hide the pixel scene (remembered across restarts)"},
			{Value: "color", Desc: "Full colour palette (default)"},
			{Value: "mono", Desc: "Minimal greys with only your harness colour"},
			{Value: "warp", Desc: "Starfield behind the whole chat — type faster to fly faster"},
			{Value: "europa", Desc: "A mission-tour trajectory plot — each loop you type joins the rosette"},
			{Value: "blackhole", Desc: "Centered black hole fed by a companion star, an orbiting world & slingshot encounters"},
			{Value: "chirp", Desc: "Black holes spiral in and merge; gravitational waves ripple out"},
			{Value: "quasar", Desc: "A quasar — typing zooms out from its disk to jets a million light-years long"},
			{Value: "supernova", Desc: "A red supergiant's last days, the explosion, and the remnant it leaves"},
			{Value: "pulsar", Desc: "A neutron star sweeping its beams — typing spins it up"},
			{Value: "binary", Desc: "Twin stars spiralling in to a merger, then a new pair"},
			{Value: "comet", Desc: "A comet whipping round the sun — two tails, growing as it nears"},
			{Value: "saturn", Desc: "Saturn and its rings — a probe dives through the Cassini Division"},
			{Value: "jupiter", Desc: "Jupiter, its Great Red Spot and four moons — Enter drops a comet"},
			{Value: "earth", Desc: "Earth from orbit — day into night, city lights, aurora, the space station"},
			{Value: "nebula", Desc: "Pillars of gas where new stars switch on as you type"},
			{Value: "collision", Desc: "Two spiral galaxies merging — a real N-body simulation"},
			{Value: "transit", Desc: "A star with planets crossing it, and its live light curve"},
			{Value: "galaxy", Desc: "A spiral galaxy turning — Enter lights a supernova"},
			{Value: "neon", Desc: "Synthwave grid racing towards a striped sunset"},
			{Value: "aurora", Desc: "Northern lights rippling across the sky"},
			{Value: "rain", Desc: "A rainstorm — type harder for a downpour, Enter for lightning"},
			{Value: "shore", Desc: "A night shore — typing raises the surf, Enter lights the breakers blue"},
			{Value: "pond", Desc: "Rain on a still pond at night — rings spread; Enter: a carp rises"},
			{Value: "embers", Desc: "A bonfire — typing feeds the flames; Enter: a gust blows embers downwind"},
			{Value: "icefish", Desc: "Ice fishing beside an igloo on an Arctic night — typing blows the snow; Enter: a catch"},
			{Value: "rocket", Desc: "A Saturn V climbs to orbit in about 12 minutes, coasts, and launches again (15 min); Enter flares the engines"},
			{Value: "snow", Desc: "Snowfall that piles up — type fast for a blizzard"},
			{Value: "currents", Desc: "Particles riding a morphing flow field, like a live wind map"},
			{Value: "fireflies", Desc: "Soft lights wandering and blinking; typing stirs them up"},
			{Value: "starlings", Desc: "A murmuration of starlings over a reed bed at dusk; Enter sends a falcon"},
			{Value: "dna", Desc: "A big tilted double helix, turning; Enter fires a UV photon"},
			{Value: "neuron", Desc: "A neuron fires, spikes leaping node to node to a synapse; Enter is a burst"},
			{Value: "mitosis", Desc: "A fruit-fly cell dividing: chromosomes, spindle, furrow"},
			{Value: "physarum", Desc: "A slime mould networking oat flakes in a dish; Enter drops an oat"},
			{Value: "turing", Desc: "Reaction–diffusion: leopard spots morph into mazes, coral, worms"},
			{Value: "ants", Desc: "An ant colony finds the short way round; Enter drops a crumb"},
			{Value: "abyss", Desc: "The deep sea: jellyfish, glowing wakes; Enter trips a burglar alarm"},
			{Value: "chromatin", Desc: "Fly from the DNA helix out to a whole chromosome; Enter tags a gene"},
			{Value: "orbital", Desc: "Hydrogen's electron clouds and quantum beats; Enter fires a photon"},
			{Value: "antenna", Desc: "A dipole antenna's field loops pinch off as light; Enter is a spark"},
			{Value: "lorenz", Desc: "The Lorenz attractor in 3D; Enter shows the butterfly effect"},
			{Value: "mandelbrot", Desc: "An endless dive into Seahorse Valley; Enter blooms a Julia set"},
			{Value: "julia", Desc: "Julia sets morphing as c walks the Mandelbrot set's edge; Enter traces 0"},
			{Value: "apollonian", Desc: "The Apollonian gasket: an endless exact dive through kissing circles"},
			{Value: "penrose", Desc: "Penrose kites & darts: an endless φ-zoom; Enter lights the arcs"},
			{Value: "primes", Desc: "Ulam's spiral: primes crowd onto diagonals; Enter traces one"},
			{Value: "sunflower", Desc: "Golden-angle seeds in Fibonacci spirals; Enter detunes into spokes"},
			{Value: "fourier", Desc: "Fourier epicycles: circles on circles draw a clef, a leaf, π, random doodles…"},
			{Value: "zeta", Desc: "ζ(½+it) loops through the origin at each Riemann zero"},
			{Value: "hopf", Desc: "The Hopf fibration: nested tori of linked circles; Enter links two"},
			{Value: "tesseract", Desc: "A tesseract and the other 4D polytopes, rotating in 4D"},
			{Value: "ripple", Desc: "Water drops into a 2D surface-wave simulation — type faster for more drops, Enter drops a big one"},
			{Value: "trivia", Desc: "Show or hide notes on what the scene is showing"},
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
	{Name: "cancel", Desc: "Cancel the currently running turn", Details: "Interrupts the active agent turn cleanly."},
	{Name: "kill", Desc: "Kill & archive the current session", Details: "Stops any running process and removes this session from the active list."},
	{
		Name:    "remote-control",
		Args:    "[on|off|rotate|copy|local]",
		Desc:    "Start remote phone control & show share URL + QR code",
		Details: "No arg opens the live Remote Control panel with QR code & connected device count.",
		Options: []slashArgOption{
			{Value: "on", Desc: "Start remote control & display share URL + QR code"},
			{Value: "off", Desc: "Stop remote control and disconnect phones"},
			{Value: "rotate", Desc: "Mint a fresh secret URL, revoking existing phone links"},
			{Value: "copy", Desc: "Copy the active remote share URL to clipboard"},
			{Value: "local", Desc: "Bind on local LAN instead of using the relay server"},
		},
	},
	{
		Name:    "remote-server",
		Args:    "[<url>[:code] [insecure]|clear]",
		Desc:    "Show or configure your saved relay link",
		Details: "Pass https://your-relay.example[:host-token] to save a custom relay, or 'clear' to reset.",
		Options: []slashArgOption{
			{Value: "clear", Desc: "Clear the saved relay server configuration"},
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
	{Name: "exit", Desc: "Exit dxh cleanly (alias for /quit)", Details: "Alias for /quit."},
}

// slashDropdownState returns (active, prefix, matches) when the composer is typing a /command
// strictly at the beginning of the input (mid-sentence /tokens do not count).
func slashDropdownState(input string) (bool, string, []slashCommand) {
	if !strings.HasPrefix(input, "/") || strings.Contains(input, "\n") || strings.Contains(input, " ") {
		return false, "", nil
	}
	prefix := strings.ToLower(strings.TrimPrefix(input, "/"))
	var matches []slashCommand
	for _, cmd := range slashCommands {
		if prefix == "" || strings.HasPrefix(cmd.Name, prefix) || strings.Contains(cmd.Name, prefix) {
			matches = append(matches, cmd)
		}
	}
	return true, prefix, matches
}

// slashArgDropdownState activates after a complete "/<cmd> " (e.g. after pressing Tab)
// to show detailed command info and filter selectable subcommand options.
func slashArgDropdownState(input string) (active bool, cmd slashCommand, argQuery string, opts []slashArgOption) {
	if !strings.HasPrefix(input, "/") || strings.Contains(input, "\n") {
		return false, slashCommand{}, "", nil
	}
	spIdx := strings.IndexByte(input, ' ')
	if spIdx <= 1 {
		return false, slashCommand{}, "", nil
	}
	name := strings.ToLower(strings.TrimSpace(input[1:spIdx]))
	found := false
	for _, c := range slashCommands {
		if c.Name == name {
			cmd = c
			found = true
			break
		}
	}
	if !found {
		return false, slashCommand{}, "", nil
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

func renderSlashArgDropdown(cmd slashCommand, argQuery string, opts []slashArgOption, cursor int, width int) []string {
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
			valStr := padRightDisplay(opt.Value, valW)
			left := sp(1) + bar + sp(1) + bg(valStyle).Render(valStr)
			descAvail := width - lipgloss.Width(left) - 4
			if descAvail >= 8 {
				left += sp(2) + bg(descStyle).Render(truncateDisplay(opt.Desc, descAvail))
			}
			if rem := width - lipgloss.Width(left); rem > 0 {
				left += sp(rem)
			}
			rows = append(rows, left)
		}

		chosen := opts[min(max(0, cursor), len(opts)-1)]
		hint := fmt.Sprintf("  ↑/↓ select · Tab complete · Enter run /%s %s · Esc close", cmd.Name, chosen.Value)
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
