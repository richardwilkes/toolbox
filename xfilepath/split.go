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
	"path/filepath"
	"strings"
)

// Split a path into its component parts. In the case of a full path, the first element will be filepath.Separator,
// possibly prefixed by a volume name. In the case of a relative path, the first element will be ".", likewise possibly
// prefixed by a volume name (e.g. "C:." for the drive-relative path `C:foo`).
func Split(path string) []string {
	path = filepath.Clean(path)
	sep := string(filepath.Separator)
	volName := filepath.VolumeName(path)
	if volName != "" && strings.Trim(volName, sep) == "" {
		// On Windows, filepath.VolumeName reports the leading separators of a path such as "//" or "////foo" as a
		// volume name even though they name neither a host nor a share. Discard it, leaving a rooted path.
		volName = ""
	}
	path = path[len(volName):]
	// Split at the separators rather than with filepath.Dir, which would take a drive specifier or device prefix that
	// what follows the volume name starts with (e.g. `D:` in `C:D:foo`) as another volume name and never reduce it.
	isSep := func(r rune) bool { return r == '/' || r == filepath.Separator }
	result := []string{"."}
	if path == "" || isSep(rune(path[0])) {
		// A path that was nothing but a volume name (e.g. `\\host\share`) denotes that volume's root.
		result[0] = sep
	}
	for _, part := range strings.FieldsFunc(path, isSep) {
		// filepath.Clean leaves "." only as the whole path or as a prefix that keeps the rest from reading as a volume.
		if part != "." {
			result = append(result, part)
		}
	}
	if volName != "" {
		result[0] = volName + result[0]
	}
	return result
}
