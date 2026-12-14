package brotli

import (
	"bytes"
	"io"
)

// DecodeAll decodes a whole br stream held in memory. The Reader reads its
// source into a buffer that holds all of data at once, so the decoder never
// stages part of a command in its internal buffer. Upstream v1.2.8 rejects
// some valid streams split across source reads mid-command as excessive
// input (the reset google/brotli's SaveErrorCode does is missing); with one
// read that cannot happen, and trailing bytes are still an error.
func DecodeAll(data []byte) ([]byte, error) {
	var r = &Reader{buf: make([]byte, len(data)+1)}
	r.Reset(bytes.NewReader(data))
	return io.ReadAll(r)
}
