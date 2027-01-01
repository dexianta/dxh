package core

import (
	"crypto/rand"
	"encoding/base64"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
)

// ExpandHome expands a leading "~" ("~", "~/…" or "~\…") to the home directory, and cleans
// the path (surrounding space, a trailing slash, "a/../b").
func ExpandHome(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				return filepath.Clean(home)
			}
			return filepath.Clean(filepath.Join(home, p[2:]))
		}
	}
	return filepath.Clean(p)
}

// ShortenHome replaces a leading home directory prefix with "~", only matching on an
// exact or path-separator boundary so sibling paths like /Users/alice2 are left intact.
func ShortenHome(p string) string {
	if p == "" {
		return ""
	}
	clean := filepath.Clean(p)
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return clean
	}
	cleanHome := filepath.Clean(home)
	if clean == cleanHome {
		return "~"
	}
	sep := string(filepath.Separator)
	prefix := cleanHome
	if !strings.HasSuffix(prefix, sep) {
		prefix += sep
	}
	if strings.HasPrefix(clean, prefix) {
		return "~" + sep + strings.TrimPrefix(clean, prefix)
	}
	return clean
}

// RandomToken returns n random bytes as URL-safe base64, for secrets and identifiers.
func RandomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// TailscalePrefix is the CGNAT range Tailscale assigns addresses from (100.64.0.0/10).
var TailscalePrefix = netip.MustParsePrefix("100.64.0.0/10")

// IsTailscaleIP reports whether ip is a Tailscale (100.64.0.0/10) address.
func IsTailscaleIP(ip net.IP) bool {
	a, ok := netip.AddrFromSlice(ip.To4())
	return ok && TailscalePrefix.Contains(a)
}

// LocalIPv4s lists the IPv4 addresses of the network interfaces that are up, other than
// loopback interfaces.
func LocalIPv4s() []net.IP {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []net.IP
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip4 := ip.To4(); ip4 != nil {
				out = append(out, ip4)
			}
		}
	}
	return out
}
