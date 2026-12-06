package discover

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// usageRec is one assistant response's token usage parsed from a local transcript.
type usageRec struct {
	ts                 int64 // unix nanos
	in, out, cacheToks int64
}

// usageFile is the cached usage scan of one append-only transcript.
type usageFile struct {
	info     os.FileInfo // the file the records came from (a replaced file starts over)
	marker   []byte      // the bytes just before complete (see scannedPrefixMarker)
	size     int64       // file size at the last scan
	complete int64       // offset just past the last complete line parsed (next scan resumes here)
	recs     []usageRec
	maxCost  float64 // highest cumulative session cost seen (Claude cost-state rows)
}

// usageCache keeps per-transcript usage records so /usage only parses bytes appended since
// the previous call instead of re-reading every transcript of the last 7 days.
type usageCache struct {
	mu    sync.Mutex
	files map[string]*usageFile
}

// usageBytesParsed counts transcript bytes read by usage scans (for tests).
var usageBytesParsed atomic.Int64

var (
	claudeUsageCache = &usageCache{files: make(map[string]*usageFile)}
	agyUsageCache    = &usageCache{files: make(map[string]*usageFile)}
)

// usageLineParser extracts usage from one complete transcript line into f.
type usageLineParser func(line []byte, f *usageFile, fileMod, now time.Time)

// collect brings every path's cached records up to date and returns the 5h / 7d buckets.
// Files missing from paths (deleted, or older than 7 days) are dropped from the cache.
func (c *usageCache) collect(paths map[string]os.FileInfo, now time.Time, parse usageLineParser, withCost bool) (b5h, b7d core.LocalUsageBucket) {
	cutoff7d := now.Add(-7 * 24 * time.Hour).UnixNano()
	cutoff5h := now.Add(-5 * time.Hour).UnixNano()

	c.mu.Lock()
	defer c.mu.Unlock()
	for p := range c.files {
		if _, ok := paths[p]; !ok {
			delete(c.files, p)
		}
	}
	for p, info := range paths {
		f := c.files[p]
		if f == nil || info.Size() < f.size || (f.info != nil && !os.SameFile(f.info, info)) ||
			(info.Size() != f.size && !bytes.Equal(scannedPrefixMarker(p, f.complete), f.marker)) {
			f = &usageFile{} // new, truncated, or replaced by another file: start over
			c.files[p] = f
		}
		f.info = info
		if info.Size() != f.size {
			f.scanFrom(p, info, now, parse)
			f.marker = scannedPrefixMarker(p, f.complete)
		}
		// Drop records that can no longer fall into the 7-day window.
		kept := f.recs[:0]
		for _, r := range f.recs {
			if r.ts >= cutoff7d {
				kept = append(kept, r)
			}
		}
		f.recs = kept

		saw7d, saw5h := false, false
		for _, r := range f.recs {
			b7d.InputTokens += r.in
			b7d.OutputTokens += r.out
			b7d.CacheTokens += r.cacheToks
			b7d.Messages++
			saw7d = true
			if r.ts >= cutoff5h {
				b5h.InputTokens += r.in
				b5h.OutputTokens += r.out
				b5h.CacheTokens += r.cacheToks
				b5h.Messages++
				saw5h = true
			}
		}
		if saw7d {
			b7d.Sessions++
			if withCost {
				b7d.CostUSD += f.maxCost
			}
		}
		if saw5h {
			b5h.Sessions++
		}
	}
	return b5h, b7d
}

// scanFrom parses complete lines from f.complete to the end of the file. A trailing line
// without a newline may still be mid-write, so it is left for the next scan.
func (f *usageFile) scanFrom(path string, info os.FileInfo, now time.Time, parse usageLineParser) {
	fh, err := os.Open(path)
	if err != nil {
		return
	}
	defer fh.Close()
	if _, err := fh.Seek(f.complete, io.SeekStart); err != nil {
		return
	}
	br := bufio.NewReaderSize(fh, 128*1024)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 && line[len(line)-1] == '\n' {
			f.complete += int64(len(line))
			usageBytesParsed.Add(int64(len(line)))
			parse(line, f, info.ModTime(), now)
		}
		if err != nil {
			break
		}
	}
	f.size = info.Size()
}
