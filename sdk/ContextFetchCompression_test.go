package sdk

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os/exec"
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

// contextServer answers GET /context with body, labelled with encoding when it
// is not empty, and records each request's Accept-Encoding.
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

// A response with no Content-Encoding (or identity) is read as it is.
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

// An error status still reports the status, not a decode error of its body.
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

// A valid br body is decoded on an error status too, so a caller of Get
// reads the error body as sent before compression.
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

// An Accept-Encoding a caller passes to Get is sent as given.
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

// GHSA-c9gr-gmg4-2vqv: the br decoder is the copy in sdk/internal/brotli,
// which has the fix, not github.com/andybalholm/brotli before v1.2.7.
func TestBrotliDecoderIsThePatchedCopy(t *testing.T) {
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
