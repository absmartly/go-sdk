// Package brotli is the Brotli decoder of github.com/andybalholm/brotli
// v1.2.8 (commit 5ad9f4053d18173b0ee17ba3d2f5164b23326017, MIT, see LICENSE),
// copied so the SDK can decode br context responses on its Go 1.17 floor:
// v1.2.7 and later fix GHSA-c9gr-gmg4-2vqv (a malformed block switch could
// panic or loop) but declare go 1.22, and earlier releases are affected.
//
// Only the decoder files are copied, unchanged except state.go, whose clear
// calls become clearCodes and clearHTrees (compat.go). The encoder is left
// out. DecodeAll (decodeall.go, not upstream code) is what the SDK calls: it
// reads the stream in one piece, avoiding an upstream defect that rejects
// some valid streams split across source reads. Update by copying the same
// files from a newer release; the tests here pin the advisory fix, the
// trailing-input checks and DecodeAll.
package brotli
