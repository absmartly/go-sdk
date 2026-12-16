package brotli

import (
	"bytes"
	"io"
	"testing"
)

// GHSA-c9gr-gmg4-2vqv: a block switch for a category with a single block
// type is invalid. Before v1.2.7 it was ignored, so decoding went on from a
// state the stream had not set up; now each switch reports BLOCK_SWITCH.
func TestBlockSwitchWithOneBlockTypeIsAnError(t *testing.T) {
	for name, decodeSwitch := range map[string]func(*Reader) int{
		"literal":       decodeLiteralBlockSwitch,
		"command":       decodeCommandBlockSwitch,
		"distance":      decodeDistanceBlockSwitch,
		"safe literal":  safeDecodeLiteralBlockSwitch,
		"safe command":  safeDecodeCommandBlockSwitch,
		"safe distance": safeDecodeDistanceBlockSwitch,
	} {
		var r = NewReader(bytes.NewReader(nil))
		decoderStateMetablockBegin(r)
		// As the decoder allocates them before the first block switch.
		r.block_type_trees = make([]huffmanCode, 3*(huffmanMaxSize258+huffmanMaxSize26))
		r.block_len_trees = r.block_type_trees[3*huffmanMaxSize258:]
		if got := decodeSwitch(r); got != decoderErrorFormatBlockSwitch {
			t.Errorf("%s block switch with one block type = %d, want %d (BLOCK_SWITCH)", name, got, decoderErrorFormatBlockSwitch)
		}
	}
}

// A valid stream decodes, and a truncated or corrupt one fails rather than
// returning data.
func TestDecodeValidAndInvalidStreams(t *testing.T) {
	// "hello hello hello", written by github.com/andybalholm/brotli at quality 0.
	var valid = []byte{0x0b, 0x08, 0x80, 0x68, 0x65, 0x6c, 0x6c, 0x6f, 0x20, 0x68, 0x65, 0x6c, 0x6c, 0x6f, 0x20, 0x68, 0x65, 0x6c, 0x6c, 0x6f, 0x03}
	var got, err = io.ReadAll(NewReader(bytes.NewReader(valid)))
	if err != nil || string(got) != "hello hello hello" {
		t.Fatalf("valid stream = %q, %v", got, err)
	}
	if _, err = io.ReadAll(NewReader(bytes.NewReader(valid[:len(valid)-3]))); err == nil {
		t.Error("truncated stream decoded without error")
	}
	if _, err = io.ReadAll(NewReader(bytes.NewReader([]byte("not brotli at all")))); err == nil {
		t.Error("non-brotli input decoded without error")
	}
}
