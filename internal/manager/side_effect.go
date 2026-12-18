package manager

import (
	"regexp"
	"strings"

	"github.com/dexianta/dxh/internal/core"
)

// sideEffectToolKeywords are tool/action identifiers that always pause for confirmation
// even in auto mode. Matched as whole identifiers/words (not arbitrary file path substrings).
var sideEffectToolKeywords = []string{
	"send_email", "gmail_send", "send_message", "post_message", "publish_",
	"submit_form", "purchase", "pay_", "transfer_",
	"delete_email", "trash_email",
}

var (
	reSQLDestructive = regexp.MustCompile(`(?i)\b(drop\s+table|drop\s+database|truncate\s+table)\b`)
	reCheckoutWord   = regexp.MustCompile(`(?i)\bcheckout\b`)
	reMktempVar      = regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(?:\$\(|` + "`" + `)\s*mktemp\b`)
)

func isSideEffectRequest(req *core.InputRequest) bool {
	_, matched := sideEffectMatchReason(req)
	return matched
}

// sideEffectMatchReason inspects an input request and returns a short human-readable trigger
// reason (e.g. "rm -rf", "git push --force", "send_email") when the side-effect guard fires.
func sideEffectMatchReason(req *core.InputRequest) (string, bool) {
	if req == nil {
		return "", false
	}
	titleLow := strings.ToLower(req.Title)
	detailsLow := strings.ToLower(req.Details)

	// 1. External/transactional tool keywords on Title or Details.
	for _, kw := range sideEffectToolKeywords {
		if containsIdentifierToken(titleLow, kw) || containsIdentifierToken(detailsLow, kw) {
			return strings.TrimSuffix(kw, "_"), true
		}
	}

	// 2. "checkout" only triggers on browser/commerce actions (in Title, or non-git non-path Details),
	// never on `git checkout` or file paths like `internal/checkout/handler.go`.
	if reCheckoutWord.MatchString(titleLow) && !strings.Contains(titleLow, "git checkout") && !looksLikeFilePathToken(titleLow, "checkout") {
		return "checkout", true
	}

	// 3. Destructive SQL statements.
	if m := reSQLDestructive.FindString(req.Title + " " + req.Details); m != "" {
		return strings.ToLower(strings.Join(strings.Fields(m), " ")), true
	}

	// 4. Shell-token-aware checks on command details (and title if command is there).
	if reason, ok := matchDangerousShellCommand(req.Details); ok {
		return reason, true
	}
	if reason, ok := matchDangerousShellCommand(req.Title); ok {
		return reason, true
	}
	return "", false
}

func containsIdentifierToken(s, kw string) bool {
	if !strings.Contains(s, kw) {
		return false
	}
	// Prefix keywords like "publish_", "pay_", "transfer_" just need a non-word start.
	isPrefix := strings.HasSuffix(kw, "_")
	for off := 0; off < len(s); {
		idx := strings.Index(s[off:], kw)
		if idx < 0 {
			return false
		}
		start := off + idx
		end := start + len(kw)
		prevOK := start == 0 || !isIdentChar(s[start-1])
		nextOK := isPrefix || end == len(s) || !isIdentChar(s[end])
		if prevOK && nextOK {
			return true
		}
		off = start + 1
	}
	return false
}

func isIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func looksLikeFilePathToken(s, word string) bool {
	return strings.Contains(s, "/"+word) || strings.Contains(s, word+"/") || strings.Contains(s, word+".")
}

// matchDangerousShellCommand looks for destructive invocations (`rm -rf` variants,
// `git push --force`) in a shell command line. It reads the line the way a shell would:
// simple command segments, then each one's argv. It also looks inside wrappers (sudo, env,
// timeout, xargs, nice, …), `sh/bash/zsh -c '…'` strings, `eval`, `ssh host '…'`,
// `find … -exec`, subshells `( … )` and `{ …; }`, and command substitutions `$( … )`,
// backticks and `<( … )`. So `/bin/zsh -lc 'rm -rf x'` (how codex runs everything) is
// caught, while `rm -rf "$D"` on a `D=$(mktemp -d)` of the same line is not.
//
// Whatever the parser can't read is caught by a backstop on the literal text: an
// `rm -rf`/`rm -fr` it didn't clear as a temp cleanup, or any `git push --force`/`-f`,
// still prompts. When in doubt, the guard prompts rather than auto-approves.
func matchDangerousShellCommand(cmdLine string) (string, bool) {
	if strings.TrimSpace(cmdLine) == "" {
		return "", false
	}
	sc := &shellScan{vars: make(map[string]bool)}
	for _, m := range reMktempVar.FindAllStringSubmatch(cmdLine, -1) {
		if len(m) > 1 {
			sc.vars[m[1]] = true
		}
	}
	if reason, ok := sc.scan(cmdLine); ok {
		return reason, true
	}
	if len(reRmRFLiteral.FindAllStringIndex(cmdLine, -1)) > sc.safeRms {
		return "rm -rf", true
	}
	if reGitPushForceLiteral.MatchString(cmdLine) {
		return "git push --force", true
	}
	return "", false
}

var (
	reRmRFLiteral         = regexp.MustCompile(`(?i)\brm\s+-(?:rf|fr)\b`)
	reGitPushForceLiteral = regexp.MustCompile(`(?i)\bgit\b[^\n;&|]*\bpush\b[^\n;&|]*\s(?:--force(?:-with-lease)?\b|-f\b)`)
)

// shellScan walks a command line and what it wraps. safeRms counts the `rm -rf`s it cleared
// as temp cleanups, which the literal backstop then allows for.
type shellScan struct {
	vars    map[string]bool // variables set from mktemp on the line
	safeRms int
	depth   int
}

// maxShellDepth bounds nested wrappers (bash -c "sh -c '…'"); deeper text is left to the
// literal backstop.
const maxShellDepth = 6

func (sc *shellScan) scan(cmdLine string) (string, bool) {
	if sc.depth >= maxShellDepth {
		return "", false
	}
	sc.depth++
	defer func() { sc.depth-- }()
	for _, inner := range commandSubstitutions(cmdLine) {
		if reason, ok := sc.scan(inner); ok {
			return reason, true
		}
	}
	for _, seg := range splitShellSegments(cmdLine) {
		toks := trimShellGrouping(tokenizeShellSegment(seg))
		if len(toks) == 0 {
			continue
		}
		// trap '…' EXIT runs its first argument as a command.
		if toks[0] == "trap" {
			if len(toks) >= 2 {
				if reason, ok := sc.scan(toks[1]); ok {
					return reason, true
				}
			}
			continue
		}
		if reason, ok := sc.inspect(toks); ok {
			return reason, true
		}
	}
	return "", false
}

// commandSubstitutions returns the insides of `$( … )`, `<( … )`, `>( … )` and backticks,
// outside single quotes (where a shell doesn't expand them).
func commandSubstitutions(s string) []string {
	var out []string
	inSingle := false
	for i := 0; i < len(s); i++ {
		switch ch := s[i]; {
		case ch == '\\' && !inSingle:
			i++
		case ch == '\'':
			inSingle = !inSingle
		case inSingle:
		case ch == '`':
			if end := strings.IndexByte(s[i+1:], '`'); end >= 0 {
				out = append(out, s[i+1:i+1+end])
				i += end + 1
			}
		case (ch == '$' || ch == '<' || ch == '>') && i+1 < len(s) && s[i+1] == '(':
			depth := 0
			for j := i + 1; j < len(s); j++ {
				if s[j] == '(' {
					depth++
				} else if s[j] == ')' {
					depth--
					if depth == 0 {
						out = append(out, s[i+2:j])
						i = j
						break
					}
				}
			}
		}
	}
	return out
}

// trimShellGrouping drops the grouping a segment can carry: `(`/`{` before the command (or
// stuck to it) and `)`/`}` after its last argument.
func trimShellGrouping(toks []string) []string {
	for len(toks) > 0 && (toks[0] == "(" || toks[0] == "{" || toks[0] == "((") {
		toks = toks[1:]
	}
	if len(toks) > 0 {
		toks[0] = strings.TrimLeft(toks[0], "({")
	}
	for len(toks) > 0 && (toks[len(toks)-1] == ")" || toks[len(toks)-1] == "}") {
		toks = toks[:len(toks)-1]
	}
	if n := len(toks); n > 0 {
		toks[n-1] = strings.TrimRight(toks[n-1], ")}")
		if toks[n-1] == "" {
			toks = toks[:n-1]
		}
	}
	return toks
}

// shellBase is a command word without its directory (/bin/rm → rm).
func shellBase(t string) string {
	if slash := strings.LastIndexByte(t, '/'); slash >= 0 {
		return t[slash+1:]
	}
	return t
}

// skipFlags returns the index of the first non-flag token from i, stepping over a value for
// each flag in valued (e.g. sudo -u root).
func skipFlags(toks []string, i int, valued ...string) int {
	for i < len(toks) && strings.HasPrefix(toks[i], "-") && toks[i] != "-" {
		flag := toks[i]
		i++
		if flag == "--" {
			break
		}
		for _, v := range valued {
			if flag == v && i < len(toks) {
				i++
				break
			}
		}
	}
	return i
}

func (sc *shellScan) inspect(toks []string) (string, bool) {
	// Step over env assignments (FOO=bar), shell keywords and wrappers that run the rest of
	// their argv as a command.
	i := 0
	for i < len(toks) {
		t := toks[i]
		if strings.Contains(t, "=") && !strings.HasPrefix(t, "-") {
			i++
			continue
		}
		switch shellBase(t) {
		case "then", "else", "do", "if", "elif", "while", "until", "!", "time":
			i++
			continue
		case "sudo":
			i = skipFlags(toks, i+1, "-u", "-g", "-C", "-h", "-p", "-U", "-r", "-t")
			continue
		case "env":
			i = skipFlags(toks, i+1, "-u", "-C", "-S")
			continue
		case "command", "builtin", "noglob", "nohup", "exec", "caffeinate", "unbuffer", "chronic":
			i = skipFlags(toks, i+1)
			continue
		case "nice", "ionice", "stdbuf":
			i = skipFlags(toks, i+1, "-n", "-c", "-i", "-o", "-e", "-p")
			continue
		case "timeout", "gtimeout":
			i = skipFlags(toks, i+1, "-s", "-k", "--signal", "--kill-after")
			if i < len(toks) {
				i++ // the duration
			}
			continue
		case "xargs", "gxargs":
			i = skipFlags(toks, i+1, "-n", "-L", "-P", "-I", "-d", "-E", "-s", "-a", "-J", "-R", "-S")
			continue
		case "watch":
			i = skipFlags(toks, i+1, "-n", "-d")
			continue
		case "sh", "bash", "zsh", "dash", "ksh", "mksh", "fish":
			// sh -c 'cmd' / zsh -lc 'cmd': the first operand after a flag cluster with c.
			hasC := false
			j := i + 1
			for j < len(toks) && strings.HasPrefix(toks[j], "-") && !strings.HasPrefix(toks[j], "--") {
				if strings.ContainsRune(toks[j][1:], 'c') {
					hasC = true
				}
				j++
				if toks[j-1] == "-o" && j < len(toks) {
					j++ // sh -o option
				}
			}
			if hasC && j < len(toks) {
				return sc.scan(toks[j])
			}
			return "", false // a script file: its contents aren't in the request
		case "eval":
			return sc.scan(strings.Join(toks[i+1:], " "))
		case "ssh":
			// ssh [opts] host cmd…: the remote command runs in the remote shell.
			j := skipFlags(toks, i+1, "-p", "-i", "-l", "-o", "-F", "-J", "-L", "-R", "-D", "-b", "-c", "-E", "-e", "-I", "-m", "-O", "-Q", "-S", "-W", "-w", "-B")
			if j+1 < len(toks) {
				return sc.scan(strings.Join(toks[j+1:], " "))
			}
			return "", false
		}
		break
	}
	if i >= len(toks) {
		return "", false
	}

	cmd := shellBase(toks[i])
	args := toks[i+1:]

	switch cmd {
	case "rm":
		recursive := false
		force := false
		var targets []string
		endFlags := false
		for _, a := range args {
			if !endFlags && a == "--" {
				endFlags = true
				continue
			}
			if !endFlags && strings.HasPrefix(a, "--") {
				switch a {
				case "--recursive":
					recursive = true
				case "--force":
					force = true
				}
				continue
			}
			if !endFlags && strings.HasPrefix(a, "-") && len(a) > 1 {
				for _, ch := range a[1:] {
					switch ch {
					case 'r', 'R':
						recursive = true
					case 'f':
						force = true
					}
				}
				continue
			}
			targets = append(targets, a)
		}
		if recursive && force {
			if len(targets) > 0 && allSafeTempCleanupTargets(targets, sc.vars) {
				sc.safeRms++
				return "", false
			}
			return "rm -rf", true
		}

	case "find":
		// find … -exec cmd … ; / + runs cmd on every match.
		for k := 0; k < len(args); k++ {
			switch args[k] {
			case "-exec", "-execdir", "-ok", "-okdir":
				end := k + 1
				for end < len(args) && args[end] != ";" && args[end] != "+" {
					end++
				}
				if reason, ok := sc.inspect(args[k+1 : end]); ok {
					return reason, true
				}
				k = end
			}
		}

	case "git":
		// Skip global git flags like `git -C dir push --force`.
		j := 0
		for j < len(args) && strings.HasPrefix(args[j], "-") {
			f := args[j]
			j++
			if (f == "-C" || f == "-c" || f == "--git-dir" || f == "--work-tree") && j < len(args) {
				j++
			}
		}
		if j < len(args) && args[j] == "push" {
			for _, a := range args[j+1:] {
				if a == "--force" || a == "-f" || a == "--force-with-lease" || strings.HasPrefix(a, "--force-with-lease=") {
					return "git push --force", true
				}
				if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.ContainsRune(a[1:], 'f') {
					return "git push -f", true
				}
			}
		}
	}
	return "", false
}

func allSafeTempCleanupTargets(targets []string, mktempVars map[string]bool) bool {
	for _, raw := range targets {
		t := strings.TrimSpace(raw)
		if t == "" || strings.Contains(t, "..") || t == "/" || t == "/tmp" || t == "/tmp/" || t == "$TMPDIR" || t == "${TMPDIR}" {
			return false
		}
		if strings.HasPrefix(t, "/tmp/") || strings.HasPrefix(t, "/private/tmp/") ||
			strings.HasPrefix(t, "$TMPDIR/") || strings.HasPrefix(t, "${TMPDIR}/") {
			continue
		}
		// Allow cleaning a variable created by `VAR=$(mktemp ...)` in the same command.
		if strings.HasPrefix(t, "$") {
			name := strings.TrimPrefix(t, "$")
			name = strings.TrimPrefix(name, "{")
			if end := strings.IndexAny(name, "}/"); end >= 0 {
				name = name[:end]
			}
			if mktempVars[name] {
				continue
			}
		}
		return false
	}
	return true
}

func splitShellSegments(s string) []string {
	var out []string
	var cur strings.Builder
	inSingle, inDouble, escaped := false, false, false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' && !inSingle {
			cur.WriteByte(ch)
			escaped = true
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			cur.WriteByte(ch)
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			cur.WriteByte(ch)
			continue
		}
		if !inSingle && !inDouble {
			if ch == ';' || ch == '\n' {
				if seg := strings.TrimSpace(cur.String()); seg != "" {
					out = append(out, seg)
				}
				cur.Reset()
				continue
			}
			if ch == '&' || ch == '|' {
				if i+1 < len(s) && s[i+1] == ch {
					i++
				}
				if seg := strings.TrimSpace(cur.String()); seg != "" {
					out = append(out, seg)
				}
				cur.Reset()
				continue
			}
		}
		cur.WriteByte(ch)
	}
	if seg := strings.TrimSpace(cur.String()); seg != "" {
		out = append(out, seg)
	}
	return out
}

func tokenizeShellSegment(seg string) []string {
	var toks []string
	var cur strings.Builder
	inSingle, inDouble, escaped := false, false, false
	hasTok := false
	for i := 0; i < len(seg); i++ {
		ch := seg[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			hasTok = true
			continue
		}
		if ch == '\\' && !inSingle {
			escaped = true
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			hasTok = true
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			hasTok = true
			continue
		}
		if !inSingle && !inDouble && (ch == ' ' || ch == '\t' || ch == '\r') {
			if hasTok {
				toks = append(toks, cur.String())
				cur.Reset()
				hasTok = false
			}
			continue
		}
		cur.WriteByte(ch)
		hasTok = true
	}
	if hasTok {
		toks = append(toks, cur.String())
	}
	return toks
}

// Secret redaction before persisting events into SQLite.
var (
	rePEMBlock    = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	reBearerToken = regexp.MustCompile(`(?i)\b(Bearer\s+)[A-Za-z0-9._~+/=-]{16,}`)
	reURLCreds    = regexp.MustCompile(`(https?://[^/\s:@]+:)([^/\s@]+)(@)`)
	reKnownKeys   = regexp.MustCompile(`\b(?:sk-(?:proj-|ant-[a-z0-9]+-)?[A-Za-z0-9_-]{20,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{35}|xox[baprs]-[A-Za-z0-9-]{16,})\b`)
	reSecretEnvKV = regexp.MustCompile(`(?i)\b((?:[A-Z0-9_]*(?:API_KEY|SECRET|PASSWORD|PASSWD|TOKEN|PRIVATE_KEY|AUTH_TOKEN|ACCESS_KEY))[ \t]*=[ \t]*)(?:"([^"\n]{6,})"|'([^'\n]{6,})'|([^\s"'` + "`" + `;|&]{6,}))`)
)

func redactSecrets(s string) string {
	if s == "" {
		return s
	}
	s = rePEMBlock.ReplaceAllString(s, "[REDACTED PRIVATE KEY]")
	s = reKnownKeys.ReplaceAllString(s, "[REDACTED]")
	s = reBearerToken.ReplaceAllString(s, "${1}[REDACTED]")
	s = reURLCreds.ReplaceAllString(s, "${1}[REDACTED]${3}")
	s = reSecretEnvKV.ReplaceAllString(s, "${1}[REDACTED]")
	return s
}

func redactEventForPersistence(ev core.Event) core.Event {
	ev.Text = redactSecrets(ev.Text)
	ev.ToolInfo = redactSecrets(ev.ToolInfo)
	ev.Error = redactSecrets(ev.Error)
	if ev.InputReq != nil {
		cp := *ev.InputReq
		cp.Details = redactSecrets(cp.Details)
		ev.InputReq = &cp
	}
	if ev.SideSubagent != nil {
		cp := *ev.SideSubagent
		cp.Prompt = redactSecrets(cp.Prompt)
		cp.Result = redactSecrets(cp.Result)
		ev.SideSubagent = &cp
	}
	return ev
}
