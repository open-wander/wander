// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package migrate

import (
	"compress/gzip"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"time"

	cleanhttp "github.com/hashicorp/go-cleanhttp"
	"github.com/open-wander/wander/api"
)

// MaxResponseSize caps each response export reads from the source, after
// decompression. The export holds every response in memory, and a source
// that is compromised, or an address that points somewhere else, could
// otherwise send an endless body. The largest legitimate responses are the
// job list of a namespace and a single job with a large job file, which stay
// well below 64 MiB.
const MaxResponseSize = 64 << 20

// maxResponse is MaxResponseSize, lowered by tests.
var maxResponse int64 = MaxResponseSize

// ResponseTooLargeError is returned when the source answers a request with
// more than MaxResponseSize bytes.
type ResponseTooLargeError struct {
	Endpoint string
}

func (e *ResponseTooLargeError) Error() string {
	return fmt.Sprintf("the source's response to %s is larger than the %d MiB limit", e.Endpoint, maxResponse>>20)
}

// newSourceClient builds the api client for the source with a transport that
// caps every response body. The api package decompresses a gzip response
// after the transport has returned it, so a cap on the raw body would not
// stop a small compressed body that expands without bound; the transport
// therefore decompresses the body itself, removes the Content-Encoding
// header so that the api package reads the body as it is, and caps the
// decompressed bytes.
//
// api.NewClient ignores TLSConfig when an HTTP client is given, so the TLS
// settings are applied here first, to a client set up as the api package
// sets up its own.
func newSourceClient(conf *api.Config) (*api.Client, error) {
	hc := cleanhttp.DefaultPooledClient()
	tr := hc.Transport.(*http.Transport)
	tr.TLSHandshakeTimeout = 10 * time.Second
	tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	tr.ForceAttemptHTTP2 = false
	if err := api.ConfigureTLS(hc, conf.TLSConfig); err != nil {
		return nil, err
	}
	hc.Transport = &limitTransport{next: tr}

	c := *conf
	c.HttpClient = hc
	return api.NewClient(&c)
}

type limitTransport struct {
	next http.RoundTripper
}

func (t *limitTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	body := resp.Body
	var src io.Reader = body
	if resp.Header.Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(body)
		if err == nil {
			src = zr
		} else if err != io.EOF {
			_ = body.Close()
			return nil, fmt.Errorf("the source's response to %s is not valid gzip: %w", req.URL.EscapedPath(), err)
		} else {
			src = http.NoBody
		}
		resp.Header.Del("Content-Encoding")
		resp.Header.Del("Content-Length")
		resp.ContentLength = -1
		resp.Uncompressed = true
	}
	resp.Body = &limitedBody{r: src, closer: body, left: maxResponse, endpoint: req.URL.EscapedPath()}
	return resp, nil
}

// limitedBody fails a read once more than left bytes have been read, rather
// than ending quietly as io.LimitReader does, so that a cut-off response is
// never mistaken for a complete one.
type limitedBody struct {
	r        io.Reader
	closer   io.Closer
	left     int64
	endpoint string
}

func (b *limitedBody) Read(p []byte) (int, error) {
	if b.left < 0 {
		return 0, &ResponseTooLargeError{Endpoint: b.endpoint}
	}
	if int64(len(p)) > b.left+1 {
		p = p[:b.left+1]
	}
	n, err := b.r.Read(p)
	b.left -= int64(n)
	if b.left < 0 {
		return 0, &ResponseTooLargeError{Endpoint: b.endpoint}
	}
	return n, err
}

func (b *limitedBody) Close() error { return b.closer.Close() }
