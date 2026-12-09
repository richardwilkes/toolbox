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
	"strings"
	"syscall"

	"github.com/richardwilkes/toolbox/v2/errs"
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

// removeIfEmpty leaves path in place, as only on Windows does a SafeFile create a file, for a stream of it, to remove.
func removeIfEmpty(string) error {
	return nil
}

// readSymlink is os.Readlink, as only on Windows does it normalize the target it reads.
func readSymlink(path string) (string, error) {
	return os.Readlink(path)
}

// openDir opens the directory at path, or the working directory if path is "".
func openDir(path string) (dirHandle, error) {
	return dirHandle{}.openDir(path)
}

// openTarget opens the directory holding the file that opening filename to write to it, creating the file if need be,
// leads to, and returns the file's name in it: filename's last name or, if that is a symlink, its target's, and so on.
// Unlike walkPath, it leaves the directories in each path for the OS to follow, from the directory holding the symlink
// for a relative target, rather than making the path absolute and replacing each symlink in it with its target, any of
// which can make it too long for the OS.
func openTarget(filename string) (dir dirHandle, name string, err error) {
	path := filename
	for links := 0; ; links++ {
		i := strings.LastIndexByte(path, '/') + 1
		// dir is the working directory at first, and after that the one holding the symlink, in which a target with no
		// directory in it names a file.
		if links == 0 || i > 0 {
			next, openErr := dir.openDir(path[:i])
			_ = dir.Close() //nolint:errcheck // nothing was made in it
			if openErr != nil {
				return dirHandle{}, "", errs.Wrap(openErr)
			}
			dir = next
		}
		name = path[i:]
		switch {
		case name == "" || name == "." || name == "..": // from a symlink's target
			err = &fs.PathError{Op: openOp, Path: filename, Err: syscall.EISDIR}
		case links > 255:
			err = errs.Newf("too many symlinks in %s", filename)
		default:
			var fi fs.FileInfo
			if fi, err = dir.Lstat(name); errors.Is(err, fs.ErrNotExist) ||
				(err == nil && fi.Mode()&fs.ModeSymlink == 0) {
				return dir, name, nil
			}
			if err == nil {
				path, err = dir.Readlink(name)
			}
		}
		if err != nil {
			_ = dir.Close() //nolint:errcheck // nothing was made in it
			return dirHandle{}, "", errs.Wrap(err)
		}
	}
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
