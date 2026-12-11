// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xfilepath_test

import (
	"testing"

	"github.com/richardwilkes/toolbox/v3/check"
	"github.com/richardwilkes/toolbox/v3/xfilepath"
)

func TestWindowsSplit(t *testing.T) {
	data := []splitData{
		{
			in:  `C:\one/two.txt`,
			out: []string{`C:\`, "one", "two.txt"},
		},
		{
			in:  `\\host\share\one\two.txt`,
			out: []string{`\\host\share\`, "one", "two.txt"},
		},
		{
			in:  `C:\`,
			out: []string{`C:\`},
		},
		{
			// A path that is nothing but a volume name denotes that volume's root.
			in:  `\\host\share`,
			out: []string{`\\host\share\`},
		},
		{
			// A drive-relative path keeps its volume name on the leading ".".
			in:  `C:foo\bar`,
			out: []string{`C:.`, "foo", "bar"},
		},
		{
			in:  `C:`,
			out: []string{`C:.`},
		},
		{
			// What follows the volume name may itself look like a volume name.
			in:  `C:D:foo\bar`,
			out: []string{`C:.`, `D:foo`, "bar"},
		},
		{
			in:  `C:\??\D:\x`,
			out: []string{`C:\`, "??", `D:`, "x"},
		},
		{
			// Leading separators that filepath.VolumeName reports as a volume name denote the root.
			in:  `////foo`,
			out: []string{`\`, "foo"},
		},
	}
	c := check.New(t)
	for i, one := range data {
		c.Equal(one.out, xfilepath.Split(one.in), "%d", i)
	}
}
