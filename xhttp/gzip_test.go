// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xhttp_test

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/xhttp"
)

func gzipAcceptingRequest() *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	req.Header.Set("Accept-Encoding", "gzip")
	return req
}

// plainWriter is an http.ResponseWriter that implements none of the optional streaming/upgrade interfaces.
type plainWriter struct {
	header http.Header
	body   bytes.Buffer
	status int
}

func (p *plainWriter) Header() http.Header {
	if p.header == nil {
		p.header = make(http.Header)
	}
	return p.header
}

func (p *plainWriter) Write(data []byte) (int, error) { return p.body.Write(data) }

func (p *plainWriter) WriteHeader(status int) { p.status = status }

// failingWriter is a plainWriter whose writes fail, as they do once the client has disconnected.
type failingWriter struct {
	plainWriter
}

func (f *failingWriter) Write(_ []byte) (int, error) { return 0, errors.New("write: broken pipe") }

// flushFailingWriter is a recorder whose flushes fail.
type flushFailingWriter struct {
	*httptest.ResponseRecorder
}

func (f *flushFailingWriter) FlushError() error { return errors.New("flush: broken pipe") }

// hijackWriter adds http.Hijacker support to a recorder, recording the first status sent and whether anything was sent
// once hijacked.
type hijackWriter struct {
	*httptest.ResponseRecorder
	status          int
	hijacked        bool
	sentAfterHijack bool
}

func (h *hijackWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h.hijacked = true
	return nil, nil, nil
}

func (h *hijackWriter) WriteHeader(status int) {
	if h.hijacked {
		h.sentAfterHijack = true
	}
	if h.status == 0 {
		h.status = status
	}
	h.ResponseRecorder.WriteHeader(status)
}

func (h *hijackWriter) Write(data []byte) (int, error) {
	if h.hijacked {
		h.sentAfterHijack = true
	}
	return h.ResponseRecorder.Write(data)
}

// pushWriter adds http.Pusher support to a recorder.
type pushWriter struct {
	*httptest.ResponseRecorder
	pushed string
}

func (p *pushWriter) Push(target string, _ *http.PushOptions) error {
	p.pushed = target
	return nil
}

// deadlineWriter is an http.ResponseWriter that records the deadlines set via the per-request deadline methods, which
// http.ResponseController reaches by descending through Unwrap.
type deadlineWriter struct {
	http.ResponseWriter
	readDeadline  time.Time
	writeDeadline time.Time
}

func (d *deadlineWriter) SetReadDeadline(deadline time.Time) error {
	d.readDeadline = deadline
	return nil
}

func (d *deadlineWriter) SetWriteDeadline(deadline time.Time) error {
	d.writeDeadline = deadline
	return nil
}

// TestGZipWrapUnwrapReachesDeadlines verifies that http.ResponseController can reach the underlying writer's deadline
// methods through the gzip wrapper, which it can only do if gzipResponseWriter implements Unwrap.
func TestGZipWrapUnwrapReachesDeadlines(t *testing.T) {
	c := check.New(t)
	underlying := &deadlineWriter{ResponseWriter: httptest.NewRecorder()}
	deadline := time.Now().Add(time.Minute)
	ran := false
	handler := xhttp.GZipWrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		ran = true
		rc := http.NewResponseController(w)
		c.NoError(rc.SetReadDeadline(deadline))
		c.NoError(rc.SetWriteDeadline(deadline))
	}))
	handler.ServeHTTP(underlying, gzipAcceptingRequest())
	c.True(ran)
	c.Equal(deadline, underlying.readDeadline)
	c.Equal(deadline, underlying.writeDeadline)
}

// TestGZipWrapSniffsOnlyUnsetContentType verifies that a handler which writes a body but never sets a Content-Type
// still gets a correctly sniffed one, while a Content-Type the handler set is kept even when the sniffed type would
// differ, and a nil Content-Type or a Transfer-Encoding, either of which turns off sniffing in net/http, leaves it
// unset. Once Content-Encoding: gzip is set, net/http stops sniffing (Go issue #31753), so the wrapper must sniff the
// uncompressed body before installing gzip, using the first 512 bytes as net/http does, not only the first write.
func TestGZipWrapSniffsOnlyUnsetContentType(t *testing.T) {
	c := check.New(t)
	const body = "<!DOCTYPE html><html><head><title>hi</title></head><body>hello</body></html>"
	longBody := "<html><body>" + strings.Repeat("hello ", 200) + "</body></html>"
	for _, tc := range []struct {
		contentType      string // Set by the handler when non-empty.
		transferEncoding string // Set by the handler when non-empty.
		wantContentType  string
		writes           []string // The body, as the handler writes it.
		noSniff          bool     // The handler sets a nil Content-Type.
	}{
		{writes: []string{body}, wantContentType: "text/html; charset=utf-8"},
		{writes: []string{"\n", body}, wantContentType: "text/html; charset=utf-8"},
		{writes: []string{"\n", longBody, body}, wantContentType: "text/html; charset=utf-8"},
		{contentType: "application/json", writes: []string{body}, wantContentType: "application/json"},
		{noSniff: true, writes: []string{body}},
		{transferEncoding: "chunked", writes: []string{body}},
	} {
		handler := xhttp.GZipWrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if tc.contentType != "" {
				w.Header().Set("Content-Type", tc.contentType)
			}
			if tc.transferEncoding != "" {
				w.Header().Set("Transfer-Encoding", tc.transferEncoding)
			}
			if tc.noSniff {
				w.Header()["Content-Type"] = nil
			}
			for _, s := range tc.writes {
				_, err := io.WriteString(w, s)
				c.NoError(err)
			}
		}))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, gzipAcceptingRequest())
		c.Equal("gzip", rec.Header().Get("Content-Encoding"))
		c.Equal(tc.wantContentType, rec.Header().Get("Content-Type"),
			"handler Content-Type %q, nil %v, Transfer-Encoding %q, %d writes", tc.contentType, tc.noSniff,
			tc.transferEncoding, len(tc.writes))
		gr, err := gzip.NewReader(rec.Body)
		c.NoError(err)
		data, err := io.ReadAll(gr)
		c.NoError(err)
		c.NoError(gr.Close())
		c.Equal(strings.Join(tc.writes, ""), string(data))
	}
}

// TestGZipWrapClearsContentLength verifies that when the response is compressed, a Content-Length the handler set for
// the uncompressed body is removed, since it no longer matches the compressed bytes.
func TestGZipWrapClearsContentLength(t *testing.T) {
	c := check.New(t)
	const body = "the quick brown fox jumps over the lazy dog, repeatedly and at length"
	handler := xhttp.GZipWrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, err := io.WriteString(w, body)
		c.NoError(err)
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, gzipAcceptingRequest())
	c.Equal("gzip", rec.Header().Get("Content-Encoding"))
	c.Equal("", rec.Header().Get("Content-Length"), "stale uncompressed Content-Length must be removed")
	gr, err := gzip.NewReader(rec.Body)
	c.NoError(err)
	data, err := io.ReadAll(gr)
	c.NoError(err)
	c.NoError(gr.Close())
	c.Equal(body, string(data))
}

// TestGZipWrapSkipsAlreadyEncoded verifies that a response the handler has already encoded (a non-empty
// Content-Encoding) is left untouched: its header is not overwritten to gzip and its bytes are not wrapped in a second
// gzip stream.
func TestGZipWrapSkipsAlreadyEncoded(t *testing.T) {
	c := check.New(t)
	const body = "pretend-brotli-bytes"
	handler := xhttp.GZipWrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Encoding", "br")
		_, err := io.WriteString(w, body)
		c.NoError(err)
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, gzipAcceptingRequest())
	c.Equal("br", rec.Header().Get("Content-Encoding"), "handler's Content-Encoding must be preserved")
	c.Equal(body, rec.Body.String(), "already-encoded body must be passed through verbatim, not re-gzipped")
}

// TestGZipWrapServesRangesUncompressed verifies that byte ranges keep addressing the uncompressed body: a 206 Partial
// Content response passes through without gzip, keeping its Content-Range, and a compressed response neither
// advertises Accept-Ranges nor carries an ETag that validates a range of the uncompressed body.
func TestGZipWrapServesRangesUncompressed(t *testing.T) {
	c := check.New(t)
	content := []byte(strings.Repeat("0123456789", 100))
	handler := xhttp.GZipWrap(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		http.ServeContent(w, req, "data.txt", time.Time{}, bytes.NewReader(content))
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, gzipAcceptingRequest())
	gzipETag := rec.Header().Get("ETag")
	for _, tc := range []struct {
		rangeHeader      string // Sent by the client when non-empty.
		ifRange          string // Sent by the client when non-empty.
		wantAcceptRanges string
		wantContentRange string
		wantStatus       int
		wantGzip         bool
	}{
		{wantStatus: http.StatusOK, wantGzip: true},
		{
			rangeHeader:      "bytes=100-199",
			wantStatus:       http.StatusPartialContent,
			wantAcceptRanges: "bytes",
			wantContentRange: "bytes 100-199/1000",
		},
		// A multipart/byteranges response has no Content-Range header of its own.
		{rangeHeader: "bytes=0-9,20-29", wantStatus: http.StatusPartialContent, wantAcceptRanges: "bytes"},
		// Resuming a compressed download must not append a range of the uncompressed body.
		{rangeHeader: "bytes=100-199", ifRange: gzipETag, wantStatus: http.StatusOK, wantGzip: true},
	} {
		req := gzipAcceptingRequest()
		if tc.rangeHeader != "" {
			req.Header.Set("Range", tc.rangeHeader)
		}
		if tc.ifRange != "" {
			req.Header.Set("If-Range", tc.ifRange)
		}
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		c.Equal(tc.wantStatus, rec.Code, "Range %q, If-Range %q", tc.rangeHeader, tc.ifRange)
		c.Equal(tc.wantGzip, rec.Header().Get("Content-Encoding") == "gzip", "Range %q, If-Range %q", tc.rangeHeader,
			tc.ifRange)
		c.Equal(tc.wantAcceptRanges, rec.Header().Get("Accept-Ranges"), "Range %q, If-Range %q", tc.rangeHeader,
			tc.ifRange)
		c.Equal(tc.wantContentRange, rec.Header().Get("Content-Range"), "Range %q, If-Range %q", tc.rangeHeader,
			tc.ifRange)
		if tc.wantContentRange != "" {
			c.Equal(string(content[100:200]), rec.Body.String(), "Range %q, If-Range %q", tc.rangeHeader, tc.ifRange)
		}
	}
}

// TestGZipWrapAcceptEncodingNegotiation verifies that the Accept-Encoding header is parsed per RFC 7231: q-values are
// honored (an explicit gzip;q=0 refusal is not compressed), gzip is matched only as a whole coding (not as a substring
// of x-gzip), and a wildcard makes gzip acceptable only when gzip is not explicitly refused. Every response, compressed
// or not, carries Vary: Accept-Encoding so caches do not serve one client's encoding to another.
func TestGZipWrapAcceptEncodingNegotiation(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		acceptEncoding string
		wantGzip       bool
	}{
		{acceptEncoding: "gzip", wantGzip: true},
		{acceptEncoding: "GZIP", wantGzip: true}, // Codings are case-insensitive.
		{acceptEncoding: "gzip;q=0.5", wantGzip: true},
		{acceptEncoding: "deflate, gzip", wantGzip: true},
		{acceptEncoding: "*", wantGzip: true},
		{acceptEncoding: "br, *", wantGzip: true},
		{acceptEncoding: "gzip;q=0", wantGzip: false},   // Explicit refusal.
		{acceptEncoding: "gzip ; q=0", wantGzip: false}, // Refusal with whitespace.
		{acceptEncoding: "deflate, gzip;q=0", wantGzip: false},
		{acceptEncoding: "gzip;q=0, *", wantGzip: false}, // Explicit refusal overrides the wildcard.
		{acceptEncoding: "x-gzip", wantGzip: false},      // Must not match as a substring.
		{acceptEncoding: "identity", wantGzip: false},
		{acceptEncoding: "*;q=0", wantGzip: false},
		{acceptEncoding: "", wantGzip: false}, // Header absent.
	} {
		handler := xhttp.GZipWrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, err := io.WriteString(w, "body")
			c.NoError(err)
		}))
		req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
		if tc.acceptEncoding != "" {
			req.Header.Set("Accept-Encoding", tc.acceptEncoding)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		gotGzip := rec.Header().Get("Content-Encoding") == "gzip"
		c.Equal(tc.wantGzip, gotGzip, "Accept-Encoding: %q", tc.acceptEncoding)
		c.Equal("Accept-Encoding", rec.Header().Get("Vary"), "Accept-Encoding: %q", tc.acceptEncoding)
		if !tc.wantGzip {
			c.Equal("body", rec.Body.String(), "Accept-Encoding: %q must pass the body through uncompressed",
				tc.acceptEncoding)
		}
	}
}

// TestGZipWrapLeavesEmptyBodyUncompressed verifies that a response without a body is not advertised as gzip and does
// not emit an (~20-byte) empty gzip stream, whether or not the handler sets a status, and that a Content-Length the
// handler set is kept.
func TestGZipWrapLeavesEmptyBodyUncompressed(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		contentLength string // Set by the handler when non-empty.
		status        int    // Zero means the handler never calls WriteHeader.
	}{
		{status: http.StatusOK},
		{status: http.StatusOK, contentLength: "0"},
		{status: http.StatusNoContent},
		{status: http.StatusNoContent, contentLength: "0"},
		{status: http.StatusNotModified},
		{},
	} {
		handler := xhttp.GZipWrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if tc.contentLength != "" {
				w.Header().Set("Content-Length", tc.contentLength)
			}
			if tc.status != 0 {
				w.WriteHeader(tc.status)
			}
		}))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, gzipAcceptingRequest())
		if tc.status != 0 {
			c.Equal(tc.status, rec.Code)
		}
		c.Equal("", rec.Header().Get("Content-Encoding"), "status %d, Content-Length %q", tc.status, tc.contentLength)
		if tc.contentLength != "" {
			c.Equal(tc.contentLength, rec.Header().Get("Content-Length"), "status %d", tc.status)
		}
		c.Equal(0, rec.Body.Len(), "status %d, Content-Length %q", tc.status, tc.contentLength)
	}
}

// TestGZipWrapEmptyBodyServerSetsContentLength drives the wrapper through a real server to verify that an empty-body
// response is sent with Content-Length: 0 and no Content-Encoding, rather than as a chunked gzip stream.
func TestGZipWrapEmptyBodyServerSetsContentLength(t *testing.T) {
	c := check.New(t)
	server := httptest.NewServer(xhttp.GZipWrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})))
	defer server.Close()
	req, err := http.NewRequest(http.MethodGet, server.URL, http.NoBody)
	c.NoError(err)
	req.Header.Set("Accept-Encoding", "gzip") // Set manually so the transport will not transparently decompress.
	resp, err := http.DefaultClient.Do(req)
	c.NoError(err)
	defer func() { c.NoError(resp.Body.Close()) }()
	body, err := io.ReadAll(resp.Body)
	c.NoError(err)
	c.Equal(http.StatusOK, resp.StatusCode)
	c.Equal("", resp.Header.Get("Content-Encoding"), "empty body must not be advertised as gzip")
	c.Equal(int64(0), resp.ContentLength, "empty body must be sent with Content-Length: 0")
	c.Equal(0, len(body), "empty body must not be sent as a gzip stream")
}

// TestGZipWrapServerSendsPrefixedTrailers drives the wrapper through a real server to verify that a trailer the handler
// sets with http.TrailerPrefix after writing the body is sent, even though the body compresses to less than net/http
// buffers before it commits to chunked encoding, which trailers require.
func TestGZipWrapServerSendsPrefixedTrailers(t *testing.T) {
	c := check.New(t)
	content := "<html><body>" + strings.Repeat("hello ", 1000) + "</body></html>"
	server := httptest.NewServer(xhttp.GZipWrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, content) //nolint:errcheck // A failure shows up as a missing body
		w.Header().Set(http.TrailerPrefix+"X-Sum", "abc")
	})))
	defer server.Close()
	req, err := http.NewRequest(http.MethodGet, server.URL, http.NoBody)
	c.NoError(err)
	req.Header.Set("Accept-Encoding", "gzip") // Set manually so the transport will not transparently decompress.
	resp, err := http.DefaultClient.Do(req)
	c.NoError(err)
	defer func() { c.NoError(resp.Body.Close()) }()
	gr, err := gzip.NewReader(resp.Body)
	c.NoError(err)
	data, err := io.ReadAll(gr)
	c.NoError(err)
	c.Equal(content, string(data))
	_, err = io.Copy(io.Discard, resp.Body) // Trailers are only available once the body has been read to EOF.
	c.NoError(err)
	c.Equal("abc", resp.Trailer.Get("X-Sum"))
}

// TestGZipWrapHeadMatchesGet verifies that a HEAD response, whose handler writes no body, gets the same status,
// Content-Encoding and Content-Length as the GET response for the same resource, whether the handler sets the status
// explicitly, leaves it as an implicit 200, or panics before writing anything, leaving the server's panic recovery to
// send a 500.
func TestGZipWrapHeadMatchesGet(t *testing.T) {
	c := check.New(t)
	for _, size := range []int{0, 10000} {
		content := bytes.Repeat([]byte("a"), size)
		for _, tc := range []struct {
			handler    http.HandlerFunc
			name       string
			wantStatus int
		}{
			{
				name:       "ServeContent",
				wantStatus: http.StatusOK,
				handler: func(w http.ResponseWriter, req *http.Request) {
					http.ServeContent(w, req, "data.txt", time.Time{}, bytes.NewReader(content))
				},
			},
			{
				name:       "implicit status",
				wantStatus: http.StatusOK,
				handler: func(w http.ResponseWriter, req *http.Request) {
					w.Header().Set("Content-Length", strconv.Itoa(len(content)))
					if req.Method != http.MethodHead {
						_, err := w.Write(content)
						c.NoError(err)
					}
				},
			},
			{
				name:       "panic",
				wantStatus: http.StatusInternalServerError,
				handler:    func(http.ResponseWriter, *http.Request) { panic("boom") },
			},
		} {
			var log bytes.Buffer
			s := newTestServer(c, &log, xhttp.GZipWrap(tc.handler).ServeHTTP)
			headers := make(map[string]http.Header)
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				req := httptest.NewRequest(method, "/", http.NoBody)
				req.Header.Set("Accept-Encoding", "gzip")
				rec := httptest.NewRecorder()
				s.ServeHTTP(rec, req)
				c.Equal(tc.wantStatus, rec.Code, "%s, %s, size %d", tc.name, method, size)
				headers[method] = rec.Header()
			}
			for _, key := range []string{"Content-Encoding", "Content-Length"} {
				c.Equal(headers[http.MethodGet].Get(key), headers[http.MethodHead].Get(key), "%s, %s, size %d", tc.name,
					key, size)
			}
		}
	}
}

// TestGZipWrapRejectsBodyForStatusWithoutBody verifies that, as with net/http, Write returns http.ErrBodyNotAllowed to
// the handler when the status cannot carry a body, rather than accepting the bytes and failing when the handler
// returns, which would be logged as an error.
func TestGZipWrapRejectsBodyForStatusWithoutBody(t *testing.T) {
	c := check.New(t)
	for _, status := range []int{http.StatusSwitchingProtocols, http.StatusNoContent, http.StatusNotModified} {
		var log bytes.Buffer
		var writeErr error
		s := newTestServer(c, &log, xhttp.GZipWrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, writeErr = io.WriteString(w, "body")
		})).ServeHTTP)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, gzipAcceptingRequest())
		c.Equal(status, rec.Code)
		c.True(errors.Is(writeErr, http.ErrBodyNotAllowed), "status %d: Write returned %v", status, writeErr)
		c.False(strings.Contains(log.String(), "level=ERROR"), "status %d, log: %s", status, log.String())
	}
}

// TestGZipWrapLeadingEmptyWriteStillCompresses verifies that a leading zero-length write does not disable compression:
// a subsequent non-empty write is still gzip-compressed.
func TestGZipWrapLeadingEmptyWriteStillCompresses(t *testing.T) {
	c := check.New(t)
	handler := xhttp.GZipWrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n, err := w.Write(nil)
		c.NoError(err)
		c.Equal(0, n)
		_, err = io.WriteString(w, "hello after empty")
		c.NoError(err)
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, gzipAcceptingRequest())
	c.Equal("gzip", rec.Header().Get("Content-Encoding"))
	gr, err := gzip.NewReader(rec.Body)
	c.NoError(err)
	data, err := io.ReadAll(gr)
	c.NoError(err)
	c.NoError(gr.Close())
	c.Equal("hello after empty", string(data))
}

// TestGZipWrapInterimResponse verifies that a 1xx interim response is forwarded without committing the gzip decision,
// so a body-bearing final status that follows is still compressed, and that one arriving after the final status is
// dropped, as net/http drops it. A recordingWriter is used because httptest's recorder does not model a real server's
// interim-response handling (it commits the first status code it sees).
func TestGZipWrapInterimResponse(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		statuses []int // Passed to WriteHeader by the handler, in order, before it writes the body.
		want     []int // Passed on to the underlying writer.
	}{
		{statuses: []int{http.StatusEarlyHints, http.StatusOK}, want: []int{http.StatusEarlyHints, http.StatusOK}},
		{statuses: []int{http.StatusOK, http.StatusEarlyHints}, want: []int{http.StatusOK}},
	} {
		handler := xhttp.GZipWrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			for _, status := range tc.statuses {
				w.WriteHeader(status)
			}
			_, err := io.WriteString(w, "after interim")
			c.NoError(err)
		}))
		rw := &recordingWriter{}
		handler.ServeHTTP(rw, gzipAcceptingRequest())
		c.Equal(tc.want, rw.writeHeaders, "statuses %v", tc.statuses)
		c.Equal("gzip", rw.Header().Get("Content-Encoding"))
		gr, err := gzip.NewReader(&rw.body)
		c.NoError(err)
		data, err := io.ReadAll(gr)
		c.NoError(err)
		c.NoError(gr.Close())
		c.Equal("after interim", string(data))
	}
}

// TestGZipWrapPanicsOnInvalidStatus verifies that, as in net/http, WriteHeader panics at the call when given an invalid
// status code, rather than recording it and leaving net/http to panic once the handler has gone on running.
func TestGZipWrapPanicsOnInvalidStatus(t *testing.T) {
	c := check.New(t)
	reached := false
	handler := xhttp.GZipWrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(0)
		reached = true
	}))
	c.Panics(func() { handler.ServeHTTP(httptest.NewRecorder(), gzipAcceptingRequest()) })
	c.False(reached, "the handler must not run past an invalid WriteHeader call")
}

// TestGZipWrapFlush verifies that the wrapped writer exposes http.Flusher and that a flush both pushes the buffered
// compressed data out and propagates to the underlying writer, which is what lets Server-Sent Events reach the client.
func TestGZipWrapFlush(t *testing.T) {
	c := check.New(t)
	ran := false
	handler := xhttp.GZipWrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		ran = true
		f, ok := w.(http.Flusher)
		c.True(ok, "wrapped ResponseWriter must implement http.Flusher")
		_, err := io.WriteString(w, "stream me")
		c.NoError(err)
		if ok {
			f.Flush()
		}
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, gzipAcceptingRequest())
	c.True(ran)
	c.True(rec.Flushed, "flush must propagate to the underlying http.Flusher")
	gr, err := gzip.NewReader(rec.Body)
	c.NoError(err)
	data, err := io.ReadAll(gr)
	c.NoError(err)
	c.NoError(gr.Close())
	c.Equal("stream me", string(data))
}

// TestGZipWrapFlushReportsErrors verifies that http.ResponseController.Flush reports a failure to send the response or
// to flush the underlying writer, and that the underlying writer cannot flush at all, rather than returning nil.
func TestGZipWrapFlushReportsErrors(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		underlying http.ResponseWriter
		name       string
	}{
		{name: "write fails", underlying: &failingWriter{}},
		{name: "flush fails", underlying: &flushFailingWriter{ResponseRecorder: httptest.NewRecorder()}},
		{name: "flush unsupported", underlying: &plainWriter{}},
	} {
		var flushErr error
		handler := xhttp.GZipWrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, err := io.WriteString(w, "stream me")
			c.NoError(err)
			flushErr = http.NewResponseController(w).Flush()
		}))
		// A done request keeps the wrapper from logging the failure to finish the gzip stream.
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		handler.ServeHTTP(tc.underlying, gzipAcceptingRequest().WithContext(ctx))
		c.HasError(flushErr, tc.name)
	}
}

// TestGZipWrapLogsCloseFailureUnlessRequestDone verifies that a failure to finish the gzip stream is logged as an
// error, except once the request's context is done, as it is when the client has disconnected.
func TestGZipWrapLogsCloseFailureUnlessRequestDone(t *testing.T) {
	c := check.New(t)
	for _, requestDone := range []bool{false, true} {
		var log bytes.Buffer
		s := newTestServer(c, &log, xhttp.GZipWrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, "body") //nolint:errcheck // The failure is reported by the close in finish
		})).ServeHTTP)
		ctx, cancel := context.WithCancel(context.Background())
		if requestDone {
			cancel()
		}
		s.ServeHTTP(&failingWriter{}, gzipAcceptingRequest().WithContext(ctx))
		cancel()
		c.Equal(!requestDone, strings.Contains(log.String(), "level=ERROR"), "request done: %v, log: %s",
			requestDone, log.String())
	}
}

// TestGZipWrapFlushUnsupportedUnderlying ensures Flush is a safe no-op when the underlying writer is not a Flusher.
func TestGZipWrapFlushUnsupportedUnderlying(t *testing.T) {
	c := check.New(t)
	ran := false
	handler := xhttp.GZipWrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		ran = true
		f, ok := w.(http.Flusher)
		c.True(ok)
		if ok {
			f.Flush() // Must not panic even though the underlying writer cannot flush.
		}
	}))
	handler.ServeHTTP(&plainWriter{}, gzipAcceptingRequest())
	c.True(ran)
}

// TestGZipWrapHijack verifies that a hijack is delegated to the underlying http.Hijacker, that a status and body the
// handler wrote first are passed on before the hijack, as net/http sends a status before handing over the connection,
// and that nothing is sent on the hijacked connection afterward.
func TestGZipWrapHijack(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		method     string
		body       string // Written by the handler before hijacking.
		status     int    // Recorded by the handler before hijacking when non-zero.
		wantStatus int    // Sent before the hijack; zero for none.
	}{
		{method: http.MethodGet},
		{method: http.MethodGet, status: http.StatusOK, wantStatus: http.StatusOK},
		{method: http.MethodGet, body: "held back", wantStatus: http.StatusOK},
		// Long enough to begin the gzip stream before the hijack.
		{method: http.MethodGet, body: strings.Repeat("a", 1000), wantStatus: http.StatusOK},
		{method: http.MethodHead},
	} {
		ran := false
		handler := xhttp.GZipWrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			ran = true
			if tc.status != 0 {
				w.WriteHeader(tc.status)
			}
			if tc.body != "" {
				_, err := io.WriteString(w, tc.body)
				c.NoError(err)
			}
			h, ok := w.(http.Hijacker)
			c.True(ok, "wrapped ResponseWriter must implement http.Hijacker")
			if ok {
				_, _, err := h.Hijack()
				c.NoError(err)
			}
		}))
		rec := &hijackWriter{ResponseRecorder: httptest.NewRecorder()}
		req := httptest.NewRequest(tc.method, "/", http.NoBody)
		req.Header.Set("Accept-Encoding", "gzip")
		handler.ServeHTTP(rec, req)
		c.True(ran)
		c.True(rec.hijacked, "hijack must delegate to the underlying http.Hijacker")
		c.Equal(tc.wantStatus, rec.status, "%s, status %d, %d body bytes", tc.method, tc.status, len(tc.body))
		c.False(rec.sentAfterHijack, "%s, status %d, %d body bytes", tc.method, tc.status, len(tc.body))
		body := rec.Body.Bytes()
		if rec.Header().Get("Content-Encoding") == "gzip" {
			// The gzip stream cannot be ended once the connection is hijacked, so read only the bytes written.
			gr, err := gzip.NewReader(rec.Body)
			c.NoError(err)
			body = make([]byte, len(tc.body))
			_, err = io.ReadFull(gr, body)
			c.NoError(err)
		}
		c.Equal(tc.body, string(body), "%s, status %d, %d body bytes", tc.method, tc.status, len(tc.body))
	}
}

func TestGZipWrapHijackUnsupportedUnderlying(t *testing.T) {
	c := check.New(t)
	ran := false
	handler := xhttp.GZipWrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		ran = true
		h, ok := w.(http.Hijacker)
		c.True(ok)
		if ok {
			_, _, err := h.Hijack()
			c.HasError(err)
		}
	}))
	handler.ServeHTTP(&plainWriter{}, gzipAcceptingRequest())
	c.True(ran)
}

func TestGZipWrapPush(t *testing.T) {
	c := check.New(t)
	ran := false
	handler := xhttp.GZipWrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		ran = true
		p, ok := w.(http.Pusher)
		c.True(ok, "wrapped ResponseWriter must implement http.Pusher")
		if ok {
			c.NoError(p.Push("/style.css", nil))
		}
	}))
	rec := &pushWriter{ResponseRecorder: httptest.NewRecorder()}
	handler.ServeHTTP(rec, gzipAcceptingRequest())
	c.True(ran)
	c.Equal("/style.css", rec.pushed)
}

func TestGZipWrapPushUnsupportedUnderlying(t *testing.T) {
	c := check.New(t)
	ran := false
	handler := xhttp.GZipWrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		ran = true
		p, ok := w.(http.Pusher)
		c.True(ok)
		if ok {
			c.HasError(p.Push("/style.css", nil))
		}
	}))
	handler.ServeHTTP(&plainWriter{}, gzipAcceptingRequest())
	c.True(ran)
}
