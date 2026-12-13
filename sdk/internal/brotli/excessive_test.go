package brotli

import (
	"bytes"
	"io"
	"testing"
	"time"
)

// From github.com/andybalholm/brotli v1.2.8 (brotli_test.go): bytes after the
// end of the stream are an error, not ignored, whether the source returns
// them one at a time or all at once. Without these checks the decoder panics
// (byte at a time) or never returns (whole buffer).

type oneByteReader struct {
	data  string
	index int
}

func (r *oneByteReader) Read(p []byte) (int, error) {
	if r.index >= len(r.data) {
		return 0, io.EOF
	}
	p[0] = r.data[r.index]
	r.index++
	return 1, nil
}

func TestDecodeByteAtATimeWithExcessiveInput(t *testing.T) {
	source := &oneByteReader{
		data: "\x1b*\x00\x88\x9c\t6N\xa8w7\xbc$00K01\xbc20K012\x98\xc8\x81C[\xa0\xf7\xde$X.\xe91A0Z1$\xe0Y07000\xab#x\xf6\xda%2\x1e",
	}
	r := NewReader(source)
	_, err := io.ReadAll(r)
	if err != errExcessiveInput {
		t.Errorf("expected excessive input error, got %v", err)
	}
}

func TestDecodeWithTrailingBytes(t *testing.T) {
	// "hello hello hello", written by github.com/andybalholm/brotli at quality 0.
	var valid = []byte{0x0b, 0x08, 0x80, 0x68, 0x65, 0x6c, 0x6c, 0x6f, 0x20, 0x68, 0x65, 0x6c, 0x6c, 0x6f, 0x20, 0x68, 0x65, 0x6c, 0x6c, 0x6f, 0x03}
	var done = make(chan error, 1)
	go func() {
		var _, err = io.ReadAll(NewReader(bytes.NewReader(append(valid, "xy"...))))
		done <- err
	}()
	select {
	case err := <-done:
		if err != errExcessiveInput {
			t.Errorf("expected excessive input error, got %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("decoding a stream with trailing bytes did not return")
	}
}
