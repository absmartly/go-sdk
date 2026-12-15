package sdk

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/go-resty/resty/v2"
)

// The unconfigured client's gzip metadata matches what a plain resty client
// on this Go version reports when Go's transport negotiates gzip itself, as
// CreateDefaultHttpClient did before 1.5.0, over HTTP/1 and HTTP/2.
func TestDefaultHttpClientGetGzipMetadataMatchesGoTransport(t *testing.T) {
	var compressed = gzipBytes(t, compressedContextBody)
	for _, http2 := range []bool{false, true} {
		for _, encoding := range []string{"gzip", "GZIP"} {
			t.Run(strconv.FormatBool(http2)+"/"+encoding, func(t *testing.T) {
				var server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Encoding", encoding)
					w.Header().Set("Content-Length", strconv.Itoa(len(compressed)))
					_, _ = w.Write(compressed)
				}))
				server.EnableHTTP2 = http2
				server.StartTLS()
				defer server.Close()
				var tlsConfig = &tls.Config{InsecureSkipVerify: true}

				var plain = resty.New().SetTLSClientConfig(tlsConfig)
				var want, err = plain.R().Get(server.URL)
				if err != nil {
					t.Fatal(err)
				}
				var client = CreateDefaultHttpClient()
				client.httpClient_.SetTLSClientConfig(tlsConfig)
				value, err := client.Get(server.URL, nil, nil).Get(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				var got = value.(*resty.Response)
				assertAny(want.RawResponse.ProtoMajor, got.RawResponse.ProtoMajor, t)
				assertAny(string(want.Body()), string(got.Body()), t)
				assertAny(want.RawResponse.Uncompressed, got.RawResponse.Uncompressed, t)
				assertAny(want.Header().Get("Content-Encoding"), got.Header().Get("Content-Encoding"), t)
				assertAny(want.Header().Get("Content-Length"), got.Header().Get("Content-Length"), t)
				assertAny(want.RawResponse.ContentLength, got.RawResponse.ContentLength, t)
			})
		}
	}
}
