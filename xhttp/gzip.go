// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xhttp

import (
	"bufio"
	"compress/gzip"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/richardwilkes/toolbox/v2/errs"
)

// sniffLen is the number of leading body bytes http.DetectContentType examines.
const sniffLen = 512

var (
	_ http.ResponseWriter                       = &gzipResponseWriter{}
	_ http.Flusher                              = &gzipResponseWriter{}
	_ interface{ FlushError() error }           = &gzipResponseWriter{}
	_ http.Hijacker                             = &gzipResponseWriter{}
	_ http.Pusher                               = &gzipResponseWriter{}
	_ interface{ Unwrap() http.ResponseWriter } = &gzipResponseWriter{}
)

type gzipResponseWriter struct {
	w           http.ResponseWriter
	gw          *gzip.Writer
	header      http.Header // The header as it was when the final status was recorded.
	buf         []byte
	status      int
	wroteHeader bool
	committed   bool
}

// GZipWrap wraps the given handler, providing automatic gzip compression when requests advertise that they accept the
// gzip encoding. Every response gets Vary: Accept-Encoding, since whether it is compressed depends on that header. A
// compressed response's strong ETag is made weak, since it no longer identifies the bytes sent.
func GZipWrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Add("Vary", "Accept-Encoding")
		if !acceptsGzip(req.Header.Get("Accept-Encoding")) {
			next.ServeHTTP(w, req)
			return
		}
		gw := &gzipResponseWriter{w: w}
		returned := false
		defer func() { gw.finish(req, returned) }()
		next.ServeHTTP(gw, req)
		returned = true
	})
}

// acceptsGzip reports whether the Accept-Encoding header value accepts the gzip encoding. Codings and their optional
// q-values are parsed per RFC 7231, so an explicit refusal ("gzip;q=0") is honored and gzip only matches as a whole
// coding (not as a substring of, e.g., "x-gzip"). When gzip is not named, a wildcard ("*") with a non-zero q-value
// also accepts it.
func acceptsGzip(acceptEncoding string) bool {
	gzipQ := -1.0 // q-value of an explicit "gzip" coding, or -1 if absent
	starQ := -1.0 // q-value of a "*" wildcard coding, or -1 if absent
	for part := range strings.SplitSeq(acceptEncoding, ",") {
		switch coding, q := parseCoding(part); coding {
		case "gzip":
			gzipQ = q
		case "*":
			starQ = q
		}
	}
	if gzipQ >= 0 {
		return gzipQ > 0
	}
	return starQ > 0
}

// parseCoding parses a single Accept-Encoding element into its lowercased coding name and q-value (defaulting to 1.0
// per RFC 7231 when no valid q parameter is present).
func parseCoding(part string) (coding string, q float64) {
	segments := strings.Split(part, ";")
	coding = strings.ToLower(strings.TrimSpace(segments[0]))
	q = 1
	for _, seg := range segments[1:] {
		if value, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(seg)), "q="); ok {
			if parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil {
				q = parsed
			}
		}
	}
	return coding, q
}

// Header implements http.ResponseWriter.
func (w *gzipResponseWriter) Header() http.Header {
	return w.w.Header()
}

// Write implements http.ResponseWriter.
func (w *gzipResponseWriter) Write(data []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if !w.committed {
		if !w.bodyAllowed() {
			// Nothing to sniff or compress, so commit now and let the underlying writer reject the body with
			// http.ErrBodyNotAllowed, as the caller expects.
			if err := w.commit(false); err != nil {
				return 0, err
			}
			return w.write(data)
		}
		// Hold back the start of the body, deferring the commit (and the compress-or-not decision), until sniffLen bytes
		// arrive, so an empty-body response keeps its Content-Length instead of gaining a gzip header and an empty gzip
		// stream, and the Content-Type is sniffed from as much of the body as net/http would use.
		n := min(len(data), sniffLen-len(w.buf))
		w.buf = append(w.buf, data[:n]...)
		if len(w.buf) < sniffLen {
			return n, nil
		}
		if err := w.commit(true); err != nil {
			return 0, err
		}
		m, err := w.write(data[n:])
		return n + m, err
	}
	return w.write(data)
}

func (w *gzipResponseWriter) write(data []byte) (int, error) {
	if w.gw != nil {
		return w.gw.Write(data)
	}
	return w.w.Write(data)
}

// WriteHeader implements http.ResponseWriter. It records the final status and a snapshot of the header, which is what
// net/http would send, but defers forwarding them to the underlying writer until the response is committed (once
// sniffLen bytes of body are written, on any Write when the status cannot carry a body, on a Flush, or when the handler
// returns), so the compress-or-not decision can be made once it is known whether the response carries a body. As in
// net/http, calls after the final status has been recorded are ignored, and an invalid status code panics at the call.
func (w *gzipResponseWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	if status < 100 || status > 999 {
		panic(fmt.Sprintf("invalid WriteHeader code %v", status))
	}
	// 1xx responses other than 101 Switching Protocols, which net/http treats as final, are interim; the final status
	// arrives in a later call, so forward them without committing.
	if status >= http.StatusContinue && status < http.StatusOK && status != http.StatusSwitchingProtocols {
		w.w.WriteHeader(status)
		return
	}
	w.wroteHeader = true
	w.status = status
	w.header = w.w.Header().Clone()
}

// commit forwards the recorded status and headers to the underlying writer exactly once, then writes the held-back
// start of the body. When useGzip is true, gzip is installed unless the response cannot carry a body (101 Switching
// Protocols, 204 No Content, 304 Not Modified), is a byte range (206 Partial Content), which addresses the uncompressed
// body, or has already been encoded by the handler (an existing Content-Encoding), since overwriting that or
// double-encoding the bytes would corrupt the content. Installing gzip drops the handler's Content-Length and
// Accept-Ranges, which describe the uncompressed body, weakens a strong ETag, which identifies the uncompressed bytes,
// so If-Range requests and caches cannot mix compressed and uncompressed ranges, and sniffs a missing Content-Type from
// the held-back body. As in net/http, the headers forwarded are those recorded at WriteHeader; changes the handler made
// since are put back into the header map afterward, so trailer values set in the meantime are still sent.
func (w *gzipResponseWriter) commit(useGzip bool) error {
	if w.committed {
		return nil
	}
	w.committed = true
	header := w.w.Header()
	later := maps.Clone(header)
	clear(header)
	maps.Copy(header, w.header)
	if useGzip && w.bodyAllowed() && w.status != http.StatusPartialContent && header.Get("Content-Encoding") == "" {
		// net/http skips its automatic Content-Type sniffing once Content-Encoding is set (Go issue #31753), and
		// sniffing compressed bytes would be wrong anyway, so sniff the uncompressed body here. As in net/http, a
		// Content-Type key with a nil value or a Transfer-Encoding turns sniffing off.
		_, haveType := header["Content-Type"]
		if len(w.buf) != 0 && !haveType && header.Get("Transfer-Encoding") == "" {
			header.Set("Content-Type", http.DetectContentType(w.buf))
		}
		header.Set("Content-Encoding", "gzip")
		header.Del("Content-Length")
		header.Del("Accept-Ranges")
		if etag := header.Get("ETag"); strings.HasPrefix(etag, `"`) {
			header.Set("ETag", "W/"+etag)
		}
		w.gw = gzip.NewWriter(w.w)
	}
	w.w.WriteHeader(w.status)
	for k, v := range later {
		if old, ok := w.header[k]; !ok || !slices.Equal(v, old) {
			header[k] = v
		}
	}
	for k := range w.header {
		if _, ok := later[k]; !ok {
			delete(header, k)
		}
	}
	if len(w.buf) == 0 {
		return nil
	}
	_, err := w.write(w.buf)
	w.buf = nil
	return err
}

// bodyAllowed reports whether the recorded status permits a response body.
func (w *gzipResponseWriter) bodyAllowed() bool {
	return w.status != http.StatusSwitchingProtocols && w.status != http.StatusNoContent &&
		w.status != http.StatusNotModified
}

// finish runs after the wrapped handler returns or panics; handlerReturned is false in the latter case. It commits a
// response that has not been committed yet and closes the gzip writer if one was installed, flushing the response if
// it has http.TrailerPrefix trailers. A failure to send the rest of the response is logged unless the request's context
// is done, as it is once the client has disconnected.
func (w *gzipResponseWriter) finish(req *http.Request, handlerReturned bool) {
	if handlerReturned && !w.wroteHeader && req.Method == http.MethodHead {
		// Give a HEAD response left with an implicit 200 the same headers as one with an explicit 200. After a panic
		// there is no implicit 200, so the status is left for a panic recovery further up to send.
		w.WriteHeader(http.StatusOK)
	}
	var err error
	if w.wroteHeader && !w.committed {
		switch {
		case len(w.buf) != 0:
			err = w.commit(true)
		case req.Method == http.MethodHead && w.header.Get("Content-Length") != "0":
			// A HEAD response carries no body but must advertise the same encoding as the GET response, so install gzip
			// for its headers, then drop the writer so no gzip stream is sent.
			err = w.commit(true)
			w.gw = nil
		default:
			// Leave an empty body uncompressed, so it keeps its Content-Length instead of gaining an empty gzip stream.
			err = w.commit(false)
		}
	}
	if w.gw != nil {
		if closeErr := w.gw.Close(); err == nil {
			err = closeErr
		}
		if err == nil && hasPrefixedTrailers(w.w.Header()) {
			// Compression can leave too little output for net/http to have started sending the body, and a body it only
			// starts once the handler returns gets a Content-Length, which cannot carry trailers. Flush now so chunked
			// encoding is used.
			if flushErr := http.NewResponseController(w.w).Flush(); !errors.Is(flushErr, http.ErrNotSupported) {
				err = flushErr
			}
		}
	}
	if err != nil && req.Context().Err() == nil {
		errs.LogTo(LoggerForRequest(req), err)
	}
}

// hasPrefixedTrailers reports whether the header holds a trailer set with http.TrailerPrefix.
func hasPrefixedTrailers(header http.Header) bool {
	for k := range header {
		if strings.HasPrefix(k, http.TrailerPrefix) {
			return true
		}
	}
	return false
}

// Flush implements http.Flusher. A flush signals a streaming body, so it commits the response (installing gzip
// compression) if that has not already happened, then flushes buffered compressed data and the underlying writer so
// streaming responses such as Server-Sent Events reach the client promptly.
func (w *gzipResponseWriter) Flush() {
	_ = w.FlushError() //nolint:errcheck // http.Flusher has no way to report it
}

// FlushError is Flush, returning the first failure, or http.ErrNotSupported if the underlying writer cannot flush. It
// is what http.ResponseController.Flush calls.
func (w *gzipResponseWriter) FlushError() error {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if !w.committed {
		if err := w.commit(true); err != nil {
			return err
		}
	}
	if w.gw != nil {
		if err := w.gw.Flush(); err != nil {
			return err
		}
	}
	return http.NewResponseController(w.w).Flush()
}

// Hijack implements http.Hijacker. Like net/http, which sends a status the handler has set before handing over the
// connection, it first passes on the recorded status with any held-back body (uncompressed) and flushes any compressed
// data. A hijacked response counts as committed, so nothing more is sent on the connection.
func (w *gzipResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := w.w.(http.Hijacker)
	if !ok {
		return nil, nil, http.ErrNotSupported
	}
	if w.wroteHeader {
		if err := w.commit(false); err != nil {
			return nil, nil, err
		}
	}
	if w.gw != nil {
		if err := w.gw.Flush(); err != nil {
			return nil, nil, err
		}
	}
	conn, rw, err := hijacker.Hijack()
	if err == nil {
		w.committed = true
		w.gw = nil
	}
	return conn, rw, err
}

// Push implements http.Pusher.
func (w *gzipResponseWriter) Push(target string, opts *http.PushOptions) error {
	if pusher, ok := w.w.(http.Pusher); ok {
		return pusher.Push(target, opts)
	}
	return http.ErrNotSupported
}

// Unwrap returns the wrapped http.ResponseWriter so that http.ResponseController can reach optional interfaces this
// writer does not implement itself, such as deadline control (SetReadDeadline/SetWriteDeadline) and EnableFullDuplex.
// Flush and FlushError are implemented here rather than delegated via Unwrap so the gzip stream is flushed too.
func (w *gzipResponseWriter) Unwrap() http.ResponseWriter {
	return w.w
}
