// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

//go:build !darwin

package xos

import "os"

// syncBeforeRename is f.Sync, as only macOS has a cheaper way to keep a rename of f from reaching the disk before f's
// content.
func syncBeforeRename(f *os.File) error {
	return f.Sync()
}
