// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xstrings

import (
	"strings"

	"github.com/richardwilkes/toolbox/v2/xunicode"
)

// Wrap text to maxColumns, prefixing each line with prefix. Words are never broken, so a word longer than the
// available width extends past maxColumns. Columns are measured with xunicode.RuneWidth, so CJK ideographs and most
// emoji take two columns and nonspacing marks take none.
func Wrap(prefix, text string, maxColumns int) string {
	var buffer strings.Builder
	prefixLen := columns(prefix)
	for i, line := range strings.Split(text, "\n") {
		if i != 0 {
			buffer.WriteByte('\n')
		}
		buffer.WriteString(prefix)
		avail := maxColumns - prefixLen
		for j, token := range strings.Fields(line) {
			tokenLen := columns(token)
			if j != 0 {
				if 1+tokenLen > avail {
					buffer.WriteByte('\n')
					buffer.WriteString(prefix)
					avail = maxColumns - prefixLen
				} else {
					buffer.WriteByte(' ')
					avail--
				}
			}
			buffer.WriteString(token)
			avail -= tokenLen
		}
	}
	return buffer.String()
}

func columns(s string) int {
	var n int
	for _, r := range s {
		n += xunicode.RuneWidth(r)
	}
	return n
}
