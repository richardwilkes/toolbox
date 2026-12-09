// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

//go:build !windows

package xos

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// isCrossDevice reports whether err is from a rename that failed because it would cross filesystems.
func isCrossDevice(err error) bool {
	return errors.Is(err, syscall.EXDEV)
}

// absPath returns path made absolute without cleaning it, as the OS applies a ".." in it to wherever a symlink before
// it leads.
func absPath(path string) (string, error) {
	if filepath.IsAbs(path) {
		return path, nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return wd + string(filepath.Separator) + path, nil
}

// volumeName is filepath.VolumeName.
func volumeName(path string) string {
	return filepath.VolumeName(path)
}

// isJunction returns false, as only Windows has junctions.
func isJunction(fs.FileInfo) bool {
	return false
}

// readLink returns the target of the symlink at path, which fi describes, or false if it is not one. It never reports a
// junction, as only Windows has junctions.
func readLink(path string, fi fs.FileInfo) (target string, isLink, junction bool, err error) {
	if fi.Mode()&fs.ModeSymlink == 0 {
		return "", false, false, nil
	}
	if target, err = os.Readlink(path); err != nil {
		return "", false, false, err
	}
	return target, true, false, nil
}
