package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestServerBannerWarnsWithoutTLS(t *testing.T) {
	var plain bytes.Buffer
	printServerBanner(&plain, "[::]:8787", "http://203.0.113.7:8787", "code123")
	out := plain.String()
	if !strings.Contains(out, "No TLS") || !strings.Contains(out, "/remote-server http://203.0.113.7:8787:code123 insecure") {
		t.Fatalf("expected a no-TLS warning and an explicit insecure opt-in, got:\n%s", out)
	}

	var tls bytes.Buffer
	printServerBanner(&tls, "[::]:8787", "https://dxh.example.com", "code123")
	if out := tls.String(); strings.Contains(out, "No TLS") || strings.Contains(out, "insecure") {
		t.Fatalf("https relay should not warn, got:\n%s", out)
	}
}
