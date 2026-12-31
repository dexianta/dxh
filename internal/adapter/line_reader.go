package adapter

import (
	"bufio"
	"bytes"
	"errors"
	"io"
)

const (
	maxAdapterLineBytes     = 16 << 20 // 16 MiB per JSON-RPC / stream-json line
	truncatedLineEdgeBytes  = 4 << 10  // leading/trailing bytes kept when draining an oversized line
)

// readLineLimited reads a single '\n'-terminated line from br without allocating unbounded
// memory. If a line exceeds maxBytes, the remainder of that line is drained and discarded
// and truncated=true is returned so callers can log and continue instead of OOMing.
func readLineLimited(br *bufio.Reader, maxBytes int) (line []byte, truncated bool, err error) {
	line, _, truncated, err = readLineLimitedWithEdges(br, maxBytes, 0)
	if truncated {
		return nil, true, err
	}
	return line, false, err
}

// readLineLimitedWithEdges is like readLineLimited, but when a line exceeds maxBytes and
// edgeBytes > 0 it retains up to edgeBytes from the start (prefix) and end (suffix) of the
// drained line so JSON-RPC callers can still identify and fail the matching pending request.
func readLineLimitedWithEdges(br *bufio.Reader, maxBytes, edgeBytes int) (line, suffix []byte, truncated bool, err error) {
	if maxBytes <= 0 {
		maxBytes = maxAdapterLineBytes
	}
	var buf bytes.Buffer
	var prefix, tail []byte
	appendTail := func(b []byte) {
		if edgeBytes <= 0 || len(b) == 0 {
			return
		}
		if len(b) >= edgeBytes {
			tail = append(tail[:0], b[len(b)-edgeBytes:]...)
			return
		}
		if over := len(tail) + len(b) - edgeBytes; over > 0 {
			copy(tail, tail[over:])
			tail = tail[:len(tail)-over]
		}
		tail = append(tail, b...)
	}
	for {
		frag, readErr := br.ReadSlice('\n')
		if !truncated {
			if buf.Len()+len(frag) > maxBytes {
				truncated = true
				if edgeBytes > 0 {
					prefix = make([]byte, 0, edgeBytes)
					if buf.Len() > 0 {
						n := min(edgeBytes, buf.Len())
						prefix = append(prefix, buf.Bytes()[:n]...)
					}
					if rem := edgeBytes - len(prefix); rem > 0 && len(frag) > 0 {
						n := min(rem, len(frag))
						prefix = append(prefix, frag[:n]...)
					}
					tail = make([]byte, 0, edgeBytes)
					appendTail(buf.Bytes())
					appendTail(frag)
				}
				buf.Reset()
			} else if len(frag) > 0 {
				buf.Write(frag)
			}
		} else if edgeBytes > 0 && len(frag) > 0 {
			if rem := edgeBytes - len(prefix); rem > 0 {
				n := min(rem, len(frag))
				prefix = append(prefix, frag[:n]...)
			}
			appendTail(frag)
		}
		if errors.Is(readErr, bufio.ErrBufferFull) {
			continue
		}
		if truncated {
			return prefix, tail, true, readErr
		}
		return buf.Bytes(), nil, false, readErr
	}
}

var _ = io.EOF
