package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestServerBannerWarnsWithoutTLS(t *testing.T) {
	var plain bytes.Buffer
	printServerBanner(&plain, "[::]:8787", "http://203.0.113.7:8787", "code123", false)
	out := plain.String()
	if !strings.Contains(out, "No TLS") || !strings.Contains(out, "/remote-server http://203.0.113.7:8787:code123 insecure") || !strings.Contains(out, "isolated by default") || !strings.Contains(out, "--peer-hub") {
		t.Fatalf("expected a no-TLS warning, insecure opt-in, and default isolated peer-hub note, got:\n%s", out)
	}

	var tls bytes.Buffer
	printServerBanner(&tls, "[::]:8787", "https://dxh.example.com", "code123", true)
	if out := tls.String(); strings.Contains(out, "No TLS") || strings.Contains(out, "insecure") || !strings.Contains(out, "enabled (--peer-hub") {
		t.Fatalf("https peer-hub relay banner mismatch:\n%s", out)
	}
}

func TestWorkspaceEnrollment(t *testing.T) {
	path := t.TempDir() + "/users"
	for i := 1; i <= 2; i++ {
		var out bytes.Buffer
		if err := runServer([]string{"--new-workspace", "--workspace-file", path}, &out); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		if len(lines) != 2 || !strings.HasPrefix(lines[1], "dxw1_") {
			t.Fatal("missing setup key")
		}
		data, err := os.ReadFile(path)
		if err != nil || len(strings.Fields(string(data))) != 2*i || bytes.Contains(data, []byte(lines[1])) {
			t.Fatal("expected separate credentials per workspace")
		}
	}
	if err := os.WriteFile(path, []byte("malformed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runServer([]string{"--workspace-file", path, "--listen", "invalid"}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "invalid workspace") {
		t.Fatal("invalid configuration must fail closed")
	}
}
