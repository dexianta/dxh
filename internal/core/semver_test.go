package core

import "testing"

func TestExtractVersion(t *testing.T) {
	for in, want := range map[string]string{
		"codex-cli 0.172.0":       "0.172.0",
		"2.1.333 (Claude Code)":   "2.1.333",
		"dxh v0.2.42":             "0.2.42",
		"codex-cli 0.2.0-alpha.3": "0.2.0-alpha.3",
		"agy":                     "",
		"":                        "",
	} {
		if got := ExtractVersion(in); got != want {
			t.Errorf("ExtractVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	for _, tc := range []struct {
		a, b   string
		want   int
		wantOK bool
	}{
		{"0.172.0", "0.175.0", -1, true},
		{"v2.1.337", "2.1.333", 1, true},
		{"1.0.0", "1.0.0-rc.1", 1, true},
		{"1.0", "1.0.0", 0, true},
		{"x", "1.0.0", 0, false},
	} {
		if got, ok := CompareVersions(tc.a, tc.b); got != tc.want || ok != tc.wantOK {
			t.Errorf("CompareVersions(%q, %q) = (%d, %v), want (%d, %v)", tc.a, tc.b, got, ok, tc.want, tc.wantOK)
		}
	}
}
