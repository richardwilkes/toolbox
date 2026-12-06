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
)

var (
	romanValues = []int{
		1_000_000, 900_000, 500_000, 400_000, 100_000, 90_000, 50_000, 40_000, 10_000, 9000, 5000, 4000,
		1000, 900, 500, 400, 100, 90, 50, 40, 10, 9, 5, 4, 1,
	}
	romanText = []string{
		"M\u0305", "C\u0305M\u0305", "D\u0305", "C\u0305D\u0305", "C\u0305", "X\u0305C\u0305",
		"L\u0305", "X\u0305L\u0305", "X\u0305", "MX\u0305", "V\u0305", "MV\u0305",
		"M", "CM", "D", "CD", "C", "XC", "L", "XL", "X", "IX", "V", "IV", "I",
	}
)

// RomanNumerals converts a number into roman numerals. A letter followed by U+0305 COMBINING OVERLINE is worth 1,000
// times the letter, e.g. 10,000 is "X\u0305", but a single thousand is always a plain "M", e.g. 4,000 is "MV\u0305".
// Values outside the range 1 to 3,999,999 yield "".
func RomanNumerals(value int) string {
	if value > 3_999_999 {
		return ""
	}
	var buffer strings.Builder
	for value > 0 {
		for i, v := range romanValues {
			if value >= v {
				buffer.WriteString(romanText[i])
				value -= v
				break
			}
		}
	}
	return buffer.String()
}
