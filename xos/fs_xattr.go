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
	"bytes"
	"errors"
	"io/fs"
	"os"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// skippedXattrs are the extended attributes keepXattrs leaves as they are, as they grant privileges to, or vouch for,
// what a file held, which Linux removes or recomputes once the file is written to.
var skippedXattrs = []string{"security.capability", "security.evm", "security.ima"}

// xattrFile is a file whose extended attributes are read or given: f, or if f is nil, the symlink at path itself, as
// Linux can't open one to read or give them, which name names in errors.
type xattrFile struct {
	f    *os.File
	path string
	name string
}

// Name returns the name of the file.
func (x xattrFile) Name() string {
	if x.f != nil {
		return x.f.Name()
	}
	return x.name
}

// list is flistxattr, or for a symlink, llistxattr.
func (x xattrFile) list(dest []byte) (int, error) {
	if x.f == nil {
		return unix.Llistxattr(x.path, dest)
	}
	defer runtime.KeepAlive(x.f)
	return unix.Flistxattr(int(x.f.Fd()), dest)
}

// get is fgetxattr, or for a symlink, lgetxattr.
func (x xattrFile) get(attr string, dest []byte) (int, error) {
	if x.f == nil {
		return unix.Lgetxattr(x.path, attr, dest)
	}
	defer runtime.KeepAlive(x.f)
	return unix.Fgetxattr(int(x.f.Fd()), attr, dest)
}

// set is fsetxattr, or for a symlink, lsetxattr.
func (x xattrFile) set(attr string, value []byte) error {
	if x.f == nil {
		return unix.Lsetxattr(x.path, attr, value, 0)
	}
	defer runtime.KeepAlive(x.f)
	return unix.Fsetxattr(int(x.f.Fd()), attr, value, 0)
}

// remove is fremovexattr, or for a symlink, lremovexattr.
func (x xattrFile) remove(attr string) error {
	if x.f == nil {
		return unix.Lremovexattr(x.path, attr)
	}
	defer runtime.KeepAlive(x.f)
	return unix.Fremovexattr(int(x.f.Fd()), attr)
}

// keepXattrs gives the file to the extended attributes of the file from, which on Linux include its POSIX ACL, setting
// only those it doesn't have with the same value, and removes any others, except those in skippedXattrs and those the
// OS doesn't let it give or remove. It gives each the value limitACL leaves of it, passing on otherGroup, which is true
// if to doesn't have from's group, after the one closedACL gives for it, if any.
func keepXattrs(from, to xattrFile, otherGroup bool) error {
	want, err := listXattrs(from)
	if err != nil {
		return err
	}
	have, err := listXattrs(to)
	if err != nil {
		return err
	}
	for _, name := range have {
		if !slices.Contains(want, name) && !slices.Contains(skippedXattrs, name) {
			if err = to.remove(name); err != nil && !isDenied(err) {
				return &fs.PathError{Op: "removexattr", Path: to.Name(), Err: err}
			}
		}
	}
	// Those in the system namespace last, as one may be an ACL that denies the owner the write access that giving one
	// in the user namespace needs.
	rank := func(name string) int {
		if strings.HasPrefix(name, "system.") {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(want, func(a, b string) int { return rank(a) - rank(b) })
	for _, name := range want {
		if slices.Contains(skippedXattrs, name) {
			continue
		}
		var value []byte
		if value, err = getXattr(from, name); err != nil {
			return err
		}
		limitACL(name, value, otherGroup)
		// Left alone if to has it already, as it usually does, such as an SELinux label, which the OS may not let even
		// be set to the value it has.
		if slices.Contains(have, name) {
			if current, getErr := getXattr(to, name); getErr == nil && bytes.Equal(current, value) {
				continue
			}
		}
		if closed := closedACL(name, value); closed != nil {
			if err = to.set(name, closed); err != nil && !isDenied(err) {
				return &fs.PathError{Op: "setxattr", Path: to.Name(), Err: err}
			}
		}
		if err = to.set(name, value); err != nil && !isDenied(err) {
			return &fs.PathError{Op: "setxattr", Path: to.Name(), Err: err}
		}
	}
	return nil
}

// getXattr returns the value of the extended attribute of f named name.
func getXattr(f xattrFile, name string) ([]byte, error) {
	return readXattr(f, "getxattr", func(dest []byte) (int, error) {
		return f.get(name, dest)
	})
}

// listXattrs returns the names of the extended attributes of f, which has none if its file system doesn't support them.
func listXattrs(f xattrFile) ([]string, error) {
	list, err := readXattr(f, "listxattr", f.list)
	if err != nil {
		if errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) {
			return nil, nil
		}
		return nil, err
	}
	// Each name ends in a NUL.
	names := strings.Split(string(list), "\x00")
	return names[:len(names)-1], nil
}

// readXattr returns what get, such as f.list, puts in a buffer for f, called first without one to learn the size it
// needs, and again as long as that has grown by the time it has one.
func readXattr(f xattrFile, op string, get func(dest []byte) (int, error)) ([]byte, error) {
	for {
		size, err := get(nil)
		if err == nil && size > 0 {
			buf := make([]byte, size)
			if size, err = get(buf); err == nil {
				return buf[:size], nil
			}
		}
		if err == nil {
			return nil, nil
		}
		if !errors.Is(err, syscall.ERANGE) {
			return nil, &fs.PathError{Op: op, Path: f.Name(), Err: err}
		}
	}
}
