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
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"

	"golang.org/x/sys/unix"
)

const (
	// posixACLAccess is the extended attribute that holds a file's POSIX ACL, if it has more entries than its mode
	// gives.
	posixACLAccess = "system.posix_acl_access"
	// posixACLVersion is POSIX_ACL_XATTR_VERSION, the version of the ACL posixACLAccess holds.
	posixACLVersion = 2
	// aclHeaderSize and aclEntrySize are the sizes of the version that starts the ACL posixACLAccess holds and of each
	// entry after it, a tag, permissions and an ID, of 2, 2 and 4 bytes, all little-endian.
	aclHeaderSize = 4
	aclEntrySize  = 8
	aclNamedUser  = 0x02 // ACL_USER
	aclGroupObj   = 0x04 // ACL_GROUP_OBJ
	aclNamedGroup = 0x08 // ACL_GROUP
	aclMask       = 0x10 // ACL_MASK
	aclOther      = 0x20 // ACL_OTHER
)

// keepACL does nothing, as a file's POSIX ACL is among the extended attributes keepXattrs gives.
func keepACL(_, _ *os.File) error {
	return nil
}

// keepLinkXattrs gives the symlink name in the directory d the extended attributes of the symlink src, as keepXattrs
// gives them, by path, as Linux can't open a symlink to read or give them. The link is named through /proc/self/fd, so
// that its path fits in PATH_MAX even where one from the root wouldn't, or, if that doesn't lead to d, as where /proc
// isn't mounted, through d's path.
func keepLinkXattrs(d dirHandle, name, src string) error {
	path := joinPath(d.prefix, name)
	if d.dir != nil && !filepath.IsAbs(path) {
		defer runtime.KeepAlive(d.dir)
		fd := int(d.dir.Fd())
		proc := "/proc/self/fd/" + strconv.Itoa(fd)
		var dirSt, procSt unix.Stat_t
		if unix.Fstat(fd, &dirSt) == nil && unix.Stat(proc, &procSt) == nil && procSt.Dev == dirSt.Dev &&
			procSt.Ino == dirSt.Ino {
			path = proc + "/" + path
		} else {
			path = joinPath(d.path, name)
		}
	}
	// otherGroup is false, as a symlink has no POSIX ACL for limitACL to limit.
	return keepXattrs(xattrFile{path: src, name: src}, xattrFile{path: path, name: joinPath(d.path, name)}, false)
}

// keepLinkMode does nothing, as Linux gives every symlink the mode 0o777.
func keepLinkMode(dirHandle, string, fs.FileInfo) error {
	return nil
}

// limitACL, if name is posixACLAccess, clears from the mask of the ACL in value the permissions its entry for the
// file's group lacks, as a file system such as tmpfs may give the file the mode the ACL gives, with the mask as its
// group permission bits, before the ACL itself. The mode the file is given after restores the mask. If otherGroup, as
// the file lacks the group of the file the ACL is from, whose members are then others, it first clears from the entry
// for the file's group the permissions the entry for others lacks, and from the entry for others those that group
// lacked, as its entry and the mask left them.
func limitACL(name string, value []byte, otherGroup bool) {
	if name != posixACLAccess {
		return
	}
	group, mask, other := aclEntries(value)
	if group < 0 || other < 0 {
		return
	}
	le := binary.LittleEndian
	perms := func(i int) uint16 { return le.Uint16(value[i:]) }
	if otherGroup {
		groupPerms := perms(group)
		if mask >= 0 {
			groupPerms &= perms(mask)
		}
		le.PutUint16(value[group:], perms(group)&perms(other))
		le.PutUint16(value[other:], perms(other)&groupPerms)
	}
	if mask >= 0 {
		le.PutUint16(value[mask:], perms(mask)&perms(group))
	}
}

// closedACL returns, if name is posixACLAccess and the ACL in value has a mask, a copy of it with its mask and entry
// for others cleared, granting no one but the file's owner anything, to give the file first, or else nil. A file system
// such as tmpfs may give a file the mode an ACL gives before the ACL itself, which meanwhile lets the mode's group and
// other permission bits apply to users and groups the ACL's own entries deny, unless the file's ACL already denies
// them, as this one does.
func closedACL(name string, value []byte) []byte {
	if name != posixACLAccess {
		return nil
	}
	_, mask, other := aclEntries(value)
	if mask < 0 || other < 0 {
		return nil
	}
	closed := slices.Clone(value)
	binary.LittleEndian.PutUint16(closed[mask:], 0)
	binary.LittleEndian.PutUint16(closed[other:], 0)
	return closed
}

// aclMaskAndOther reports whether the file f has a POSIX ACL with a mask, which its group permission bits then are, and
// the permissions of the ACL's entry for others, which its other permission bits are.
func aclMaskAndOther(f *os.File) (masked bool, other fs.FileMode, err error) {
	acl, err := posixACL(f)
	if err != nil {
		return false, 0, err
	}
	_, mask, otherAt := aclEntries(acl)
	if mask < 0 || otherAt < 0 {
		return false, 0, nil
	}
	return true, fs.FileMode(binary.LittleEndian.Uint16(acl[otherAt:]) & 0o7), nil
}

// aclGroup returns, if f's POSIX ACL has a mask, which its group permission bits then are, the permissions of the ACL's
// entry for the file's group, less those any entry for a named user lacks, as such a user in that group has only its
// own, and the permissions every entry for a named user or group grants, as the mask limits each. Otherwise, it returns
// 0o7 for both, as the group permission bits are then all the group's, and the ACL has no named entries.
func aclGroup(f *os.File) (group, named fs.FileMode, err error) {
	acl, err := posixACL(f)
	if err != nil {
		return 0, 0, err
	}
	groupAt, mask, _ := aclEntries(acl)
	if groupAt < 0 || mask < 0 {
		return 0o7, 0o7, nil
	}
	le := binary.LittleEndian
	group = fs.FileMode(le.Uint16(acl[groupAt:]) & 0o7)
	named = 0o7
	for i := aclHeaderSize; i < len(acl); i += aclEntrySize {
		perms := fs.FileMode(le.Uint16(acl[i+2:]) & le.Uint16(acl[mask:]))
		switch le.Uint16(acl[i:]) {
		case aclNamedUser:
			group &= perms
			named &= perms
		case aclNamedGroup:
			named &= perms
		}
	}
	return group, named, nil
}

// posixACL returns the POSIX ACL of f, as posixACLAccess holds it, or nil if it has none.
func posixACL(f *os.File) ([]byte, error) {
	acl, err := getXattr(xattrFile{f: f}, posixACLAccess)
	if errors.Is(err, unix.ENODATA) || errors.Is(err, unix.EOPNOTSUPP) {
		return nil, nil
	}
	return acl, err
}

// aclEntries returns the offsets in acl, a POSIX ACL as posixACLAccess holds it, of the permissions of its entries for
// the file's group, its mask and others, or -1 for each it lacks.
func aclEntries(acl []byte) (group, mask, other int) {
	le := binary.LittleEndian
	group, mask, other = -1, -1, -1
	if len(acl) < aclHeaderSize || (len(acl)-aclHeaderSize)%aclEntrySize != 0 || le.Uint32(acl) != posixACLVersion {
		return group, mask, other
	}
	for i := aclHeaderSize; i < len(acl); i += aclEntrySize {
		switch le.Uint16(acl[i:]) {
		case aclGroupObj:
			group = i + 2
		case aclMask:
			mask = i + 2
		case aclOther:
			other = i + 2
		}
	}
	return group, mask, other
}
