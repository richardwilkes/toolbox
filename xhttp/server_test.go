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
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/xhttp"
)

// recordingWriter is an http.ResponseWriter and http.Hijacker that records every status code passed to WriteHeader, so
// tests can detect a missing or superfluous WriteHeader call.
type recordingWriter struct {
	header       http.Header
	writeHeaders []int
	body         bytes.Buffer
}

func (r *recordingWriter) Header() http.Header {
	if r.header == nil {
		r.header = make(http.Header)
	}
	return r.header
}

func (r *recordingWriter) Write(data []byte) (int, error) { return r.body.Write(data) }

func (r *recordingWriter) WriteHeader(status int) { r.writeHeaders = append(r.writeHeaders, status) }

func (r *recordingWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) { return nil, nil, nil }

// newTestServer creates a server bound to the loopback interface, as listening on all interfaces makes the Windows
// firewall prompt for permission.
func newTestServer(c check.Checker, log *bytes.Buffer, handler http.HandlerFunc) *xhttp.Server {
	s, err := xhttp.NewServer(&xhttp.ServerConfig{
		Logger:  slog.New(slog.NewTextHandler(log, nil)),
		Host:    "127.0.0.1",
		Handler: handler,
	})
	c.NoError(err)
	return s
}

// TestServerPanicBeforeWriteRecordsStatus verifies that when a handler panics before writing anything, the recovery
// sends a 500 through the StatusWriter so both the client and the access log see status 500.
func TestServerPanicBeforeWriteRecordsStatus(t *testing.T) {
	c := check.New(t)
	var log bytes.Buffer
	s := newTestServer(c, &log, func(_ http.ResponseWriter, _ *http.Request) {
		panic("boom before write")
	})
	rec := &recordingWriter{}
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", http.NoBody))

	c.Equal([]int{http.StatusInternalServerError}, rec.writeHeaders)
	c.Contains(log.String(), "status=500")
}

// TestServerLogsUseMetadataLogger verifies that the access log line, and the line logging a handler's panic, use the
// request's Metadata logger, so attributes added to it, such as the user BasicAuthWrap adds, appear in them.
func TestServerLogsUseMetadataLogger(t *testing.T) {
	c := check.New(t)
	for _, panics := range []bool{false, true} {
		var log bytes.Buffer
		handler := xhttp.BasicAuthWrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			if panics {
				panic("boom")
			}
		}), func(user, _ string) ([]byte, bool) { return sha256Hasher("secret"), user == "alice" }, sha256Hasher, "realm")
		req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
		req.SetBasicAuth("alice", "secret")
		newTestServer(c, &log, handler.ServeHTTP).ServeHTTP(&recordingWriter{}, req)
		for line := range strings.Lines(log.String()) {
			c.Contains(line, "user=alice", "panics: %v", panics)
		}
	}
}

// serveCatchingPanic calls h.ServeHTTP, returning the value of any panic that escapes it.
func serveCatchingPanic(h http.Handler, w http.ResponseWriter, req *http.Request) (recovered any) {
	defer func() { recovered = recover() }()
	h.ServeHTTP(w, req)
	return nil
}

// TestServerPanicAbortsResponse verifies that when a handler panics after committing a response or hijacking the
// connection, or panics with http.ErrAbortHandler at any point, the server aborts the response by panicking with
// http.ErrAbortHandler, as net/http does, rather than letting it complete as if whole. No 500 is sent after the
// handler's own status, which the access log reports, or on a hijacked connection, and only a panic other than
// http.ErrAbortHandler is logged as an error.
func TestServerPanicAbortsResponse(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		handler     http.HandlerFunc
		name        string
		wantHeaders []int
		wantLogged  bool
	}{
		{
			name: "panic after write",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusAccepted)
				_, _ = io.WriteString(w, "partial") //nolint:errcheck // Ignored for testing
				panic("boom after write")
			},
			wantHeaders: []int{http.StatusAccepted},
			wantLogged:  true,
		},
		{
			name: "panic after hijack",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _, err := http.NewResponseController(w).Hijack()
				c.NoError(err)
				panic("boom after hijack")
			},
			wantLogged: true,
		},
		{
			name: "abort after write",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusAccepted)
				_, _ = io.WriteString(w, "partial") //nolint:errcheck // Ignored for testing
				panic(http.ErrAbortHandler)
			},
			wantHeaders: []int{http.StatusAccepted},
		},
		{
			name:    "abort before write",
			handler: func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
		},
	} {
		var log bytes.Buffer
		s := newTestServer(c, &log, tc.handler)
		rec := &recordingWriter{}
		c.Equal(http.ErrAbortHandler, serveCatchingPanic(s, rec, httptest.NewRequest(http.MethodGet, "/", http.NoBody)),
			tc.name)
		c.Equal(tc.wantHeaders, rec.writeHeaders, tc.name)
		c.Equal(tc.wantLogged, strings.Contains(log.String(), "level=ERROR"), "%s, log: %s", tc.name, log.String())
		if len(tc.wantHeaders) != 0 {
			c.Contains(log.String(), "status=202", tc.name)
		}
	}
}

// TestNewServerRequiresCertAndKeyTogether verifies that NewServer returns an error, rather than silently serving plain
// HTTP, when only one of CertFile and KeyFile is set.
func TestNewServerRequiresCertAndKeyTogether(t *testing.T) {
	c := check.New(t)
	for _, cfg := range []*xhttp.ServerConfig{{CertFile: "server.pem"}, {KeyFile: "server.key"}} {
		_, err := xhttp.NewServer(cfg)
		c.HasError(err, "CertFile %q, KeyFile %q", cfg.CertFile, cfg.KeyFile)
	}
}

// TestServerRunReturnsServeError verifies that a serve-time failure (here, a TLS server pointed at non-existent
// certificate files) is returned from Run itself, not merely stashed away for Error to report, and that the listener
// Run opened is closed.
func TestServerRunReturnsServeError(t *testing.T) {
	c := check.New(t)
	var log bytes.Buffer
	s, err := xhttp.NewServer(&xhttp.ServerConfig{
		Logger:   slog.New(slog.NewTextHandler(&log, nil)),
		Host:     "127.0.0.1",
		CertFile: filepath.Join(t.TempDir(), "missing-cert.pem"),
		KeyFile:  filepath.Join(t.TempDir(), "missing-key.pem"),
	})
	c.NoError(err)
	c.Equal(xhttp.ProtocolHTTPS, s.Protocol())

	runErr := s.Run()
	c.HasError(runErr)
	// The same error must also be observable via Error.
	c.Equal(runErr, s.Error())
	l, err := net.Listen("tcp", s.ListenerAddress().String())
	c.NoError(err, "the port must be free again")
	if err == nil {
		c.NoError(l.Close())
	}
}

// TestServerRunReturnsNilOnCleanShutdown verifies that a normal shutdown via Stop causes Run to return nil rather than
// leaking http.ErrServerClosed to the caller.
func TestServerRunReturnsNilOnCleanShutdown(t *testing.T) {
	c := check.New(t)
	var log bytes.Buffer
	s := newTestServer(c, &log, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	runErr := make(chan error, 1)
	go func() { runErr <- s.Run() }()
	s.WaitForStart()
	s.Stop()
	c.NoError(<-runErr)
	c.NoError(s.Error())
}

// returnsWithin calls f in a new goroutine and reports whether it returns within a few seconds.
func returnsWithin(f func()) bool {
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
		return true
	case <-time.After(5 * time.Second):
		return false
	}
}

// runReturns calls s.Run, returning its result, and false if it does not return within a few seconds.
func runReturns(s *xhttp.Server) (returned bool, err error) {
	if !returnsWithin(func() { err = s.Run() }) {
		return false, nil
	}
	return true, err
}

// TestServerStopBeforeRun verifies that a Stop that comes before Run, as in a shutdown during startup, is not lost: the
// server counts as stopped at once, and Run returns without serving.
func TestServerStopBeforeRun(t *testing.T) {
	c := check.New(t)
	var log bytes.Buffer
	s := newTestServer(c, &log, func(http.ResponseWriter, *http.Request) {})
	s.Stop()
	c.True(s.Stopped())
	returned, err := runReturns(s)
	c.True(returned, "Run did not return")
	c.NoError(err)
	c.False(s.Started())
	if !returned {
		s.Stop()
	}
}

// TestServerStopClosesConnectionsAfterGracePeriod verifies that when a request outlasts StopGracePeriod, Stop closes
// its connection, which cancels the request's context, rather than leaving the handler serving.
func TestServerStopClosesConnectionsAfterGracePeriod(t *testing.T) {
	c := check.New(t)
	entered := make(chan struct{}, 1)
	canceled := make(chan struct{}, 1)
	var log bytes.Buffer
	s, err := xhttp.NewServer(&xhttp.ServerConfig{
		Logger:          slog.New(slog.NewTextHandler(&log, nil)),
		Host:            "127.0.0.1",
		StopGracePeriod: 100 * time.Millisecond,
		Handler: http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
			entered <- struct{}{}
			select {
			case <-req.Context().Done():
				canceled <- struct{}{}
			case <-time.After(10 * time.Second):
			}
		}),
	})
	c.NoError(err)
	go s.Run() //nolint:errcheck // Not under test
	s.WaitForStart()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+s.ListenerAddress().String(), http.NoBody)
		if reqErr == nil {
			if resp, doErr := http.DefaultClient.Do(req); doErr == nil {
				_ = resp.Body.Close() //nolint:errcheck // Not under test
			}
		}
	}()
	<-entered
	s.Stop()
	c.True(returnsWithin(func() { <-canceled }), "the request's context was not canceled")
}

// signalWriter is an io.Writer that closes signal the first time it is written text containing substr.
type signalWriter struct {
	signal chan struct{}
	substr string
	once   sync.Once
}

func (w *signalWriter) Write(data []byte) (int, error) {
	if bytes.Contains(data, []byte(w.substr)) {
		w.once.Do(func() { close(w.signal) })
	}
	return len(data), nil
}

// TestServerAccessorsDoNotWaitForStop verifies that a handler can call ListenerAddress and Error while Stop waits for
// it to finish, rather than blocking until the grace period runs out.
func TestServerAccessorsDoNotWaitForStop(t *testing.T) {
	c := check.New(t)
	stopping := &signalWriter{signal: make(chan struct{}), substr: "stopping "}
	entered := make(chan struct{}, 1)
	var s *xhttp.Server
	s, err := xhttp.NewServer(&xhttp.ServerConfig{
		Logger:          slog.New(slog.NewTextHandler(stopping, nil)),
		Host:            "127.0.0.1",
		StopGracePeriod: 2 * time.Second,
		Handler: http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
			entered <- struct{}{}
			<-stopping.signal
			_ = s.ListenerAddress()
			_ = s.Error() //nolint:errcheck // Only the call matters
		}),
	})
	c.NoError(err)
	go s.Run() //nolint:errcheck // Not under test
	s.WaitForStart()
	go func() {
		if resp, getErr := http.Get("http://" + s.ListenerAddress().String()); getErr == nil { //nolint:noctx // Not needed
			_ = resp.Body.Close() //nolint:errcheck // Not under test
		}
	}()
	<-entered
	s.Stop()
	c.NoError(s.Error())
}

// TestServerListenFailureEndsWaits verifies that when Run cannot listen, WaitForStart and WaitForStop return rather
// than blocking forever, the server reports itself stopped without having started, and Error reports the failure.
func TestServerListenFailureEndsWaits(t *testing.T) {
	c := check.New(t)
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	c.NoError(err)
	defer func() { c.NoError(occupied.Close()) }()
	addr, ok := occupied.Addr().(*net.TCPAddr)
	c.True(ok)
	var log bytes.Buffer
	s, err := xhttp.NewServer(&xhttp.ServerConfig{
		Logger: slog.New(slog.NewTextHandler(&log, nil)),
		Host:   "127.0.0.1",
		Port:   addr.Port,
	})
	c.NoError(err)
	go s.Run() //nolint:errcheck // Reported by Error
	c.True(returnsWithin(s.WaitForStart), "WaitForStart did not return")
	c.True(returnsWithin(s.WaitForStop), "WaitForStop did not return")
	c.False(s.Started())
	c.True(s.Stopped())
	c.HasError(s.Error())
}

// TestServerRunTwiceReturnsError verifies that a Run after an earlier one has finished, whether stopped or failed,
// returns an error rather than panicking and leaving the server locked.
func TestServerRunTwiceReturnsError(t *testing.T) {
	c := check.New(t)
	for _, stop := range []bool{true, false} {
		var log bytes.Buffer
		cfg := &xhttp.ServerConfig{Logger: slog.New(slog.NewTextHandler(&log, nil)), Host: "127.0.0.1"}
		if !stop {
			// Run fails, as ServeTLS cannot load the certificate.
			cfg.CertFile = filepath.Join(t.TempDir(), "missing-cert.pem")
			cfg.KeyFile = filepath.Join(t.TempDir(), "missing-key.pem")
		}
		s, err := xhttp.NewServer(cfg)
		c.NoError(err)
		first := make(chan error, 1)
		go func() { first <- s.Run() }()
		s.WaitForStart()
		if stop {
			s.Stop()
		}
		<-first //nolint:errcheck // Not under test
		returned, err := runReturns(s)
		c.True(returned, "second Run did not return; stopped: %v", stop)
		c.HasError(err, "stopped: %v", stop)
	}
}

func newTestServerWithWriteTimeout(c check.Checker, writeTimeout time.Duration, handler http.HandlerFunc) *xhttp.Server {
	var log bytes.Buffer
	s, err := xhttp.NewServer(&xhttp.ServerConfig{
		Logger:       slog.New(slog.NewTextHandler(&log, nil)),
		Handler:      handler,
		WriteTimeout: writeTimeout,
	})
	c.NoError(err)
	return s
}

// TestServerContextDeadlineFollowsWriteTimeout verifies that, when WriteTimeout is configured, the request context
// handed to the handler carries a deadline of WriteTimeout anchored to the moment the request is received (which is
// when net/http arms the socket's write deadline), not some later or earlier instant, and that without WriteTimeout no
// deadline is added.
func TestServerContextDeadlineFollowsWriteTimeout(t *testing.T) {
	c := check.New(t)
	for _, writeTimeout := range []time.Duration{200 * time.Millisecond, 0} {
		var gotDeadline time.Time
		var gotOK bool
		s := newTestServerWithWriteTimeout(c, writeTimeout, func(_ http.ResponseWriter, req *http.Request) {
			gotDeadline, gotOK = req.Context().Deadline()
		})

		before := time.Now()
		s.ServeHTTP(&recordingWriter{}, httptest.NewRequest(http.MethodGet, "/", http.NoBody))
		after := time.Now()

		if writeTimeout == 0 {
			c.False(gotOK, "handler context should not have a deadline when WriteTimeout is unset")
			continue
		}
		c.True(gotOK, "handler context should have a deadline when WriteTimeout is set")
		// The anchor is the request-start instant captured inside ServeHTTP, which falls within [before, after], so the
		// deadline must fall within [before+WriteTimeout, after+WriteTimeout].
		c.False(gotDeadline.Before(before.Add(writeTimeout)), "deadline anchored before the request was received")
		c.False(gotDeadline.After(after.Add(writeTimeout)), "deadline anchored after the request completed")
	}
}

// TestServerWriteTimeoutResetPerRequest verifies that the context deadline is derived fresh for each request rather
// than drifting across requests, mirroring a reused keep-alive connection where net/http re-arms the socket write
// deadline for every request.
func TestServerWriteTimeoutResetPerRequest(t *testing.T) {
	c := check.New(t)
	const writeTimeout = 200 * time.Millisecond
	var remaining []time.Duration
	s := newTestServerWithWriteTimeout(c, writeTimeout, func(_ http.ResponseWriter, req *http.Request) {
		deadline, ok := req.Context().Deadline()
		c.True(ok)
		remaining = append(remaining, time.Until(deadline))
	})

	s.ServeHTTP(&recordingWriter{}, httptest.NewRequest(http.MethodGet, "/", http.NoBody))
	// Simulate an idle gap between two requests on the same keep-alive connection.
	time.Sleep(writeTimeout * 3 / 4)
	s.ServeHTTP(&recordingWriter{}, httptest.NewRequest(http.MethodGet, "/", http.NoBody))

	c.Equal(2, len(remaining))
	// If the deadline drifted (anchored once and shared), the second request's remaining budget would be roughly a
	// quarter of WriteTimeout after the sleep. A fresh per-request deadline leaves nearly the full budget.
	c.True(remaining[1] > writeTimeout*3/4,
		"second request should get a fresh WriteTimeout budget, got", remaining[1])
}

// TestServerWriteTimeoutCancelsSlowHandler verifies the deadline actually fires: a handler that outlives WriteTimeout
// observes ctx.Done() with a DeadlineExceeded error rather than blocking indefinitely.
func TestServerWriteTimeoutCancelsSlowHandler(t *testing.T) {
	c := check.New(t)
	const writeTimeout = 100 * time.Millisecond
	var ctxErr error
	s := newTestServerWithWriteTimeout(c, writeTimeout, func(_ http.ResponseWriter, req *http.Request) {
		select {
		case <-req.Context().Done():
			ctxErr = req.Context().Err()
		case <-time.After(5 * time.Second):
			ctxErr = errors.New("handler was not canceled by the write timeout")
		}
	})
	s.ServeHTTP(&recordingWriter{}, httptest.NewRequest(http.MethodGet, "/", http.NoBody))
	c.True(errors.Is(ctxErr, context.DeadlineExceeded), "expected DeadlineExceeded, got", ctxErr)
}
