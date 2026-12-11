// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

//go:build darwin

package xos

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/richardwilkes/toolbox/v2/check"
	"golang.org/x/sys/unix"
)

// TestKeepLinkXattrsKeepsLinkPrivate verifies that keepLinkXattrs leaves the symlink it gives the extended attributes
// and ACL of another readable by no one but its owner, as its mode decides who may read them, for keepLinkMode to give
// it the other's mode after.
func TestKeepLinkXattrsKeepsLinkPrivate(t *testing.T) {
	c := check.New(t)
	dir := c.TempDir()
	src := filepath.Join(dir, "src")
	c.NoError(os.Symlink("target", src))
	giveLinkMetadata(t, src, time.Now())
	to := filepath.Join(dir, "to")
	c.NoError(os.Symlink("target", to))
	d, err := openDir(dir)
	c.NoError(err)
	defer d.Close() //nolint:errcheck // nothing was written through it, so there is nothing to lose
	c.NoError(keepLinkXattrs(d, "to", src))
	c.Equal(metadataOf(t, src), metadataOf(t, to), "the link must have src's metadata")
	fi, err := os.Lstat(to)
	c.NoError(err)
	c.True(fi.Mode()&0o077 == 0, "the link must grant no one but its owner anything, not %v", fi.Mode())
}

// ForeignGroupDir returns a new directory, removed when the test ends, whose files and directories created in it get a
// group that the process, within run, which just calls a function, may not give a file: one it isn't in, which a
// directory created in /tmp gets. It skips the test if it can't.
func ForeignGroupDir(t *testing.T) (dir string, run func(func())) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root may give a file any group")
	}
	dir, err := os.MkdirTemp("/tmp", "xos-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if removeErr := os.RemoveAll(dir); removeErr != nil {
			t.Error(removeErr)
		}
	})
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	groups, err := os.Getgroups()
	if err != nil {
		t.Fatal(err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("no group found")
	}
	if gid := int(st.Gid); gid == os.Getegid() || slices.Contains(groups, gid) {
		t.Skip("a directory created in /tmp has a group the process is in")
	}
	return dir, func(f func()) { f() }
}

// noACLDir skips the test, as only Linux gives a file a POSIX ACL.
func noACLDir(t *testing.T) string {
	t.Helper()
	t.Skip("only Linux gives a file a POSIX ACL")
	return ""
}

// withoutProc skips the test, as macOS has no /proc.
func withoutProc(t *testing.T) bool {
	t.Helper()
	t.Skip("macOS has no /proc")
	return false
}

// testLinkXattr is the extended attribute giveLinkMetadata gives a symlink.
const testLinkXattr = testXattr

// giveLinkACL gives the symlink at path itself an ACL, which a new one lacks.
func giveLinkACL(t *testing.T, path string) {
	t.Helper()
	if out, err := exec.Command("/bin/chmod", "-h", "+a", "user:nobody deny read", path).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

// linkACLOf returns the ACL of the file or symlink at path itself, as readACL gives it, or nil if it has none.
func linkACLOf(t *testing.T, path string) []byte {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_SYMLINK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close() //nolint:errcheck // nothing was written, so there is nothing to lose
	acl, err := readACL(f)
	if err != nil {
		t.Fatal(err)
	}
	return acl
}

// giveGroupACL skips the test, as only on Linux has a file's ACL an entry for its group.
func giveGroupACL(t *testing.T, _ string, _ uint16) {
	t.Helper()
	t.Skip("only on Linux has a file's ACL an entry for its group")
}

// posixACLOf returns "", as only Linux gives a file a POSIX ACL.
func posixACLOf(*testing.T, string) string {
	return ""
}
