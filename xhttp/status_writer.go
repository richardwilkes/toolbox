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
	"errors"
	"net"
	"net/http"
)

var (
	_ http.ResponseWriter                       = &StatusWriter{}
	_ http.Flusher                              = &StatusWriter{}
	_ interface{ FlushError() error }           = &StatusWriter{}
	_ http.Hijacker                             = &StatusWriter{}
	_ http.Pusher                               = &StatusWriter{}
	_ interface{ Unwrap() http.ResponseWriter } = &StatusWriter{}
)

// StatusWriter wraps an http.ResponseWriter and provides methods to retrieve the status code and number of bytes
// written.
type StatusWriter struct {
	w           http.ResponseWriter
	status      int
	bytes       int
	headOp      bool
	upgrade     bool
	wroteHeader bool
}

// NewStatusWriter creates a new StatusWriter.
func NewStatusWriter(w http.ResponseWriter, req *http.Request) *StatusWriter {
	return &StatusWriter{
		w:       w,
		status:  http.StatusOK,
		headOp:  req.Method == http.MethodHead,
		upgrade: req.Header.Get("Upgrade") != "",
	}
}

// Status returns the final status sent, or http.StatusOK if none has been set. If the connection is hijacked before a
// status is set, the handler sends any status itself, so http.StatusSwitchingProtocols is assumed for a request with an
// Upgrade header, such as a WebSocket handshake.
func (w *StatusWriter) Status() int {
	return w.status
}

// BytesWritten returns the number of bytes written.
func (w *StatusWriter) BytesWritten() int {
	return w.bytes
}

// HeaderWritten reports whether the response header has been committed, by WriteHeader with a final status, a Write, a
// Flush the underlying writer supports, or a hijack. After that, net/http ignores (and logs) a WriteHeader, so panic
// recovery can use this to decide whether a status can still be set.
func (w *StatusWriter) HeaderWritten() bool {
	return w.wroteHeader
}

// Header implements http.ResponseWriter.
func (w *StatusWriter) Header() http.Header {
	return w.w.Header()
}

// Write implements http.ResponseWriter. For HEAD requests, the data is passed on, since net/http uses it to fill in
// headers such as Content-Type and Content-Length, but not counted, since no body is sent.
func (w *StatusWriter) Write(data []byte) (int, error) {
	w.wroteHeader = true // The first write commits the implicit 200 header on the underlying writer.
	n, err := w.w.Write(data)
	if !w.headOp {
		w.bytes += n
	}
	return n, err
}

// WriteHeader implements http.ResponseWriter. A 1xx interim status other than 101 Switching Protocols, which net/http
// treats as final, is passed on without being recorded, since the final status follows it. Once the header has been
// committed, a call changes nothing, as the underlying writer ignores it.
func (w *StatusWriter) WriteHeader(status int) {
	w.w.WriteHeader(status)
	if w.wroteHeader ||
		(status >= http.StatusContinue && status < http.StatusOK && status != http.StatusSwitchingProtocols) {
		return
	}
	w.wroteHeader = true
	w.status = status
}

// Flush implements http.Flusher.
func (w *StatusWriter) Flush() {
	_ = w.FlushError() //nolint:errcheck // http.Flusher has no way to report it
}

// FlushError is Flush, returning any failure, or http.ErrNotSupported if the underlying writer cannot flush. It is what
// http.ResponseController.Flush calls.
func (w *StatusWriter) FlushError() error {
	err := http.NewResponseController(w.w).Flush()
	if !errors.Is(err, http.ErrNotSupported) {
		w.wroteHeader = true // Flushing commits the implicit 200 header, as a Write does.
	}
	return err
}

// Hijack implements http.Hijacker. A successful hijack counts as committing the header, since no status can be sent
// afterward.
func (w *StatusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if hijacker, ok := w.w.(http.Hijacker); ok {
		conn, rw, err := hijacker.Hijack()
		if err == nil {
			if !w.wroteHeader && w.upgrade {
				w.status = http.StatusSwitchingProtocols
			}
			w.wroteHeader = true
		}
		return conn, rw, err
	}
	return nil, nil, http.ErrNotSupported
}

// Push implements http.Pusher.
func (w *StatusWriter) Push(target string, opts *http.PushOptions) error {
	if pusher, ok := w.w.(http.Pusher); ok {
		return pusher.Push(target, opts)
	}
	return http.ErrNotSupported
}

// Unwrap returns the wrapped http.ResponseWriter, so http.ResponseController can reach the methods StatusWriter lacks,
// such as the deadline setters and EnableFullDuplex.
func (w *StatusWriter) Unwrap() http.ResponseWriter {
	return w.w
}
