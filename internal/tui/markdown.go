package tui

import (
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type mdStyleMask uint16

const (
	mdStylePlain mdStyleMask = 0
)

const (
	mdStyleBold mdStyleMask = 1 << iota
	mdStyleItalic
	mdStyleCode
	mdStyleLink
	mdStyleStrike
	mdStyleHeading1
	mdStyleHeading2
	mdStyleHeading3
)

type mdRun struct {
	text  string
	style mdStyleMask
	url   string
}

// renderMarkdownProse formats headings, lists, task checklists, blockquotes/alerts,
// GFM tables, horizontal rules, fenced code blocks, and rich inline spans (bold,
// italic, strikethrough, code, links) — parsing inline spans BEFORE wrapping so
// styling carries seamlessly across wrapped lines.
func renderMarkdownProse(text string, width int) []string {
	lines, _ := renderMarkdownProseSel(text, width)
	return lines
}

// mdLine is how a rendered Markdown line copies: the cells of decoration before its text
// (indent, bullet bar, code or quote bar), how it joins the line above, and whether it's a
// frame with nothing to copy (a code block's corners, a rule).
type mdLine struct {
	indent int
	join   selJoin
	skip   bool
}

// renderMarkdownProseSel is renderMarkdownProse with each line's mdLine.
func renderMarkdownProseSel(text string, width int) ([]string, []mdLine) {
	if width < 12 {
		width = 12
	}
	rawLines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var out []string
	var metas []mdLine
	emit := func(line string, meta mdLine) {
		out = append(out, line)
		metas = append(metas, meta)
	}
	// wrapped emits a block's wrapped lines: the first after first cells of decoration, the
	// rest after rest cells, joined as the wrap found them.
	wrapped := func(lines []string, joins []selJoin, first, rest string, firstW, restW int) {
		for k, ln := range lines {
			if k == 0 {
				emit(first+ln, mdLine{indent: firstW})
			} else {
				emit(rest+ln, mdLine{indent: restW, join: joins[k]})
			}
		}
	}
	inCode := false
	codeFence := ""

	for i := 0; i < len(rawLines); i++ {
		raw := rawLines[i]
		trimmed := strings.TrimSpace(raw)

		// Fenced code blocks (``` or ~~~)
		if !inCode {
			if fence, lang, ok := parseCodeFenceOpen(trimmed); ok {
				inCode = true
				codeFence = fence
				if lang != "" {
					emit("  "+styleCodeBar.Render("╭─ ")+styleCodeLang.Render(truncateDisplay(lang, max(6, width-5))), mdLine{skip: true})
				} else {
					emit("  "+styleCodeBar.Render("╭───"), mdLine{skip: true})
				}
				continue
			}
		} else {
			if isCodeFenceClose(trimmed, codeFence) {
				inCode = false
				codeFence = ""
				emit("  "+styleCodeBar.Render("╰───"), mdLine{skip: true})
				continue
			}
			for k, seg := range wrapCodeLine(raw, max(10, width-4)) {
				meta := mdLine{indent: 4}
				if k > 0 {
					meta.join = joinTight // the code line went on; the screen wrapped it
				}
				emit("  "+styleCodeBar.Render("│ ")+styleCodeText.Render(seg), meta)
			}
			continue
		}

		if trimmed == "" {
			emit("", mdLine{})
			continue
		}

		// Horizontal rule (---, ***, ___)
		if isHorizontalRule(trimmed) {
			ruleW := min(width, 40)
			emit("  "+styleDivider.Render(strings.Repeat("─", ruleW)), mdLine{skip: true})
			continue
		}

		// GFM pipe table (header row + separator row + 0+ body rows)
		if i+1 < len(rawLines) && looksLikeTableRow(trimmed) {
			if aligns, ok := parseTableSeparator(strings.TrimSpace(rawLines[i+1])); ok {
				headerCells := splitTableRow(trimmed)
				if len(headerCells) == len(aligns) || (len(headerCells) > 0 && len(aligns) > 0) {
					var bodyRows [][]string
					j := i + 2
					for j < len(rawLines) && looksLikeTableRow(strings.TrimSpace(rawLines[j])) {
						bodyRows = append(bodyRows, splitTableRow(strings.TrimSpace(rawLines[j])))
						j++
					}
					for _, ln := range renderMarkdownTable(headerCells, aligns, bodyRows, width) {
						emit(ln, mdLine{indent: 2})
					}
					i = j - 1
					continue
				}
			}
		}

		// Blockquote (> ... or bare >) including GitHub alert callouts (> [!NOTE], etc.)
		if trimmed == ">" || strings.HasPrefix(trimmed, "> ") || strings.HasPrefix(trimmed, ">\t") {
			body := ""
			if len(trimmed) > 1 {
				body = strings.TrimSpace(trimmed[1:])
			}
			if body == "" {
				emit("  "+styleQuoteBar.Render("▎"), mdLine{indent: 3})
				continue
			}
			if alertTitle, alertBar, alertHead, ok := parseGitHubAlert(body); ok {
				emit("  "+alertBar.Render("▎ ")+alertHead.Render(alertTitle), mdLine{indent: 4})
				continue
			}
			bar := "  " + styleQuoteBar.Render("▎ ")
			lines, joins := wrapMarkdownInlineJoins(body, max(10, width-2), mdStylePlain)
			wrapped(lines, joins, bar, bar, 4, 4)
			continue
		}

		// Markdown headings (# .. ######)
		if level, headingBody, ok := parseHeading(trimmed); ok {
			base := mdStyleHeading1
			if level == 2 {
				base = mdStyleHeading2
			} else if level >= 3 {
				base = mdStyleHeading3
			}
			lines, joins := wrapMarkdownInlineJoins(headingBody, width, base)
			wrapped(lines, joins, "  ", "  ", 2, 2)
			continue
		}

		// Unordered bullet / task checklist items (- , * , + )
		if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "+ ") {
			indent := leadingIndentCols(raw)
			if indent > 6 {
				indent = 6
			}
			pad := strings.Repeat(" ", indent)
			body := strings.TrimSpace(trimmed[2:])

			bullet := styleMuted.Render("•") + " "
			if strings.HasPrefix(body, "[x] ") || strings.HasPrefix(body, "[X] ") {
				bullet = styleToolOK.Render("✓") + " "
				body = strings.TrimSpace(body[4:])
			} else if strings.HasPrefix(body, "[ ] ") {
				bullet = styleDim.Render("○") + " "
				body = strings.TrimSpace(body[4:])
			}

			// The bullet and its nesting copy too; a wrapped line's hanging indent doesn't.
			lines, joins := wrapMarkdownInlineJoins(body, max(10, width-indent-2), mdStylePlain)
			wrapped(lines, joins, "  "+pad+bullet, "  "+pad+"  ", 2, 2+indent+2)
			continue
		}

		// Ordered list items (1. , 12. , 1) )
		if numPrefix, body, ok := splitOrderedList(trimmed); ok {
			indent := leadingIndentCols(raw)
			if indent > 6 {
				indent = 6
			}
			pad := strings.Repeat(" ", indent)
			hang := strings.Repeat(" ", indent+len(numPrefix))
			lines, joins := wrapMarkdownInlineJoins(body, max(10, width-indent-len(numPrefix)), mdStylePlain)
			wrapped(lines, joins, "  "+pad+styleMuted.Render(numPrefix), "  "+hang, 2, 2+indent+len(numPrefix))
			continue
		}

		// Normal paragraph line (parse inline markdown BEFORE wrapping!)
		lines, joins := wrapMarkdownInlineJoins(trimmed, width, mdStylePlain)
		wrapped(lines, joins, "  ", "  ", 2, 2)
	}

	return out, metas
}

func leadingIndentCols(raw string) int {
	cols := 0
	for _, r := range raw {
		if r == ' ' {
			cols++
		} else if r == '\t' {
			cols += 2
		} else {
			break
		}
	}
	return cols
}

func parseCodeFenceOpen(trimmed string) (fence, lang string, ok bool) {
	if len(trimmed) < 3 {
		return "", "", false
	}
	ch := trimmed[0]
	if ch != '`' && ch != '~' {
		return "", "", false
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < 3 {
		return "", "", false
	}
	rest := strings.TrimSpace(trimmed[n:])
	// Inline code like ```foo``` on a single line is not a fenced block opener.
	if ch == '`' && strings.ContainsRune(rest, '`') {
		return "", "", false
	}
	return trimmed[:n], rest, true
}

func isCodeFenceClose(trimmed, openFence string) bool {
	if openFence == "" || len(trimmed) < len(openFence) {
		return false
	}
	ch := openFence[0]
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != ch {
			return false
		}
	}
	return true
}

func isHorizontalRule(trimmed string) bool {
	if len(trimmed) < 3 {
		return false
	}
	var ch rune
	count := 0
	for _, r := range trimmed {
		if r == ' ' || r == '\t' {
			continue
		}
		if r != '-' && r != '*' && r != '_' {
			return false
		}
		if ch == 0 {
			ch = r
		} else if r != ch {
			return false
		}
		count++
	}
	return count >= 3
}

func parseHeading(trimmed string) (level int, body string, ok bool) {
	if !strings.HasPrefix(trimmed, "#") {
		return 0, "", false
	}
	n := 0
	for n < len(trimmed) && n < 6 && trimmed[n] == '#' {
		n++
	}
	if n == 0 || n >= len(trimmed) || trimmed[n] != ' ' {
		return 0, "", false
	}
	body = strings.TrimSpace(trimmed[n+1:])
	// Strip optional closing ### markers.
	body = strings.TrimRight(body, " #")
	if body == "" {
		return 0, "", false
	}
	return n, body, true
}

func parseGitHubAlert(body string) (title string, barStyle, headStyle lipgloss.Style, ok bool) {
	upper := strings.ToUpper(strings.TrimSpace(body))
	switch {
	case strings.HasPrefix(upper, "[!NOTE]"):
		return "Note" + strings.TrimPrefix(body, body[:len("[!NOTE]")]), styleUserBar, styleRunBadge, true
	case strings.HasPrefix(upper, "[!TIP]"):
		return "Tip" + strings.TrimPrefix(body, body[:len("[!TIP]")]), styleToolOK, styleToolOK, true
	case strings.HasPrefix(upper, "[!IMPORTANT]"):
		return "Important" + strings.TrimPrefix(body, body[:len("[!IMPORTANT]")]), styleUserBar, styleBold, true
	case strings.HasPrefix(upper, "[!WARNING]"):
		return "Warning" + strings.TrimPrefix(body, body[:len("[!WARNING]")]), styleWarnBadge, styleWarnBadge, true
	case strings.HasPrefix(upper, "[!CAUTION]"):
		return "Caution" + strings.TrimPrefix(body, body[:len("[!CAUTION]")]), styleErrBadge, styleErrBadge, true
	default:
		return "", lipgloss.Style{}, lipgloss.Style{}, false
	}
}

// --- Inline Markdown Parser ---

func parseInlineMarkdown(s string, base mdStyleMask) []mdRun {
	var runs []mdRun
	var plain strings.Builder

	flush := func() {
		if plain.Len() > 0 {
			runs = append(runs, mdRun{text: plain.String(), style: base})
			plain.Reset()
		}
	}

	i := 0
	n := len(s)
	for i < n {
		// Backslash escape for ASCII punctuation outside code spans.
		if s[i] == '\\' && i+1 < n && isASCIIPunct(s[i+1]) {
			plain.WriteByte(s[i+1])
			i += 2
			continue
		}

		// Inline code (`...` or ``...``)
		if s[i] == '`' {
			ticks := 0
			for i+ticks < n && s[i+ticks] == '`' {
				ticks++
			}
			delim := s[i : i+ticks]
			if end := findClosingBackticks(s, i+ticks, delim); end >= 0 {
				flush()
				code := s[i+ticks : end]
				if ticks >= 2 && len(code) >= 2 && code[0] == ' ' && code[len(code)-1] == ' ' && strings.TrimSpace(code) != "" {
					code = code[1 : len(code)-1]
				}
				linkURL := ""
				if looksLikeInlineFilePath(code) {
					linkURL = strings.TrimSpace(code)
				}
				runs = append(runs, mdRun{text: code, style: base | mdStyleCode, url: linkURL})
				i = end + ticks
				continue
			}
		}

		// Markdown image ![alt](url) -> render clickable alt softly (skip noisy path/URL)
		if s[i] == '!' && i+1 < n && s[i+1] == '[' {
			if label, rawURL, nextIdx, ok := parseMarkdownLink(s, i+1); ok {
				flush()
				if strings.TrimSpace(label) == "" {
					label = "image"
				}
				runs = append(runs, mdRun{text: label, style: base | mdStyleLink, url: rawURL})
				i = nextIdx
				continue
			}
		}

		// Markdown link [label](url) -> render clickable styled label (handles nested `code` / **bold**)
		if s[i] == '[' {
			if label, rawURL, nextIdx, ok := parseMarkdownLink(s, i); ok {
				flush()
				if label != "" {
					inner := parseInlineMarkdown(label, base|mdStyleLink)
					for k := range inner {
						// The link's own URL wins, even over a code span that looks like a
						// file path ([`app.go`](https://…#L42) opens the web page).
						inner[k].url = rawURL
					}
					runs = append(runs, inner...)
				}
				i = nextIdx
				continue
			}
		}

		// Strikethrough ~~...~~
		if i+1 < n && s[i] == '~' && s[i+1] == '~' {
			if end := findInlineClosing(s, i+2, "~~"); end > i+2 {
				flush()
				runs = append(runs, parseInlineMarkdown(s[i+2:end], base|mdStyleStrike)...)
				i = end + 2
				continue
			}
		}

		// Bold **...**
		if i+1 < n && s[i] == '*' && s[i+1] == '*' {
			if end := findInlineClosing(s, i+2, "**"); end > i+2 {
				flush()
				runs = append(runs, parseInlineMarkdown(s[i+2:end], base|mdStyleBold)...)
				i = end + 2
				continue
			}
		}

		// Bold __...__ (only at word boundaries so foo__bar__baz is untouched)
		if i+1 < n && s[i] == '_' && s[i+1] == '_' && !prevIsWordChar(s, i) {
			if end := findWordBoundaryClosing(s, i+2, "__"); end > i+2 {
				flush()
				runs = append(runs, parseInlineMarkdown(s[i+2:end], base|mdStyleBold)...)
				i = end + 2
				continue
			}
		}

		// Italic *...*
		if s[i] == '*' && (i+1 < n && s[i+1] != '*' && !isSpaceByte(s[i+1])) {
			if end := findSingleStarClosing(s, i+1); end > i+1 {
				flush()
				runs = append(runs, parseInlineMarkdown(s[i+1:end], base|mdStyleItalic)...)
				i = end + 1
				continue
			}
		}

		// Italic _..._ (strictly at word boundaries so snake_case_names are untouched!)
		if s[i] == '_' && !prevIsWordChar(s, i) && i+1 < n && s[i+1] != '_' && !isSpaceByte(s[i+1]) {
			if end := findWordBoundaryClosing(s, i+1, "_"); end > i+1 {
				flush()
				runs = append(runs, parseInlineMarkdown(s[i+1:end], base|mdStyleItalic)...)
				i = end + 1
				continue
			}
		}

		r, sz := utf8.DecodeRuneInString(s[i:])
		plain.WriteRune(r)
		i += sz
	}

	flush()
	return runs
}

func isASCIIPunct(b byte) bool {
	return strings.IndexByte("\\`*_{}[]()#+-.!|~<>", b) >= 0
}

func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\t'
}

func prevIsWordChar(s string, idx int) bool {
	if idx <= 0 {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(s[:idx])
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

func nextIsWordChar(s string, idx int) bool {
	if idx >= len(s) {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s[idx:])
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

func findClosingBackticks(s string, start int, delim string) int {
	k := len(delim)
	for pos := start; pos <= len(s)-k; pos++ {
		if s[pos:pos+k] == delim {
			// Ensure exact backtick run length (don't match 2 ticks inside 3 ticks).
			if (pos == start || s[pos-1] != '`') && (pos+k == len(s) || s[pos+k] != '`') {
				return pos
			}
		}
	}
	return -1
}

// findInlineClosing finds a matching closing delimiter (e.g. "**" or "~~") while
// skipping over backtick code spans so `a**b` doesn't terminate bold early.
func findInlineClosing(s string, start int, delim string) int {
	if start >= len(s) || isSpaceByte(s[start]) {
		return -1
	}
	k := len(delim)
	for pos := start; pos <= len(s)-k; {
		if s[pos] == '\\' && pos+1 < len(s) {
			pos += 2
			continue
		}
		if s[pos] == '`' {
			ticks := 0
			for pos+ticks < len(s) && s[pos+ticks] == '`' {
				ticks++
			}
			if end := findClosingBackticks(s, pos+ticks, s[pos:pos+ticks]); end >= 0 {
				pos = end + ticks
				continue
			}
		}
		if s[pos:pos+k] == delim && pos > start && !isSpaceByte(s[pos-1]) {
			// If closing "**" is part of "***", let the trailing "**" close so "*inner*" works.
			if delim == "**" && pos+k < len(s) && s[pos+k] == '*' {
				pos++
				continue
			}
			return pos
		}
		pos++
	}
	return -1
}

func findSingleStarClosing(s string, start int) int {
	for pos := start; pos < len(s); {
		if s[pos] == '\\' && pos+1 < len(s) {
			pos += 2
			continue
		}
		if s[pos] == '`' {
			ticks := 0
			for pos+ticks < len(s) && s[pos+ticks] == '`' {
				ticks++
			}
			if end := findClosingBackticks(s, pos+ticks, s[pos:pos+ticks]); end >= 0 {
				pos = end + ticks
				continue
			}
		}
		if s[pos] == '*' {
			// Skip "**" bold markers inside italic.
			if pos+1 < len(s) && s[pos+1] == '*' {
				pos += 2
				continue
			}
			if pos > start && !isSpaceByte(s[pos-1]) {
				return pos
			}
		}
		pos++
	}
	return -1
}

func findWordBoundaryClosing(s string, start int, delim string) int {
	if start >= len(s) || isSpaceByte(s[start]) {
		return -1
	}
	k := len(delim)
	for pos := start; pos <= len(s)-k; {
		if s[pos] == '\\' && pos+1 < len(s) {
			pos += 2
			continue
		}
		if s[pos] == '`' {
			ticks := 0
			for pos+ticks < len(s) && s[pos+ticks] == '`' {
				ticks++
			}
			if end := findClosingBackticks(s, pos+ticks, s[pos:pos+ticks]); end >= 0 {
				pos = end + ticks
				continue
			}
		}
		if s[pos:pos+k] == delim && pos > start && !isSpaceByte(s[pos-1]) && !nextIsWordChar(s, pos+k) {
			return pos
		}
		pos++
	}
	return -1
}

// parseMarkdownLink parses [label](url) starting at s[start] == '['.
// Supports nested brackets (e.g. `[foo[0]](...)`), inline backticks in label,
// and balanced parentheses in URLs (e.g. `https://en.wikipedia.org/wiki/A_(B)`).
func parseMarkdownLink(s string, start int) (label string, rawURL string, nextIdx int, ok bool) {
	if start >= len(s) || s[start] != '[' {
		return "", "", 0, false
	}
	depth := 0
	closeBracket := -1
	for pos := start; pos < len(s); {
		if s[pos] == '\\' && pos+1 < len(s) {
			pos += 2
			continue
		}
		if s[pos] == '`' {
			ticks := 0
			for pos+ticks < len(s) && s[pos+ticks] == '`' {
				ticks++
			}
			if end := findClosingBackticks(s, pos+ticks, s[pos:pos+ticks]); end >= 0 {
				pos = end + ticks
				continue
			}
		}
		if s[pos] == '[' {
			depth++
		} else if s[pos] == ']' {
			depth--
			if depth == 0 {
				closeBracket = pos
				break
			}
		}
		pos++
	}
	if closeBracket < 0 || closeBracket+1 >= len(s) || s[closeBracket+1] != '(' {
		return "", "", 0, false
	}

	parenDepth := 0
	closeParen := -1
	for pos := closeBracket + 1; pos < len(s); pos++ {
		if s[pos] == '\\' && pos+1 < len(s) {
			pos++
			continue
		}
		if s[pos] == '(' {
			parenDepth++
		} else if s[pos] == ')' {
			parenDepth--
			if parenDepth == 0 {
				closeParen = pos
				break
			}
		}
	}
	if closeParen < 0 {
		return "", "", 0, false
	}
	linkURL := strings.TrimSpace(s[closeBracket+2 : closeParen])
	if linkURL == "" {
		return "", "", 0, false
	}
	return s[start+1 : closeBracket], linkURL, closeParen + 1, true
}

// --- Styled Word-Wrapping ---

func renderRunStyle(mask mdStyleMask) lipgloss.Style {
	switch {
	case mask&mdStyleCode != 0:
		if mask&(mdStyleBold|mdStyleHeading1|mdStyleHeading2|mdStyleHeading3) != 0 {
			return styleInlineCodeBold
		}
		return styleInlineCode
	case mask&mdStyleLink != 0:
		if mask&(mdStyleBold|mdStyleHeading1|mdStyleHeading2|mdStyleHeading3) != 0 {
			return styleLinkBold
		}
		return styleLink
	case mask&mdStyleStrike != 0:
		return styleStrike
	case mask&mdStyleHeading1 != 0 || mask&mdStyleHeading2 != 0:
		return styleHeading
	case mask&mdStyleHeading3 != 0:
		return styleHeadingSub
	case mask&mdStyleBold != 0 && mask&mdStyleItalic != 0:
		return styleBoldItalic
	case mask&mdStyleBold != 0:
		return styleBold
	case mask&mdStyleItalic != 0:
		return styleItalic
	default:
		return styleText
	}
}

type mdWord struct {
	runs  []mdRun
	width int
}

// wrapMarkdownInline parses inline markdown in s and wraps the styled tokens cleanly
// to at most width visual cells, preserving active formatting across line breaks.
func wrapMarkdownInline(s string, width int, base mdStyleMask) []string {
	lines, _ := wrapMarkdownInlineJoins(s, width, base)
	return lines
}

// wrapMarkdownInlineJoins is wrapMarkdownInline with how each line joins the one before:
// with a space where it wrapped between words, tightly where it broke a long word.
func wrapMarkdownInlineJoins(s string, width int, base mdStyleMask) ([]string, []selJoin) {
	if width <= 4 {
		runs := parseInlineMarkdown(s, base)
		return []string{renderRuns(runs)}, []selJoin{joinBreak}
	}
	runs := parseInlineMarkdown(s, base)
	words := tokenizeRunsIntoWords(runs)
	if len(words) == 0 {
		return []string{""}, []selJoin{joinBreak}
	}

	var lines []string
	var joins []selJoin
	var cur []mdRun
	curW := 0
	lineJoin := joinBreak

	// flushLine ends the current line; next is how the line after it joins.
	flushLine := func(next selJoin) {
		lines = append(lines, renderRuns(cur))
		joins = append(joins, lineJoin)
		cur = nil
		curW = 0
		lineJoin = next
	}

	for _, w := range words {
		if w.width <= width {
			if curW == 0 {
				cur = append(cur, w.runs...)
				curW = w.width
				continue
			}
			if curW+1+w.width <= width {
				spaceStyle := base
				spaceURL := ""
				if len(cur) > 0 && len(w.runs) > 0 {
					spaceStyle = base | (cur[len(cur)-1].style & w.runs[0].style)
					if cur[len(cur)-1].url != "" && cur[len(cur)-1].url == w.runs[0].url {
						spaceURL = cur[len(cur)-1].url
					}
				}
				cur = appendRunText(cur, " ", spaceStyle, spaceURL)
				for _, r := range w.runs {
					cur = appendRunText(cur, r.text, r.style, r.url)
				}
				curW += 1 + w.width
				continue
			}
			flushLine(joinSpace)
			cur = append(cur, w.runs...)
			curW = w.width
			continue
		}

		// Oversized single word (e.g. a very long path or identifier): break by visual cell width.
		if curW > 0 {
			flushLine(joinSpace)
		}
		for _, r := range w.runs {
			for _, ch := range r.text {
				cs := string(ch)
				cw := lipgloss.Width(cs)
				if cw <= 0 {
					cw = 1
				}
				if curW+cw > width && curW > 0 {
					flushLine(joinTight)
				}
				cur = appendRunText(cur, cs, r.style, r.url)
				curW += cw
			}
		}
	}
	if len(cur) > 0 || len(lines) == 0 {
		flushLine(joinBreak)
	}
	return lines, joins
}

// tokenizeRunsIntoWords splits runs at whitespace while keeping adjacent styled
// fragments (like "(" + `code` + ")" or **bold** + ",") together in one word.
func tokenizeRunsIntoWords(runs []mdRun) []mdWord {
	var words []mdWord
	var curRuns []mdRun
	curW := 0

	flushWord := func() {
		if len(curRuns) > 0 {
			words = append(words, mdWord{runs: curRuns, width: curW})
			curRuns = nil
			curW = 0
		}
	}

	for _, r := range runs {
		var seg strings.Builder
		for _, ch := range r.text {
			if unicode.IsSpace(ch) {
				if seg.Len() > 0 {
					txt := seg.String()
					curRuns = appendRunText(curRuns, txt, r.style, r.url)
					curW += lipgloss.Width(txt)
					seg.Reset()
				}
				flushWord()
				continue
			}
			seg.WriteRune(ch)
		}
		if seg.Len() > 0 {
			txt := seg.String()
			curRuns = appendRunText(curRuns, txt, r.style, r.url)
			curW += lipgloss.Width(txt)
		}
	}
	flushWord()
	return words
}

func appendRunText(runs []mdRun, txt string, style mdStyleMask, linkURL string) []mdRun {
	if txt == "" {
		return runs
	}
	if n := len(runs); n > 0 && runs[n-1].style == style && runs[n-1].url == linkURL {
		runs[n-1].text += txt
		return runs
	}
	return append(runs, mdRun{text: txt, style: style, url: linkURL})
}

func sanitizeOSC8URL(u string) string {
	var b strings.Builder
	for _, r := range u {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func renderRuns(runs []mdRun) string {
	var b strings.Builder
	for _, r := range runs {
		if r.text == "" {
			continue
		}
		styled := renderRunStyle(r.style).Render(r.text)
		if u := sanitizeOSC8URL(r.url); u != "" {
			// Terminals can handle Cmd-click themselves and need file:// URLs.
			// An empty cwd leaves relative paths for the session's click handler
			// and keeps filesystem lookups out of rendering.
			u, _ = resolveClickedLinkFast(u, "")
			b.WriteString("\x1b]8;;" + u + "\x1b\\" + styled + "\x1b]8;;\x1b\\")
		} else {
			b.WriteString(styled)
		}
	}
	return b.String()
}

// extractOSC8LinkAt inspects a rendered terminal line and returns the OSC 8 hyperlink URL
// covering visual cell column col (0-based), enabling direct single-click opening inside dxh.
func extractOSC8LinkAt(line string, col int) (string, bool) {
	if col < 0 || !strings.Contains(line, "\x1b]8;") {
		return "", false
	}
	curURL := ""
	x := 0
	for i := 0; i < len(line); {
		if line[i] == '\x1b' && i+1 < len(line) {
			if line[i+1] == '[' {
				j := i + 2
				for j < len(line) && !((line[j] >= 'A' && line[j] <= 'Z') || (line[j] >= 'a' && line[j] <= 'z')) {
					j++
				}
				if j < len(line) {
					j++
				}
				i = j
				continue
			}
			if line[i+1] == ']' {
				// OSC sequence terminated by BEL (\x07) or ST (\x1b\\).
				j := i + 2
				endContent := j
				for j < len(line) {
					if line[j] == '\x07' {
						endContent = j
						j++
						break
					}
					if line[j] == '\x1b' && j+1 < len(line) && line[j+1] == '\\' {
						endContent = j
						j += 2
						break
					}
					j++
				}
				osc := line[i+2 : endContent]
				if strings.HasPrefix(osc, "8;") {
					if semi := strings.IndexByte(osc[2:], ';'); semi >= 0 {
						curURL = osc[2+semi+1:]
					}
				}
				i = j
				continue
			}
		}
		r, sz := utf8.DecodeRuneInString(line[i:])
		rw := lipgloss.Width(string(r))
		if rw < 1 {
			rw = 1
		}
		if col >= x && col < x+rw {
			if curURL != "" {
				return curURL, true
			}
			return "", false
		}
		x += rw
		i += sz
	}
	return "", false
}

// highlightOSC8LinkAt highlights the OSC 8 hyperlink span covering visual column col
// with styleLinkHover while preserving the OSC 8 target URL and exact visual width.
func highlightOSC8LinkAt(line string, col int) string {
	if col < 0 || !strings.Contains(line, "\x1b]8;") {
		return line
	}
	curURL := ""
	spanStart := -1
	contentStart := -1
	spanColStart := -1
	x := 0
	for i := 0; i < len(line); {
		if line[i] == '\x1b' && i+1 < len(line) {
			if line[i+1] == '[' {
				j := i + 2
				for j < len(line) && !((line[j] >= 'A' && line[j] <= 'Z') || (line[j] >= 'a' && line[j] <= 'z')) {
					j++
				}
				if j < len(line) {
					j++
				}
				i = j
				continue
			}
			if line[i+1] == ']' {
				j := i + 2
				endContent := j
				for j < len(line) {
					if line[j] == '\x07' {
						endContent = j
						j++
						break
					}
					if line[j] == '\x1b' && j+1 < len(line) && line[j+1] == '\\' {
						endContent = j
						j += 2
						break
					}
					j++
				}
				osc := line[i+2 : endContent]
				if strings.HasPrefix(osc, "8;") {
					if semi := strings.IndexByte(osc[2:], ';'); semi >= 0 {
						nextURL := osc[2+semi+1:]
						if curURL != "" && nextURL == "" {
							if col >= spanColStart && col < x && spanStart >= 0 && contentStart >= 0 {
								plain := stripSGR(line[contentStart:i])
								return line[:spanStart] + "\x1b]8;;" + curURL + "\x1b\\" + styleLinkHover.Render(plain) + "\x1b]8;;\x1b\\" + line[j:]
							}
							curURL = ""
							spanStart = -1
							contentStart = -1
							spanColStart = -1
						} else if nextURL != "" {
							curURL = nextURL
							spanStart = i
							contentStart = j
							spanColStart = x
						}
					}
				}
				i = j
				continue
			}
		}
		r, sz := utf8.DecodeRuneInString(line[i:])
		rw := lipgloss.Width(string(r))
		if rw < 1 {
			rw = 1
		}
		x += rw
		i += sz
	}
	return line
}

func stripSGR(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '\x1b' && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && !((s[j] >= 'A' && s[j] <= 'Z') || (s[j] >= 'a' && s[j] <= 'z')) {
				j++
			}
			if j < len(s) {
				j++
			}
			i = j
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

var (
	reInlineLineSuffix  = regexp.MustCompile(`(?i)(?:#L?\d+(?:-L?\d+)?|:\d+(?:-\d+|:\d+)?)$`)
	reInlineVersionOnly = regexp.MustCompile(`^\d+(?:\.\d+)+$`)
	knownInlineFileExts = map[string]struct{}{
		"go": {}, "ts": {}, "tsx": {}, "js": {}, "jsx": {}, "mjs": {}, "cjs": {}, "mts": {}, "cts": {},
		"py": {}, "rs": {}, "rb": {}, "java": {}, "kt": {}, "kts": {}, "swift": {},
		"c": {}, "cc": {}, "cpp": {}, "cxx": {}, "h": {}, "hh": {}, "hpp": {}, "cs": {}, "php": {},
		"scala": {}, "zig": {}, "lua": {}, "ex": {}, "exs": {}, "erl": {}, "hs": {}, "ml": {},
		"html": {}, "htm": {}, "css": {}, "scss": {}, "sass": {}, "less": {}, "vue": {}, "svelte": {}, "astro": {}, "svg": {},
		"md": {}, "mdx": {}, "txt": {}, "rst": {}, "json": {}, "jsonc": {}, "yaml": {}, "yml": {}, "toml": {}, "ini": {}, "xml": {}, "csv": {}, "tsv": {},
		"sql": {}, "graphql": {}, "gql": {}, "prisma": {}, "proto": {}, "tf": {}, "hcl": {},
		"sh": {}, "bash": {}, "zsh": {}, "fish": {}, "ps1": {}, "dockerfile": {}, "makefile": {}, "mk": {}, "cmake": {}, "gradle": {}, "mod": {}, "sum": {}, "lock": {},
		"env": {}, "gitignore": {}, "editorconfig": {}, "prettierrc": {}, "eslintrc": {},
		"png": {}, "jpg": {}, "jpeg": {}, "gif": {}, "webp": {}, "pdf": {}, "log": {},
	}
	knownBareFilenames = map[string]struct{}{
		"Makefile": {}, "Dockerfile": {}, "Containerfile": {}, "Gemfile": {}, "Rakefile": {}, "Procfile": {},
		"README": {}, "LICENSE": {}, "CHANGELOG": {}, "go.mod": {}, "go.sum": {},
	}
	nonFileObjPrefixes = []string{
		"console.", "window.", "document.", "Math.", "Object.", "Array.", "JSON.", "Promise.",
		"Number.", "String.", "Boolean.", "Error.", "process.", "this.", "self.", "state.",
		"msg.", "err.", "req.", "res.", "ctx.", "fmt.", "os.", "io.",
	}
)

// looksLikeInlineFilePath reports whether an inline backtick code span looks like a
// clickable source/doc/image file path (optionally with :line or #Lline).
func looksLikeInlineFilePath(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 260 {
		return false
	}
	if strings.ContainsAny(s, " \t\r\n()[]{}=;$<>?*\"'`|\\") {
		return false
	}
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") ||
		strings.HasPrefix(low, "mailto:") || strings.HasPrefix(low, "ws://") || strings.HasPrefix(low, "wss://") {
		return false
	}
	if strings.HasPrefix(low, "file://") {
		return true
	}
	stripped := reInlineLineSuffix.ReplaceAllString(s, "")
	if stripped == "" || stripped == "/" || stripped == "." || stripped == ".." {
		return false
	}
	if strings.HasPrefix(stripped, "-") || reInlineVersionOnly.MatchString(stripped) {
		return false
	}
	// Reject single-segment slash commands like /reload, /diff, /model.
	if strings.HasPrefix(stripped, "/") && strings.IndexByte(stripped[1:], '/') < 0 {
		return false
	}
	hasSlash := strings.ContainsRune(stripped, '/')
	base := stripped
	if idx := strings.LastIndexByte(stripped, '/'); idx >= 0 {
		base = stripped[idx+1:]
	}
	if base == "" || base == "." || base == ".." {
		return false
	}
	if _, ok := knownBareFilenames[base]; ok {
		return true
	}
	if dot := strings.LastIndexByte(base, '.'); dot > 0 && dot < len(base)-1 {
		ext := strings.ToLower(base[dot+1:])
		if _, ok := knownInlineFileExts[ext]; !ok {
			return false
		}
		if !hasSlash {
			for _, pre := range nonFileObjPrefixes {
				if strings.HasPrefix(base, pre) {
					return false
				}
			}
		}
		return true
	}
	if strings.HasPrefix(base, ".") && len(base) > 1 {
		head := strings.SplitN(base[1:], ".", 2)[0]
		if _, ok := knownInlineFileExts[strings.ToLower(head)]; ok {
			return true
		}
	}
	return false
}

// fileURIForAbsPath formats an absolute local path as a valid file:// URI (escaping #, %, ?).
func fileURIForAbsPath(abs string) string {
	return (&url.URL{Scheme: "file", Path: filepath.Clean(abs)}).String()
}

// resolveClickedLinkFast resolves web URLs, file:// URIs, ~/, absolute paths, and direct
// cwd-relative stat hits synchronously without walking the filesystem. When needsWalk is true,
// callers should complete resolution asynchronously (via resolveClickedLink) so the UI thread
// never stalls on large repos or slow disks.
func resolveClickedLinkFast(rawURL, cwd string) (resolved string, needsWalk bool) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return "", false
	}
	low := strings.ToLower(rawURL)
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "mailto:") {
		return rawURL, false
	}
	if hasValidURLScheme(low) && !strings.HasPrefix(low, "file://") {
		return rawURL, false // any other scheme (vscode://, obsidian://, slack://): the opener's job
	}
	p := rawURL
	isFileURI := strings.HasPrefix(low, "file://")
	if isFileURI {
		if u, err := url.Parse(rawURL); err == nil && u.Path != "" {
			p = u.Path
		} else {
			p = rawURL[len("file://"):]
			if dec, err := url.PathUnescape(p); err == nil && dec != "" {
				p = dec
			}
		}
	}
	p = reInlineLineSuffix.ReplaceAllString(p, "")
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				p = home
			} else {
				p = filepath.Join(home, p[2:])
			}
		}
	}
	if filepath.IsAbs(p) {
		if isFileURI {
			return rawURL, false
		}
		return fileURIForAbsPath(p), false
	}
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return rawURL, false
	}
	cand := filepath.Clean(filepath.Join(cwd, p))
	if _, err := os.Stat(cand); err == nil {
		return fileURIForAbsPath(cand), false
	}
	return rawURL, true
}

// resolveClickedLink resolves relative or ~/-prefixed file references against cwd into a
// file:// URI while leaving web URLs untouched. Never falls back to dxh's process CWD.
func resolveClickedLink(rawURL, cwd string) string {
	resolved, needsWalk := resolveClickedLinkFast(rawURL, cwd)
	if !needsWalk {
		return resolved
	}
	cwd = strings.TrimSpace(cwd)
	p := reInlineLineSuffix.ReplaceAllString(strings.TrimSpace(rawURL), "")
	// Fast bounded fallback inside cwd for bare basenames (e.g. `app.go:42`).
	normSuffix := "/" + filepath.ToSlash(filepath.Clean(p))
	deadline := time.Now().Add(1500 * time.Millisecond)
	var found string
	visited := 0
	_ = filepath.WalkDir(cwd, func(cur string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		visited++
		if visited > 2500 || (visited%128 == 0 && time.Now().After(deadline)) {
			return fs.SkipAll
		}
		if d.IsDir() {
			if cur != cwd {
				name := d.Name()
				if strings.HasPrefix(name, ".") || name == "node_modules" || name == "dist" || name == "build" || name == "vendor" || name == "__pycache__" || name == "target" || name == "Library" {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if strings.HasSuffix(filepath.ToSlash(cur), normSuffix) {
			found = cur
			return fs.SkipAll
		}
		return nil
	})
	if found != "" {
		return fileURIForAbsPath(found)
	}
	// Return an explicit non-existent path rooted inside cwd so openLinkTarget never
	// accidentally opens a same-named file from dxh's own process CWD.
	return fileURIForAbsPath(filepath.Join(cwd, p))
}

// openLinkTarget launches a clicked URL or local file:// path using the OS default handler
// (macOS `open`, Linux `xdg-open`), returning a concise display label for the toast.
// openLink opens a clicked link; tests swap it out.
var openLink = openLinkTarget

// hasValidURLScheme reports whether s starts with an RFC 3986 scheme followed by "://".
func hasValidURLScheme(s string) bool {
	idx := strings.Index(s, "://")
	if idx <= 0 {
		return false
	}
	for i := 0; i < idx; i++ {
		c := s[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if i == 0 {
			if !isAlpha {
				return false
			}
		} else if !isAlpha && !isDigit && c != '+' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

func openLinkTarget(rawURL string) (string, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return "", nil
	}
	for _, r := range rawURL {
		if r < 0x20 || r == 0x7f {
			return rawURL, fmt.Errorf("invalid link")
		}
	}
	target := rawURL
	label := rawURL
	isLocal := false
	low := strings.ToLower(rawURL)
	if strings.HasPrefix(low, "file://") {
		isLocal = true
		if u, err := url.Parse(rawURL); err == nil && u.Path != "" {
			target = u.Path
		} else {
			target = rawURL[len("file://"):]
		}
		target = reInlineLineSuffix.ReplaceAllString(target, "")
		label = filepath.Base(target)
	} else if strings.HasPrefix(rawURL, "/") {
		isLocal = true
		target = reInlineLineSuffix.ReplaceAllString(rawURL, "")
		label = filepath.Base(target)
	} else if !hasValidURLScheme(low) && !strings.HasPrefix(low, "mailto:") {
		isLocal = true
		target = reInlineLineSuffix.ReplaceAllString(rawURL, "")
		label = filepath.Base(target)
	}
	if isLocal {
		if _, err := os.Stat(target); err != nil {
			return label, fmt.Errorf("file not found: %s", target)
		}
		if strings.HasPrefix(target, "-") {
			target = "." + string(filepath.Separator) + target
		}
	} else if strings.HasPrefix(target, "-") {
		return label, fmt.Errorf("invalid link")
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	if err := cmd.Start(); err != nil {
		return label, err
	}
	go func() { _ = cmd.Wait() }()
	return label, nil
}

// canOpenImageNatively reports whether openSavedImage can launch a native viewer
// (desktop GUI or kitten icat over SSH) rather than needing the terminal fallback panel.
func canOpenImageNatively() bool {
	if os.Getenv("SSH_CONNECTION") == "" && os.Getenv("SSH_TTY") == "" {
		return true
	}
	_, err := exec.LookPath("kitten")
	return err == nil
}

// openSavedImage opens a local viewer on the viewing device. In an SSH window,
// stream the bytes to the user's terminal instead of launching a GUI on the host.
func openSavedImage(filename string, done func(error) tea.Msg) tea.Cmd {
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" {
		icat, err := exec.LookPath("kitten")
		if err != nil {
			os.Remove(filename)
			return func() tea.Msg { return done(err) }
		}
		return tea.ExecProcess(exec.Command(icat, "icat", "--transfer-mode=stream", "--stdin=no", "--hold", filename), func(err error) tea.Msg {
			os.Remove(filename)
			return done(err)
		})
	}
	return func() tea.Msg {
		_, err := openLink(fileURIForAbsPath(filename))
		if err != nil {
			os.Remove(filename)
		}
		return done(err)
	}
}

// openSSHImageCmd streams a local image via `kitten icat` when connected over SSH,
// returning nil when not over SSH (or when kitten isn't installed) so callers fall back
// to the native desktop viewer without deleting the file.
func openSSHImageCmd(path, label string) tea.Cmd {
	if os.Getenv("SSH_CONNECTION") == "" && os.Getenv("SSH_TTY") == "" {
		return nil
	}
	icat, err := exec.LookPath("kitten")
	if err != nil {
		return nil
	}
	return tea.ExecProcess(exec.Command(icat, "icat", "--transfer-mode=stream", "--stdin=no", "--hold", path), func(err error) tea.Msg {
		if err != nil {
			return linkOpenedMsg{label: label, err: err}
		}
		return nil
	})
}

func plainMarkdownWidth(s string) int {
	runs := parseInlineMarkdown(s, mdStylePlain)
	total := 0
	for _, r := range runs {
		total += lipgloss.Width(r.text)
	}
	return total
}

func wrapCodeLine(line string, width int) []string {
	// Expand tabs to 2 spaces so visual width is predictable in terminal cells.
	line = strings.ReplaceAll(line, "\t", "  ")
	if width <= 4 || lipgloss.Width(line) <= width {
		return []string{line}
	}
	var out []string
	var cur strings.Builder
	curW := 0
	for _, r := range line {
		s := string(r)
		rw := lipgloss.Width(s)
		if rw <= 0 {
			rw = 1
		}
		if curW+rw > width && curW > 0 {
			out = append(out, cur.String())
			cur.Reset()
			curW = 0
		}
		cur.WriteRune(r)
		curW += rw
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// --- GFM Pipe Tables ---

type tableAlign int

const (
	alignLeft tableAlign = iota
	alignCenter
	alignRight
)

func looksLikeTableRow(trimmed string) bool {
	return strings.Contains(trimmed, "|")
}

func splitTableRow(trimmed string) []string {
	s := strings.TrimSpace(trimmed)
	s = strings.TrimPrefix(s, "|")
	s = strings.TrimSuffix(s, "|")
	var cells []string
	var cur strings.Builder
	inCode := false
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && s[i+1] == '|' {
			cur.WriteByte('|')
			i++
			continue
		}
		if s[i] == '`' {
			inCode = !inCode
		}
		if s[i] == '|' && !inCode {
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(s[i])
	}
	cells = append(cells, strings.TrimSpace(cur.String()))
	return cells
}

func parseTableSeparator(trimmed string) ([]tableAlign, bool) {
	if !strings.Contains(trimmed, "|") || !strings.Contains(trimmed, "-") {
		return nil, false
	}
	parts := splitTableRow(trimmed)
	if len(parts) == 0 {
		return nil, false
	}
	aligns := make([]tableAlign, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if len(p) < 3 {
			return nil, false
		}
		left := strings.HasPrefix(p, ":")
		right := strings.HasSuffix(p, ":")
		core := strings.Trim(p, ":")
		if len(core) == 0 {
			return nil, false
		}
		for _, r := range core {
			if r != '-' {
				return nil, false
			}
		}
		switch {
		case left && right:
			aligns = append(aligns, alignCenter)
		case right:
			aligns = append(aligns, alignRight)
		default:
			aligns = append(aligns, alignLeft)
		}
	}
	return aligns, true
}

func renderMarkdownTable(header []string, aligns []tableAlign, rows [][]string, width int) []string {
	cols := len(aligns)
	if len(header) > cols {
		cols = len(header)
	}
	for _, r := range rows {
		if len(r) > cols {
			cols = len(r)
		}
	}
	if cols == 0 {
		return nil
	}
	for len(aligns) < cols {
		aligns = append(aligns, alignLeft)
	}

	// Calculate natural display widths for each column.
	colW := make([]int, cols)
	for c := 0; c < cols; c++ {
		colW[c] = 3
		if c < len(header) {
			if w := plainMarkdownWidth(header[c]); w > colW[c] {
				colW[c] = w
			}
		}
		for _, r := range rows {
			if c < len(r) {
				if w := plainMarkdownWidth(r[c]); w > colW[c] {
					colW[c] = w
				}
			}
		}
	}

	sepTotal := 3 * (cols - 1)
	avail := width - sepTotal
	if avail < cols*3 {
		// Ultra-narrow pane fallback: render each row cleanly as wrapped prose.
		var fallback []string
		for _, r := range rows {
			var parts []string
			for c := 0; c < cols && c < len(r); c++ {
				if c < len(header) && header[c] != "" {
					parts = append(parts, "**"+header[c]+"**: "+r[c])
				} else if r[c] != "" {
					parts = append(parts, r[c])
				}
			}
			for _, ln := range wrapMarkdownInline(strings.Join(parts, " · "), width, mdStylePlain) {
				fallback = append(fallback, "  "+ln)
			}
		}
		return fallback
	}

	// Shrink widest columns iteratively until the table fits cleanly inside width.
	sumW := func() int {
		t := 0
		for _, w := range colW {
			t += w
		}
		return t
	}
	for sumW() > avail {
		maxIdx := 0
		for c := 1; c < cols; c++ {
			if colW[c] > colW[maxIdx] {
				maxIdx = c
			}
		}
		if colW[maxIdx] <= 3 {
			break
		}
		colW[maxIdx]--
	}

	alignStyled := func(rendered string, targetW int, al tableAlign) string {
		w := lipgloss.Width(rendered)
		if w >= targetW {
			return rendered
		}
		pad := targetW - w
		switch al {
		case alignRight:
			return strings.Repeat(" ", pad) + rendered
		case alignCenter:
			left := pad / 2
			right := pad - left
			return strings.Repeat(" ", left) + rendered + strings.Repeat(" ", right)
		default:
			return rendered + strings.Repeat(" ", pad)
		}
	}

	renderRow := func(cells []string, base mdStyleMask) []string {
		wrappedCols := make([][]string, cols)
		maxLines := 1
		for c := 0; c < cols; c++ {
			val := ""
			if c < len(cells) {
				val = cells[c]
			}
			wrapped := wrapMarkdownInline(val, colW[c], base)
			if len(wrapped) == 0 {
				wrapped = []string{""}
			}
			wrappedCols[c] = wrapped
			if len(wrapped) > maxLines {
				maxLines = len(wrapped)
			}
		}
		vSep := styleDivider.Render(" │ ")
		lines := make([]string, 0, maxLines)
		for lnIdx := 0; lnIdx < maxLines; lnIdx++ {
			var parts []string
			for c := 0; c < cols; c++ {
				cellLine := ""
				if lnIdx < len(wrappedCols[c]) {
					cellLine = wrappedCols[c][lnIdx]
				}
				parts = append(parts, alignStyled(cellLine, colW[c], aligns[c]))
			}
			lines = append(lines, "  "+strings.Join(parts, vSep))
		}
		return lines
	}

	var out []string
	out = append(out, renderRow(header, mdStyleBold)...)
	var sepParts []string
	for c := 0; c < cols; c++ {
		sepParts = append(sepParts, strings.Repeat("─", colW[c]))
	}
	out = append(out, "  "+styleDivider.Render(strings.Join(sepParts, "─┼─")))
	for _, r := range rows {
		out = append(out, renderRow(r, mdStylePlain)...)
	}
	return out
}

// stripInlineMarkdownToPlain converts markdown text into clean single-line plain text
// (stripping **bold**, `code`, [label](url), etc.) for compact 1-line previews.
