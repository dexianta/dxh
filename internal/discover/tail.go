package discover

import (
	"bytes"
	"context"
	"io"
	"os"
)

// reverseChunk is the read size used when walking a transcript backwards.
const reverseChunk int64 = 256 << 10

// reverseScan describes what scanLinesReverse covered.
type reverseScan struct {
	size     int64 // file size at the time of the scan
	read     int64 // bytes read
	complete int64 // offset just past the file's last newline (lo if unknown)
}

// scanLinesReverse calls fn for each non-empty line of path at or after offset lo (which must
// be the start of a line, e.g. 0), newest first, reading at most maxBytes from the end of the
// file (maxBytes <= 0 = no limit). It stops when fn returns false or ctx is done. A line cut by
// the maxBytes boundary is not reported. The slice passed to fn is only valid during the call.
func scanLinesReverse(ctx context.Context, path string, lo, maxBytes int64, fn func(line []byte) bool) (reverseScan, error) {
	res := reverseScan{complete: lo}
	f, err := os.Open(path)
	if err != nil {
		return res, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return res, err
	}
	size := st.Size()
	res.size = size
	if lo > size {
		lo = 0
		res.complete = 0
	}
	floor := lo
	if maxBytes > 0 && size-maxBytes > floor {
		floor = size - maxBytes
	}

	pos := size
	var carry []byte // start of a line whose beginning lies in an older, not yet read chunk
	for pos > floor {
		if ctx != nil && ctx.Err() != nil {
			return res, ctx.Err()
		}
		start := pos - reverseChunk
		if start < floor {
			start = floor
		}
		buf := make([]byte, pos-start, pos-start+int64(len(carry)))
		if _, err := f.ReadAt(buf, start); err != nil && err != io.EOF {
			return res, err
		}
		if pos == size {
			if nl := bytes.LastIndexByte(buf, '\n'); nl >= 0 {
				res.complete = start + int64(nl) + 1
			}
		}
		res.read += pos - start
		buf = append(buf, carry...)
		pos = start
		for {
			nl := bytes.LastIndexByte(buf, '\n')
			if nl < 0 {
				break
			}
			if ln := bytes.TrimSpace(buf[nl+1:]); len(ln) > 0 && !fn(ln) {
				return res, nil
			}
			buf = buf[:nl]
		}
		carry = buf
	}
	// The remainder is a whole line only when the scan reached a line start.
	if floor == lo {
		if ln := bytes.TrimSpace(carry); len(ln) > 0 {
			fn(ln)
		}
	}
	return res, nil
}
