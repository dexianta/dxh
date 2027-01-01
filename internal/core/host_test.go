package core

import (
	"net"
	"path/filepath"
	"testing"
)

func TestExpandHome(t *testing.T) {
	t.Setenv("HOME", "/home/me")
	for in, want := range map[string]string{
		"~":           "/home/me",
		" ~/code/x ":  filepath.Join("/home/me", "code/x"),
		"~\\code":     filepath.Join("/home/me", "code"),
		"/abs/path":   "/abs/path",
		"/abs/dir/":   "/abs/dir",
		"":            "",
		"~other/path": "~other/path",
	} {
		if got := ExpandHome(in); got != want {
			t.Errorf("ExpandHome(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestShortenHome(t *testing.T) {
	t.Setenv("HOME", "/home/me")
	for in, want := range map[string]string{
		"":                       "",
		"/home/me":               "~",
		"/home/me/":              "~",
		"/home/me/code/dxh":      filepath.Join("~", "code/dxh"),
		"/home/me2/code/dxh":     "/home/me2/code/dxh",
		"/home/me-work/project":  "/home/me-work/project",
		"/other/path":            "/other/path",
	} {
		if got := ShortenHome(in); got != want {
			t.Errorf("ShortenHome(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsTailscaleIP(t *testing.T) {
	for ip, want := range map[string]bool{
		"100.64.0.1": true, "100.127.255.254": true, "100.128.0.1": false,
		"192.168.1.10": false, "127.0.0.1": false, "fd7a:115c:a1e0::1": false,
	} {
		if got := IsTailscaleIP(net.ParseIP(ip)); got != want {
			t.Errorf("IsTailscaleIP(%s) = %v, want %v", ip, got, want)
		}
	}
	if IsTailscaleIP(nil) {
		t.Error("nil is not a Tailscale address")
	}
}

func TestRandomTokenLength(t *testing.T) {
	a, err := RandomToken(24)
	b, _ := RandomToken(24)
	if err != nil || len(a) != 32 || a == b {
		t.Fatalf("want two different 32-character tokens, got %q %q (%v)", a, b, err)
	}
}

func TestUsageWindowsAndTokens(t *testing.T) {
	if !(UsageWindow{Label: "5h"}).IsFiveHour() || !(UsageWindow{WindowMins: 300}).IsFiveHour() || (UsageWindow{Label: "Codex Spark 5h", WindowMins: 300}).IsFiveHour() {
		t.Error("five-hour window detection changed")
	}
	if !(UsageWindow{Label: "Weekly"}).IsWeekly() || !(UsageWindow{WindowMins: 10080}).IsWeekly() || (UsageWindow{WindowMins: 300}).IsWeekly() {
		t.Error("weekly window detection changed")
	}
	for n, want := range map[int64]string{950: "950", 12_400: "12k", 3_400_000: "3.4M", 1_200_000_000: "1.2B"} {
		if got := CompactTokens(n); got != want {
			t.Errorf("CompactTokens(%d) = %q, want %q", n, got, want)
		}
	}
}
