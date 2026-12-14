// Package brotli is the Brotli decoder of github.com/andybalholm/brotli
// v1.2.8 (commit 5ad9f4053d18173b0ee17ba3d2f5164b23326017, MIT, see LICENSE),
// copied so the SDK can decode br context responses on its Go 1.17 floor:
// v1.2.7 and later fix GHSA-c9gr-gmg4-2vqv (a malformed block switch could
// panic or loop) but declare go 1.22, and earlier releases are affected.
//
// Only the decoder files are copied. Two are changed: state.go, whose clear
// calls become clearCodes and clearHTrees (compat.go), and decode.go, whose
// saveErrorCode resets a depleted internal input buffer as SaveErrorCode does
// in google/brotli's c/dec/decode.c; without it, a valid stream whose last
// command the source split across reads was rejected as excessive input. The
// encoder is left out. Update by copying the same files from a newer release
// and keeping that reset unless upstream has it; the tests here pin the
// advisory fix, the trailing-input checks and the split final command.
package brotli
