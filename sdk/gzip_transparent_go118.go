//go:build go1.18

package sdk

import "strings"

// transportDecodesGzip reports whether Go's transport would decode a response
// with this Content-Encoding itself: since Go 1.18 both HTTP/1 and HTTP/2
// match "gzip" case-insensitively.
func transportDecodesGzip(encoding string, _ int) bool {
	return strings.EqualFold(encoding, "gzip")
}
