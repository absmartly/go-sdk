package brotli

import (
	"bytes"
	"io"
)

// DecodeAll decodes a whole br stream held in memory. The Reader decodes
// straight from data, without a source read, so the decoder never stages part
// of a command in its internal buffer. Upstream v1.2.8 rejects some valid
// streams split across source reads mid-command as excessive input (the reset
// google/brotli's SaveErrorCode does is missing); with no split that cannot
// happen, and trailing bytes are still an error. data is only read.
func DecodeAll(data []byte) ([]byte, error) {
	var r = &Reader{src: bytes.NewReader(nil), buf: []byte{}, in: data}
	decoderStateInit(r)
	return io.ReadAll(r)
}
