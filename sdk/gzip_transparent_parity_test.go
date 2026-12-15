package sdk

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/go-resty/resty/v2"
)

type gzipWireCase struct {
	name          string
	status        int
	encoding      string
	contentLength string // sent as Content-Length when not empty
	flush         bool   // flush the headers before ending the response
	body          []byte
}

// goTransportDecodes is Go's own rule for which gzip responses it decodes
// when it negotiated gzip: case-insensitive, except over HTTP/2 before Go
// 1.18, which matched only "gzip".
func goTransportDecodes(encoding string, http2 bool) bool {
	if http2 && strings.HasPrefix(runtime.Version()+".", "go1.17.") {
		return encoding == "gzip"
	}
	return strings.EqualFold(encoding, "gzip")
}

// TestDefaultHttpClientGetGzipWireMatrix compares the unconfigured client's
// conditional GET with a plain resty client on the same Go version, which lets
// Go's transport negotiate gzip as CreateDefaultHttpClient did before 1.5.0:
// same status, error, body and metadata (encoding and length headers and
// their presence, ContentLength, Uncompressed), over the HTTP version each
// subtest asserts was negotiated.
func TestDefaultHttpClientGetGzipWireMatrix(t *testing.T) {
	var compressed = gzipBytes(t, compressedContextBody)
	var cases = []gzipWireCase{
		{name: "200 gzip", status: http.StatusOK, encoding: "gzip", contentLength: strconv.Itoa(len(compressed)), body: compressed},
		{name: "200 GZIP", status: http.StatusOK, encoding: "GZIP", contentLength: strconv.Itoa(len(compressed)), body: compressed},
		{name: "404 gzip", status: http.StatusNotFound, encoding: "gzip", contentLength: strconv.Itoa(len(compressed)), body: compressed},
		{name: "404 Gzip", status: http.StatusNotFound, encoding: "Gzip", contentLength: strconv.Itoa(len(compressed)), body: compressed},
		{name: "200 corrupt", status: http.StatusOK, encoding: "gzip", contentLength: "15", body: []byte("not gzip at all")},
		{name: "502 corrupt", status: http.StatusBadGateway, encoding: "gzip", contentLength: "15", body: []byte("not gzip at all")},
		{name: "200 empty chunked", status: http.StatusOK, encoding: "gzip", flush: true},
		{name: "200 length 0", status: http.StatusOK, encoding: "gzip", contentLength: "0"},
		{name: "200 length 0 flushed", status: http.StatusOK, encoding: "gzip", contentLength: "0", flush: true},
		{name: "304", status: http.StatusNotModified, encoding: "gzip"},
		{name: "304 flushed", status: http.StatusNotModified, encoding: "gzip", flush: true},
		{name: "304 GZIP flushed", status: http.StatusNotModified, encoding: "GZIP", flush: true},
		{name: "304 with length", status: http.StatusNotModified, encoding: "gzip", contentLength: "1234"},
		{name: "304 with length flushed", status: http.StatusNotModified, encoding: "gzip", contentLength: "1234", flush: true},
		{name: "200 length 100 no body", status: http.StatusOK, encoding: "gzip", contentLength: "100"},
		{name: "200 cut in gzip header", status: http.StatusOK, encoding: "gzip", contentLength: "5", body: compressed[:5]},
		{name: "200 cut after gzip header", status: http.StatusOK, encoding: "gzip", contentLength: "11", body: compressed[:11]},
		{name: "200 chunked cut in gzip header", status: http.StatusOK, encoding: "gzip", flush: true, body: compressed[:5]},
		{name: "200 truncated body", status: http.StatusOK, encoding: "gzip", contentLength: strconv.Itoa(len(compressed) - 6), body: compressed[:len(compressed)-6]},
	}
	for _, http2 := range []bool{false, true} {
		for _, tc := range cases {
			tc := tc
			t.Run("h"+strconv.FormatBool(http2)+"/"+tc.name, func(t *testing.T) {
				var server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("If-None-Match") != `"cached"` {
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					w.Header().Set("Content-Encoding", tc.encoding)
					if tc.contentLength != "" {
						w.Header().Set("Content-Length", tc.contentLength)
					}
					w.WriteHeader(tc.status)
					if tc.flush {
						w.(http.Flusher).Flush()
					}
					_, _ = w.Write(tc.body)
				}))
				server.EnableHTTP2 = http2
				server.StartTLS()
				defer server.Close()
				var tlsConfig = &tls.Config{InsecureSkipVerify: true}
				var conditional = map[string]string{"If-None-Match": `"cached"`}

				var want, wantErr = resty.New().SetTLSClientConfig(tlsConfig).R().SetHeaders(conditional).Get(server.URL)
				var client = CreateDefaultHttpClient()
				client.httpClient_.SetTLSClientConfig(tlsConfig)
				var value, gotErr = client.Get(server.URL, nil, conditional).Get(context.Background())
				var got = value.(*resty.Response)

				var proto = 1
				if http2 {
					proto = 2
				}
				assertAny(proto, want.RawResponse.ProtoMajor, t)
				assertAny(proto, got.RawResponse.ProtoMajor, t)
				assertAny(tc.status, got.StatusCode(), t)
				if (wantErr == nil) != (gotErr == nil) || (wantErr != nil && wantErr.Error() != gotErr.Error()) {
					t.Fatalf("error = %v, want %v", gotErr, wantErr)
				}
				assertAny(string(want.Body()), string(got.Body()), t)
				assertAny(want.RawResponse.Uncompressed, got.RawResponse.Uncompressed, t)
				assertAny(want.RawResponse.ContentLength, got.RawResponse.ContentLength, t)
				for _, key := range []string{"Content-Encoding", "Content-Length"} {
					assertAny(want.Header().Values(key), got.Header().Values(key), t)
				}
				if tc.name == "200 GZIP" || tc.name == "404 Gzip" {
					assertAny(goTransportDecodes(tc.encoding, http2), got.RawResponse.Uncompressed, t)
				}
			})
		}
	}
}

// A flushed HTTP/2 304 revalidates without error, as in v1.4.1: resty would
// otherwise fail to open a gzip reader on its empty stream.
func TestDefaultHttpClientGetFlushedNotModifiedOverHTTP2(t *testing.T) {
	var server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		w.WriteHeader(http.StatusNotModified)
		w.(http.Flusher).Flush()
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	var client = CreateDefaultHttpClient()
	client.httpClient_.SetTLSClientConfig(&tls.Config{InsecureSkipVerify: true})
	var value, err = client.Get(server.URL, nil, map[string]string{"If-None-Match": `"cached"`}).Get(context.Background())
	if err != nil {
		t.Fatalf("Get error = %v, want a successful 304", err)
	}
	var response = value.(*resty.Response)
	assertAny(2, response.RawResponse.ProtoMajor, t)
	assertAny(http.StatusNotModified, response.StatusCode(), t)
}
