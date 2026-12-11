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
	"time"

	"golang.org/x/sys/unix"
)

// dirHandle is a directory, in which files are made, renamed and removed by name. It is held open, so that no path to
// them need fit in PATH_MAX, as one to a temporary file there may not where one to the file it is to replace does. One
// that can't be read, such as a drop box, can't be opened, so the nearest one above it in its path that can be is held
// open instead, with the path from there joined to their names, as looking a name up needs only search permission.
type dirHandle struct {
	dir    *os.File // the directory held open, or nil for the working directory
	prefix string   // the path from dir to the directory, or "" if dir is the directory
	path   string   // the directory's path, naming its files in errors, or "" for the working directory
}

// openDir opens the directory at path, relative to d unless it is absolute, as the OS resolves it from there rather
// than by d's path joined to it, which may be too long for the OS, or d's own directory if path is "".
func (d dirHandle) openDir(path string) (dirHandle, error) {
	if filepath.IsAbs(path) {
		d = dirHandle{}
	}
	sub := dirHandle{path: joinPath(d.path, path)}
	var fd int
	err := d.do(path, func(dirfd int, name string) (err error) {
		if name == "" {
			name = "."
		}
		fd, err = unix.Openat(dirfd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		return err
	})
	if err == nil {
		sub.dir = os.NewFile(uintptr(fd), sub.path)
		return sub, nil
	}
	if !errors.Is(err, fs.ErrPermission) {
		return dirHandle{}, &fs.PathError{Op: openOp, Path: sub.path, Err: err}
	}
	// It can't be read, so the directory above it in path is opened instead.
	end := len(path)
	for end > 0 && path[end-1] == '/' {
		end--
	}
	if end == 0 {
		// There is no directory above it in path: it is the root, used by its path, or d's own directory, used as d
		// is, with a copy of d's descriptor.
		sub.prefix = d.prefix + path
		if d.dir != nil {
			fd, err = unix.FcntlInt(d.dir.Fd(), unix.F_DUPFD_CLOEXEC, 0)
			runtime.KeepAlive(d.dir)
			if err != nil {
				return dirHandle{}, &fs.PathError{Op: openOp, Path: sub.path, Err: err}
			}
			sub.dir = os.NewFile(uintptr(fd), sub.path)
		}
		return sub, nil
	}
	i := strings.LastIndexByte(path[:end], '/') + 1
	parent, err := d.openDir(path[:i])
	if err != nil {
		return dirHandle{}, err
	}
	parent.prefix = joinPath(parent.prefix, path[i:end]) + "/"
	parent.path = sub.path
	return parent, nil
}

// do calls f with the descriptor of the directory held open, or AT_FDCWD if none is, and the path from there to name
// in the directory, again if a signal interrupts it, as os does.
func (d dirHandle) do(name string, f func(dirfd int, name string) error) error {
	dirfd := unix.AT_FDCWD
	if d.dir != nil {
		dirfd = int(d.dir.Fd())
	}
	name = joinPath(d.prefix, name)
	err := f(dirfd, name)
	for errors.Is(err, unix.EINTR) {
		err = f(dirfd, name)
	}
	runtime.KeepAlive(d.dir)
	return err
}

// Close closes the directory held open, if any.
func (d dirHandle) Close() error {
	if d.dir == nil {
		return nil
	}
	return d.dir.Close()
}

// OpenFile is os.OpenFile for name in the directory, except that it gives the setuid, setgid and sticky bits of perm
// only to a file it creates with O_EXCL, by a chmod after, ignoring failing to, as os.OpenFile does on some systems for
// the sticky bit.
func (d dirHandle) OpenFile(name string, flag int, perm fs.FileMode) (*os.File, error) {
	var fd int
	if err := d.do(name, func(dirfd int, name string) (err error) {
		fd, err = unix.Openat(dirfd, name, flag|unix.O_CLOEXEC, uint32(perm.Perm()))
		return err
	}); err != nil {
		return nil, &fs.PathError{Op: openOp, Path: joinPath(d.path, name), Err: err}
	}
	f := os.NewFile(uintptr(fd), joinPath(d.path, name))
	if special := perm & (fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky); special != 0 &&
		flag&(os.O_CREATE|os.O_EXCL) == os.O_CREATE|os.O_EXCL {
		if fi, statErr := f.Stat(); statErr == nil {
			_ = f.Chmod(fi.Mode().Perm() | special) //nolint:errcheck // see above
		}
	}
	return f, nil
}

// Lstat is os.Lstat for name in the directory.
func (d dirHandle) Lstat(name string) (fs.FileInfo, error) {
	return d.stat("lstat", name, unix.AT_SYMLINK_NOFOLLOW)
}

// Stat is os.Stat for name in the directory.
func (d dirHandle) Stat(name string) (fs.FileInfo, error) {
	return d.stat("stat", name, 0)
}

// stat is Lstat if flags has AT_SYMLINK_NOFOLLOW, or else Stat, which op names.
func (d dirHandle) stat(op, name string, flags int) (fs.FileInfo, error) {
	fi := &fileStat{name: filepath.Base(name)}
	if err := d.do(name, func(dirfd int, name string) error {
		return unix.Fstatat(dirfd, name, &fi.sys, flags)
	}); err != nil {
		return nil, &fs.PathError{Op: op, Path: joinPath(d.path, name), Err: err}
	}
	return fi, nil
}

// Readlink is os.Readlink for name in the directory.
func (d dirHandle) Readlink(name string) (string, error) {
	for size := 128; ; size *= 2 {
		buf := make([]byte, size)
		var n int
		if err := d.do(name, func(dirfd int, name string) (err error) {
			n, err = unix.Readlinkat(dirfd, name, buf)
			return err
		}); err != nil {
			return "", &fs.PathError{Op: "readlink", Path: joinPath(d.path, name), Err: err}
		}
		if n < size {
			return string(buf[:n]), nil
		}
	}
}

// Remove is os.Remove for name in the directory.
func (d dirHandle) Remove(name string) error {
	err := d.do(name, func(dirfd int, name string) error { return unix.Unlinkat(dirfd, name, 0) })
	if err == nil {
		return nil
	}
	dirErr := d.do(name, func(dirfd int, name string) error { return unix.Unlinkat(dirfd, name, unix.AT_REMOVEDIR) })
	if dirErr == nil {
		return nil
	}
	// As os.Remove does, the error from removing it as a directory is reported unless it isn't one.
	if !errors.Is(dirErr, unix.ENOTDIR) {
		err = dirErr
	}
	return &fs.PathError{Op: "remove", Path: joinPath(d.path, name), Err: err}
}

// Rename is os.Rename for names in the directory.
func (d dirHandle) Rename(oldname, newname string) error {
	if err := d.do(oldname, func(dirfd int, name string) error {
		return unix.Renameat(dirfd, name, dirfd, joinPath(d.prefix, newname))
	}); err != nil {
		return &os.LinkError{Op: "rename", Old: joinPath(d.path, oldname), New: joinPath(d.path, newname), Err: err}
	}
	return nil
}

// symlink is os.Symlink for name in the directory. It needs no fs.FileInfo for what target leads to, as only Windows
// makes a symlink to a directory differently from one to a file.
func (d dirHandle) symlink(target, name string, _ fs.FileInfo) error {
	if err := d.do(name, func(dirfd int, name string) error {
		return unix.Symlinkat(target, dirfd, name)
	}); err != nil {
		return &os.LinkError{Op: "symlink", Old: target, New: joinPath(d.path, name), Err: err}
	}
	return nil
}

// keepLinkMetadata gives the symlink name in the directory, a copy of the symlink src, which fi, from os.Lstat,
// describes, src's modification time, unless its file system can't set it, what keepLinkXattrs gives it of src, src's
// owner and group, as far as the OS lets it, and what keepLinkMode gives it.
func (d dirHandle) keepLinkMetadata(name, src string, fi fs.FileInfo) error {
	// UTIME_OMIT, which leaves the access time as it is, as copyFileTo does.
	omit := int64(-2)
	if runtime.GOOS == LinuxOS {
		omit = 1<<30 - 2
	}
	ts := []unix.Timespec{{Nsec: omit}, unix.NsecToTimespec(fi.ModTime().UnixNano())}
	if err := d.do(name, func(dirfd int, name string) error {
		return unix.UtimesNanoAt(dirfd, name, ts, unix.AT_SYMLINK_NOFOLLOW)
	}); err != nil && !errors.Is(err, unix.ENOTSUP) && !errors.Is(err, unix.EOPNOTSUPP) {
		return &fs.PathError{Op: "chtimes", Path: joinPath(d.path, name), Err: err}
	}
	if err := keepLinkXattrs(d, name, src); err != nil {
		return err
	}
	want, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	if err := chownAsAllowed(int(want.Uid), int(want.Gid), func(uid, gid int) error {
		if err := d.do(name, func(dirfd int, name string) error {
			return unix.Fchownat(dirfd, name, uid, gid, unix.AT_SYMLINK_NOFOLLOW)
		}); err != nil {
			return &fs.PathError{Op: "lchown", Path: joinPath(d.path, name), Err: err}
		}
		return nil
	}); err != nil {
		return err
	}
	// Last, as a chown may clear the setuid and setgid bits, and the mode may deny the access keepLinkXattrs needs.
	return keepLinkMode(d, name, fi)
}

// createTemp is OpenFile for temp with O_RDWR|O_CREATE|O_EXCL and perm, and reports false, as only on Windows does a
// temporary file need more to keep its data private than the mode, or anything of the file it is to replace or be a
// copy of.
func (d dirHandle) createTemp(temp, _ string, perm fs.FileMode, _ fs.FileInfo) (*os.File, bool, error) {
	f, err := d.OpenFile(temp, os.O_RDWR|os.O_CREATE|os.O_EXCL, perm)
	return f, false, err
}

// replace is Rename, as only Windows has streams of a file, which a file can't be renamed onto. It ignores private, as
// only on Windows can createTemp report it.
func (d dirHandle) replace(from, to string, _ bool) error {
	return d.Rename(from, to)
}

// renameCopy is Rename, as copyMetadata, or for a symlink keepLinkMetadata, has given the copy what it keeps of the
// file it is a copy of, which only on Windows is given as the copy is renamed.
func (d dirHandle) renameCopy(tmp, name, _ string) error {
	return d.Rename(tmp, name)
}

// fileStat is the fs.FileInfo of a file in a dirHandle, as os gives it.
type fileStat struct {
	name string
	sys  unix.Stat_t
}

// Name returns the file's name.
func (fi *fileStat) Name() string {
	return fi.name
}

// Size returns the file's length in bytes.
func (fi *fileStat) Size() int64 {
	return fi.sys.Size
}

// Mode returns the file's mode bits.
func (fi *fileStat) Mode() fs.FileMode {
	mode := fs.FileMode(fi.sys.Mode & 0o777)
	switch fi.sys.Mode & unix.S_IFMT {
	case unix.S_IFBLK:
		mode |= fs.ModeDevice
	case unix.S_IFCHR:
		mode |= fs.ModeDevice | fs.ModeCharDevice
	case unix.S_IFDIR:
		mode |= fs.ModeDir
	case unix.S_IFIFO:
		mode |= fs.ModeNamedPipe
	case unix.S_IFLNK:
		mode |= fs.ModeSymlink
	case unix.S_IFSOCK:
		mode |= fs.ModeSocket
	}
	if fi.sys.Mode&unix.S_ISUID != 0 {
		mode |= fs.ModeSetuid
	}
	if fi.sys.Mode&unix.S_ISGID != 0 {
		mode |= fs.ModeSetgid
	}
	if fi.sys.Mode&unix.S_ISVTX != 0 {
		mode |= fs.ModeSticky
	}
	return mode
}

// ModTime returns the file's modification time.
func (fi *fileStat) ModTime() time.Time {
	return time.Unix(fi.sys.Mtim.Unix())
}

// IsDir reports whether the file is a directory.
func (fi *fileStat) IsDir() bool {
	return fi.Mode().IsDir()
}

// Sys returns the *unix.Stat_t the file's information came from.
func (fi *fileStat) Sys() any {
	return &fi.sys
}
