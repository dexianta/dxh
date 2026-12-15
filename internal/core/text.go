package core

import "strings"

// Truncate shortens s to at most max runes, ending with "…" when it cut anything. It counts
// runes, never bytes, so it can't split a UTF-8 character.
func Truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 0 {
		return ""
	}
	return string(r[:max-1]) + "…"
}

// OneLine is s on a single line (runs of whitespace, newlines included, become one space),
// truncated like Truncate.
func OneLine(s string, max int) string {
	return Truncate(strings.Join(strings.Fields(s), " "), max)
}
