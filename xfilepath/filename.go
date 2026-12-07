// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xfilepath

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

// SanitizeName sanitizes a file name by escaping the characters and names that Windows, macOS, or Linux disallow, using
// '@' as the escape character, so that UnsanitizeName can restore the original. "", ".", and ".." become "@0", "@1",
// and "@2"; '@', '/', '\', and ':' become "@3" through "@6"; and characters below U+0020, the other characters Windows
// disallows (< > " | ? *), a dot or space that ends the name, the first character of a Windows reserved device name
// (e.g. "CON" or "nul.txt"), and each byte that is not valid UTF-8 become "@x" followed by the byte's value as two
// uppercase hexadecimal digits. The result can be up to four times as long as name, so it may exceed a file system's
// name length limit (commonly 255 bytes) even when name does not.
func SanitizeName(name string) string {
	if name == "" {
		return "@0"
	}
	if name == "." {
		return "@1"
	}
	if name == ".." {
		return "@2"
	}
	reserved := isReservedDeviceName(name)
	var buffer strings.Builder
	for i := 0; i < len(name); {
		r, size := utf8.DecodeRuneInString(name[i:])
		switch {
		case r == '@':
			buffer.WriteString("@3")
		case r == '/':
			buffer.WriteString("@4")
		case r == '\\':
			buffer.WriteString("@5")
		case r == ':':
			buffer.WriteString("@6")
		case r < ' ', strings.ContainsRune(`<>"|?*`, r), r == utf8.RuneError && size == 1, i == 0 && reserved,
			i == len(name)-1 && (r == '.' || r == ' '):
			fmt.Fprintf(&buffer, "@x%02X", name[i])
		default:
			buffer.WriteString(name[i : i+size])
		}
		i += size
	}
	return buffer.String()
}

// isReservedDeviceName reports whether Windows treats the name as a device, which it does when the part before the
// first dot, ignoring trailing spaces, is a reserved device name.
func isReservedDeviceName(name string) bool {
	if i := strings.IndexByte(name, '.'); i != -1 {
		name = name[:i]
	}
	name = strings.TrimRight(name, " ")
	for _, one := range []string{"CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$"} {
		if strings.EqualFold(name, one) {
			return true
		}
	}
	if len(name) > 3 && (strings.EqualFold(name[:3], "COM") || strings.EqualFold(name[:3], "LPT")) {
		switch name[3:] {
		case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³":
			return true
		}
	}
	return false
}

// UnsanitizeName reverses the effects of a call to SanitizeName.
func UnsanitizeName(name string) string {
	if name == "@0" {
		return ""
	}
	if name == "@1" {
		return "."
	}
	if name == "@2" {
		return ".."
	}
	var buffer strings.Builder
	found := false
	skip := 0
	// Every escape is ASCII, so process bytes rather than runes to keep any that are not valid UTF-8.
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case skip != 0:
			skip--
		case found:
			switch c {
			case '3':
				buffer.WriteByte('@')
			case '4':
				buffer.WriteByte('/')
			case '5':
				buffer.WriteByte('\\')
			case '6':
				buffer.WriteByte(':')
			case 'x':
				if ch, ok := decodeHexEscape(name[i+1:]); ok {
					buffer.WriteByte(ch)
					skip = 2
				} else {
					buffer.WriteString("@x")
				}
			default:
				buffer.WriteByte('@')
				buffer.WriteByte(c)
			}
			found = false
		case c == '@':
			found = true
		default:
			buffer.WriteByte(c)
		}
	}
	if found {
		buffer.WriteByte('@')
	}
	return buffer.String()
}

// decodeHexEscape returns the byte whose value s starts with as two hexadecimal digits, if any.
func decodeHexEscape(s string) (byte, bool) {
	if len(s) < 2 {
		return 0, false
	}
	v, err := strconv.ParseUint(s[:2], 16, 8)
	if err != nil {
		return 0, false
	}
	return byte(v), true
}

// BaseName returns the file name without the directory or extension.
func BaseName(path string) string {
	return TrimExtension(filepath.Base(path))
}

// TrimExtension trims any extension from the path.
func TrimExtension(path string) string {
	// The volume name can contain dots (e.g. `\\host\share.x`), so look for the extension only after it.
	ext := filepath.Ext(path[len(filepath.VolumeName(path)):])
	// Leading dots mark a hidden file (e.g. ".bashrc" or "..foo") or a directory reference ("..") rather than an
	// extension, so if only dots precede what filepath.Ext matched in the final path element there is nothing to trim.
	if strings.Trim(strings.TrimSuffix(filepath.Base(path), ext), ".") == "" {
		return path
	}
	return path[:len(path)-len(ext)]
}
