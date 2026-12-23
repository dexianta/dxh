package core

import (
	"net/url"
	"path"
	"strings"
)

// Artifact links refer to immutable bytes owned by the session that contains the link.
const ArtifactPrefix = "dxh-artifact://"
const MaxArtifactBytes = 1500 << 10

type Artifact struct {
	Name string `json:"name"`
	MIME string `json:"mime"`
	Data []byte `json:"data"`
}

func ArtifactLink(id, name string) string {
	// Parentheses are Markdown delimiters even though URL path segments allow them.
	segment := url.PathEscape(name)
	segment = strings.NewReplacer("(", "%28", ")", "%29").Replace(segment)
	return ArtifactPrefix + id + "/" + segment
}

func ParseArtifactLink(ref string) (id, name string, ok bool) {
	rest, ok := strings.CutPrefix(ref, ArtifactPrefix)
	if !ok {
		return "", "", false
	}
	id, segment, ok := strings.Cut(rest, "/")
	if !ok || len(id) != 64 || strings.Trim(id, "0123456789abcdef") != "" {
		return "", "", false
	}
	name, err := url.PathUnescape(segment)
	if err != nil || name == "" || name == "." || name == ".." || path.Base(name) != name || strings.ContainsAny(name, "\\") || strings.ContainsFunc(name, func(r rune) bool { return r < 32 || r == 127 }) {
		return "", "", false
	}
	return id, name, true
}
