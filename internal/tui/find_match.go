package tui

import (
	"slices"
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Search inside one conversation. The web app follows the same rules (90-files-diff.js):
// every word has to be there, in any order, and part of a word is enough. Only when nothing
// matches that way are close spellings accepted.

// findHit is one place that matches: a line, or two when the words fall either side of a wrap.
type findHit struct {
	line  int              // the first line of the match
	spans map[int][][2]int // line index → rune ranges to highlight
}

func isFindWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func lowerRunes(s string) []rune {
	out := []rune(s)
	for i, r := range out {
		out[i] = unicode.ToLower(r)
	}
	return out
}

func findTerms(query string, near bool) [][]rune {
	words := strings.Fields(query)
	if near {
		words = strings.FieldsFunc(query, func(r rune) bool { return !isFindWordRune(r) })
	}
	terms := make([][]rune, len(words))
	for i, w := range words {
		terms[i] = lowerRunes(w)
	}
	return terms
}

// findTypos is how many wrong letters a word may have. Short words must be right.
func findTypos(term []rune) int {
	switch {
	case len(term) >= 8:
		return 2
	case len(term) >= 4:
		return 1
	}
	return 0
}

// nearPrefix returns how many runes of word match term with at most typos mistakes, or 0.
// A missing, extra or wrong letter is one mistake, and so are two swapped ones.
func nearPrefix(term, word []rune, typos int) int {
	if typos == 0 || len(word) < max(4, len(term)-typos) || word[0] != term[0] {
		return 0
	}
	word = word[:min(len(word), len(term)+typos)]
	var before []int
	row := make([]int, len(word)+1)
	for j := range row {
		row[j] = j
	}
	for i := 1; i <= len(term); i++ {
		next := make([]int, len(word)+1)
		next[0] = i
		for j := 1; j <= len(word); j++ {
			cost := 1
			if term[i-1] == word[j-1] {
				cost = 0
			}
			next[j] = min(row[j]+1, next[j-1]+1, row[j-1]+cost)
			if i > 1 && j > 1 && term[i-1] == word[j-2] && term[i-2] == word[j-1] {
				next[j] = min(next[j], before[j-2]+1)
			}
		}
		before, row = row, next
	}
	best, end := typos+1, 0
	for j := 1; j <= len(word); j++ {
		if row[j] <= best {
			best, end = row[j], j
		}
	}
	if best > typos {
		return 0
	}
	return end
}

// findTermSpans finds one word in a line.
func findTermSpans(line, term []rune, near bool) (spans [][2]int) {
	for i := 0; i+len(term) <= len(line); {
		if slices.Equal(line[i:i+len(term)], term) {
			spans = append(spans, [2]int{i, i + len(term)})
			i += len(term)
		} else {
			i++
		}
	}
	typos := findTypos(term)
	if len(spans) > 0 || !near || typos == 0 {
		return spans
	}
	for i := 0; i < len(line); {
		if !isFindWordRune(line[i]) {
			i++
			continue
		}
		end := i
		for end < len(line) && isFindWordRune(line[end]) {
			end++
		}
		if n := nearPrefix(term, line[i:end], typos); n > 0 {
			spans = append(spans, [2]int{i, i + n})
		}
		i = end
	}
	return spans
}

// findInLines returns the matches newest first, and whether they are only close spellings.
func findInLines(lines []string, query string) (hits []findHit, near bool) {
	plain := make([][]rune, len(lines))
	for i, line := range lines {
		plain[i] = lowerRunes(ansi.Strip(line))
	}
	for _, near := range []bool{false, true} {
		if hits := findPass(plain, findTerms(query, near), near); len(hits) > 0 {
			return hits, near
		}
	}
	return nil, false
}

func findPass(plain [][]rune, terms [][]rune, near bool) (hits []findHit) {
	if len(terms) == 0 {
		return nil
	}
	found := make([][][][2]int, len(plain)) // line → word → where
	count := func(per [][][2]int) (n int) {
		for _, spans := range per {
			if len(spans) > 0 {
				n++
			}
		}
		return n
	}
	for i, line := range plain {
		per := make([][][2]int, len(terms))
		for t, term := range terms {
			per[t] = findTermSpans(line, term, near)
		}
		found[i] = per
	}
	flat := func(per [][][2]int) (out [][2]int) {
		for _, spans := range per {
			out = append(out, spans...)
		}
		return out
	}
	for i := 0; i < len(plain); i++ {
		n := count(found[i])
		if n == 0 {
			continue
		}
		if n == len(terms) {
			hits = append(hits, findHit{line: i, spans: map[int][][2]int{i: flat(found[i])}})
			continue
		}
		// The rest of the words may have wrapped onto the next line.
		if i+1 == len(plain) || count(found[i+1]) == len(terms) {
			continue
		}
		both := true
		for t := range terms {
			both = both && len(found[i][t])+len(found[i+1][t]) > 0
		}
		if both {
			hits = append(hits, findHit{line: i, spans: map[int][][2]int{i: flat(found[i]), i + 1: flat(found[i+1])}})
			i++
		}
	}
	slices.Reverse(hits)
	return hits
}

// highlightFindSpans marks rune ranges of a styled line, leaving the rest as it was.
func highlightFindSpans(line string, spans [][2]int, style lipgloss.Style) string {
	runes := []rune(ansi.Strip(line))
	spans = slices.Clone(spans)
	slices.SortFunc(spans, func(a, b [2]int) int { return b[0] - a[0] }) // from the right, so columns hold
	limit := len(runes)
	for _, sp := range spans {
		end := min(sp[1], limit)
		if sp[0] >= end {
			continue
		}
		limit = sp[0]
		c0 := ansi.StringWidth(string(runes[:sp[0]]))
		c1 := c0 + ansi.StringWidth(string(runes[sp[0]:end]))
		line = ansi.Truncate(line, c0, "") + "\x1b]8;;\x1b\\\x1b[0m" + style.Render(string(runes[sp[0]:end])) + ansi.TruncateLeft(line, c1, "")
	}
	return line
}
