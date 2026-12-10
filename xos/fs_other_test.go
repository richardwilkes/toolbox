// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

//go:build !windows

package xos_test

import (
	"os"
	"syscall"
	"testing"
)

// errTooManyLinks is the error the OS fails to open a path with for having more symlinks than it follows.
const errTooManyLinks = syscall.ELOOP

// createJunction fails the test, as only Windows has junctions.
func createJunction(t *testing.T, _, _ string) {
	t.Helper()
	t.Fatal("junctions are Windows only")
}

// createSymlink fails the test, as only Windows has reparse data.
func createSymlink(t *testing.T, _, _, _ string, _ bool) {
	t.Helper()
	t.Fatal("raw symlinks are Windows only")
}

// readPrintName fails the test, as only Windows has reparse data.
func readPrintName(t *testing.T, _ string) string {
	t.Helper()
	t.Fatal("print names are Windows only")
	return ""
}

// adminSharePath fails the test, as only Windows has admin shares.
func adminSharePath(t *testing.T, _ string) string {
	t.Helper()
	t.Fatal("admin shares are Windows only")
	return ""
}

// makeUnreadable keeps the file at path from being opened for reading by removing its permissions, or skips the test if
// run by root, which needs none.
func makeUnreadable(t *testing.T, path string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root reads a file whatever its permissions")
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
}

// denyCreating fails the test, as POSIX permissions can't deny creating a file in a directory without denying removing
// one.
func denyCreating(t *testing.T, _ string) {
	t.Helper()
	t.Fatal("denying only creation is Windows only")
}

// ntDevicePath fails the test, as only Windows has NT device paths.
func ntDevicePath(t *testing.T, _ string) string {
	t.Helper()
	t.Fatal("NT device paths are Windows only")
	return ""
}
