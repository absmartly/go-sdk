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

// A valid stream whose last command is read through the internal buffer (the
// source split it mid-command) decodes at every split, and still fails with a
// trailing byte. The stream is one last metablock "aa": command 407 inserts
// two literals of a one-symbol code and carries 24 copy-length extra bits.
func TestDecodeSplitFinalCommand(t *testing.T) {
	var stream = "\x22\x00\x00\x00\x44\x58\x5c\x16\x80\x15\x8d\x04"
	for cut := 0; cut <= len(stream); cut++ {
		var source = &splitReader{parts: []string{stream[:cut], stream[cut:]}}
		var got, err = io.ReadAll(NewReader(source))
		if err != nil || string(got) != "aa" {
			t.Errorf("split at %d: %q, %v", cut, got, err)
		}
	}
	var got, err = io.ReadAll(NewReader(&oneByteReader{data: stream}))
	if err != nil || string(got) != "aa" {
		t.Errorf("byte at a time: %q, %v", got, err)
	}
	if _, err = io.ReadAll(NewReader(&oneByteReader{data: stream + "x"})); err != errExcessiveInput {
		t.Errorf("with a trailing byte: %v, want excessive input", err)
	}
}

type splitReader struct {
	parts []string
}

func (r *splitReader) Read(p []byte) (int, error) {
	for len(r.parts) > 0 && r.parts[0] == "" {
		r.parts = r.parts[1:]
	}
	if len(r.parts) == 0 {
		return 0, io.EOF
	}
	var n = copy(p, r.parts[0])
	r.parts[0] = r.parts[0][n:]
	return n, nil
}
