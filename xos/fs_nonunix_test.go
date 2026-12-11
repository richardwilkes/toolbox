// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

//go:build !unix

package xos_test

import "testing"

// fileSizeLimit skips the test, as only Unix has a limit on the size of the files a process writes to set.
func fileSizeLimit(t *testing.T) int64 {
	t.Helper()
	t.Skip("only Unix has a file size limit to set")
	return 0
}

// limitFileSize skips the test, as only Unix has a limit on the size of the files a process writes to set.
func limitFileSize(t *testing.T, _ int64, _ func()) {
	t.Helper()
	t.Skip("only Unix has a file size limit to set")
}

// setUmask does nothing, as only Unix has a umask.
func setUmask(*testing.T, int) {}
