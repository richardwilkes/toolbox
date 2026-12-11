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
	"bytes"
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	// kauthNone is KAUTH_UID_NONE and KAUTH_GID_NONE, which fchmod_extended takes as leaving the owner or group as
	// it is.
	kauthNone = uintptr(^uint32(0) - 100)
	// keepFileMode is the mode, -1, that fchmod_extended takes as leaving the mode as it is.
	keepFileMode = ^uintptr(0)
	// filesecRemoveACL is _FILESEC_REMOVE_ACL, which fchmod_extended takes as removing the ACL.
	filesecRemoveACL = 1
	// aclCountOffset is the offset of the ACL's entry count in a kauth_filesec, after its magic number and the GUIDs of
	// the owner and group.
	aclCountOffset = 4 + 16 + 16
	// noACL is KAUTH_FILESEC_NOACL, the entry count of the ACL of a file that has none.
	noACL = ^uint32(0)
	// maxACLSize is the size of a kauth_filesec with KAUTH_ACL_MAX_ENTRIES entries, each 24 bytes, after the 8 bytes of
	// the ACL's entry count and flags.
	maxACLSize = aclCountOffset + 8 + 128*24
)

// keepACL gives the file to the ACL of the file from, or removes its own if from has none, unless it has the same one
// already or the OS doesn't let it be given it, as on a file system without ACLs.
func keepACL(from, to *os.File) error {
	want, err := readACL(from)
	if err != nil {
		return err
	}
	have, err := readACL(to)
	if err != nil {
		return err
	}
	if bytes.Equal(want, have) {
		return nil
	}
	defer runtime.KeepAlive(to)
	var errno syscall.Errno
	if want == nil {
		_, _, errno = syscall.Syscall6(syscall.SYS_FCHMOD_EXTENDED, to.Fd(), kauthNone, kauthNone, keepFileMode,
			filesecRemoveACL, 0)
	} else {
		_, _, errno = syscall.Syscall6(syscall.SYS_FCHMOD_EXTENDED, to.Fd(), kauthNone, kauthNone, keepFileMode,
			uintptr(unsafe.Pointer(&want[0])), 0)
	}
	if errno != 0 && !isDenied(errno) {
		return &fs.PathError{Op: "chmod", Path: to.Name(), Err: errno}
	}
	return nil
}

// keepLinkXattrs gives the symlink name in the directory d the extended attributes and ACL of the symlink src, as
// keepXattrs and keepACL give them, through descriptors open on the symlinks themselves, having first given it the mode
// 0o600, as its mode decides who may read them, for keepLinkMode to give it src's mode after.
func keepLinkXattrs(d dirHandle, name, src string) error {
	// Nor waiting for a writer, should src be a FIFO by now.
	from, err := dirHandle{}.OpenFile(src, os.O_RDONLY|unix.O_SYMLINK|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer from.Close() //nolint:errcheck // nothing was written, so there is nothing to lose
	// Readable and writable by its owner, the process, as giving them needs, but by no one else.
	if err = lchmod(d, name, 0o600); err != nil {
		return err
	}
	to, err := d.OpenFile(name, os.O_RDONLY|unix.O_SYMLINK, 0)
	if err != nil {
		return err
	}
	defer to.Close() //nolint:errcheck // what was given is given, or has failed to be, by now
	// otherGroup is false, as limitACL does nothing on macOS.
	if err = keepXattrs(xattrFile{f: from}, xattrFile{f: to}, false); err != nil {
		return err
	}
	return keepACL(from, to)
}

// keepLinkMode gives the symlink name in the directory d, a copy of the symlink fi, from os.Lstat, describes, that
// symlink's mode, which decides who may read its extended attributes, limited as limitGroup limits a file's.
func keepLinkMode(d dirHandle, name string, fi fs.FileInfo) error {
	want, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	have, err := d.Lstat(name)
	if err != nil {
		return err
	}
	mode := uint32(want.Mode) & 0o7777
	if _, group := sameOwner(fi, have); !group {
		both := mode >> 3 & mode & 0o7
		mode = mode&^0o77 | both<<3 | both
	}
	return lchmod(d, name, mode)
}

// lchmod gives the symlink name in the directory d the mode, unless its file system can't give a symlink one.
func lchmod(d dirHandle, name string, mode uint32) error {
	if err := d.do(name, func(dirfd int, name string) error {
		return unix.Fchmodat(dirfd, name, mode, unix.AT_SYMLINK_NOFOLLOW)
	}); err != nil && !errors.Is(err, unix.ENOTSUP) && !errors.Is(err, unix.EOPNOTSUPP) {
		return &fs.PathError{Op: "lchmod", Path: joinPath(d.path, name), Err: err}
	}
	return nil
}

// limitACL does nothing, as no extended attribute holds a macOS ACL, which has no entry for the file's group.
func limitACL(string, []byte, bool) {}

// closedACL returns nil, as no extended attribute holds a macOS ACL.
func closedACL(string, []byte) []byte {
	return nil
}

// aclMaskAndOther reports false, as on macOS a file's group permission bits are its group's, whatever ACL it has.
func aclMaskAndOther(*os.File) (masked bool, other fs.FileMode, err error) {
	return false, 0, nil
}

// aclGroup returns 0o7 for both, as on macOS a file's group permission bits are all its group's, and its other
// permission bits all others', whatever ACL it has.
func aclGroup(*os.File) (group, named fs.FileMode, err error) {
	return 0o7, 0o7, nil
}

// readACL returns the ACL of f, as fstat64_extended gives it, a kauth_filesec in host byte order, or nil if f has none.
func readACL(f *os.File) ([]byte, error) {
	defer runtime.KeepAlive(f)
	var st syscall.Stat_t
	buf := make([]byte, maxACLSize)
	for {
		// buf's size going in, and the ACL's coming out, which is copied to buf only if it has room for it.
		size := uint64(len(buf))
		if _, _, errno := syscall.Syscall6(syscall.SYS_FSTAT64_EXTENDED, f.Fd(), uintptr(unsafe.Pointer(&st)),
			uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, 0); errno != 0 {
			return nil, &fs.PathError{Op: "fstat", Path: f.Name(), Err: errno}
		}
		if size <= uint64(len(buf)) {
			buf = buf[:size]
			break
		}
		buf = make([]byte, size)
	}
	// A file without an ACL has nothing for it, or one with noACL as its entry count.
	if len(buf) < aclCountOffset+4 || binary.NativeEndian.Uint32(buf[aclCountOffset:]) == noACL {
		return nil, nil
	}
	return buf, nil
}
