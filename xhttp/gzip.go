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

	"github.com/richardwilkes/toolbox/v3/errs"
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

// GZipWrap wraps the handler, compressing responses with gzip for requests whose Accept-Encoding accepts it. Every
// response gets Vary: Accept-Encoding, and a compressed response's strong ETag is made weak, as it no longer identifies
// the bytes sent.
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

// acceptsGzip reports whether the Accept-Encoding header value accepts gzip, parsing codings and q-values per RFC 7231,
// so "gzip;q=0" refuses it. Only a whole "gzip" coding, matched case-insensitively, names it; if none does, an "x-gzip"
// coding, which RFC 9110 makes equivalent, decides; if neither appears, a "*" with a non-zero q-value accepts it.
func acceptsGzip(acceptEncoding string) bool {
	gzipQ := -1.0  // q-value of an explicit "gzip" coding, or -1 if absent
	xGzipQ := -1.0 // q-value of an "x-gzip" coding, or -1 if absent
	starQ := -1.0  // q-value of a "*" wildcard coding, or -1 if absent
	for part := range strings.SplitSeq(acceptEncoding, ",") {
		switch coding, q := parseCoding(part); coding {
		case "gzip":
			gzipQ = q
		case "x-gzip":
			xGzipQ = q
		case "*":
			starQ = q
		}
	}
	for _, q := range []float64{gzipQ, xGzipQ} {
		if q >= 0 {
			return q > 0
		}
	}
	return starQ > 0
}

// parseCoding parses an Accept-Encoding element into its lowercased coding and q-value, which is 1 if no valid q
// parameter is present.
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
			// Nothing to sniff or compress, so commit now and let the underlying writer return http.ErrBodyNotAllowed.
			if err := w.commit(false); err != nil {
				return 0, err
			}
			return w.write(data)
		}
		// Defer the commit, and with it the choice to compress, until sniffLen bytes arrive, so an empty body keeps its
		// Content-Length instead of becoming an empty gzip stream, and a missing Content-Type is sniffed from as much
		// of the body as net/http would use.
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

// WriteHeader implements http.ResponseWriter. As net/http does, it records the final status with a snapshot of the
// header, ignores later calls, and panics on an invalid code. The status and header are forwarded on commit (once
// sniffLen body bytes are written, on a Write when the status allows no body, or on a Flush, a Hijack, or the handler's
// return), so whether to compress can be decided once it is known whether there is a body.
func (w *gzipResponseWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	if status < 100 || status > 999 {
		panic(fmt.Sprintf("invalid WriteHeader code %v", status))
	}
	// A 1xx other than 101 Switching Protocols, which net/http treats as final, is interim, so forward it and wait for
	// the final status.
	if status >= http.StatusContinue && status < http.StatusOK && status != http.StatusSwitchingProtocols {
		w.w.WriteHeader(status)
		return
	}
	w.wroteHeader = true
	w.status = status
	w.header = w.w.Header().Clone()
}

// commit forwards the recorded status and header to the underlying writer, once, then writes the held-back body. If
// useGzip is true, it installs gzip unless the status allows no body, the status is 206 Partial Content, whose range
// addresses the uncompressed body, or the handler set a Content-Encoding. Installing gzip sniffs a missing Content-Type
// from the held-back body, drops Content-Length and Accept-Ranges, which describe the uncompressed body, and weakens a
// strong ETag, so If-Range requests and caches cannot mix compressed and uncompressed ranges. As in net/http, the
// header sent is the one recorded at WriteHeader; changes the handler made since are put back into the header map
// afterward, so trailers set in the meantime are still sent.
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
		// net/http does not sniff once Content-Encoding is set, and sniffing compressed bytes would be wrong anyway. As
		// in net/http, a nil Content-Type value or a Transfer-Encoding turns sniffing off.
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
// recorded status not yet committed and closes the gzip writer, if any, flushing the response if it has
// http.TrailerPrefix trailers. A failure to send the rest of the response is logged unless the request's context is
// done, as it is once the client has disconnected.
func (w *gzipResponseWriter) finish(req *http.Request, handlerReturned bool) {
	if handlerReturned && !w.wroteHeader && req.Method == http.MethodHead {
		// Give a HEAD response left with an implicit 200 the headers an explicit 200 would get. After a panic, the
		// status is left for a panic recovery further up to send.
		w.WriteHeader(http.StatusOK)
	}
	var err error
	if w.wroteHeader && !w.committed {
		switch {
		case len(w.buf) != 0:
			err = w.commit(true)
		case req.Method == http.MethodHead && w.header.Get("Content-Length") != "0":
			// A HEAD response must advertise the encoding the GET response would have, so install gzip for its headers,
			// then drop the writer so no gzip stream is sent.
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
			// Compressed output can be too small for net/http to have started the body, and one it starts only once the
			// handler returns gets a Content-Length, ruling out trailers, so flush to force chunking.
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

// Flush implements http.Flusher. A flush signals a streaming body, so it commits the response, compressed if allowed,
// then flushes the gzip stream and the underlying writer so data such as Server-Sent Events reaches the client.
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

// Hijack implements http.Hijacker. As net/http sends a status set before a hijack, it first forwards the recorded
// status with any held-back body, uncompressed, and flushes the gzip stream. Once hijacked, the response counts as
// committed, so nothing more is sent.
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

// Unwrap returns the wrapped http.ResponseWriter, so http.ResponseController can reach the methods this writer lacks,
// such as the deadline setters and EnableFullDuplex.
func (w *gzipResponseWriter) Unwrap() http.ResponseWriter {
	return w.w
}
