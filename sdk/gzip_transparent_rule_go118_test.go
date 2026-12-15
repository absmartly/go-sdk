//go:build go1.18

package sdk

import "testing"

func TestTransportDecodesGzipRule(t *testing.T) {
	for _, proto := range []int{1, 2} {
		assertAny(true, transportDecodesGzip("gzip", proto), t)
		assertAny(true, transportDecodesGzip("GZIP", proto), t)
		assertAny(false, transportDecodesGzip("br", proto), t)
	}
}
