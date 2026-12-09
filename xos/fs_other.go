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

// cutStream returns false, as only Windows has streams of a file picked by a ":" in its name.
func cutStream(string) (file, stream string, found bool) {
	return "", "", false
}

// rename is os.Rename, as only Windows has streams of a file, which a file can't be renamed onto.
func rename(from, to string) error {
	return os.Rename(from, to)
}

// removeIfEmpty leaves path in place, as only on Windows does a SafeFile create a file, for a stream of it, to remove.
func removeIfEmpty(string) error {
	return nil
}

// readSymlink is os.Readlink, as only on Windows does it normalize the target it reads.
func readSymlink(path string) (string, error) {
	return os.Readlink(path)
}

// symlink is os.Symlink, as only Windows makes a symlink to a directory differently from one to a file.
func symlink(oldname, newname string, _ fs.FileInfo) error {
	return os.Symlink(oldname, newname)
}

// isJunction returns false, as only Windows has junctions.
func isJunction(string, fs.FileInfo) (bool, error) {
	return false, nil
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
