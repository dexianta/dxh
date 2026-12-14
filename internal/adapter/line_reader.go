package adapter

import (
	"bufio"
	"bytes"
	"errors"
	"io"
)

const maxAdapterLineBytes = 16 << 20 // 16 MiB per JSON-RPC / stream-json line

// readLineLimited reads a single '\n'-terminated line from br without allocating unbounded
// memory. If a line exceeds maxBytes, the remainder of that line is drained and discarded
// and truncated=true is returned so callers can log and continue instead of OOMing.
func readLineLimited(br *bufio.Reader, maxBytes int) (line []byte, truncated bool, err error) {
	if maxBytes <= 0 {
		maxBytes = maxAdapterLineBytes
	}
	var buf bytes.Buffer
	for {
		frag, readErr := br.ReadSlice('\n')
		if !truncated {
			if buf.Len()+len(frag) > maxBytes {
				truncated = true
				buf.Reset()
			} else if len(frag) > 0 {
				buf.Write(frag)
			}
		}
		if errors.Is(readErr, bufio.ErrBufferFull) {
			continue
		}
		if truncated {
			return nil, true, readErr
		}
		return buf.Bytes(), false, readErr
	}
}

var _ = io.EOF
