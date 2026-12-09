package core

import (
	"regexp"
	"strconv"
	"strings"
)

type semver struct {
	nums [3]int
	pre  string
}

func parseSemver(raw string) (semver, bool) {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if s == "" {
		return semver{}, false
	}
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	var pre string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		pre = s[idx+1:]
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return semver{}, false
	}
	v := semver{pre: pre}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if part == "" || err != nil || n < 0 {
			return semver{}, false
		}
		v.nums[i] = n
	}
	return v, true
}

// CompareVersions compares two strict numeric semver strings (with optional leading "v").
// Returns (-1, true) if a < b, (0, true) if a == b, (1, true) if a > b, or (0, false) if malformed.
func CompareVersions(a, b string) (int, bool) {
	pa, oka := parseSemver(a)
	pb, okb := parseSemver(b)
	if !oka || !okb {
		return 0, false
	}
	for i := 0; i < 3; i++ {
		if pa.nums[i] < pb.nums[i] {
			return -1, true
		}
		if pa.nums[i] > pb.nums[i] {
			return 1, true
		}
	}
	switch {
	case pa.pre == pb.pre:
		return 0, true
	case pa.pre == "":
		return 1, true // release > prerelease
	case pb.pre == "":
		return -1, true
	case pa.pre < pb.pre:
		return -1, true
	}
	return 1, true
}

var versionInText = regexp.MustCompile(`\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?`)

// ExtractVersion finds the first x.y.z version in a CLI's --version output
// ("codex-cli 0.172.0", "2.1.333 (Claude Code)"); "" if there is none.
func ExtractVersion(s string) string {
	return versionInText.FindString(s)
}
