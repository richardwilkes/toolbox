// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xterm

import (
	"strconv"
)

// Kind represents the kind of terminal in use. Its methods return the escape sequence for the described operation, or
// an empty string if the kind doesn't support it. Values outside the range Dumb to Color24 behave as Dumb.
type Kind int

// Possible terminal kinds.
const (
	InvalidKind Kind = iota // Invalid terminal kind
	Dumb                    // No color support nor ANSI codes
	Mono                    // Monochrome, but supports some ANSI codes
	Color4                  // 4-bit (16 colors)
	Color8                  // 8-bit (256 colors)
	Color24                 // 24-bit (16,777,216 colors)
)

const (
	start = "\033["
	end   = "m"
)

var ansi256ToAnsi16 = []uint8{
	// Standard colors
	30, 31, 32, 33, 34, 35, 36, 37, 90, 91, 92, 93, 94, 95, 96, 97,
	// 6x6x6 color cube
	30, 30, 30, 34, 34, 34, 30, 30, 34, 34, 34, 34, 32, 32, 90, 34, 34, 34,
	32, 32, 36, 36, 36, 36, 32, 32, 36, 36, 36, 36, 32, 32, 92, 36, 36, 36,
	30, 30, 30, 34, 34, 34, 30, 90, 90, 34, 34, 34, 32, 90, 90, 90, 94, 94,
	32, 32, 90, 36, 36, 94, 32, 32, 92, 36, 36, 96, 32, 92, 92, 92, 96, 96,
	30, 30, 90, 90, 34, 94, 31, 90, 90, 90, 94, 94, 90, 90, 90, 90, 94, 94,
	33, 90, 90, 90, 94, 94, 33, 92, 92, 92, 96, 96, 92, 92, 92, 92, 96, 96,
	31, 31, 90, 35, 35, 35, 31, 31, 90, 35, 35, 35, 31, 90, 90, 90, 94, 94,
	33, 33, 90, 37, 37, 94, 33, 33, 92, 37, 37, 37, 33, 92, 92, 92, 37, 96,
	31, 31, 31, 35, 35, 35, 31, 31, 91, 35, 35, 35, 31, 91, 91, 35, 35, 95,
	33, 33, 91, 37, 37, 95, 33, 33, 93, 37, 37, 37, 33, 93, 93, 93, 37, 97,
	31, 31, 91, 35, 35, 35, 31, 91, 91, 35, 35, 95, 31, 91, 91, 91, 95, 95,
	33, 91, 91, 91, 95, 95, 33, 93, 93, 93, 37, 97, 33, 93, 93, 93, 97, 97,
	// Greyscale
	30, 30, 30, 30, 30, 90, 90, 90, 90, 90, 90, 90,
	90, 90, 90, 37, 37, 37, 37, 37, 37, 37, 97, 97,
}

func (k Kind) usesANSI() bool {
	return k >= Mono && k <= Color24
}

func (k Kind) usesColor() bool {
	return k >= Color4 && k <= Color24
}

// Bell causes the bell to sound.
func (k Kind) Bell() string {
	return "\007"
}

// Reset colors and styles.
func (k Kind) Reset() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[m"
}

// Up moves the cursor up 'count' rows, stopping at the top edge of the screen. A 'count' less than 1 yields an empty
// string.
func (k Kind) Up(count int) string {
	if !k.usesANSI() || count < 1 {
		return ""
	}
	return start + strconv.Itoa(count) + "A"
}

// Down moves the cursor down 'count' rows, stopping at the bottom edge of the screen. A 'count' less than 1 yields an
// empty string.
func (k Kind) Down(count int) string {
	if !k.usesANSI() || count < 1 {
		return ""
	}
	return start + strconv.Itoa(count) + "B"
}

// Right moves the cursor right 'count' columns, stopping at the right edge of the screen. A 'count' less than 1 yields
// an empty string.
func (k Kind) Right(count int) string {
	if !k.usesANSI() || count < 1 {
		return ""
	}
	return start + strconv.Itoa(count) + "C"
}

// Left moves the cursor left 'count' columns, stopping at the left edge of the screen. A 'count' less than 1 yields an
// empty string.
func (k Kind) Left(count int) string {
	if !k.usesANSI() || count < 1 {
		return ""
	}
	return start + strconv.Itoa(count) + "D"
}

// Position the cursor at 'row' and 'column'. Both values are 1-based; values less than 1 are treated as 1.
func (k Kind) Position(row, column int) string {
	if !k.usesANSI() {
		return ""
	}
	return start + strconv.Itoa(max(row, 1)) + ";" + strconv.Itoa(max(column, 1)) + "H"
}

// Clear clears the screen.
func (k Kind) Clear() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[2J"
}

// ClearToStart clears the screen from the cursor to the beginning of the screen.
func (k Kind) ClearToStart() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[1J"
}

// ClearToEnd clears the screen from the cursor to the end of the screen.
func (k Kind) ClearToEnd() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[J"
}

// EraseLine clears the current row.
func (k Kind) EraseLine() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[2K"
}

// EraseLineToStart clears from the cursor position to the start of the current row.
func (k Kind) EraseLineToStart() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[1K"
}

// EraseLineToEnd clears from the cursor position to the end of the current row.
func (k Kind) EraseLineToEnd() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[K"
}

// SavePosition saves the current cursor position.
func (k Kind) SavePosition() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[s"
}

// RestorePosition restores the previously saved cursor position.
func (k Kind) RestorePosition() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[u"
}

// HideCursor makes the cursor invisible.
func (k Kind) HideCursor() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[?25l"
}

// ShowCursor makes the cursor visible.
func (k Kind) ShowCursor() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[?25h"
}

// Bold turns on bold text formatting.
func (k Kind) Bold() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[1m"
}

// NoBold turns off bold and dim text formatting.
func (k Kind) NoBold() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[22m"
}

// Dim turns on dim text formatting.
func (k Kind) Dim() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[2m"
}

// NoDim turns off dim and bold text formatting.
func (k Kind) NoDim() string {
	return k.NoBold()
}

// Italic turns on italic text formatting.
func (k Kind) Italic() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[3m"
}

// NoItalic turns off italic text formatting.
func (k Kind) NoItalic() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[23m"
}

// Underline turns on underline text formatting.
func (k Kind) Underline() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[4m"
}

// NoUnderline turns off underline text formatting.
func (k Kind) NoUnderline() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[24m"
}

// Blink turns on blink text formatting.
func (k Kind) Blink() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[5m"
}

// NoBlink turns off blink text formatting.
func (k Kind) NoBlink() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[25m"
}

// Inverse turns on inverse text formatting (foreground and background colors are swapped).
func (k Kind) Inverse() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[7m"
}

// NoInverse turns off inverse text formatting.
func (k Kind) NoInverse() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[27m"
}

// StrikeThrough turns on strikethrough text formatting.
func (k Kind) StrikeThrough() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[9m"
}

// NoStrikeThrough turns off strikethrough text formatting.
func (k Kind) NoStrikeThrough() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[29m"
}

// Overline turns on overline text formatting.
func (k Kind) Overline() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[53m"
}

// NoOverline turns off overline text formatting.
func (k Kind) NoOverline() string {
	if !k.usesANSI() {
		return ""
	}
	return "\033[55m"
}

// Black foreground.
func (k Kind) Black() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[30m"
}

// Red foreground.
func (k Kind) Red() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[31m"
}

// Green foreground.
func (k Kind) Green() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[32m"
}

// Yellow foreground.
func (k Kind) Yellow() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[33m"
}

// Blue foreground.
func (k Kind) Blue() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[34m"
}

// Magenta foreground.
func (k Kind) Magenta() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[35m"
}

// Cyan foreground.
func (k Kind) Cyan() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[36m"
}

// White foreground.
func (k Kind) White() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[37m"
}

// Grey foreground. Same as BrightBlack.
func (k Kind) Grey() string {
	return k.BrightBlack()
}

// Gray foreground. Same as BrightBlack.
func (k Kind) Gray() string {
	return k.BrightBlack()
}

// BrightBlack foreground.
func (k Kind) BrightBlack() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[90m"
}

// BrightRed foreground.
func (k Kind) BrightRed() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[91m"
}

// BrightGreen foreground.
func (k Kind) BrightGreen() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[92m"
}

// BrightYellow foreground.
func (k Kind) BrightYellow() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[93m"
}

// BrightBlue foreground.
func (k Kind) BrightBlue() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[94m"
}

// BrightMagenta foreground.
func (k Kind) BrightMagenta() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[95m"
}

// BrightCyan foreground.
func (k Kind) BrightCyan() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[96m"
}

// BrightWhite foreground.
func (k Kind) BrightWhite() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[97m"
}

// FgReset resets the foreground color to the default.
func (k Kind) FgReset() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[39m"
}

// BgBlack background.
func (k Kind) BgBlack() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[40m"
}

// BgRed background.
func (k Kind) BgRed() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[41m"
}

// BgGreen background.
func (k Kind) BgGreen() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[42m"
}

// BgYellow background.
func (k Kind) BgYellow() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[43m"
}

// BgBlue background.
func (k Kind) BgBlue() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[44m"
}

// BgMagenta background.
func (k Kind) BgMagenta() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[45m"
}

// BgCyan background.
func (k Kind) BgCyan() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[46m"
}

// BgWhite background.
func (k Kind) BgWhite() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[47m"
}

// BgGrey background. Same as BgBrightBlack.
func (k Kind) BgGrey() string {
	return k.BgBrightBlack()
}

// BgGray background. Same as BgBrightBlack.
func (k Kind) BgGray() string {
	return k.BgBrightBlack()
}

// BgBrightBlack background.
func (k Kind) BgBrightBlack() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[100m"
}

// BgBrightRed background.
func (k Kind) BgBrightRed() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[101m"
}

// BgBrightGreen background.
func (k Kind) BgBrightGreen() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[102m"
}

// BgBrightYellow background.
func (k Kind) BgBrightYellow() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[103m"
}

// BgBrightBlue background.
func (k Kind) BgBrightBlue() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[104m"
}

// BgBrightMagenta background.
func (k Kind) BgBrightMagenta() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[105m"
}

// BgBrightCyan background.
func (k Kind) BgBrightCyan() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[106m"
}

// BgBrightWhite background.
func (k Kind) BgBrightWhite() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[107m"
}

// BgReset resets the background color to the default.
func (k Kind) BgReset() string {
	if !k.usesColor() {
		return ""
	}
	return "\033[49m"
}

// Color256 sets the foreground color using an 8-bit ANSI color code.
//
// See https://en.wikipedia.org/wiki/ANSI_escape_code#8-bit.
func (k Kind) Color256(color uint8) string {
	switch k {
	case Color4:
		return start + strconv.Itoa(int(ansi256ToAnsi16[color])) + end
	case Color8, Color24:
		return "\033[38;5;" + strconv.Itoa(int(color)) + end
	default:
		return ""
	}
}

// BgColor256 sets the background color using an 8-bit ANSI color code.
//
// See https://en.wikipedia.org/wiki/ANSI_escape_code#8-bit.
func (k Kind) BgColor256(color uint8) string {
	switch k {
	case Color4:
		return start + strconv.Itoa(int(ansi256ToAnsi16[color]+10)) + end
	case Color8, Color24:
		return "\033[48;5;" + strconv.Itoa(int(color)) + end
	default:
		return ""
	}
}

// RGB sets the foreground color using RGB values.
func (k Kind) RGB(r, g, b uint8) string {
	switch k {
	case Color4:
		return start + strconv.Itoa(int(ansi256ToAnsi16[rgbToAnsi256(r, g, b)])) + end
	case Color8:
		return k.Color256(rgbToAnsi256(r, g, b))
	case Color24:
		return "\033[38;2;" + strconv.Itoa(int(r)) + ";" + strconv.Itoa(int(g)) + ";" + strconv.Itoa(int(b)) + end
	default:
		return ""
	}
}

// BgRGB sets the background color using RGB values.
func (k Kind) BgRGB(r, g, b uint8) string {
	switch k {
	case Color4:
		return start + strconv.Itoa(int(ansi256ToAnsi16[rgbToAnsi256(r, g, b)]+10)) + end
	case Color8:
		return k.BgColor256(rgbToAnsi256(r, g, b))
	case Color24:
		return "\033[48;2;" + strconv.Itoa(int(r)) + ";" + strconv.Itoa(int(g)) + ";" + strconv.Itoa(int(b)) + end
	default:
		return ""
	}
}

func rgbToAnsi256(red, green, blue uint8) uint8 {
	if red == green && green == blue {
		// The greyscale ramp (232-255) has levels 8, 18, ..., 238; the cube's greys are 16, 59, 102, 145, 188 and 231.
		ramp := min((max(red, 8)-3)/10, 23)
		cube := rgbTo256s(red)
		if absDiff(red, 8+10*ramp) < absDiff(red, cubeLevel(cube)) {
			return 232 + ramp
		}
		return 16 + 43*cube
	}
	return 16 + 36*rgbTo256s(red) + 6*rgbTo256s(green) + rgbTo256s(blue)
}

func absDiff(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}

// cubeLevel returns the channel value of color cube level 'index'.
func cubeLevel(index uint8) uint8 {
	if index == 0 {
		return 0
	}
	return 55 + 40*index
}

// rgbTo256s returns the index of the color cube level (0, 95, 135, 175, 215 or 255) nearest to 'value'.
func rgbTo256s(value uint8) uint8 {
	switch {
	case value < 48:
		return 0
	case value < 115:
		return 1
	default:
		return (value - 35) / 40
	}
}
