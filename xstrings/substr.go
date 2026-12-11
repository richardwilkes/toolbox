// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xstrings

import "unicode/utf8"

// FirstN returns the first n runes of a string.
func FirstN(s string, n int) string {
	if n < 1 {
		return ""
	}
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

// LastN returns the last n runes of a string.
func LastN(s string, n int) string {
	if n < 1 {
		return ""
	}
	i := len(s)
	for ; n > 0 && i > 0; n-- {
		_, size := utf8.DecodeLastRuneInString(s[:i])
		i -= size
	}
	return s[i:]
}

// Truncate the string to count runes, keeping the start if keepFirst is true or the end if not. If anything is trimmed,
// a … is added in its place.
func Truncate(s string, count int, keepFirst bool) string {
	var result string
	if keepFirst {
		result = FirstN(s, count)
	} else {
		result = LastN(s, count)
	}
	if result != s {
		if keepFirst {
			result += "…"
		} else {
			result = "…" + result
		}
	}
	return result
}
