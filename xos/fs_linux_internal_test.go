// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

//go:build linux

package xos

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/richardwilkes/toolbox/v3/check"
	"golang.org/x/sys/unix"
)

// testACLName is the extended attribute that holds a file's POSIX ACL.
const testACLName = "system.posix_acl_access"

// TestCopyMetadataLimitsACL verifies that copyMetadata gives a file the POSIX ACL of the file it copies from without
// any permission in its mask that its entry for the file's group lacks, as a file system may apply the mask, as the
// file's group permission bits, before the ACL itself, and if it can't give the file that file's group, without any
// permission that others lack in that entry.
func TestCopyMetadataLimitsACL(t *testing.T) {
	for _, tc := range []struct {
		name    string
		group   uint16 // The permissions of the ACL's entry for the file's group.
		foreign bool   // Whether the file copied from has what ForeignGroupDir gives it.
	}{
		{name: "of a group the process is in", group: 0},
		{name: "of a group the process isn't in", group: 4, foreign: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			dir := c.TempDir()
			run := func(f func()) { f() }
			if tc.foreign {
				dir, run = ForeignGroupDir(t)
			}
			from := filepath.Join(dir, "from.txt")
			c.NoError(os.WriteFile(from, nil, 0o600))
			giveACL(t, from, 4, tc.group)
			to := filepath.Join(c.TempDir(), "to.txt")
			c.NoError(os.WriteFile(to, nil, 0o600))
			fromFile, err := os.Open(from)
			if err != nil {
				t.Fatal(err)
			}
			defer fromFile.Close() //nolint:errcheck // nothing was written, so there is nothing to lose
			toFile, err := os.OpenFile(to, os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer toFile.Close() //nolint:errcheck // nothing was written, so there is nothing to lose
			run(func() { err = copyMetadata(fromFile, toFile) })
			c.NoError(err)
			c.Equal("user::rw-,user:1:r--,group::---,mask::---,other::---", posixACLOf(t, to))
		})
	}
}

// TestCopyMetadataKeepsDeniedUserOutWhileGivingACL verifies that a user denied by its own entry in the POSIX ACL that
// copyMetadata gives a file can't open the file meanwhile, even on tmpfs, which gives a file the mode an ACL gives it
// before the ACL itself.
func TestCopyMetadataKeepsDeniedUserOutWhileGivingACL(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("only root can open a file as another user")
	}
	if runtime.GOMAXPROCS(0) < 2 {
		t.Skip("the file can't be opened while it is given the ACL without another CPU")
	}
	var st unix.Statfs_t
	if err := unix.Statfs("/dev/shm", &st); err != nil || st.Type != unix.TMPFS_MAGIC {
		t.Skip("/dev/shm is not tmpfs")
	}
	const denied = 65534
	c := check.New(t)
	from := filepath.Join(c.TempDir(), "from.txt")
	c.NoError(os.WriteFile(from, nil, 0o600))
	setACL(t, from, [][3]uint32{
		{0x01, 6, ^uint32(0)}, // user::rw-
		{0x02, 0, denied},     // user:65534:---
		{0x04, 4, ^uint32(0)}, // group::r--
		{0x10, 4, ^uint32(0)}, // mask::r--
		{0x20, 4, ^uint32(0)}, // other::r--
	})
	fromFile, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer fromFile.Close() //nolint:errcheck // nothing was written, so there is nothing to lose
	dir, err := os.MkdirTemp("/dev/shm", "xos-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.NoError(os.RemoveAll(dir)) })
	c.NoError(os.Chmod(dir, 0o755))
	to := filepath.Join(dir, "to.txt")
	var stop atomic.Bool
	opened := make(chan int)
	go func() {
		// Never unlocked, so that the thread ends with the goroutine rather than run others as the denied user.
		runtime.LockOSThread()
		if setErr := unix.Setfsuid(denied); setErr != nil {
			t.Error(setErr)
		}
		n := 0
		for !stop.Load() {
			if fd, openErr := unix.Open(to, unix.O_RDONLY|unix.O_CLOEXEC, 0); openErr == nil {
				n++
				_ = unix.Close(fd) //nolint:errcheck // nothing was written, so there is nothing to lose
			}
		}
		opened <- n
	}()
	// Enough times for the other thread to open it some of them, were the ACL's own entries not applied throughout.
	for range 2000 {
		var toFile *os.File
		if toFile, err = os.OpenFile(to, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600); err != nil {
			break
		}
		err = copyMetadata(fromFile, toFile)
		if closeErr := toFile.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
		if removeErr := os.Remove(to); removeErr != nil && err == nil {
			err = removeErr
		}
		if err != nil {
			break
		}
	}
	stop.Store(true)
	c.NoError(err)
	c.Equal(0, <-opened, "the user the ACL denies must never open the file")
}

// ForeignGroupDir returns a new directory, removed when the test ends, whose files and directories created in it get a
// group that the process, within run, may not give a file: as root, a group it isn't in, which the directory is given
// with its setgid bit, and which run keeps it from giving by calling a function on a thread without CAP_CHOWN. It
// skips the test unless the process is root.
func ForeignGroupDir(t *testing.T) (dir string, run func(func())) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("only root can give a file a group the process isn't in")
	}
	groups, err := os.Getgroups()
	if err != nil {
		t.Fatal(err)
	}
	gid := 1
	for gid == os.Getegid() || slices.Contains(groups, gid) {
		gid++
	}
	dir = t.TempDir()
	if err = os.Chown(dir, -1, gid); err != nil {
		// As in a user namespace that doesn't map it.
		t.Skipf("the directory could not be given group %d: %v", gid, err)
	}
	if err = os.Chmod(dir, fs.ModeSetgid|0o755); err != nil {
		t.Fatal(err)
	}
	return dir, func(f func()) {
		done := make(chan struct{})
		go func() {
			defer close(done)
			// Never unlocked, so that the thread ends with the goroutine rather than run others without CAP_CHOWN.
			runtime.LockOSThread()
			hdr := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
			var data [2]unix.CapUserData
			if capErr := unix.Capget(&hdr, &data[0]); capErr != nil {
				t.Error(capErr)
				return
			}
			data[0].Effective &^= 1 << unix.CAP_CHOWN
			if capErr := unix.Capset(&hdr, &data[0]); capErr != nil {
				t.Error(capErr)
				return
			}
			f()
		}()
		<-done
	}
}

// ownMountNamespaceEnv is set in the environment of the process inOwnMountNamespace reruns a test in.
const ownMountNamespaceEnv = "XOS_TEST_OWN_MOUNT_NAMESPACE"

// inOwnMountNamespace reports whether the process is in a mount namespace of its own, in which the test can change
// mounts without changing the system. If it isn't, it first reruns the test in a new process in one, failing or
// skipping the test as that does, and reports false, for the test to end. It skips the test unless the process is root.
func inOwnMountNamespace(t *testing.T) bool {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("only root can change mounts")
	}
	if os.Getenv(ownMountNamespaceEnv) != "" {
		return true
	}
	names := strings.Split(t.Name(), "/")
	for i, name := range names {
		names[i] = "^" + regexp.QuoteMeta(name) + "$"
	}
	cmd := exec.Command(os.Args[0], "-test.run="+strings.Join(names, "/"), "-test.v")
	cmd.Env = append(os.Environ(), ownMountNamespaceEnv+"=1")
	// In a new mount namespace, whose mounts Go also makes private, so that no change made there is seen elsewhere.
	cmd.SysProcAttr = &syscall.SysProcAttr{Unshareflags: syscall.CLONE_NEWNS}
	out, err := cmd.CombinedOutput()
	switch {
	case err != nil:
		t.Fatalf("%v:\n%s", err, out)
	case bytes.Contains(out, []byte("--- SKIP")):
		t.Skipf("skipped in a mount namespace of its own:\n%s", out)
	}
	return false
}

// noACLDir returns a new directory on a file system without POSIX ACLs, a ramfs mounted on it in the mount namespace
// inOwnMountNamespace gives, removed when the test ends, or "" if the test has run in another process, for it to end.
func noACLDir(t *testing.T) string {
	t.Helper()
	if !inOwnMountNamespace(t) {
		return ""
	}
	dir := t.TempDir()
	if err := unix.Mount("xos-test", dir, "ramfs", 0, ""); err != nil {
		t.Fatal(err)
	}
	// Registered after t.TempDir, so it runs before the directory is removed, which needs it.
	t.Cleanup(func() {
		if err := unix.Unmount(dir, 0); err != nil {
			t.Error(err)
		}
	})
	return dir
}

// withoutProc reports true once it has detached /proc in the mount namespace inOwnMountNamespace gives, or false if the
// test has run in another process, for it to end.
func withoutProc(t *testing.T) bool {
	t.Helper()
	if !inOwnMountNamespace(t) {
		return false
	}
	if err := unix.Unmount("/proc", unix.MNT_DETACH); err != nil {
		t.Fatal(err)
	}
	return true
}

// testLinkXattr is the extended attribute giveLinkMetadata gives a symlink, in the trusted namespace, as Linux lets a
// symlink have none in the user namespace.
const testLinkXattr = "trusted.xos-test"

// giveLinkACL does nothing, as Linux gives a symlink no ACL.
func giveLinkACL(*testing.T, string) {}

// linkACLOf returns nil, as only macOS gives a file an ACL that isn't among its extended attributes.
func linkACLOf(*testing.T, string) []byte {
	return nil
}

// giveGroupACL gives the file at path the POSIX ACL user::rw-,user:1:r--,group::r--,mask::r--,other::---, but with
// user as the permissions of its entry for user 1, or skips the test if its file system doesn't support one.
func giveGroupACL(t *testing.T, path string, user uint16) {
	t.Helper()
	giveACL(t, path, user, 4)
}

// giveACL gives the file at path the POSIX ACL giveGroupACL does, with user and group as the permissions of its entries
// for user 1 and the file's group, or skips the test if its file system doesn't support one.
func giveACL(t *testing.T, path string, user, group uint16) {
	t.Helper()
	setACL(t, path, [][3]uint32{
		{0x01, 6, ^uint32(0)},             // user::rw-
		{0x02, uint32(user), 1},           // user:1:
		{0x04, uint32(group), ^uint32(0)}, // group::
		{0x10, 4, ^uint32(0)},             // mask::r--
		{0x20, 0, ^uint32(0)},             // other::---
	})
}

// setACL gives the file at path the POSIX ACL with entries, each a tag, permissions and an ID, or skips the test if its
// file system doesn't support one.
func setACL(t *testing.T, path string, entries [][3]uint32) {
	t.Helper()
	// A version, then entries, each a tag, permissions and an ID, of 2, 2 and 4 bytes, all little-endian.
	le := binary.LittleEndian
	acl := le.AppendUint32(nil, 2)
	for _, entry := range entries {
		acl = le.AppendUint32(le.AppendUint16(le.AppendUint16(acl, uint16(entry[0])), uint16(entry[1])), entry[2])
	}
	err := unix.Setxattr(path, testACLName, acl, 0)
	if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EOPNOTSUPP) {
		t.Skip("the file system doesn't support POSIX ACLs")
	}
	if err != nil {
		t.Fatal(err)
	}
}

// posixACLOf returns the entries of the POSIX ACL of the file at path, as getfacl lists them, joined by commas, or ""
// if it has none.
func posixACLOf(t *testing.T, path string) string {
	t.Helper()
	acl := make([]byte, 1024)
	n, err := unix.Getxattr(path, testACLName, acl)
	if errors.Is(err, unix.ENODATA) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	le := binary.LittleEndian
	var entries []string
	for b := acl[4:n]; len(b) >= 8; b = b[8:] {
		tag, perm := le.Uint16(b), le.Uint16(b[2:])
		var entry string
		switch tag {
		case 0x01:
			entry = "user::"
		case 0x02:
			entry = "user:" + strconv.FormatUint(uint64(le.Uint32(b[4:])), 10) + ":"
		case 0x04:
			entry = "group::"
		case 0x08:
			entry = "group:" + strconv.FormatUint(uint64(le.Uint32(b[4:])), 10) + ":"
		case 0x10:
			entry = "mask::"
		default:
			entry = "other::"
		}
		for i, c := range "rwx" {
			if perm&(4>>i) != 0 {
				entry += string(c)
			} else {
				entry += "-"
			}
		}
		entries = append(entries, entry)
	}
	return strings.Join(entries, ",")
}
