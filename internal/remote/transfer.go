package remote

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/dexianta/dxh/internal/uploads"
)

const (
	maxTransferBytes = 32 << 20
	// Base64 expands both data and the encrypted envelope. Keep each frame small
	// enough for slow links to deliver within the relay's 10 second write deadline.
	transferChunkBytes = 256 << 10
)

func (a *Agent) replyTransfer(clientID, reqID, path string, chunk *FileChunk, err error) {
	resp := ClientEnvelope{Type: "file_result", ReqID: reqID, Path: path, Chunk: chunk, OK: err == nil}
	if err != nil {
		resp.Error = err.Error()
	}
	a.sendToClient(clientID, resp)
}

// Only one unfinished upload per connection. Never accept a destination path
// or reopen a file by name to append a chunk.
type fileUploads struct {
	mu     sync.Mutex
	active map[string]*pendingUpload
}

type pendingUpload struct {
	id            string
	file          *os.File
	size, written int64
	timer         *time.Timer
}

func (u *fileUploads) cancel(client string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.discard(client)
}

func (u *fileUploads) cancelAll() {
	u.mu.Lock()
	defer u.mu.Unlock()
	for client := range u.active {
		u.discard(client)
	}
}

func (u *fileUploads) discard(client string) {
	if p := u.active[client]; p != nil {
		delete(u.active, client)
		p.timer.Stop()
		p.file.Close()
		os.Remove(p.file.Name())
	}
}

var unsafeUploadChars = regexp.MustCompile(`[^\pL\pM\pN._-]+`)

func (u *fileUploads) write(client string, msg ClientEnvelope) (string, error) {
	return u.writeTo(client, msg, "")
}

func (u *fileUploads) writeTo(client string, msg ClientEnvelope, destDir string) (string, error) {
	c := msg.Chunk
	if c == nil || c.Size < 0 || c.Size > maxTransferBytes || c.Offset < 0 ||
		c.Offset > c.Size || len(c.Data) > transferChunkBytes || int64(len(c.Data)) > c.Size-c.Offset ||
		(len(c.Data) == 0 && c.Size != 0) || msg.ItemID == "" || len(msg.ItemID) > 128 {
		return "", fmt.Errorf("invalid file chunk or file exceeds 32 MiB")
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if c.Offset == 0 {
		name := unsafeUploadChars.ReplaceAllString(filepath.Base(msg.Name), "_")
		if name == "" || name == "." || name == ".." {
			name = "upload"
		}
		if len(name) > 220 {
			return "", fmt.Errorf("file name too long")
		}
		dir := destDir
		if dir == "" {
			var err error
			dir, err = uploads.Dir()
			if err != nil {
				return "", err
			}
		} else {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return "", err
			}
		}
		u.discard(client)
		f, err := os.CreateTemp(dir, "file-*-"+name)
		if err != nil {
			return "", err
		}
		if u.active == nil {
			u.active = make(map[string]*pendingUpload)
		}
		u.active[client] = &pendingUpload{id: msg.ItemID, file: f, size: c.Size}
	}
	p := u.active[client]
	if p == nil || p.id != msg.ItemID || p.size != c.Size || p.written != c.Offset {
		return "", fmt.Errorf("upload interrupted, please retry")
	}
	if p.timer != nil {
		p.timer.Stop()
	}
	// A stalled upload also expires if the relay drops without a client_left.
	var timer *time.Timer
	timer = time.AfterFunc(time.Minute, func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.active[client] == p && p.timer == timer {
			u.discard(client)
		}
	})
	p.timer = timer
	if _, err := p.file.Write(c.Data); err != nil {
		u.discard(client)
		return "", err
	}
	p.written += int64(len(c.Data))
	if p.written < p.size {
		return "", nil
	}
	delete(u.active, client)
	p.timer.Stop()
	if err := p.file.Close(); err != nil {
		os.Remove(p.file.Name())
		return "", err
	}
	return p.file.Name(), nil
}

// The viewer already resolved the path. Reapply the preview policy to every
// range, without searching by basename if the original disappeared.
func downloadChunk(path string, roots []string, c *FileChunk) (*FileChunk, error) {
	if c == nil || !filepath.IsAbs(path) || c.Size < 0 || c.Size > maxTransferBytes ||
		c.Offset < 0 || c.Offset > c.Size || len(c.Data) != 0 {
		return nil, fmt.Errorf("invalid download or file exceeds 32 MiB")
	}
	resolved, err := validateReadableTarget(path, canonicalAllowedRoots(roots))
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() || info.Size() != c.Size {
		return nil, fmt.Errorf("file unavailable or changed, reopen it to download")
	}
	f, err := os.Open(resolved)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) {
		return nil, fmt.Errorf("file changed, reopen it to download")
	}
	revision := strconv.FormatInt(current.ModTime().UnixNano(), 10)
	if c.Offset > 0 && c.Revision != revision {
		return nil, fmt.Errorf("file changed during download, please retry")
	}
	c.Revision = revision
	c.Data = make([]byte, min(c.Size-c.Offset, transferChunkBytes))
	if _, err := f.ReadAt(c.Data, c.Offset); err != nil {
		return nil, err
	}
	return c, nil
}
