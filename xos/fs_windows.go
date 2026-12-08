// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xos

import (
	"errors"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// isCrossDevice reports whether err is from a rename that failed because it would cross volumes.
func isCrossDevice(err error) bool {
	return errors.Is(err, windows.ERROR_NOT_SAME_DEVICE)
}

// absPath returns path made absolute, cleaning it as Windows does before following any symlink in it.
func absPath(path string) (string, error) {
	return filepath.Abs(path)
}
