package remote

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/hex"
	"net"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// DiscoverListeningPorts finds TCP ports that can be reached over loopback.
func DiscoverListeningPorts(ctx context.Context, exclude map[int]bool) []PreviewPortInfo {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	ports := make(map[int]string)
	add := func(port int, process string) {
		if port > 0 && port <= 65535 && !exclude[port] && ports[port] == "" {
			ports[port] = process
		}
	}
	switch runtime.GOOS {
	case "darwin":
		out, _ := exec.CommandContext(ctx, "lsof", "-nP", "-iTCP", "-sTCP:LISTEN", "-F", "pcn").Output()
		parsePreviewLSOF(string(out), add)
	case "linux":
		out, err := exec.CommandContext(ctx, "ss", "-tlnpH").Output()
		if err == nil {
			parsePreviewSS(string(out), add)
		} else {
			for _, name := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
				if data, err := os.ReadFile(name); err == nil {
					parsePreviewProcTCP(string(data), add)
				}
			}
		}
	}

	out := make([]PreviewPortInfo, 0, len(ports))
	for port, process := range ports {
		out = append(out, PreviewPortInfo{Port: port, Process: process})
	}
	slices.SortFunc(out, func(a, b PreviewPortInfo) int { return a.Port - b.Port })
	return out
}

func reachablePreviewBind(host string) bool {
	ip := net.ParseIP(host)
	return host == "*" || ip != nil && (ip.IsUnspecified() || ip.Equal(net.IPv4(127, 0, 0, 1)) || ip.Equal(net.IPv6loopback))
}

func addPreviewBind(addr, process string, add func(int, string)) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || !reachablePreviewBind(host) {
		return
	}
	n, err := strconv.Atoi(port)
	if err == nil {
		add(n, process)
	}
}

func parsePreviewLSOF(data string, add func(int, string)) {
	s := bufio.NewScanner(strings.NewReader(data))
	var process string
	for s.Scan() {
		line := s.Text()
		if len(line) == 0 {
			continue
		}
		switch line[0] {
		case 'p':
			process = ""
		case 'c':
			process = line[1:]
		case 'n':
			addPreviewBind(line[1:], process, add)
		}
	}
}

func parsePreviewSS(data string, add func(int, string)) {
	for line := range strings.SplitSeq(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 || fields[0] != "LISTEN" {
			continue
		}
		var process string
		if _, users, ok := strings.Cut(line, `users:(("`); ok {
			process, _, _ = strings.Cut(users, `"`)
		}
		addPreviewBind(fields[3], process, add)
	}
}

func parsePreviewProcTCP(data string, add func(int, string)) {
	for line := range strings.SplitSeq(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[3] != "0A" { // TCP_LISTEN
			continue
		}
		addr, port, ok := strings.Cut(fields[1], ":")
		if !ok {
			continue
		}
		ip, err := hex.DecodeString(addr)
		if err != nil || len(ip) != net.IPv4len && len(ip) != net.IPv6len {
			continue
		}
		// proc prints the address as a sequence of native-endian 32-bit words.
		for i := 0; i < len(ip); i += 4 {
			binary.NativeEndian.PutUint32(ip[i:], binary.BigEndian.Uint32(ip[i:]))
		}
		if reachablePreviewBind(net.IP(ip).String()) {
			n, err := strconv.ParseUint(port, 16, 16)
			if err == nil {
				add(int(n), "")
			}
		}
	}
}
