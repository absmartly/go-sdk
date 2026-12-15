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
	for _, status := range []int{http.StatusOK, http.StatusNotFound} {
		for _, http2 := range []bool{false, true} {
			for _, encoding := range []string{"gzip", "GZIP"} {
				t.Run(strconv.Itoa(status)+"/"+strconv.FormatBool(http2)+"/"+encoding, func(t *testing.T) {
					var server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						w.Header().Set("Content-Encoding", encoding)
						w.Header().Set("Content-Length", strconv.Itoa(len(compressed)))
						w.WriteHeader(status)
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
					assertAny(status, got.StatusCode(), t)
					for _, key := range []string{"Content-Encoding", "Content-Length"} {
						var _, wantKey = want.Header()[key]
						var _, gotKey = got.Header()[key]
						assertAny(wantKey, gotKey, t)
					}
				})
			}
		}
	}
}

// A gzip body that does not decode fails with resty's error and, as with Go's
// own transport, the metadata of a response Go would have decoded.
func TestDefaultHttpClientGetUndecodableGzipMetadataMatchesGoTransport(t *testing.T) {
	var corrupt = []byte("not gzip at all")
	for _, status := range []int{http.StatusOK, http.StatusBadGateway} {
		for _, http2 := range []bool{false, true} {
			t.Run(strconv.Itoa(status)+"/"+strconv.FormatBool(http2), func(t *testing.T) {
				var server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Encoding", "gzip")
					w.Header().Set("Content-Length", strconv.Itoa(len(corrupt)))
					w.WriteHeader(status)
					_, _ = w.Write(corrupt)
				}))
				server.EnableHTTP2 = http2
				server.StartTLS()
				defer server.Close()
				var tlsConfig = &tls.Config{InsecureSkipVerify: true}

				var want, wantErr = resty.New().SetTLSClientConfig(tlsConfig).R().Get(server.URL)
				var client = CreateDefaultHttpClient()
				client.httpClient_.SetTLSClientConfig(tlsConfig)
				var value, gotErr = client.Get(server.URL, nil, nil).Get(context.Background())
				if wantErr == nil || gotErr == nil {
					t.Fatalf("errors: plain %v, SDK %v; want both to fail", wantErr, gotErr)
				}
				assertAny(wantErr.Error(), gotErr.Error(), t)
				var got = value.(*resty.Response)
				assertAny(want.RawResponse.Uncompressed, got.RawResponse.Uncompressed, t)
				assertAny(want.Header().Get("Content-Encoding"), got.Header().Get("Content-Encoding"), t)
				assertAny(want.Header().Get("Content-Length"), got.Header().Get("Content-Length"), t)
				assertAny(want.RawResponse.ContentLength, got.RawResponse.ContentLength, t)
			})
		}
	}
}

// An empty chunked gzip body reads as empty, without error, as with Go's own
// transport.
func TestDefaultHttpClientGetEmptyGzipBodyMatchesGoTransport(t *testing.T) {
	var server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
	}))
	defer server.Close()
	var want, wantErr = resty.New().R().Get(server.URL)
	var value, gotErr = CreateDefaultHttpClient().Get(server.URL, nil, nil).Get(context.Background())
	assertAny(nil, wantErr, t)
	assertAny(nil, gotErr, t)
	var got = value.(*resty.Response)
	assertAny(0, len(got.Body()), t)
	assertAny(want.RawResponse.Uncompressed, got.RawResponse.Uncompressed, t)
	assertAny(want.Header().Get("Content-Encoding"), got.Header().Get("Content-Encoding"), t)
	assertAny(want.RawResponse.ContentLength, got.RawResponse.ContentLength, t)
}

// An HTTP/1 gzip response declaring Content-Length: 0 has no body, so Go's
// transport left its headers alone.
func TestDefaultHttpClientGetEmptyLengthGzipMatchesGoTransport(t *testing.T) {
	var server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Length", "0")
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	var want, wantErr = resty.New().R().Get(server.URL)
	var value, gotErr = CreateDefaultHttpClient().Get(server.URL, nil, nil).Get(context.Background())
	assertAny(nil, wantErr, t)
	assertAny(nil, gotErr, t)
	var got = value.(*resty.Response)
	assertAny(false, got.RawResponse.Uncompressed, t)
	assertAny(want.RawResponse.Uncompressed, got.RawResponse.Uncompressed, t)
	assertAny(want.Header().Get("Content-Encoding"), got.Header().Get("Content-Encoding"), t)
	assertAny(want.Header().Get("Content-Length"), got.Header().Get("Content-Length"), t)
	assertAny(want.RawResponse.ContentLength, got.RawResponse.ContentLength, t)
}
