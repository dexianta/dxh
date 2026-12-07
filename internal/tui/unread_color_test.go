package tui

import "testing"

// UNREAD (finished, unseen) and WORKING must not share a color, in every theme.
func TestUnreadAndWorkingColorsDiffer(t *testing.T) {
	defer ApplyTheme("midnight")
	for _, th := range builtinThemes {
		ApplyTheme(th.ID)
		if styleUnreadBadge.GetForeground() == styleRunBadge.GetForeground() {
			t.Fatalf("theme %s: unread and working use the same color", th.ID)
		}
		if styleUnreadBadge.GetForeground() == styleWarnBadge.GetForeground() {
			t.Fatalf("theme %s: unread and your-turn use the same color", th.ID)
		}
	}
}
