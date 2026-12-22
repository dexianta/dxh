package tui

import (
	"strings"
	"testing"
)

func TestSlashDropdownDeclutterAndPrefixRanking(t *testing.T) {
	open, prefix, matches := slashDropdownState("/")
	if !open || prefix != "" {
		t.Fatalf("expected open dropdown with empty prefix on bare '/', got open=%v prefix=%q", open, prefix)
	}
	for _, cmd := range matches {
		if cmd.Name == "auto" || cmd.Name == "ask" || cmd.Name == "exit" {
			t.Fatalf("pure alias /%s should be hidden on bare '/' menu", cmd.Name)
		}
		if cmd.Name == "sidebar" && strings.Contains(strings.ToLower(cmd.Desc), "sessions") {
			t.Fatalf("stale /sidebar description still mentions sessions: %q", cmd.Desc)
		}
	}

	// Typing an alias explicitly still matches it.
	for _, alias := range []string{"auto", "ask", "exit"} {
		open, _, aliasMatches := slashDropdownState("/" + alias[:2])
		if !open {
			t.Fatalf("expected open dropdown for /%s", alias[:2])
		}
		found := false
		for _, cmd := range aliasMatches {
			if cmd.Name == alias {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected hidden alias /%s to match when typed as /%s", alias, alias[:2])
		}
	}

	// Exact prefix matches must appear before substring matches.
	open, _, rMatches := slashDropdownState("/r")
	if !open || len(rMatches) < 2 {
		t.Fatalf("expected multiple matches for /r, got %d", len(rMatches))
	}
	seenSubstring := false
	for _, cmd := range rMatches {
		isPrefix := strings.HasPrefix(cmd.Name, "r")
		if !isPrefix {
			seenSubstring = true
		} else if seenSubstring {
			t.Fatalf("prefix match /%s appeared after a substring match in /r results", cmd.Name)
		}
	}
}
