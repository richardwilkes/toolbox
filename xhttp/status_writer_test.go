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
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/richardwilkes/toolbox/v3/check"
	"github.com/richardwilkes/toolbox/v3/xhttp"
)

// TestStatusWriterUnwrapReachesDeadlines verifies that http.ResponseController can reach the underlying writer's
// deadline methods through the StatusWriter, which it can only do if StatusWriter implements Unwrap.
func TestStatusWriterUnwrapReachesDeadlines(t *testing.T) {
	c := check.New(t)
	underlying := &deadlineWriter{ResponseWriter: httptest.NewRecorder()}
	sw := xhttp.NewStatusWriter(underlying, httptest.NewRequest(http.MethodGet, "/", http.NoBody))

	rc := http.NewResponseController(sw)
	deadline := time.Now().Add(time.Minute)
	c.NoError(rc.SetReadDeadline(deadline))
	c.NoError(rc.SetWriteDeadline(deadline))
	c.Equal(deadline, underlying.readDeadline)
	c.Equal(deadline, underlying.writeDeadline)
}

// TestStatusWriterRecordsSentStatus verifies that Status and HeaderWritten describe the final status sent to the
// underlying writer: a 1xx interim response other than 101 Switching Protocols is not one, a Flush sends the implicit
// 200, a WriteHeader after the header has been sent changes nothing, and a hijack before a status is set is taken to
// send 101 only for a request asking to upgrade.
func TestStatusWriterRecordsSentStatus(t *testing.T) {
	c := check.New(t)
	hijack := func(w http.ResponseWriter) {
		_, _, err := http.NewResponseController(w).Hijack()
		c.NoError(err)
	}
	for _, tc := range []struct {
		do                func(w http.ResponseWriter)
		name              string
		wantStatus        int
		upgrade           bool
		wantHeaderWritten bool
	}{
		{
			name: "interim then body",
			do: func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusEarlyHints)
				_, _ = io.WriteString(w, "body") //nolint:errcheck // Can't fail for test
			},
			wantStatus:        http.StatusOK,
			wantHeaderWritten: true,
		},
		{
			name:       "interim only",
			do:         func(w http.ResponseWriter) { w.WriteHeader(http.StatusEarlyHints) },
			wantStatus: http.StatusOK,
		},
		{
			name:              "switching protocols",
			do:                func(w http.ResponseWriter) { w.WriteHeader(http.StatusSwitchingProtocols) },
			wantStatus:        http.StatusSwitchingProtocols,
			wantHeaderWritten: true,
		},
		{
			name: "flush",
			do: func(w http.ResponseWriter) {
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
			},
			wantStatus:        http.StatusOK,
			wantHeaderWritten: true,
		},
		{
			name: "status after body",
			do: func(w http.ResponseWriter) {
				_, _ = io.WriteString(w, "partial") //nolint:errcheck // Can't fail for test
				w.WriteHeader(http.StatusInternalServerError)
			},
			wantStatus:        http.StatusOK,
			wantHeaderWritten: true,
		},
		{
			name:              "hijacked upgrade",
			do:                hijack,
			upgrade:           true,
			wantStatus:        http.StatusSwitchingProtocols,
			wantHeaderWritten: true,
		},
		{
			name:              "hijacked without upgrade",
			do:                hijack,
			wantStatus:        http.StatusOK,
			wantHeaderWritten: true,
		},
		{
			name: "hijacked upgrade after status",
			do: func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusBadRequest)
				hijack(w)
			},
			upgrade:           true,
			wantStatus:        http.StatusBadRequest,
			wantHeaderWritten: true,
		},
	} {
		req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
		if tc.upgrade {
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", "websocket")
		}
		sw := xhttp.NewStatusWriter(&hijackWriter{ResponseRecorder: httptest.NewRecorder()}, req)
		tc.do(sw)
		c.Equal(tc.wantStatus, sw.Status(), tc.name)
		c.Equal(tc.wantHeaderWritten, sw.HeaderWritten(), tc.name)
	}
}

// TestStatusWriterHeadKeepsDerivedHeaders verifies that under xhttp.Server, the response to a HEAD request gets the
// Content-Type and Content-Length that net/http derives from the body the handler writes, as the GET response does.
func TestStatusWriterHeadKeepsDerivedHeaders(t *testing.T) {
	c := check.New(t)
	var log bytes.Buffer
	server := httptest.NewServer(newTestServer(c, &log, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "<html><body>hello</body></html>") //nolint:errcheck // Can't fail for test
	}))
	defer server.Close()
	headers := make(map[string]http.Header)
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req, err := http.NewRequest(method, server.URL, http.NoBody)
		c.NoError(err)
		resp, err := http.DefaultClient.Do(req)
		c.NoError(err)
		_, err = io.Copy(io.Discard, resp.Body)
		c.NoError(err)
		c.NoError(resp.Body.Close())
		headers[method] = resp.Header
	}
	for _, key := range []string{"Content-Type", "Content-Length"} {
		c.NotEqual("", headers[http.MethodGet].Get(key), key)
		c.Equal(headers[http.MethodGet].Get(key), headers[http.MethodHead].Get(key), key)
	}
}

// TestStatusWriterFlushReportsErrors verifies that under xhttp.Server, http.ResponseController.Flush reports a failure
// to flush, with or without GZipWrap, and that the underlying writer cannot flush at all, rather than returning nil.
func TestStatusWriterFlushReportsErrors(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		underlying http.ResponseWriter
		name       string
		gzip       bool
	}{
		{name: "flush fails", underlying: &flushFailingWriter{ResponseRecorder: httptest.NewRecorder()}},
		{name: "flush unsupported", underlying: &plainWriter{}},
		{name: "gzip flush fails", underlying: &flushFailingWriter{ResponseRecorder: httptest.NewRecorder()}, gzip: true},
	} {
		var flushErr error
		var handler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			flushErr = http.NewResponseController(w).Flush()
		})
		if tc.gzip {
			handler = xhttp.GZipWrap(handler)
		}
		var log bytes.Buffer
		newTestServer(c, &log, handler.ServeHTTP).ServeHTTP(tc.underlying, gzipAcceptingRequest())
		c.HasError(flushErr, tc.name)
	}
}
