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
	"runtime"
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

// keepMetadata gives the temporary file the owner and group of the file it is to replace, if that exists, as far as the
// OS lets it, and the extended attributes keepXattrs gives it. Of the rest of what describes that file, keepMode gives
// the temporary file its mode.
func (f *SafeFile) keepMetadata() error {
	// Not through a symlink, as only the name is replaced, nor waiting for a writer, should it be a FIFO by now.
	target, err := f.dir.OpenFile(f.target, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	defer target.Close() //nolint:errcheck // nothing was written, so there is nothing to lose
	fi, err := target.Stat()
	if err != nil {
		return err
	}
	if err = f.keepOwner(fi); err != nil {
		return err
	}
	return keepXattrs(target, f.File)
}

// keepOwner gives the temporary file the owner and group of the file fi describes, as far as the OS lets it. Only what
// differs is changed, as the temporary file usually has both already.
func (f *SafeFile) keepOwner(fi fs.FileInfo) error {
	want, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	tempInfo, err := f.Stat()
	if err != nil {
		return err
	}
	have, ok := tempInfo.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	uid, gid := -1, -1
	if have.Uid != want.Uid {
		uid = int(want.Uid)
	}
	if have.Gid != want.Gid {
		gid = int(want.Gid)
	}
	if uid == -1 && gid == -1 {
		return nil
	}
	// Only a privileged process may give a file away, and any other only a group it is in, nor may any give an ID that
	// isn't valid there, such as in a user namespace.
	err = f.Chown(uid, gid)
	if uid != -1 && gid != -1 && (isDenied(err) || errors.Is(err, syscall.EINVAL)) {
		err = f.Chown(-1, gid)
	}
	if isDenied(err) || errors.Is(err, syscall.EINVAL) {
		return nil
	}
	return err
}

// isDenied reports whether err is from the OS not letting a file be changed as asked, or not supporting the change, as
// a FUSE file system that doesn't implement chown reports with ENOSYS.
func isDenied(err error) bool {
	return errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.ENOTSUP) ||
		errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.ENOSYS)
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
	// The OS counts the symlinks it follows in those directories toward its limit for the whole of filename, so only it
	// can tell whether that is exceeded.
	if _, statErr := os.Stat(filename); errors.Is(statErr, syscall.ELOOP) {
		return dirHandle{}, "", errs.Wrap(statErr)
	}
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
		case links > maxReparses:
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

// maxReparses is the number of symlinks the OS follows in a path before failing with ELOOP, its MAXSYMLINKS: 40 on
// Linux and 32 on macOS.
var maxReparses = func() int {
	if runtime.GOOS == LinuxOS {
		return 40
	}
	return 32
}()

// volumeReparses returns 0, as only Windows counts links followed to reach a volume.
func volumeReparses(string) int {
	return 0
}

// readLink returns the target of the symlink at path, which fi describes, and 1, the links followed in following it, or
// 0 if it is not one. It never reports a junction, as only Windows has junctions.
func readLink(path string, fi fs.FileInfo) (target string, reparses int, junction bool, err error) {
	if fi.Mode()&fs.ModeSymlink == 0 {
		return "", 0, false, nil
	}
	if target, err = os.Readlink(path); err != nil {
		return "", 0, false, err
	}
	return target, 1, false, nil
}
