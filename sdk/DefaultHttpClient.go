package sdk

import (
	"context"
	"crypto/tls"
	"github.com/absmartly/go-sdk/sdk/future"
	"github.com/absmartly/go-sdk/sdk/internal/brotli"
	"github.com/go-resty/resty/v2"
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

// Get sends Accept-Encoding: br, gzip on non-range requests and decodes
// gzip and Brotli response bodies. The
// response headers normally retain the server's Content-Encoding even after
// decoding. When Go would previously have negotiated and decoded gzip itself,
// Get preserves Go's metadata instead: Uncompressed is true and the encoding
// and length headers are removed. An Accept-Encoding in headers replaces the
// default; a br body is then returned as sent,
// as before 1.5.0, for the caller to decode. A gzip body that does not
// decode fails the request with resty's decode error, whatever the status, as
// in earlier releases; a br body that does not decode fails only a 2xx.
func (e DefaultHttpClient) Get(url string, query map[string]string, headers map[string]string) *future.Future {

	fut := future.Call(func() (future.Value, error) {
		var request = e.httpClient_.R().SetQueryParams(query).SetHeaders(headers)
		var ownEncoding = len(request.Header.Values("Accept-Encoding")) == 0 && request.Header.Get("Range") == ""
		if ownEncoding {
			request.SetHeader("Accept-Encoding", contextAcceptEncoding)
		}
		var response, err = request.Get(url)
		if err != nil || !ownEncoding {
			return response, err
		}
		// Before we set Accept-Encoding ourselves, the unconfigured client
		// let Go negotiate gzip (except for range requests). Resty now
		// does the decoding, but callers still get the same metadata.
		if transport, transportErr := e.httpClient_.Transport(); transportErr == nil &&
			!transport.DisableCompression &&
			response != nil && response.RawResponse != nil && response.RawResponse.ContentLength != 0 &&
			strings.EqualFold(response.Header().Get("Content-Encoding"), "gzip") {
			raw := response.RawResponse
			raw.Header.Del("Content-Encoding")
			raw.Header.Del("Content-Length")
			raw.ContentLength = -1
			raw.Uncompressed = true
		}
		return response, decodeBrotli(response)
	})
	return fut
}

// decodeBrotli replaces a br response body with its decoded bytes. Resty has
// already read the body, and decoded it when it was gzip. A body that does
// not decode fails a 2xx response with a body; on an error status it is left
// as received, so the caller can still report the status.
func decodeBrotli(response *resty.Response) error {
	if response == nil || response.RawResponse == nil ||
		response.StatusCode() == http.StatusNoContent || response.StatusCode() == http.StatusResetContent ||
		!strings.EqualFold(response.Header().Get("Content-Encoding"), "br") {
		return nil
	}
	var decoded, err = brotli.DecodeAll(response.Body())
	if err == nil {
		response.SetBody(decoded)
	} else if response.IsSuccess() {
		return err
	}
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
