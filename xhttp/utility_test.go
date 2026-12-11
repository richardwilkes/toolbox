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
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/richardwilkes/toolbox/v3/check"
	"github.com/richardwilkes/toolbox/v3/xhttp"
)

// TestJSONResponse verifies that JSONResponse sends the status with the encoded data, and that data it cannot encode
// gets a 500 rather than the requested status with an empty body.
func TestJSONResponse(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		data            any
		name            string
		wantBody        string
		wantContentType string
		wantStatus      int
	}{
		{
			name:            "encodable",
			data:            map[string]int{"x": 1},
			wantStatus:      http.StatusCreated,
			wantContentType: "application/json; charset=utf-8",
			wantBody:        "{\"x\":1}\n",
		},
		{
			name:            "not encodable",
			data:            map[string]float64{"x": math.NaN()},
			wantStatus:      http.StatusInternalServerError,
			wantContentType: "text/plain; charset=utf-8",
			wantBody:        http.StatusText(http.StatusInternalServerError) + "\n",
		},
	} {
		var log bytes.Buffer
		s := newTestServer(c, &log, func(w http.ResponseWriter, req *http.Request) {
			xhttp.JSONResponse(w, req, http.StatusCreated, tc.data)
		})
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", http.NoBody))
		c.Equal(tc.wantStatus, rec.Code, tc.name)
		c.Equal(tc.wantContentType, rec.Header().Get("Content-Type"), tc.name)
		c.Equal(tc.wantBody, rec.Body.String(), tc.name)
	}
}

// TestExtractJSONBody verifies that ExtractJSONBody decodes a body holding a single JSON value, numbers as
// json.Number, rejecting anything but whitespace after the value, as json.Unmarshal does, and rejects a body larger
// than DefaultMaxJSONBodySize with an *http.MaxBytesError.
func TestExtractJSONBody(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		body         string
		name         string
		wantErr      bool
		wantTooLarge bool
	}{
		{name: "value", body: `{"Count":1}`},
		{name: "trailing whitespace", body: "{\"Count\":1}\r\n "},
		{name: "trailing data", body: `{"Count":1} trailing junk`, wantErr: true},
		{name: "second value", body: `{"Count":1}{"Count":2}`, wantErr: true},
		{name: "extra closing brace", body: `{"Count":1}}`, wantErr: true},
		{
			name:         "over limit",
			body:         `{"Count":"` + strings.Repeat("a", xhttp.DefaultMaxJSONBodySize) + `"}`,
			wantErr:      true,
			wantTooLarge: true,
		},
	} {
		var data struct{ Count any }
		err := xhttp.ExtractJSONBody(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body)), &data)
		c.Equal(tc.wantErr, err != nil, "%s: %v", tc.name, err)
		_, tooLarge := errors.AsType[*http.MaxBytesError](err)
		c.Equal(tc.wantTooLarge, tooLarge, tc.name)
		if !tc.wantErr {
			c.Equal(json.Number("1"), data.Count, tc.name)
		}
	}
}

// TestExtractJSONBodyReturnsWithoutDraining verifies that ExtractJSONBody returns once it has its result, rather than
// waiting for the rest of a body the client has stopped sending; net/http deals with that once the handler returns.
func TestExtractJSONBodyReturnsWithoutDraining(t *testing.T) {
	c := check.New(t)
	result := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		var data map[string]any
		result <- xhttp.ExtractJSONBody(req, &data)
	}))
	defer server.Close()
	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	c.NoError(err)
	defer func() { c.NoError(conn.Close()) }()
	// Promise a longer body than is sent, then stall.
	_, err = io.WriteString(conn, "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 1000\r\n\r\n{\"a\":x")
	c.NoError(err)
	select {
	case err = <-result:
		c.HasError(err)
	case <-time.After(5 * time.Second):
		c.True(false, "ExtractJSONBody did not return")
	}
}

//nolint:goconst // The tests are more readable without constants for duplicated string
func TestClientIP(t *testing.T) {
	const proxy = "10.0.0.1:80" // A private address, so trusted as a proxy.
	for _, tc := range []struct {
		name          string
		xForwardedFor string
		forwarded     string
		remoteAddr    string
		want          string
	}{
		{name: "X-Forwarded-For wins", xForwardedFor: "203.0.113.7", forwarded: "for=192.0.2.60", remoteAddr: proxy, want: "203.0.113.7"},
		{name: "X-Forwarded-For skips trusted proxies", xForwardedFor: "203.0.113.7, 10.0.0.2", remoteAddr: proxy, want: "203.0.113.7"},
		{name: "X-Forwarded-For takes nearest untrusted", xForwardedFor: "203.0.113.66, 198.51.100.7", remoteAddr: proxy, want: "198.51.100.7"},
		{name: "X-Forwarded-For all trusted takes furthest", xForwardedFor: "10.0.0.3, 10.0.0.2", remoteAddr: proxy, want: "10.0.0.3"},
		{name: "X-Forwarded-For invalid falls through to RemoteAddr", xForwardedFor: "203.0.113.7, unknown", remoteAddr: proxy, want: "10.0.0.1"},
		{name: "X-Forwarded-For from loopback peer", xForwardedFor: "203.0.113.7", remoteAddr: "127.0.0.1:80", want: "203.0.113.7"},
		{name: "X-Forwarded-For from untrusted peer ignored", xForwardedFor: "203.0.113.66", remoteAddr: "198.51.100.23:9999", want: "198.51.100.23"},
		{name: "Forwarded simple", forwarded: "for=192.0.2.60", remoteAddr: proxy, want: "192.0.2.60"},
		{name: "Forwarded uppercase param", forwarded: "For=192.0.2.60", remoteAddr: proxy, want: "192.0.2.60"},
		{name: "Forwarded mixed-case param", forwarded: "FOR=192.0.2.60", remoteAddr: proxy, want: "192.0.2.60"},
		{name: "Forwarded quoted IPv4 with port", forwarded: `for="192.0.2.60:4711"`, remoteAddr: proxy, want: "192.0.2.60"},
		{name: "Forwarded quoted IPv6 with brackets and port", forwarded: `for="[2001:db8::1]:443"`, remoteAddr: proxy, want: "2001:db8::1"},
		{name: "Forwarded quoted IPv6 with brackets no port", forwarded: `for="[2001:db8::1]"`, remoteAddr: proxy, want: "2001:db8::1"},
		{name: "Forwarded bare IPv6", forwarded: "for=2001:db8::1", remoteAddr: proxy, want: "2001:db8::1"},
		{name: "Forwarded with other params first", forwarded: "proto=https;for=192.0.2.60;by=203.0.113.43", remoteAddr: proxy, want: "192.0.2.60"},
		{name: "Forwarded with whitespace", forwarded: "for = 192.0.2.60 ; proto=http", remoteAddr: proxy, want: "192.0.2.60"},
		{name: "Forwarded takes nearest untrusted element", forwarded: "for=192.0.2.43, for=198.51.100.17", remoteAddr: proxy, want: "198.51.100.17"},
		{name: "Forwarded obfuscated falls through to RemoteAddr", forwarded: "for=unknown", remoteAddr: proxy, want: "10.0.0.1"},
		{name: "Forwarded from untrusted peer ignored", forwarded: "for=192.0.2.60", remoteAddr: "198.51.100.23:9999", want: "198.51.100.23"},
		{name: "RemoteAddr only", remoteAddr: "198.51.100.23:9999", want: "198.51.100.23"},
		{name: "RemoteAddr IPv6", remoteAddr: "[2001:db8::99]:443", want: "2001:db8::99"},
		{name: "nothing yields nil", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
			req.RemoteAddr = tc.remoteAddr
			if tc.xForwardedFor != "" {
				req.Header.Set("X-Forwarded-For", tc.xForwardedFor)
			}
			if tc.forwarded != "" {
				req.Header.Set("Forwarded", tc.forwarded)
			}
			got := xhttp.ClientIP(req)
			if tc.want == "" {
				c.True(got == nil, "%s: expected nil, got %v", tc.name, got)
				return
			}
			c.True(got != nil, "%s: expected %s, got nil", tc.name, tc.want)
			if got != nil {
				c.Equal(tc.want, got.String(), tc.name)
			}
		})
	}
}
