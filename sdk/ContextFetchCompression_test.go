package sdk

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/absmartly/go-sdk/sdk/jsonmodels"
	"github.com/go-resty/resty/v2"
)

const compressedContextBody = `{"experiments":[{"id":1,"name":"exp_test_ab","unitType":"session_id"}]}`

func gzipBytes(t *testing.T, body string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	var writer = gzip.NewWriter(&buffer)
	if _, err := writer.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

// brotliBytes returns compressedContextBody as github.com/andybalholm/brotli's
// default writer encodes it; the SDK only has a decoder.
func brotliBytes(t *testing.T, body string) []byte {
	t.Helper()
	if body != compressedContextBody {
		t.Fatalf("no br encoding of %q", body)
	}
	var encoded, err = hex.DecodeString("1b46000004626ea57ed9622555e7983f0984e7037c72f620d0282491b6b673e5c3c33eb5cf49641c7c23bd11eb3584282dcbd2f5d0f8c34bad11d232fd0bf5cd9d17")
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

type contextServer struct {
	*httptest.Server
	mu       sync.Mutex
	accepted []string
}

func newContextServer(t *testing.T, status int, encoding string, body []byte) *contextServer {
	var server = &contextServer{}
	server.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		server.mu.Lock()
		server.accepted = append(server.accepted, r.Header.Get("Accept-Encoding"))
		server.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if encoding != "" {
			w.Header().Set("Content-Encoding", encoding)
		}
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	return server
}

func (s *contextServer) acceptEncodings() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.accepted...)
}

func fetchContextData(t *testing.T, server *contextServer) (interface{}, error) {
	t.Helper()
	var config = ClientConfig{Endpoint_: server.URL + "/v1", ApiKey_: "test-api-key", Application_: "website",
		Environment_: "dev"}
	return CreateDefaultClient(config).GetContextData().Get(context.Background())
}

func wantCompressedContext(t *testing.T, value interface{}, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("GetContextData() error = %v", err)
	}
	var data, ok = value.(jsonmodels.ContextData)
	if !ok || len(data.Experiments) != 1 || data.Experiments[0].Name != "exp_test_ab" {
		t.Fatalf("GetContextData() = %#v, want the decoded exp_test_ab payload", value)
	}
}

// Cross-SDK scenarios 272 and 274: the context GET advertises gzip and br.
func TestGetContextDataAdvertisesGzipAndBrotli(t *testing.T) {
	var server = newContextServer(t, http.StatusOK, "", []byte(compressedContextBody))
	var value, err = fetchContextData(t, server)
	wantCompressedContext(t, value, err)
	assertAny([]string{"br, gzip"}, server.acceptEncodings(), t)
}

func TestGetContextDataDecodesGzip(t *testing.T) {
	var server = newContextServer(t, http.StatusOK, "gzip", gzipBytes(t, compressedContextBody))
	var value, err = fetchContextData(t, server)
	wantCompressedContext(t, value, err)
}

func TestDefaultHttpClientGetPreservesGzipMetadata(t *testing.T) {
	for _, tc := range []struct {
		name        string
		configured  bool
		headers     map[string]string
		transparent bool
	}{
		{name: "unconfigured", transparent: true},
		{name: "configured", configured: true},
		{name: "explicit encoding", headers: map[string]string{"Accept-Encoding": "gzip"}},
		{name: "range", headers: map[string]string{"Range": "bytes=0-100"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var compressed = gzipBytes(t, compressedContextBody)
			var server = newContextServer(t, http.StatusOK, "gzip", compressed)
			var client = CreateDefaultHttpClient()
			if tc.configured {
				client.DefaultHttpClientConfig(CreateDefaultHttpClientConfig())
			}
			var value, err = client.Get(server.URL, nil, tc.headers).Get(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			var response = value.(*resty.Response)
			assertAny(compressedContextBody, string(response.Body()), t)
			assertAny(tc.transparent, response.RawResponse.Uncompressed, t)
			if tc.transparent {
				assertAny("", response.Header().Get("Content-Encoding"), t)
				assertAny("", response.Header().Get("Content-Length"), t)
				assertAny(int64(-1), response.RawResponse.ContentLength, t)
			} else {
				assertAny("gzip", response.Header().Get("Content-Encoding"), t)
				assertAny(strconv.Itoa(len(compressed)), response.Header().Get("Content-Length"), t)
				assertAny(int64(len(compressed)), response.RawResponse.ContentLength, t)
			}
		})
	}
}

func TestDefaultHttpClientGetPreservesNotModifiedEncoding(t *testing.T) {
	for _, tc := range []struct {
		name          string
		http2         bool
		contentLength string
	}{
		{name: "http1"},
		{name: "http2 with Content-Length", http2: true, contentLength: "1234"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("If-None-Match") != `"cached"` {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Encoding", "gzip")
				if tc.contentLength != "" {
					w.Header().Set("Content-Length", tc.contentLength)
				}
				w.WriteHeader(http.StatusNotModified)
			}))
			server.EnableHTTP2 = tc.http2
			server.StartTLS()
			defer server.Close()
			var client = CreateDefaultHttpClient()
			client.httpClient_.SetTLSClientConfig(&tls.Config{InsecureSkipVerify: true})
			var value, err = client.Get(server.URL, nil, map[string]string{"If-None-Match": `"cached"`}).Get(context.Background())
			// Over HTTP/2 the declared length makes resty open a gzip reader
			// on the empty body, as before 1.5.0.
			if tc.contentLength == "" {
				assertAny(nil, err, t)
			} else if err == nil || err.Error() != "unexpected EOF" {
				t.Fatalf("Get error = %v, want unexpected EOF", err)
			}
			var response = value.(*resty.Response)
			assertAny(http.StatusNotModified, response.StatusCode(), t)
			assertAny(0, len(response.Body()), t)
			assertAny("gzip", response.Header().Get("Content-Encoding"), t)
			assertAny(tc.contentLength, response.Header().Get("Content-Length"), t)
			assertAny(false, response.RawResponse.Uncompressed, t)
			if tc.contentLength == "" {
				assertAny(int64(0), response.RawResponse.ContentLength, t)
			} else {
				assertAny(int64(1234), response.RawResponse.ContentLength, t)
			}
		})
	}
}

func TestDefaultHttpClientGetPreservesPartialBrotliResponse(t *testing.T) {
	var partial = brotliBytes(t, compressedContextBody)[:8]
	var server = newContextServer(t, http.StatusPartialContent, "br", partial)
	var client = CreateDefaultHttpClient()
	var value, err = client.Get(server.URL, nil, map[string]string{"Range": "bytes=0-7"}).Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var response = value.(*resty.Response)
	assertAny(http.StatusPartialContent, response.StatusCode(), t)
	assertAny(partial, response.Body(), t)
	assertAny([]string{""}, server.acceptEncodings(), t)
}

func TestDefaultHttpClientGetSkipsBrotliOnBodylessStatus(t *testing.T) {
	for _, status := range []int{http.StatusNoContent, http.StatusResetContent} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var server = newContextServer(t, status, "br", nil)
			var client = CreateDefaultHttpClient()
			var value, err = client.Get(server.URL, nil, nil).Get(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			var response = value.(*resty.Response)
			assertAny(status, response.StatusCode(), t)
			assertAny(0, len(response.Body()), t)
		})
	}
}

func TestGetContextDataDecodesBrotli(t *testing.T) {
	// Content-Encoding values are case-insensitive.
	for _, encoding := range []string{"br", "BR"} {
		t.Run(encoding, func(t *testing.T) {
			var server = newContextServer(t, http.StatusOK, encoding, brotliBytes(t, compressedContextBody))
			var value, err = fetchContextData(t, server)
			wantCompressedContext(t, value, err)
		})
	}
}

func TestGetContextDataReadsIdentity(t *testing.T) {
	var server = newContextServer(t, http.StatusOK, "identity", []byte(compressedContextBody))
	var value, err = fetchContextData(t, server)
	wantCompressedContext(t, value, err)
}

func TestGetContextDataFailsOnCorruptBrotli(t *testing.T) {
	var server = newContextServer(t, http.StatusOK, "br", []byte(compressedContextBody))
	var value, err = fetchContextData(t, server)
	if err == nil {
		t.Fatalf("GetContextData() = %#v, want an error for a body that is not br", value)
	}
}

// A valid br body whose final command crosses the 32 KiB boundary at which a
// streaming brotli Reader reads its source decodes: upstream v1.2.8 rejects
// it as excessive input when read in pieces. The stream is a 32,754-byte
// metadata block, then a last metablock "aa" whose single command (407)
// inserts two literals of a one-symbol code with 24 copy-length extra bits.
func TestDefaultHttpClientGetDecodesBrotliSplitAtReadBoundary(t *testing.T) {
	var stream = append([]byte{0xcc, 0xf8, 0x3f}, bytes.Repeat([]byte{'m'}, 32754)...)
	stream = append(stream, 0x11, 0x00, 0x00, 0x00, 0x22, 0x2c, 0x2e, 0x0b, 0xc0, 0x8a, 0x46, 0x02)
	var server = newContextServer(t, http.StatusOK, "br", stream)
	var httpClient = CreateDefaultHttpClient()
	httpClient.DefaultHttpClientConfig(CreateDefaultHttpClientConfig())
	var value, err = httpClient.Get(server.URL, nil, nil).Get(context.Background())
	assertAny(nil, err, t)
	assertAny("aa", string(value.(*resty.Response).Body()), t)
}

func TestGetContextDataReportsStatusOfUndecodableBrotliError(t *testing.T) {
	var server = newContextServer(t, http.StatusServiceUnavailable, "br", []byte("unavailable"))
	var config = ClientConfig{Endpoint_: server.URL + "/v1", ApiKey_: "test-api-key", Application_: "website",
		Environment_: "dev"}
	var httpClient = CreateDefaultHttpClient()
	var httpConfig = CreateDefaultHttpClientConfig()
	httpConfig.MaxRetries_ = 0
	httpClient.DefaultHttpClientConfig(httpConfig)
	var _, err = CreateClient(config, httpClient).GetContextData().Get(context.Background())
	if err == nil || err.Error() != "503 Service Unavailable" {
		t.Fatalf("GetContextData() error = %v, want 503 Service Unavailable", err)
	}
}

func TestDefaultHttpClientGetDecodesBrotliErrorBody(t *testing.T) {
	var server = newContextServer(t, http.StatusServiceUnavailable, "br", brotliBytes(t, compressedContextBody))
	var httpClient = CreateDefaultHttpClient()
	var httpConfig = CreateDefaultHttpClientConfig()
	httpConfig.MaxRetries_ = 0
	httpClient.DefaultHttpClientConfig(httpConfig)
	var value, err = httpClient.Get(server.URL, nil, nil).Get(context.Background())
	assertAny(nil, err, t)
	var response = value.(*resty.Response)
	assertAny(http.StatusServiceUnavailable, response.StatusCode(), t)
	assertAny(compressedContextBody, string(response.Body()), t)
}

// Publish sends no Accept-Encoding: only the context fetch asks for
// compression.
func TestPublishSendsNoAcceptEncoding(t *testing.T) {
	var server = newContextServer(t, http.StatusOK, "", []byte(`{}`))
	var config = ClientConfig{Endpoint_: server.URL + "/v1", ApiKey_: "test-api-key", Application_: "website",
		Environment_: "dev"}
	var _, err = CreateDefaultClient(config).Publish(jsonmodels.PublishEvent{}).Get(context.Background())
	assertAny(nil, err, t)
	assertAny([]string{""}, server.acceptEncodings(), t)
}

func TestDefaultHttpClientGetKeepsCallerAcceptEncoding(t *testing.T) {
	var server = newContextServer(t, http.StatusOK, "", []byte(compressedContextBody))
	var httpClient = CreateDefaultHttpClient()
	httpClient.DefaultHttpClientConfig(CreateDefaultHttpClientConfig())
	var value, err = httpClient.Get(server.URL, nil, map[string]string{"accept-encoding": "identity"}).
		Get(context.Background())
	assertAny(nil, err, t)
	assertAny(compressedContextBody, string(value.(*resty.Response).Body()), t)
	assertAny([]string{"identity"}, server.acceptEncodings(), t)
}

// A caller that sets Accept-Encoding itself, with any value or key case and
// even the SDK's own "br, gzip", gets the br body as sent, as before 1.5.0,
// and decodes it.
func TestDefaultHttpClientGetLeavesCallerBrotliEncoded(t *testing.T) {
	var encoded = brotliBytes(t, compressedContextBody)
	for _, header := range []map[string]string{
		{"Accept-Encoding": "br"},
		{"Accept-Encoding": "br, gzip"},
		{"accept-encoding": "br, gzip"},
	} {
		var server = newContextServer(t, http.StatusOK, "br", encoded)
		var httpClient = CreateDefaultHttpClient()
		httpClient.DefaultHttpClientConfig(CreateDefaultHttpClientConfig())
		var value, err = httpClient.Get(server.URL, nil, header).Get(context.Background())
		assertAny(nil, err, t)
		for _, sent := range header {
			assertAny([]string{sent}, server.acceptEncodings(), t)
		}
		if got := value.(*resty.Response).Body(); !bytes.Equal(got, encoded) {
			t.Errorf("Accept-Encoding %v: body %q, want the br body as sent", header, got)
		}
	}
}

// The sdk package imports the patched copy in sdk/internal/brotli and never
// github.com/andybalholm/brotli, whose releases before v1.2.7 have
// GHSA-c9gr-gmg4-2vqv. This checks the import graph only: that Get decodes br
// is pinned by TestGetContextDataDecodesBrotli, and the decoder's fix by
// sdk/internal/brotli's TestBlockSwitchWithOneBlockTypeIsAnError.
func TestSDKImportsOnlyThePatchedBrotliCopy(t *testing.T) {
	var deps, err = exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Skipf("go list: %v", err)
	}
	if strings.Contains(string(deps), "github.com/andybalholm/brotli") {
		t.Fatal("sdk imports github.com/andybalholm/brotli; decode br with sdk/internal/brotli")
	}
	if !strings.Contains(string(deps), "github.com/absmartly/go-sdk/sdk/internal/brotli") {
		t.Fatal("sdk does not import sdk/internal/brotli")
	}
}
