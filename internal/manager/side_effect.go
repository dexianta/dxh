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

// matchDangerousShellCommand splits a shell command line into simple command segments and
// inspects tokenized argv for destructive invocations (`rm -rf` variants, `git push --force`).
func matchDangerousShellCommand(cmdLine string) (string, bool) {
	if strings.TrimSpace(cmdLine) == "" {
		return "", false
	}
	mktempVars := make(map[string]bool)
	for _, m := range reMktempVar.FindAllStringSubmatch(cmdLine, -1) {
		if len(m) > 1 {
			mktempVars[m[1]] = true
		}
	}

	segments := splitShellSegments(cmdLine)
	for _, seg := range segments {
		toks := tokenizeShellSegment(seg)
		if len(toks) == 0 {
			continue
		}
		// Unwrap trap '...' EXIT / sh -c '...' inner commands.
		if toks[0] == "trap" && len(toks) >= 2 {
			if reason, ok := matchDangerousShellCommandWithVars(toks[1], mktempVars); ok {
				return reason, true
			}
			continue
		}
		if reason, ok := inspectShellTokens(toks, mktempVars); ok {
			return reason, true
		}
	}
	return "", false
}

func matchDangerousShellCommandWithVars(cmdLine string, mktempVars map[string]bool) (string, bool) {
	for _, seg := range splitShellSegments(cmdLine) {
		toks := tokenizeShellSegment(seg)
		if len(toks) == 0 {
			continue
		}
		if reason, ok := inspectShellTokens(toks, mktempVars); ok {
			return reason, true
		}
	}
	return "", false
}

func inspectShellTokens(toks []string, mktempVars map[string]bool) (string, bool) {
	// Skip leading env assignments (FOO=bar) and wrappers (sudo, env, command, noglob, timeout).
	i := 0
	for i < len(toks) {
		t := toks[i]
		if strings.Contains(t, "=") && !strings.HasPrefix(t, "-") {
			i++
			continue
		}
		switch t {
		case "sudo", "env", "command", "builtin", "noglob", "nohup", "exec":
			i++
			// Skip short flags on sudo/env (e.g. sudo -u root, env -i).
			for i < len(toks) && strings.HasPrefix(toks[i], "-") {
				flag := toks[i]
				i++
				if t == "sudo" && (flag == "-u" || flag == "-g" || flag == "-C") && i < len(toks) {
					i++
				}
			}
			continue
		}
		break
	}
	if i >= len(toks) {
		return "", false
	}

	cmd := toks[i]
	// Strip path prefix (e.g. /bin/rm -> rm).
	if slash := strings.LastIndexByte(cmd, '/'); slash >= 0 {
		cmd = cmd[slash+1:]
	}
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
			if len(targets) > 0 && allSafeTempCleanupTargets(targets, mktempVars) {
				return "", false
			}
			return "rm -rf", true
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
	return ev
}
