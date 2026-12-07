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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"

	"github.com/richardwilkes/toolbox/v2/errs"
)

// DefaultMaxJSONBodySize is the limit, in bytes, ExtractJSONBody places on the request body. It matches the limit
// net/http's ParseForm places on a form body.
const DefaultMaxJSONBodySize = 10 << 20

// ErrorStatus sends an HTTP response header with 'statusCode' and follows it with the standard text for that code as
// the body.
func ErrorStatus(w http.ResponseWriter, statusCode int) {
	http.Error(w, http.StatusText(statusCode), statusCode)
}

// RequestError logs an error to the logger associated with the request.
func RequestError(req *http.Request, err error) {
	errs.LogTo(LoggerForRequest(req), err)
}

// RequestWarning logs an error to the logger associated with the request as a warning.
func RequestWarning(req *http.Request, err error) {
	errs.LogWithLevel(context.Background(), slog.LevelWarn, LoggerForRequest(req), err)
}

// DisableCaching disables caching for the given response writer. To be effective, should be called before any data is
// written.
func DisableCaching(w http.ResponseWriter) {
	header := w.Header()
	header.Set("Cache-Control", "no-store")
	header.Set("Pragma", "no-cache")
}

// JSONResponse writes a JSON response with a status code. If data cannot be encoded, the error is logged and a 500
// Internal Server Error is sent instead.
func JSONResponse(w http.ResponseWriter, req *http.Request, statusCode int, data any) {
	// Encode before sending the status, so a failure can still change it.
	var buffer bytes.Buffer
	if err := json.NewEncoder(&buffer).Encode(data); err != nil {
		RequestError(req, err)
		ErrorStatus(w, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(statusCode)
	if _, err := w.Write(buffer.Bytes()); err != nil {
		RequestError(req, err)
	}
}

// ExtractJSONBody calls ExtractJSONBodyWithLimit with a maxBytes of DefaultMaxJSONBodySize.
func ExtractJSONBody(req *http.Request, data any) error {
	return ExtractJSONBodyWithLimit(req, data, DefaultMaxJSONBodySize)
}

// ExtractJSONBodyWithLimit decodes the request body, which must hold a single JSON value, into data (with numbers as
// json.Number). As with json.Unmarshal, anything but whitespace after the value is an error; checking for it reads the
// body to its end. Reading more than maxBytes of the body fails with an *http.MaxBytesError; a maxBytes of zero or less
// means no limit. The body is left for the server to close, as it does once the handler returns.
func ExtractJSONBodyWithLimit(req *http.Request, data any, maxBytes int64) error {
	body := req.Body
	if maxBytes > 0 {
		body = http.MaxBytesReader(nil, body, maxBytes)
	}
	decoder := json.NewDecoder(body)
	decoder.UseNumber()
	if err := decoder.Decode(data); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		if _, isSyntaxErr := errors.AsType[*json.SyntaxError](err); err == nil || isSyntaxErr {
			err = errs.New("invalid data after top-level JSON value")
		}
		return err
	}
	return nil
}

// ClientIP determines the client's IP address. Since a client can send any X-Forwarded-For or Forwarded header, these
// are consulted only when the request came from a trusted proxy, taken to be a peer with a loopback, private, or
// link-local address. The X-Forwarded-For header, or failing that the Forwarded header, is then walked from the
// nearest hop outward, past further trusted proxies, and the first address that is not one is returned; if every hop
// is a trusted proxy, the furthest is returned. Otherwise, or if neither header is present or a hop is not a valid IP,
// the IP from RemoteAddr is returned. Returns nil if RemoteAddr does not hold a valid IP.
func ClientIP(req *http.Request) net.IP {
	// RemoteAddr is in the form "IP:port", we take the IP part.
	host, _, err := net.SplitHostPort(req.RemoteAddr)
	if err != nil {
		return nil
	}
	remote := net.ParseIP(host)
	if remote == nil || !isTrustedProxy(remote) {
		return remote
	}
	hops := forwardedHops(req)
	for i := len(hops) - 1; i >= 0; i-- {
		if hops[i] == nil {
			return remote
		}
		if !isTrustedProxy(hops[i]) {
			return hops[i]
		}
	}
	if len(hops) != 0 {
		return hops[0]
	}
	return remote
}

// isTrustedProxy reports whether ip is a loopback, private, or link-local address, which ClientIP takes to be a proxy.
func isTrustedProxy(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

// forwardedHops returns the addresses listed by the X-Forwarded-For header, or failing that the Forwarded header, from
// the furthest hop to the nearest, with nil for one that is not a valid IP. Each proxy appends the address it received
// the request from, so only the hops appended by trusted proxies can be believed.
// See https://developer.mozilla.org/en-US/docs/Web/HTTP/Headers/X-Forwarded-For and
// https://developer.mozilla.org/en-US/docs/Web/HTTP/Headers/Forwarded for more information.
func forwardedHops(req *http.Request) []net.IP {
	var hops []net.IP
	if xForwardedFor := strings.Join(req.Header.Values("X-Forwarded-For"), ","); xForwardedFor != "" {
		for entry := range strings.SplitSeq(xForwardedFor, ",") {
			hops = append(hops, net.ParseIP(strings.TrimSpace(entry)))
		}
		return hops
	}
	// Forwarded holds comma-separated elements, one per proxy, each with semicolon-separated parameters.
	for element := range strings.SplitSeq(strings.Join(req.Header.Values("Forwarded"), ","), ",") {
		if strings.TrimSpace(element) != "" {
			hops = append(hops, forwardedFor(element))
		}
	}
	return hops
}

// forwardedFor returns the IP in the "for" parameter of a Forwarded header element, or nil if it has none. Per RFC 7239
// the parameter name is case-insensitive and the value may be quoted and may include a port and IPv6 brackets (e.g.
// for="[2001:db8::1]:443").
func forwardedFor(element string) net.IP {
	for pair := range strings.SplitSeq(element, ";") {
		name, value, ok := strings.Cut(pair, "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(name), "for") {
			continue
		}
		value = strings.Trim(strings.TrimSpace(value), `"`)
		// Strip a trailing port if present (which also removes IPv6 brackets); otherwise strip any bare brackets.
		if host, _, err := net.SplitHostPort(value); err == nil {
			value = host
		} else {
			value = strings.TrimSuffix(strings.TrimPrefix(value, "["), "]")
		}
		return net.ParseIP(value)
	}
	return nil
}
