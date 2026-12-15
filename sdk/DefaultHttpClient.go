package sdk

import (
	"context"
	"crypto/tls"
	"errors"
	"github.com/absmartly/go-sdk/sdk/future"
	"github.com/absmartly/go-sdk/sdk/internal/brotli"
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

// Get sends Accept-Encoding: br, gzip on non-range requests and decodes gzip
// and Brotli bodies, keeping the server's Content-Encoding header, except that
// the unconfigured client reports a gzip response Go's own transport would
// have decoded as Go does: Uncompressed, without encoding or length headers.
// An Accept-Encoding in headers replaces the default and leaves a br body as
// sent. A gzip body that does not decode fails the request whatever the
// status; a br body that does not decode fails only a 2xx.
func (e DefaultHttpClient) Get(url string, query map[string]string, headers map[string]string) *future.Future {

	fut := future.Call(func() (future.Value, error) {
		var request = e.httpClient_.R().SetQueryParams(query).SetHeaders(headers)
		var ownEncoding = len(request.Header.Values("Accept-Encoding")) == 0 && request.Header.Get("Range") == ""
		if ownEncoding {
			request.SetHeader("Accept-Encoding", contextAcceptEncoding)
		}
		var response, err = request.Get(url)
		if !ownEncoding {
			return response, err
		}
		// The unconfigured client used to let Go negotiate gzip: report the
		// metadata Go's transport gave for the responses it decoded, also
		// when the body then failed to decode. Go read an empty gzip body as
		// empty, where resty's gzip reader reports io.EOF.
		if response != nil && response.RawResponse != nil && goDecodedGzip(response, err) {
			if transport, transportErr := e.httpClient_.Transport(); transportErr == nil && !transport.DisableCompression {
				raw := response.RawResponse
				raw.Header.Del("Content-Encoding")
				raw.Header.Del("Content-Length")
				raw.ContentLength = -1
				raw.Uncompressed = true
				if errors.Is(err, io.EOF) && len(response.Body()) == 0 {
					err = nil
				}
			}
		}
		if err != nil {
			return response, err
		}
		return response, decodeBrotli(response)
	})
	return fut
}

// goDecodedGzip reports whether Go's transport, negotiating gzip itself, would
// have decoded this response, which it does when the response frames a body:
// over HTTP/1 a length other than 0; over HTTP/2 a stream left open after the
// headers, whose length is -1 unless declared. An HTTP/2 stream that ended
// with its headers despite a declared length has a body that fails at once
// with io.ErrUnexpectedEOF, which Go returned undecoded.
func goDecodedGzip(response *resty.Response, err error) bool {
	var raw = response.RawResponse
	if raw.ContentLength == 0 || !transportDecodesGzip(raw.Header.Get("Content-Encoding"), raw.ProtoMajor) {
		return false
	}
	return raw.ProtoMajor != 2 || raw.ContentLength < 0 ||
		!(errors.Is(err, io.ErrUnexpectedEOF) && len(response.Body()) == 0)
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
