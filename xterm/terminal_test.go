// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xterm_test

import (
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/richardwilkes/toolbox/v3/check"
	"github.com/richardwilkes/toolbox/v3/xterm"
)

func TestRawReadReportsWhetherAByteArrived(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		r      io.Reader
		name   string
		wantCh byte
		wantOK bool
	}{
		{name: "byte with io.EOF", r: iotest.DataErrReader(strings.NewReader("y")), wantCh: 'y', wantOK: true},
		{name: "io.EOF alone", r: strings.NewReader("")},
	} {
		ch, ok := xterm.RawRead(tc.r)
		c.Equal(tc.wantCh, ch, tc.name)
		c.Equal(tc.wantOK, ok, tc.name)
	}
}
