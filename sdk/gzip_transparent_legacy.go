//go:build !go1.18

package sdk

import "strings"

// transportDecodesGzip reports whether Go's transport would decode a response
// with this Content-Encoding itself: before Go 1.18 HTTP/1 matched "gzip"
// case-insensitively but HTTP/2 only as exactly "gzip".
func transportDecodesGzip(encoding string, protoMajor int) bool {
	if protoMajor == 2 {
		return encoding == "gzip"
	}
	return strings.EqualFold(encoding, "gzip")
}
