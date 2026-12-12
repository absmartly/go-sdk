package sdk

import (
	"bytes"
	"context"
	"crypto/tls"
	"github.com/absmartly/go-sdk/sdk/future"
	"github.com/andybalholm/brotli"
	"github.com/go-resty/resty/v2"
	"io"
	"net"
	"net/http"
	"strings"
)

// contextAcceptEncoding is the Accept-Encoding of the GET, which fetches the
// context data. Resty decodes a gzip body itself and Get decodes a br body.
// The transport's own compression stays disabled: with it, Go would add gzip
// to every request but drop the header's br.
const contextAcceptEncoding = "br, gzip"

type DefaultHttpClient struct {
	HTTPClient
	httpClient_ *resty.Client
}

type Logger struct {
	resty.Logger
}

// Logger is the default silent Resty logger. Set DefaultHttpClientConfig.Logger
// to receive Resty retry and transport diagnostics.
func (l Logger) Errorf(format string, v ...interface{}) {}

func (l Logger) Warnf(format string, v ...interface{}) {}

func (l Logger) Debugf(format string, v ...interface{}) {}

func CreateDefaultHttpClient() DefaultHttpClient {
	return DefaultHttpClient{httpClient_: resty.New()}
}

func defaultTransportDialContext(dialer *net.Dialer) func(context.Context, string, string) (net.Conn, error) {
	return dialer.DialContext
}

func (e DefaultHttpClient) DefaultHttpClientConfig(config DefaultHttpClientConfig) {
	e.httpClient_.SetRetryCount(config.MaxRetries_)
	e.httpClient_.SetRetryWaitTime(config.RetryInterval_)
	e.httpClient_.SetTimeout(config.ConnectionRequestTimeout_)
	e.httpClient_.AddRetryCondition(RetryCondition())
	e.httpClient_.SetLogger(config.Logger)
	var transport = &http.Transport{
		MaxIdleConnsPerHost: config.MaxConnectionsPerHost_,
		MaxIdleConns:        config.MaxConnectionsPerHost_,
		DialContext: defaultTransportDialContext(&net.Dialer{
			Timeout:   config.ConnectTimeout_,
			KeepAlive: config.ConnectionKeepAlive_,
		}),
		DisableCompression: true,
		MaxConnsPerHost:    config.MaxConnectionsPerHost_,
	}
	e.httpClient_.SetTransport(transport)
	e.httpClient_.SetTLSClientConfig(&tls.Config{
		MinVersion: tls.VersionTLS12,
	})
}

// Get sends Accept-Encoding: br, gzip unless headers sets Accept-Encoding, and
// returns the response with its body decoded when the server answered with
// Content-Encoding gzip or br.
func (e DefaultHttpClient) Get(url string, query map[string]string, headers map[string]string) *future.Future {

	fut := future.Call(func() (future.Value, error) {
		var request = e.httpClient_.R().SetQueryParams(query)
		if !hasHeader(headers, "Accept-Encoding") {
			request.SetHeader("Accept-Encoding", contextAcceptEncoding)
		}
		var response, err = request.SetHeaders(headers).Get(url)
		if err != nil {
			return response, err
		}
		return response, decodeBrotli(response)
	})
	return fut
}

func hasHeader(headers map[string]string, name string) bool {
	for key := range headers {
		if http.CanonicalHeaderKey(key) == name {
			return true
		}
	}
	return false
}

// decodeBrotli replaces a br response body with its decoded bytes. Resty has
// already read the body, and decoded it when it was gzip. A body that does
// not decode fails a 2xx response; an error response keeps its raw body, so
// its status is what the caller reports.
func decodeBrotli(response *resty.Response) error {
	if response == nil || response.RawResponse == nil ||
		!strings.EqualFold(strings.TrimSpace(response.Header().Get("Content-Encoding")), "br") {
		return nil
	}
	var decoded, err = io.ReadAll(brotli.NewReader(bytes.NewReader(response.Body())))
	if err != nil {
		if response.IsSuccess() {
			return err
		}
		return nil
	}
	response.SetBody(decoded)
	return nil
}

func (e DefaultHttpClient) Put(url string, query map[string]string, headers map[string]string, body []byte) *future.Future {

	fut := future.Call(func() (future.Value, error) {
		return e.httpClient_.R().SetQueryParams(query).SetHeaders(headers).SetBody(body).Put(url)
	})
	return fut
}

func (e DefaultHttpClient) Post(url string, query map[string]string, headers map[string]string, body []byte) *future.Future {

	fut := future.Call(func() (future.Value, error) {
		return e.httpClient_.R().SetQueryParams(query).SetHeaders(headers).SetBody(body).Post(url)
	})
	return fut
}
