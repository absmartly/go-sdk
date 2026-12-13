package sdk

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/absmartly/go-sdk/sdk/jsonmodels"
	"github.com/andybalholm/brotli"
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

func brotliBytes(t *testing.T, body string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	var writer = brotli.NewWriter(&buffer)
	if _, err := writer.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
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

// A caller that asks for br itself gets the br body as sent, as before 1.5.0,
// and decodes it.
func TestDefaultHttpClientGetLeavesCallerBrotliEncoded(t *testing.T) {
	var encoded = brotliBytes(t, compressedContextBody)
	var server = newContextServer(t, http.StatusOK, "br", encoded)
	var httpClient = CreateDefaultHttpClient()
	httpClient.DefaultHttpClientConfig(CreateDefaultHttpClientConfig())
	var value, err = httpClient.Get(server.URL, nil, map[string]string{"Accept-Encoding": "br"}).
		Get(context.Background())
	assertAny(nil, err, t)
	assertAny(encoded, value.(*resty.Response).Body(), t)
	assertAny([]string{"br"}, server.acceptEncodings(), t)
}
