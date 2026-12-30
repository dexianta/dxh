package work

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// MaxThreadCacheBytes caps total cached read payload bytes stored on disk per chat thread.
	MaxThreadCacheBytes = 64 << 20
	// MaxThreadCacheEntries caps the number of cached read files retained per chat thread.
	MaxThreadCacheEntries = 64
	// MaxThreadCacheAge is the retention window before stale per-thread cached reads are pruned.
	MaxThreadCacheAge = 7 * 24 * time.Hour

	maxThreadCacheMetaBytes = 4 << 10
)

var (
	threadResultIDRe = regexp.MustCompile(`^r_[A-Za-z0-9]{1,32}$`)
	threadCacheLocks sync.Map // clean dir path -> *sync.Mutex
)

func threadDirLock(dir string) *sync.Mutex {
	v, _ := threadCacheLocks.LoadOrStore(filepath.Clean(dir), &sync.Mutex{})
	return v.(*sync.Mutex)
}

type threadCacheMeta struct {
	ID         string `json:"id"`
	SessionID  string `json:"session_id"`
	Scope      string `json:"scope"`
	IsJSON     bool   `json:"is_json"`
	Bytes      int    `json:"bytes"`
	CreatedAt  int64  `json:"created_at"`
	LastUsedAt int64  `json:"last_used_at"`
}

// threadReadCache stores raw Python SDK read payloads (up to maxResultBytes each) in a private
// per-thread directory (<DataDir>/sessions/<session-id>/) so large responses do not sit in Go
// RAM between scripts and can be reloaded across follow-up scripts and turns without re-fetching.
type threadReadCache struct {
	sessionsRoot string
	sessionID    string
	scope        string
	maxBytes     int
	maxEntries   int
	maxAge       time.Duration
	now          func() time.Time
}

func newThreadReadCache(sessionsRoot, sessionID, scope string) *threadReadCache {
	sessionsRoot = strings.TrimSpace(sessionsRoot)
	sessionID = strings.TrimSpace(sessionID)
	scope = strings.TrimSpace(scope)
	if sessionsRoot == "" || !userIDDirRe.MatchString(sessionID) || scope == "" {
		return nil
	}
	return &threadReadCache{
		sessionsRoot: sessionsRoot,
		sessionID:    sessionID,
		scope:        scope,
		maxBytes:     MaxThreadCacheBytes,
		maxEntries:   MaxThreadCacheEntries,
		maxAge:       MaxThreadCacheAge,
		now:          time.Now,
	}
}

func (c *threadReadCache) currentTime() time.Time {
	if c != nil && c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *threadReadCache) ensureDir() (string, error) {
	if c == nil || c.sessionsRoot == "" || !userIDDirRe.MatchString(c.sessionID) {
		return "", errors.New("thread cache disabled")
	}
	if err := os.MkdirAll(c.sessionsRoot, 0o700); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(c.sessionsRoot)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if st, err := root.Lstat(c.sessionID); err == nil {
		if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
			return "", errors.New("invalid thread cache directory")
		}
	} else if errors.Is(err, os.ErrNotExist) {
		if err := root.Mkdir(c.sessionID, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
	} else {
		return "", err
	}
	return filepath.Join(c.sessionsRoot, c.sessionID), nil
}

// Save atomically persists a validated read payload to the thread's cache directory,
// enforcing per-thread LRU byte/entry caps and age expiry.
func (c *threadReadCache) Save(id, raw string, isJSON bool) error {
	if c == nil || !threadResultIDRe.MatchString(id) || len(raw) > maxResultBytes || len(raw) > c.maxBytes {
		return errors.New("cannot cache read on disk")
	}
	dir, err := c.ensureDir()
	if err != nil {
		return err
	}
	mu := threadDirLock(dir)
	mu.Lock()
	defer mu.Unlock()

	now := c.currentTime()
	c.pruneAndEvictLocked(dir, now, len(raw), id)

	meta := threadCacheMeta{
		ID:         id,
		SessionID:  c.sessionID,
		Scope:      c.scope,
		IsJSON:     isJSON,
		Bytes:      len(raw),
		CreatedAt:  now.UnixNano(),
		LastUsedAt: now.UnixNano(),
	}
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	if err := writePrivateFileAtomic(dir, id+".dat", []byte(raw)); err != nil {
		return err
	}
	if err := writePrivateFileAtomic(dir, id+".json", metaBytes); err != nil {
		_ = os.Remove(filepath.Join(dir, id+".dat"))
		return err
	}
	return nil
}

// Load reads a previously cached payload for id if it belongs to the same thread & scope,
// has not expired, and passes strict file/size/UTF-8 validation.
func (c *threadReadCache) Load(id string) (string, bool, bool) {
	if c == nil || !threadResultIDRe.MatchString(id) {
		return "", false, false
	}
	root, err := os.OpenRoot(c.sessionsRoot)
	if err != nil {
		return "", false, false
	}
	defer root.Close()
	st, err := root.Lstat(c.sessionID)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		return "", false, false
	}
	dir := filepath.Join(c.sessionsRoot, c.sessionID)
	mu := threadDirLock(dir)
	mu.Lock()
	defer mu.Unlock()

	sroot, err := os.OpenRoot(dir)
	if err != nil {
		return "", false, false
	}
	defer sroot.Close()

	metaRaw, ok := readRegularRootFile(sroot, id+".json", maxThreadCacheMetaBytes)
	if !ok {
		return "", false, false
	}
	var meta threadCacheMeta
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		return "", false, false
	}
	now := c.currentTime()
	if meta.ID != id || meta.SessionID != c.sessionID || meta.Scope != c.scope {
		return "", false, false
	}
	if meta.Bytes < 0 || meta.Bytes > maxResultBytes {
		return "", false, false
	}
	if c.maxAge > 0 && meta.CreatedAt > 0 && now.Sub(time.Unix(0, meta.CreatedAt)) > c.maxAge {
		removeEntryFiles(dir, id)
		return "", false, false
	}
	data, ok := readRegularRootFile(sroot, id+".dat", maxResultBytes)
	if !ok || len(data) != meta.Bytes || !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
		return "", false, false
	}
	// Best-effort LRU touch.
	meta.LastUsedAt = now.UnixNano()
	if updated, err := json.Marshal(meta); err == nil {
		_ = writePrivateFileAtomic(dir, id+".json", updated)
	}
	return string(data), meta.IsJSON, true
}

func (c *threadReadCache) pruneAndEvictLocked(dir string, now time.Time, incomingBytes int, replacingID string) {
	sroot, err := os.OpenRoot(dir)
	if err != nil {
		return
	}
	defer sroot.Close()

	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type liveEntry struct {
		id         string
		bytes      int
		lastUsedAt int64
		createdAt  int64
	}
	known := make(map[string]bool)
	var live []liveEntry
	totalBytes := 0

	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".tmp-") {
			if info, err := e.Info(); err == nil && now.Sub(info.ModTime()) > time.Hour {
				_ = os.Remove(filepath.Join(dir, name))
			}
			continue
		}
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		if !threadResultIDRe.MatchString(id) {
			_ = os.Remove(filepath.Join(dir, name))
			continue
		}
		raw, ok := readRegularRootFile(sroot, name, maxThreadCacheMetaBytes)
		var meta threadCacheMeta
		if !ok || json.Unmarshal(raw, &meta) != nil || meta.ID != id || meta.Bytes < 0 || meta.Bytes > maxResultBytes {
			removeEntryFiles(dir, id)
			continue
		}
		if c.maxAge > 0 && meta.CreatedAt > 0 && now.Sub(time.Unix(0, meta.CreatedAt)) > c.maxAge {
			removeEntryFiles(dir, id)
			continue
		}
		dst, err := sroot.Lstat(id + ".dat")
		if err != nil || dst.Mode()&os.ModeSymlink != 0 || !dst.Mode().IsRegular() || int(dst.Size()) != meta.Bytes {
			removeEntryFiles(dir, id)
			continue
		}
		if id == replacingID {
			removeEntryFiles(dir, id)
			continue
		}
		known[id] = true
		live = append(live, liveEntry{
			id:         id,
			bytes:      meta.Bytes,
			lastUsedAt: meta.LastUsedAt,
			createdAt:  meta.CreatedAt,
		})
		totalBytes += meta.Bytes
	}

	// Clean up orphan .dat files whose .json metadata was missing or expired.
	for _, e := range entries {
		name := e.Name()
		if strings.HasSuffix(name, ".dat") {
			id := strings.TrimSuffix(name, ".dat")
			if !known[id] {
				_ = os.Remove(filepath.Join(dir, name))
			}
		}
	}

	if totalBytes+incomingBytes <= c.maxBytes && len(live) < c.maxEntries {
		return
	}
	sort.Slice(live, func(i, j int) bool {
		if live[i].lastUsedAt != live[j].lastUsedAt {
			return live[i].lastUsedAt < live[j].lastUsedAt
		}
		if live[i].createdAt != live[j].createdAt {
			return live[i].createdAt < live[j].createdAt
		}
		return live[i].id < live[j].id
	})
	kept := len(live)
	for _, item := range live {
		if totalBytes+incomingBytes <= c.maxBytes && kept < c.maxEntries {
			break
		}
		removeEntryFiles(dir, item.id)
		totalBytes -= item.bytes
		kept--
	}
}

func readRegularRootFile(root *os.Root, name string, maxBytes int) ([]byte, bool) {
	st, err := root.Lstat(name)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() || st.Size() > int64(maxBytes) {
		return nil, false
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(maxBytes)+1))
	if err != nil || len(data) > maxBytes {
		return nil, false
	}
	return data, true
}

func writePrivateFileAtomic(dir, name string, data []byte) error {
	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	tmpName := ".tmp-" + hex.EncodeToString(rnd[:])
	tmpPath := filepath.Join(dir, tmpName)
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, filepath.Join(dir, name)); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func removeEntryFiles(dir, id string) {
	_ = os.Remove(filepath.Join(dir, id+".json"))
	_ = os.Remove(filepath.Join(dir, id+".dat"))
}

// DeleteThreadCache removes a thread's private scratch folder safely (never following symlinks).
func DeleteThreadCache(sessionsRoot, sessionID string) {
	sessionsRoot = strings.TrimSpace(sessionsRoot)
	sessionID = strings.TrimSpace(sessionID)
	if sessionsRoot == "" || !userIDDirRe.MatchString(sessionID) {
		return
	}
	root, err := os.OpenRoot(sessionsRoot)
	if err != nil {
		return
	}
	defer root.Close()
	st, err := root.Lstat(sessionID)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		return
	}
	dir := filepath.Join(sessionsRoot, sessionID)
	mu := threadDirLock(dir)
	mu.Lock()
	defer mu.Unlock()
	_ = os.RemoveAll(dir)
}

// PruneThreadCaches sweeps expired cached reads and empty session directories under sessionsRoot.
func PruneThreadCaches(sessionsRoot string, maxAge time.Duration) {
	sessionsRoot = strings.TrimSpace(sessionsRoot)
	if sessionsRoot == "" {
		return
	}
	if maxAge <= 0 {
		maxAge = MaxThreadCacheAge
	}
	root, err := os.OpenRoot(sessionsRoot)
	if err != nil {
		return
	}
	defer root.Close()
	entries, err := os.ReadDir(sessionsRoot)
	if err != nil {
		return
	}
	now := time.Now()
	for _, e := range entries {
		sid := e.Name()
		if !userIDDirRe.MatchString(sid) {
			continue
		}
		st, err := root.Lstat(sid)
		if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
			continue
		}
		dir := filepath.Join(sessionsRoot, sid)
		mu := threadDirLock(dir)
		mu.Lock()
		c := &threadReadCache{
			sessionsRoot: sessionsRoot,
			sessionID:    sid,
			maxBytes:     MaxThreadCacheBytes,
			maxEntries:   MaxThreadCacheEntries,
			maxAge:       maxAge,
			now:          func() time.Time { return now },
		}
		c.pruneAndEvictLocked(dir, now, 0, "")
		if rem, err := os.ReadDir(dir); err == nil && len(rem) == 0 {
			_ = os.Remove(dir)
		}
		mu.Unlock()
	}
}
