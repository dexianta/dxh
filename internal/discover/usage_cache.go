package discover

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// UsageDailyDays is the number of local calendar days tracked in ProviderUsage.Daily.
const UsageDailyDays = 14

// usageRec is one assistant response's token usage parsed from a local transcript.
type usageRec struct {
	TS        int64 `json:"ts"` // unix nanos
	In        int64 `json:"in"`
	Out       int64 `json:"out"`
	CacheToks int64 `json:"c,omitempty"`
}

// dailyAcc accumulates one file's token usage for a single local calendar day.
type dailyAcc struct {
	In        int64   `json:"in"`
	Out       int64   `json:"out"`
	CacheToks int64   `json:"c,omitempty"`
	Messages  int     `json:"m,omitempty"`
	CostUSD   float64 `json:"usd,omitempty"`
}

type usageTuple struct {
	In        int64 `json:"in"`
	Out       int64 `json:"out"`
	CacheToks int64 `json:"c,omitempty"`
}

// usageFile is the cached usage scan of one append-only transcript.
type usageFile struct {
	info           os.FileInfo          // in-memory FileInfo (nil right after disk reload)
	modUnix        int64                // unix nanos of info.ModTime()
	marker         []byte               // bytes just before complete (see scannedPrefixMarker)
	size           int64                // file size at the last scan
	complete       int64                // offset just past the last complete line parsed (next scan resumes here)
	recs           []usageRec           // rolling 7d records (exact timestamps for 5h / 7d buckets)
	daily          map[string]dailyAcc  // local YYYY-MM-DD -> accumulated tokens for this file
	seenMsgs       map[string]usageTuple // Claude message.id -> max seen usage (prevents multi-block double-counting)
	seenOrder      []string             // insertion order for bounding seenMsgs size on persistence
	codexPrev      [3]int64             // Codex previous cumulative total_token_usage [rawIn, out, cache]
	hasCodexPrev   bool
	lastRateLimits json.RawMessage // latest Codex rate_limits seen in this file
	maxCost        float64         // highest cumulative session cost seen (Claude cost-state rows)
}

func (f *usageFile) record(ts time.Time, in, out, cache int64, countMsg bool, cutoff7d int64, firstDay time.Time) {
	if in < 0 {
		in = 0
	}
	if out < 0 {
		out = 0
	}
	if cache < 0 {
		cache = 0
	}
	if in == 0 && out == 0 && cache == 0 && !countMsg {
		return
	}
	ns := ts.UnixNano()
	if ns >= cutoff7d {
		f.recs = append(f.recs, usageRec{TS: ns, In: in, Out: out, CacheToks: cache})
	}
	if !ts.Before(firstDay) {
		day := ts.Local().Format("2006-01-02")
		if f.daily == nil {
			f.daily = make(map[string]dailyAcc, 4)
		}
		acc := f.daily[day]
		acc.In += in
		acc.Out += out
		acc.CacheToks += cache
		if countMsg {
			acc.Messages++
		}
		f.daily[day] = acc
	}
}

func (f *usageFile) recordCost(ts time.Time, totalCost float64, firstDay time.Time) {
	if totalCost <= f.maxCost {
		return
	}
	delta := totalCost - f.maxCost
	f.maxCost = totalCost
	if !ts.Before(firstDay) {
		day := ts.Local().Format("2006-01-02")
		if f.daily == nil {
			f.daily = make(map[string]dailyAcc, 4)
		}
		acc := f.daily[day]
		acc.CostUSD += delta
		f.daily[day] = acc
	}
}

func (f *usageFile) cloneForScan() *usageFile {
	cp := &usageFile{
		info:           f.info,
		modUnix:        f.modUnix,
		size:           f.size,
		complete:       f.complete,
		codexPrev:      f.codexPrev,
		hasCodexPrev:   f.hasCodexPrev,
		maxCost:        f.maxCost,
	}
	if len(f.marker) > 0 {
		cp.marker = append([]byte(nil), f.marker...)
	}
	if len(f.recs) > 0 {
		cp.recs = append([]usageRec(nil), f.recs...)
	}
	if len(f.daily) > 0 {
		cp.daily = make(map[string]dailyAcc, len(f.daily))
		for k, v := range f.daily {
			cp.daily[k] = v
		}
	}
	if len(f.seenMsgs) > 0 {
		cp.seenMsgs = make(map[string]usageTuple, len(f.seenMsgs))
		for k, v := range f.seenMsgs {
			cp.seenMsgs[k] = v
		}
	}
	if len(f.seenOrder) > 0 {
		cp.seenOrder = append([]string(nil), f.seenOrder...)
	}
	if len(f.lastRateLimits) > 0 {
		cp.lastRateLimits = append(json.RawMessage(nil), f.lastRateLimits...)
	}
	return cp
}

// usageCache keeps per-transcript usage records so /usage only parses bytes appended since
// the previous call instead of re-reading every transcript of the last 14 days.
type usageCache struct {
	mu          sync.Mutex
	files       map[string]*usageFile
	diskKey     string // non-empty for real home-dir caches that persist to ~/.dxh/usage-cache-*.json
	loadOnce    sync.Once
}

// usageBytesParsed counts transcript bytes read by usage scans (for tests).
var usageBytesParsed atomic.Int64

var (
	codexUsageCache  = &usageCache{files: make(map[string]*usageFile), diskKey: "codex"}
	claudeUsageCache = &usageCache{files: make(map[string]*usageFile), diskKey: "claude"}
	agyUsageCache    = &usageCache{files: make(map[string]*usageFile), diskKey: "agy"}
)

// usageLineParser extracts usage from one complete transcript line into f.
type usageLineParser func(line []byte, f *usageFile, fileMod, now, firstDay time.Time, cutoff7d int64)

func localDayStart(t time.Time) time.Time {
	lt := t.Local()
	return time.Date(lt.Year(), lt.Month(), lt.Day(), 0, 0, 0, 0, lt.Location())
}

func usageDailyWindow(now time.Time) (firstDay time.Time, dayKeys []string, dayIdx map[string]int) {
	todayStart := localDayStart(now)
	firstDay = todayStart.AddDate(0, 0, -(UsageDailyDays - 1))
	dayKeys = make([]string, UsageDailyDays)
	dayIdx = make(map[string]int, UsageDailyDays)
	for i := 0; i < UsageDailyDays; i++ {
		k := firstDay.AddDate(0, 0, i).Format("2006-01-02")
		dayKeys[i] = k
		dayIdx[k] = i
	}
	return firstDay, dayKeys, dayIdx
}

type usageCacheDisk struct {
	Version int                        `json:"v"`
	Files   map[string]usageFileDisk   `json:"files"`
}

type usageFileDisk struct {
	ModUnix        int64                 `json:"mod"`
	Size           int64                 `json:"sz"`
	Complete       int64                 `json:"off"`
	Marker         []byte                `json:"mk,omitempty"`
	Recs           []usageRec            `json:"recs,omitempty"`
	Daily          map[string]dailyAcc   `json:"daily,omitempty"`
	SeenMsgs       map[string]usageTuple `json:"seen,omitempty"`
	CodexPrev      [3]int64              `json:"cprev,omitempty"`
	HasCodexPrev   bool                  `json:"hcprev,omitempty"`
	LastRateLimits json.RawMessage       `json:"rl,omitempty"`
	MaxCost        float64               `json:"cost,omitempty"`
}

func usageCacheDiskPath(diskKey string) string {
	if diskKey == "" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".dxh", "usage-scan-"+diskKey+"-v1.json")
}

func (c *usageCache) loadFromDiskLocked() {
	path := usageCacheDiskPath(c.diskKey)
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return
	}
	var disk usageCacheDisk
	if json.Unmarshal(raw, &disk) != nil || disk.Version != 1 {
		return
	}
	for p, df := range disk.Files {
		if _, exists := c.files[p]; exists {
			continue
		}
		var seenOrder []string
		if len(df.SeenMsgs) > 0 {
			seenOrder = make([]string, 0, len(df.SeenMsgs))
			for id := range df.SeenMsgs {
				seenOrder = append(seenOrder, id)
			}
			sort.Strings(seenOrder)
		}
		f := &usageFile{
			modUnix:        df.ModUnix,
			size:           df.Size,
			complete:       df.Complete,
			marker:         df.Marker,
			recs:           df.Recs,
			daily:          df.Daily,
			seenMsgs:       df.SeenMsgs,
			seenOrder:      seenOrder,
			codexPrev:      df.CodexPrev,
			hasCodexPrev:   df.HasCodexPrev,
			lastRateLimits: df.LastRateLimits,
			maxCost:        df.MaxCost,
		}
		c.files[p] = f
	}
}

func saveUsageCacheDisk(diskKey string, snap usageCacheDisk) {
	path := usageCacheDiskPath(diskKey)
	if path == "" {
		return
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".usage-scan-*.tmp")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return
	}
	if err := tmp.Close(); err != nil {
		return
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return
	}
	cleanup = false
}

type usageCollectResult struct {
	b5h            core.LocalUsageBucket
	b7d            core.LocalUsageBucket
	daily          []core.DailyTokenUsage
	latestRateLim  json.RawMessage
}

// collect brings every path's cached records up to date (scanning dirty files concurrently)
// and returns the rolling 5h / 7d buckets plus the 14-day local calendar breakdown.
// Files missing from paths (deleted, or older than 14 days) are dropped from the cache.
func (c *usageCache) collect(paths map[string]os.FileInfo, now time.Time, parse usageLineParser, withCost bool, persist bool) usageCollectResult {
	cutoff7d := now.Add(-7 * 24 * time.Hour).UnixNano()
	cutoff5h := now.Add(-5 * time.Hour).UnixNano()
	firstDay, dayKeys, dayIdx := usageDailyWindow(now)
	firstDayKey := dayKeys[0]

	if persist && c.diskKey != "" {
		c.loadOnce.Do(func() {
			c.mu.Lock()
			c.loadFromDiskLocked()
			c.mu.Unlock()
		})
	}

	type scanJob struct {
		path  string
		info  os.FileInfo
		base  *usageFile
		entry *usageFile
	}
	var jobs []scanJob

	c.mu.Lock()
	for p := range c.files {
		if _, ok := paths[p]; !ok {
			delete(c.files, p)
		}
	}
	for p, info := range paths {
		f := c.files[p]
		needsReset := false
		needsScan := false
		if f == nil || info.Size() < f.size {
			needsReset = true
		} else if f.info != nil {
			if !os.SameFile(f.info, info) {
				needsReset = true
			} else if info.Size() != f.size {
				if !bytes.Equal(scannedPrefixMarker(p, f.complete), f.marker) {
					needsReset = true
				} else {
					needsScan = true
				}
			}
		} else {
			// Loaded from disk cache: validate size + mtime (or prefix marker on append/touch).
			if info.Size() != f.size {
				if f.complete > 0 && !bytes.Equal(scannedPrefixMarker(p, f.complete), f.marker) {
					needsReset = true
				} else {
					needsScan = true
				}
			} else if info.ModTime().UnixNano() != f.modUnix {
				if f.complete > 0 && !bytes.Equal(scannedPrefixMarker(p, f.complete), f.marker) {
					needsReset = true
				} else {
					f.modUnix = info.ModTime().UnixNano()
					f.info = info
				}
			} else {
				f.info = info
			}
		}

		if needsReset {
			jobs = append(jobs, scanJob{path: p, info: info, base: f, entry: &usageFile{info: info, modUnix: info.ModTime().UnixNano()}})
		} else if needsScan {
			cp := f.cloneForScan()
			cp.info = info
			cp.modUnix = info.ModTime().UnixNano()
			jobs = append(jobs, scanJob{path: p, info: info, base: f, entry: cp})
		}
	}
	c.mu.Unlock()

	// Scan dirty/new files concurrently outside the lock.
	if len(jobs) > 0 {
		workers := min(4, len(jobs))
		ch := make(chan int, len(jobs))
		for i := range jobs {
			ch <- i
		}
		close(ch)
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for idx := range ch {
					j := &jobs[idx]
					j.entry.scanFrom(j.path, j.info, now, firstDay, cutoff7d, parse)
					j.entry.marker = scannedPrefixMarker(j.path, j.entry.complete)
				}
			}()
		}
		wg.Wait()
	}

	var res usageCollectResult
	res.daily = make([]core.DailyTokenUsage, UsageDailyDays)
	for i, k := range dayKeys {
		res.daily[i].Date = k
	}

	var latestRLTime time.Time
	var diskSnap *usageCacheDisk

	c.mu.Lock()
	for _, j := range jobs {
		prev := c.files[j.path]
		accept := prev == j.base || prev == nil
		if !accept {
			if prev.info != nil && j.entry.info != nil && !os.SameFile(prev.info, j.entry.info) {
				// File was replaced during concurrent scans: only publish if our entry matches
				// the inode currently on disk.
				if cur, err := os.Stat(j.path); err == nil && os.SameFile(cur, j.entry.info) {
					accept = true
				}
			} else if j.entry.complete >= prev.complete {
				accept = true
			}
		}
		if accept {
			c.files[j.path] = j.entry
		}
	}

	// Sort paths deterministically for aggregation and pick latest rate_limits by mtime.
	sortedPaths := make([]string, 0, len(paths))
	for p := range paths {
		sortedPaths = append(sortedPaths, p)
	}
	sort.Strings(sortedPaths)

	for _, p := range sortedPaths {
		info := paths[p]
		f := c.files[p]
		if f == nil {
			continue
		}
		// Prune records older than 7d and daily entries older than firstDayKey.
		kept := f.recs[:0]
		for _, r := range f.recs {
			if r.TS >= cutoff7d {
				kept = append(kept, r)
			}
		}
		f.recs = kept
		for day := range f.daily {
			if day < firstDayKey {
				delete(f.daily, day)
			}
		}

		saw7d, saw5h := false, false
		for _, r := range f.recs {
			res.b7d.InputTokens += r.In
			res.b7d.OutputTokens += r.Out
			res.b7d.CacheTokens += r.CacheToks
			res.b7d.Messages++
			saw7d = true
			if r.TS >= cutoff5h {
				res.b5h.InputTokens += r.In
				res.b5h.OutputTokens += r.Out
				res.b5h.CacheTokens += r.CacheToks
				res.b5h.Messages++
				saw5h = true
			}
		}
		if saw7d {
			res.b7d.Sessions++
			if withCost {
				res.b7d.CostUSD += f.maxCost
			}
		}
		if saw5h {
			res.b5h.Sessions++
		}

		for day, acc := range f.daily {
			idx, ok := dayIdx[day]
			if !ok {
				continue
			}
			d := &res.daily[idx]
			d.InputTokens += acc.In
			d.OutputTokens += acc.Out
			d.CacheTokens += acc.CacheToks
			d.Messages += acc.Messages
			if withCost {
				d.CostUSD += acc.CostUSD
			}
			if acc.Messages > 0 || acc.In > 0 || acc.Out > 0 || acc.CacheToks > 0 {
				d.Sessions++
			}
		}

		if len(f.lastRateLimits) > 0 && info.ModTime().After(latestRLTime) {
			latestRLTime = info.ModTime()
			res.latestRateLim = append(json.RawMessage(nil), f.lastRateLimits...)
		}
	}

	if persist && c.diskKey != "" && len(jobs) > 0 {
		snap := usageCacheDisk{
			Version: 1,
			Files:   make(map[string]usageFileDisk, len(c.files)),
		}
		recentCut := now.Add(-24 * time.Hour)
		for p, f := range c.files {
			var seenPersist map[string]usageTuple
			// Only persist recent message IDs for files modified in the last 24h so disk cache stays compact.
			if len(f.seenMsgs) > 0 && f.modUnix >= recentCut.UnixNano() {
				if len(f.seenOrder) > 16 {
					seenPersist = make(map[string]usageTuple, 16)
					for _, id := range f.seenOrder[len(f.seenOrder)-16:] {
						seenPersist[id] = f.seenMsgs[id]
					}
				} else {
					seenPersist = make(map[string]usageTuple, len(f.seenMsgs))
					for k, v := range f.seenMsgs {
						seenPersist[k] = v
					}
				}
			}
			var dailyCopy map[string]dailyAcc
			if len(f.daily) > 0 {
				dailyCopy = make(map[string]dailyAcc, len(f.daily))
				for k, v := range f.daily {
					dailyCopy[k] = v
				}
			}
			var recsCopy []usageRec
			if len(f.recs) > 0 {
				recsCopy = append([]usageRec(nil), f.recs...)
			}
			var rlCopy json.RawMessage
			if len(f.lastRateLimits) > 0 {
				rlCopy = append(json.RawMessage(nil), f.lastRateLimits...)
			}
			snap.Files[p] = usageFileDisk{
				ModUnix:        f.modUnix,
				Size:           f.size,
				Complete:       f.complete,
				Marker:         append([]byte(nil), f.marker...),
				Recs:           recsCopy,
				Daily:          dailyCopy,
				SeenMsgs:       seenPersist,
				CodexPrev:      f.codexPrev,
				HasCodexPrev:   f.hasCodexPrev,
				LastRateLimits: rlCopy,
				MaxCost:        f.maxCost,
			}
		}
		diskSnap = &snap
	}
	c.mu.Unlock()

	if diskSnap != nil {
		saveUsageCacheDisk(c.diskKey, *diskSnap)
	}
	return res
}

// scanFrom parses complete lines from f.complete to the end of the file. A trailing line
// without a newline may still be mid-write, so it is left for the next scan.
func (f *usageFile) scanFrom(path string, info os.FileInfo, now, firstDay time.Time, cutoff7d int64, parse usageLineParser) {
	fh, err := os.Open(path)
	if err != nil {
		return
	}
	defer fh.Close()
	if _, err := fh.Seek(f.complete, io.SeekStart); err != nil {
		return
	}
	br := bufio.NewReaderSize(fh, 256*1024)
	observed := f.complete
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			observed += int64(len(line))
			if line[len(line)-1] == '\n' {
				f.complete += int64(len(line))
				usageBytesParsed.Add(int64(len(line)))
				parse(line, f, info.ModTime(), now, firstDay, cutoff7d)
			}
		}
		if err != nil {
			break
		}
	}
	f.size = observed
}
