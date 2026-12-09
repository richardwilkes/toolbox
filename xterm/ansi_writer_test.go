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
	"bytes"
	"strings"
	"testing"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/xterm"
)

// TestWrapTextWrapsAtVisibleWidth relies on a non-file writer being treated as 80 columns wide, which leaves a
// 79-column budget with an empty prefix.
func TestWrapTextWrapsAtVisibleWidth(t *testing.T) {
	c := check.New(t)
	const eraseLine = "\033[2K"
	cyrillic := strings.TrimSpace(strings.Repeat("абвг ", 9))
	first := strings.Repeat("w", 71)
	a := strings.Repeat("a", 40)
	b := strings.Repeat("b", 40)
	hyperlink := "\033]8;;https://example.com\033\\" + strings.Repeat("b", 38) + "\033]8;;\a"
	controlStrings := "\033_Gf=100;AAAA\033\\\033P$q q\033\\\033^a b\033\\\033Xc d\033\\"
	for _, tc := range []struct {
		prefix  string
		text    string
		want    string
		tabSize string
	}{
		// The budget resets for each input line: line 2 fits on its own even though line 1 nearly exhausted it.
		{text: first + "\naaaa bbbb", want: first + "\naaaa bbbb\n"},
		// Two 40-column words cannot share a 79-column line.
		{text: a + " " + b, want: a + "\n" + b + "\n"},
		// A 40-column and a 38-column word fill the 79-column line exactly.
		{text: a + " " + strings.Repeat("b", 38), want: a + " " + strings.Repeat("b", 38) + "\n"},
		// Nine 4-rune Cyrillic words are 44 visible columns (80 bytes), so they stay on one line.
		{text: cyrillic, want: cyrillic + "\n"},
		// Wide runes take 2 columns: the prefix is 6 columns, leaving 73, and each 3-rune word is 6, so 10 words fit.
		{
			prefix: "日本: ",
			text:   strings.Repeat("日本語 ", 15),
			want: "日本: " + strings.TrimSpace(strings.Repeat("日本語 ", 10)) + "\n      " +
				strings.TrimSpace(strings.Repeat("日本語 ", 5)) + "\n",
		},
		// "→ " is 2 columns (4 bytes), so continuation lines are indented by 2 spaces.
		{prefix: "→ ", text: a + " " + b, want: "→ " + a + "\n  " + b + "\n"},
		// Lines that follow a newline in the text are indented too, except empty ones.
		{prefix: "Error: ", text: "first line\n\nsecond line", want: "Error: first line\n\n       second line\n"},
		// 40 + 1 + 37 columns fit on one line only if the 4-byte erase-line escape is zero-width.
		{
			text: a + " " + eraseLine + strings.Repeat("b", 37),
			want: a + " " + eraseLine + strings.Repeat("b", 37) + "\n",
		},
		// A non-SGR escape in the prefix is likewise zero-width, so it does not widen the continuation indent.
		{prefix: eraseLine + "→ ", text: a + " " + b, want: eraseLine + "→ " + a + "\n  " + b + "\n"},
		// ':' and '>' are parameter bytes too, so colon-form SGR and private-marker escapes are zero-width.
		{
			text: a + " " + "\033[38:2:255:0:0m\033[>4;2m" + strings.Repeat("b", 37),
			want: a + " " + "\033[38:2:255:0:0m\033[>4;2m" + strings.Repeat("b", 37) + "\n",
		},
		// OSC sequences, terminated by either ST or BEL, are zero-width, so a 38-column hyperlink fits after a.
		{
			text: a + " " + hyperlink,
			want: a + " " + hyperlink + "\n",
		},
		// Escape sequences containing spaces, such as an OSC title or a CSI with a space intermediate byte, are kept
		// whole and zero-width, so 40 + 1 + 38 columns fit on one line.
		{
			text: a + " \033]0;My App Title Here\a\033[2 q" + strings.Repeat("b", 38),
			want: a + " \033]0;My App Title Here\a\033[2 q" + strings.Repeat("b", 38) + "\n",
		},
		// APC, DCS, PM and SOS strings are likewise kept whole and zero-width, so 40 + 1 + 38 columns fit on one line.
		{
			text: a + " " + controlStrings + strings.Repeat("b", 38),
			want: a + " " + controlStrings + strings.Repeat("b", 38) + "\n",
		},
		// No-break spaces (U+00A0, U+2007, U+202F) are kept and never wrapped at, so the 39-column word wraps whole.
		{
			text: a + " " + strings.Repeat("b", 33) + "\u00a01\u20072\u202f3",
			want: a + "\n" + strings.Repeat("b", 33) + "\u00a01\u20072\u202f3\n",
		},
		// A tab in the prefix reaches column 8, leaving 71 columns, too few for 40 + 1 + 38, and indents by 8 spaces.
		{
			prefix: "\t",
			text:   a + " " + strings.Repeat("b", 38),
			want:   "\t" + a + "\n        " + strings.Repeat("b", 38) + "\n",
		},
		// With TABSIZE empty, a leading tab is kept and reaches column 8, leaving 71 columns, too few for 40 + 1 + 31.
		{
			text: "\t" + a + " " + strings.Repeat("b", 31),
			want: "\t" + a + "\n" + strings.Repeat("b", 31) + "\n",
		},
		// A TABSIZE that is not positive also falls back to 8.
		{
			text:    "\t" + a + " " + strings.Repeat("b", 31),
			want:    "\t" + a + "\n" + strings.Repeat("b", 31) + "\n",
			tabSize: "0",
		},
		// With TABSIZE=4, a leading tab advances to column 4, leaving 75 columns, enough for 40 + 1 + 34.
		{
			text:    "\t" + a + " " + strings.Repeat("b", 34),
			want:    "\t" + a + " " + strings.Repeat("b", 34) + "\n",
			tabSize: "4",
		},
		// Spaces after a leading escape are kept as indentation and use 4 columns, leaving 75, too few for 40 + 1 + 35.
		{
			text: "\033[1m    " + a + " " + strings.Repeat("b", 35),
			want: "\033[1m    " + a + "\n" + strings.Repeat("b", 35) + "\n",
		},
		// A zero-width word never starts a new line: with no room left for its space, it joins the line without it.
		{
			text: strings.Repeat("a", 79) + " \033[0m",
			want: strings.Repeat("a", 79) + "\033[0m\n",
		},
	} {
		t.Setenv("TABSIZE", tc.tabSize)
		var buf bytes.Buffer
		xterm.NewAnsiWriter(&buf).WrapText(tc.prefix, tc.text)
		c.Equal(tc.want, buf.String(), "TABSIZE=%q WrapText(%q, %q)", tc.tabSize, tc.prefix, tc.text)
	}
}
