// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xnet

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/richardwilkes/toolbox/v2/check"
)

// TestExternalIPAddressResponseLimit verifies that a site's response is accepted up to maxResponseBytes and rejected
// beyond it.
func TestExternalIPAddressResponseLimit(t *testing.T) {
	c := check.New(t)
	const addr = "203.0.113.7"
	for _, tc := range []struct {
		want net.IP
		size int
	}{
		{size: maxResponseBytes, want: net.ParseIP(addr).To4()},
		{size: maxResponseBytes + 1, want: nil},
	} {
		body := addr + strings.Repeat("\n", tc.size-len(addr))
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Write([]byte(body)) //nolint:errcheck // Can't fail for test, so no need to check
		}))
		got := externalIPAddress(context.Background(), 5*time.Second, []string{server.URL}, true)
		server.Close()
		c.Equal(tc.want, got, "response of %d bytes", tc.size)
	}
}
