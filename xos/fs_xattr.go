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

// keepXattrs gives the file to the extended attributes of the file from, which on Linux include its POSIX ACL, setting
// only those it doesn't have with the same value, and removes any others, except those in skippedXattrs and those the
// OS doesn't let it give or remove.
func keepXattrs(from, to *os.File) error {
	want, err := listXattrs(from)
	if err != nil {
		return err
	}
	have, err := listXattrs(to)
	if err != nil {
		return err
	}
	defer runtime.KeepAlive(to)
	toFd := int(to.Fd())
	for _, name := range have {
		if !slices.Contains(want, name) && !slices.Contains(skippedXattrs, name) {
			if err = unix.Fremovexattr(toFd, name); err != nil && !isDenied(err) {
				return &fs.PathError{Op: "removexattr", Path: to.Name(), Err: err}
			}
		}
	}
	for _, name := range want {
		if slices.Contains(skippedXattrs, name) {
			continue
		}
		var value []byte
		if value, err = getXattr(from, name); err != nil {
			return err
		}
		// Left alone if to has it already, as it usually does, such as an SELinux label, which the OS may not let even
		// be set to the value it has.
		if slices.Contains(have, name) {
			if current, getErr := getXattr(to, name); getErr == nil && bytes.Equal(current, value) {
				continue
			}
		}
		if err = unix.Fsetxattr(toFd, name, value, 0); err != nil && !isDenied(err) {
			return &fs.PathError{Op: "setxattr", Path: to.Name(), Err: err}
		}
	}
	return nil
}

// getXattr returns the value of the extended attribute of f named name.
func getXattr(f *os.File, name string) ([]byte, error) {
	return readXattr(f, "getxattr", func(fd int, dest []byte) (int, error) {
		return unix.Fgetxattr(fd, name, dest)
	})
}

// listXattrs returns the names of the extended attributes of f, which has none if its file system doesn't support them.
func listXattrs(f *os.File) ([]string, error) {
	list, err := readXattr(f, "listxattr", unix.Flistxattr)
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

// readXattr returns what get, such as unix.Flistxattr, puts in a buffer for f, called first without one to learn the
// size it needs, and again as long as that has grown by the time it has one.
func readXattr(f *os.File, op string, get func(fd int, dest []byte) (int, error)) ([]byte, error) {
	defer runtime.KeepAlive(f)
	fd := int(f.Fd())
	for {
		size, err := get(fd, nil)
		if err == nil && size > 0 {
			buf := make([]byte, size)
			if size, err = get(fd, buf); err == nil {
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
