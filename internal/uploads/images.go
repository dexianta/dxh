// Package uploads saves images that another device sent with a prompt (the phone app, or a
// window viewing a session on this host) as files the session's harness can read.
package uploads

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// Image is one uploaded image: its bytes and the sender's name for it (a label only).
type Image struct {
	Name string
	Data []byte
}

// Dir is where uploads are kept: ~/.dxh/remote-uploads, readable only by this user.
func Dir() (string, error) {
	home, err := os.UserHomeDir()
	base := ""
	if err == nil && home != "" {
		base = filepath.Join(home, ".dxh", "remote-uploads")
	} else {
		base = filepath.Join(os.TempDir(), "dxh-remote-uploads")
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", err
	}
	return base, nil
}

// Save checks images (count, total size, and that each really is a PNG, JPEG, WebP or GIF by
// its bytes, whatever the sender claims) and writes them into Dir under names chosen here.
// Nothing is written unless all of them pass.
func Save(images []Image, maxImages, maxTotalBytes int) ([]core.Attachment, error) {
	if len(images) == 0 {
		return nil, nil
	}
	if len(images) > maxImages {
		return nil, fmt.Errorf("too many images (max %d per message)", maxImages)
	}
	exts := make([]string, len(images))
	mimes := make([]string, len(images))
	total := 0
	for i, img := range images {
		if len(img.Data) == 0 {
			return nil, fmt.Errorf("empty image #%d", i+1)
		}
		total += len(img.Data)
		if total > maxTotalBytes {
			return nil, fmt.Errorf("images exceed the %s limit", sizeLabel(maxTotalBytes))
		}
		mimes[i] = http.DetectContentType(img.Data)
		switch mimes[i] {
		case "image/png":
			exts[i] = ".png"
		case "image/jpeg":
			exts[i] = ".jpg"
		case "image/webp":
			exts[i] = ".webp"
		case "image/gif":
			exts[i] = ".gif"
		default:
			return nil, fmt.Errorf("unsupported image #%d type (%s)", i+1, mimes[i])
		}
	}

	dir, err := Dir()
	if err != nil {
		return nil, fmt.Errorf("prepare upload dir: %w", err)
	}
	atts := make([]core.Attachment, 0, len(images))
	for i, img := range images {
		var rnd [6]byte
		_, _ = rand.Read(rnd[:])
		fname := fmt.Sprintf("img-%d-%s%s", time.Now().UnixMilli(), hex.EncodeToString(rnd[:]), exts[i])
		fullPath := filepath.Join(dir, fname)
		if err := os.WriteFile(fullPath, img.Data, 0o600); err != nil {
			for _, a := range atts {
				_ = os.Remove(a.Path)
			}
			return nil, fmt.Errorf("save image #%d: %w", i+1, err)
		}
		cleanName := filepath.Base(strings.TrimSpace(img.Name))
		if cleanName == "" || cleanName == "." || cleanName == string(filepath.Separator) {
			cleanName = fname
		}
		atts = append(atts, core.Attachment{
			Path:     fullPath,
			MimeType: mimes[i],
			Name:     cleanName,
			Size:     int64(len(img.Data)),
		})
	}
	return atts, nil
}

func sizeLabel(n int) string {
	if n >= 1<<20 {
		mb := float64(n) / (1 << 20)
		if mb == float64(int(mb)) {
			return fmt.Sprintf("%d MB", int(mb))
		}
		return fmt.Sprintf("%.1f MB", mb)
	}
	return fmt.Sprintf("%d KB", n>>10)
}
