//go:build !go1.18

package sdk

import "testing"

// Go 1.17's HTTP/2 transport decodes only an exactly lowercase "gzip".
func TestTransportDecodesGzipRule(t *testing.T) {
	assertAny(true, transportDecodesGzip("gzip", 1), t)
	assertAny(true, transportDecodesGzip("GZIP", 1), t)
	assertAny(true, transportDecodesGzip("gzip", 2), t)
	assertAny(false, transportDecodesGzip("GZIP", 2), t)
	assertAny(false, transportDecodesGzip("Gzip", 2), t)
	assertAny(false, transportDecodesGzip("br", 1), t)
}
