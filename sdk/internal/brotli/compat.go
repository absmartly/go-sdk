package brotli

// Declarations the decoder shares with the encoder files of
// github.com/andybalholm/brotli, which are not copied here, and stand-ins for
// the Go 1.21 clear builtin, so the package builds on Go 1.17.

type prefixCodeRange struct {
	offset uint32
	nbits  uint32
}

var kBlockLengthPrefixCode = [numBlockLenSymbols]prefixCodeRange{
	prefixCodeRange{1, 2},
	prefixCodeRange{5, 2},
	prefixCodeRange{9, 2},
	prefixCodeRange{13, 2},
	prefixCodeRange{17, 3},
	prefixCodeRange{25, 3},
	prefixCodeRange{33, 3},
	prefixCodeRange{41, 3},
	prefixCodeRange{49, 4},
	prefixCodeRange{65, 4},
	prefixCodeRange{81, 4},
	prefixCodeRange{97, 4},
	prefixCodeRange{113, 5},
	prefixCodeRange{145, 5},
	prefixCodeRange{177, 5},
	prefixCodeRange{209, 5},
	prefixCodeRange{241, 6},
	prefixCodeRange{305, 6},
	prefixCodeRange{369, 7},
	prefixCodeRange{497, 8},
	prefixCodeRange{753, 9},
	prefixCodeRange{1265, 10},
	prefixCodeRange{2289, 11},
	prefixCodeRange{4337, 12},
	prefixCodeRange{8433, 13},
	prefixCodeRange{16625, 24},
}

func assert(cond bool) {
	if !cond {
		panic("assertion failure")
	}
}

// clearCodes and clearHTrees stand in for the clear builtin (Go 1.21).
func clearCodes(s []huffmanCode) {
	for i := range s {
		s[i] = huffmanCode{}
	}
}

func clearHTrees(s [][]huffmanCode) {
	for i := range s {
		s[i] = nil
	}
}
