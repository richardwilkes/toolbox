// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xunicode_test

import (
	"testing"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/xunicode"
)

func TestRuneWidth(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		r     rune
		width int
	}{
		{'a', 1},
		{'~', 1},
		{'é', 1},
		{'→', 1},     // East Asian Ambiguous
		{0xFFFD, 1},  // East Asian Ambiguous replacement character
		{0xFF61, 1},  // Halfwidth
		{0x2764, 1},  // Emoji that defaults to text presentation
		{0x0600, 1},  // Prepended concatenation mark (format character)
		{0x303F, 1},  // Just past the 2FF0..303E wide range
		{0xA48D, 1},  // Just past the 3250..A48C wide range
		{0x3FFFE, 1}, // Plane 3 code point that is not wide
		{0x00, 0},    // Control
		{0x1B, 0},    // Control
		{0x7F, 0},    // Control
		{0x85, 0},    // Control
		{0x0301, 0},  // Nonspacing mark
		{0x20DD, 0},  // Enclosing mark
		{0xFE0F, 0},  // Variation selector
		{0xE0100, 0}, // Variation selector supplement
		{0x200D, 0},  // Zero width joiner (format character)
		{0x00AD, 0},  // Soft hyphen (format character)
		{0xE0067, 0}, // Tag (format character)
		{0x3099, 0},  // Nonspacing mark that is also East Asian Wide
		{0x1160, 0},  // Hangul vowel jamo
		{0x11FF, 0},  // Hangul final consonant jamo
		{0xD7B0, 0},  // Hangul vowel jamo extended
		{0xD7FB, 0},  // Hangul final consonant jamo extended
		{0x115F, 2},  // Hangul leading consonant jamo
		{'한', 2},
		{'日', 2},
		{0x3000, 2}, // Fullwidth ideographic space
		{0xFF21, 2}, // Fullwidth A
		{0xA48C, 2}, // End of the 3250..A48C wide range
		{'🚀', 2},
		{'🔸', 2},
		{0x1F3FB, 2}, // Emoji modifier
		{0x2FFFD, 2}, // Unassigned, but defaults to wide
	} {
		c.Equal(tc.width, xunicode.RuneWidth(tc.r), "RuneWidth(%U)", tc.r)
	}
}
