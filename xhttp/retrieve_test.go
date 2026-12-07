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
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/xhttp"
	"github.com/richardwilkes/toolbox/v2/xio"
	"github.com/richardwilkes/toolbox/v2/xos"
)

func TestHasHttpOrFileURLPrefix(t *testing.T) {
	c := check.New(t)
	c.True(xhttp.HasHTTPOrFileURLPrefix("http://example.com"))
	c.True(xhttp.HasHTTPOrFileURLPrefix("https://example.com"))
	c.True(xhttp.HasHTTPOrFileURLPrefix("file:///tmp/foo"))
	c.True(xhttp.HasHTTPOrFileURLPrefix("HTTP://example.com"))
	c.True(xhttp.HasHTTPOrFileURLPrefix("HTTPS://example.com"))
	c.True(xhttp.HasHTTPOrFileURLPrefix("File:///tmp/foo"))
	c.False(xhttp.HasHTTPOrFileURLPrefix("ftp://example.com"))
	c.False(xhttp.HasHTTPOrFileURLPrefix("/tmp/foo"))
	c.False(xhttp.HasHTTPOrFileURLPrefix("c:/tmp/foo"))
	c.False(xhttp.HasHTTPOrFileURLPrefix("c:\\tmp\\foo"))
}

func TestRetrieveData_FileURL(t *testing.T) {
	c := check.New(t)
	file := filepath.Join(t.TempDir(), "retrieve_test_2.txt")
	content := []byte("hello fileurl")
	c.NoError(os.WriteFile(file, content, 0o600))
	p := filepath.ToSlash(file) // ToSlash is necessary for Windows compatibility
	// A Windows path starts with a drive letter rather than a separator, so the localhost form needs a leading slash to
	// keep the drive letter from running into the host portion of the URL.
	rooted := p
	if !strings.HasPrefix(rooted, "/") {
		rooted = "/" + rooted
	}
	for _, fileURL := range []string{
		"file://" + p,
		"file://localhost" + rooted,
	} {
		data, err := xhttp.RetrieveData(context.Background(), nil, fileURL)
		c.NoError(err, fileURL)
		c.Equal(content, data, fileURL)
	}
}

func TestStreamData_FileURLWindowsDrivePath(t *testing.T) {
	if runtime.GOOS != xos.WindowsOS {
		t.Skip("Windows drive path handling only applies on Windows")
	}
	c := check.New(t)
	file := filepath.Join(t.TempDir(), "retrieve_test_drive.txt")
	content := []byte("hello drive")
	c.NoError(os.WriteFile(file, content, 0o600))
	// On Windows, filepath.ToSlash(file) yields something like C:/Users/...; the file URL becomes file:///C:/Users/...
	fileURL := "file:///" + filepath.ToSlash(file)
	r, err := xhttp.StreamData(context.Background(), nil, fileURL)
	c.NoError(err)
	defer xio.CloseIgnoringErrors(r)
	data, err := io.ReadAll(r)
	c.NoError(err)
	c.Equal(content, data)
}

func TestStreamData_FileURLWindowsDriveHost(t *testing.T) {
	if runtime.GOOS != xos.WindowsOS {
		t.Skip("Windows drive path handling only applies on Windows")
	}
	c := check.New(t)
	file := filepath.Join(t.TempDir(), "retrieve_test_drive_host.txt")
	content := []byte("hello drive host")
	c.NoError(os.WriteFile(file, content, 0o600))
	// A two-slash form such as "file://" followed by C:/Users/... puts the drive letter in the URL host; it must still
	// resolve to a local path.
	fileURL := "file://" + filepath.ToSlash(file)
	r, err := xhttp.StreamData(context.Background(), nil, fileURL)
	c.NoError(err)
	defer xio.CloseIgnoringErrors(r)
	data, err := io.ReadAll(r)
	c.NoError(err)
	c.Equal(content, data)
}

func TestRetrieveDataWithLimit(t *testing.T) {
	c := check.New(t)
	file := filepath.Join(t.TempDir(), "retrieve_test_limit.txt")
	content := []byte("0123456789") // 10 bytes
	c.NoError(os.WriteFile(file, content, 0o600))

	data, err := xhttp.RetrieveDataWithLimit(context.Background(), nil, file, 100)
	c.NoError(err)
	c.Equal(content, data)

	data, err = xhttp.RetrieveDataWithLimit(context.Background(), nil, file, int64(len(content)))
	c.NoError(err)
	c.Equal(content, data)

	_, err = xhttp.RetrieveDataWithLimit(context.Background(), nil, file, int64(len(content))-1)
	c.HasError(err)

	// Zero means no limit.
	data, err = xhttp.RetrieveDataWithLimit(context.Background(), nil, file, 0)
	c.NoError(err)
	c.Equal(content, data)

	// math.MaxInt64 also effectively means no limit.
	data, err = xhttp.RetrieveDataWithLimit(context.Background(), nil, file, math.MaxInt64)
	c.NoError(err)
	c.Equal(content, data)
}

func TestRetrieveDataWithLimit_HTTPOverLimitDrainsForReuse(t *testing.T) {
	c := check.New(t)
	body := bytes.Repeat([]byte("x"), 4096)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write(body) //nolint:errcheck // Can't fail for test, so no need to check
	}))
	defer server.Close()
	client := server.Client()

	// The first request exceeds the limit and must still return the limit error.
	_, err := xhttp.RetrieveDataWithLimit(context.Background(), client, server.URL, 16)
	c.HasError(err)

	// Because the over-limit body was drained before the connection was closed, the keep-alive connection is returned
	// to the idle pool and the follow-up request reuses it rather than dialing a new one.
	var reused bool
	trace := &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) { reused = info.Reused },
	}
	ctx := httptrace.WithClientTrace(context.Background(), trace)
	data, err := xhttp.RetrieveDataWithLimit(ctx, client, server.URL, int64(len(body)))
	c.NoError(err)
	c.Equal(body, data)
	c.True(reused)
}

func TestRetrieveData_HTTP(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		newServer func(http.Handler) *httptest.Server
		tls       bool
	}{
		{newServer: httptest.NewServer},
		{newServer: httptest.NewTLSServer, tls: true},
	} {
		server := tc.newServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Write([]byte("hello http")) //nolint:errcheck // Can't fail for test, so no need to check
		}))
		var client *http.Client // nil uses http.DefaultClient
		if tc.tls {
			client = server.Client()
		}
		data, err := xhttp.RetrieveData(context.Background(), client, server.URL)
		server.Close()
		c.NoError(err, server.URL)
		c.Equal([]byte("hello http"), data, server.URL)
	}
}

func TestRetrieveData_HTTPErrorStatus(t *testing.T) {
	c := check.New(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(404)
		w.Write([]byte("not found")) //nolint:errcheck // Can't fail for test, so no need to check
	}))
	defer server.Close()
	_, err := xhttp.RetrieveData(context.Background(), nil, server.URL)
	c.HasError(err)
}

// TestRetrieveDataErrorsRedactPassword verifies that an error from retrieving a URL whose userinfo holds a password
// does not reveal the password.
func TestRetrieveDataErrorsRedactPassword(t *testing.T) {
	c := check.New(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/forbidden" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Write(bytes.Repeat([]byte("x"), 100)) //nolint:errcheck // Can't fail for test, so no need to check
	}))
	defer server.Close()
	stopped := httptest.NewServer(http.NotFoundHandler())
	stopped.Close()
	const userinfo = "://alice:s3cr3t@"
	for _, u := range []string{
		strings.Replace(server.URL, "://", userinfo, 1) + "/forbidden",
		strings.Replace(server.URL, "://", userinfo, 1) + "/over-limit",
		strings.Replace(stopped.URL, "://", userinfo, 1),
		"http" + userinfo + "%41:8080/",
		"file" + userinfo + "otherhost/x",
	} {
		_, err := xhttp.RetrieveDataWithLimit(context.Background(), nil, u, 10)
		c.HasError(err, u)
		if err != nil {
			c.NotContains(err.Error(), "s3cr3t", u)
		}
	}
}

func TestRetrieveData_FileNotFound(t *testing.T) {
	c := check.New(t)
	_, err := xhttp.RetrieveData(context.Background(), nil, "nonexistent_file_123456789.txt")
	c.HasError(err)
}

func TestStreamData_RejectsBadURL(t *testing.T) {
	c := check.New(t)
	for _, u := range []string{
		"http://%41:8080/",
		"ftp://example.com",
		"file://otherhost/share/file.txt",
	} {
		_, err := xhttp.StreamData(context.Background(), nil, u)
		c.HasError(err, u)
	}
}
