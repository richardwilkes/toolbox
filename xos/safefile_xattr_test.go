// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

//go:build !windows

package xos_test

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/xos"
	"golang.org/x/sys/unix"
)

// TestSafeFilePreservesExistingPOSIXMetadata verifies that committing a SafeFile over an existing file keeps its owner
// and group, as far as the process may give them, its extended attributes, and on macOS its ACL.
func TestSafeFilePreservesExistingPOSIXMetadata(t *testing.T) {
	c := check.New(t)
	filename := filepath.Join(c.TempDir(), "keep.txt")
	c.NoError(os.WriteFile(filename, []byte("original"), 0o600))
	owner := func() (uid, gid int) {
		fi, err := os.Stat(filename)
		if err != nil {
			t.Fatal(err)
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			t.Fatal("no owner found")
		}
		return int(st.Uid), int(st.Gid)
	}
	createdUID, createdGID := owner()
	uid, gid := createdUID, createdGID
	if os.Geteuid() == 0 {
		// As when root writes a user's file, unless uid and gid 1 aren't valid here, as in a user namespace that
		// doesn't map them.
		if chownErr := os.Chown(filename, 1, 1); chownErr == nil {
			uid, gid = 1, 1
		} else {
			t.Logf("the file could not be given uid and gid 1: %v", chownErr)
		}
	}
	if uid == createdUID {
		// Otherwise, a group the process is in, which any process may give a file it owns, if the group is valid here.
		groups, err := os.Getgroups()
		c.NoError(err)
		for _, g := range groups {
			if g != gid && os.Chown(filename, -1, g) == nil {
				gid = g
				break
			}
		}
	}
	const name = "user.xos-test"
	xattrErr := unix.Setxattr(filename, name, []byte("kept"), 0)
	if !errors.Is(xattrErr, unix.ENOTSUP) && !errors.Is(xattrErr, unix.EOPNOTSUPP) {
		c.NoError(xattrErr)
	}
	var acl string
	if runtime.GOOS == xos.MacOS {
		c.NoError(exec.Command("/bin/chmod", "+a", "user:nobody deny read", filename).Run())
		acl = aclOf(t, filename)
	}
	if uid == createdUID && gid == createdGID && xattrErr != nil && acl == "" {
		t.Skip("the file could be given neither another owner or group nor an extended attribute")
	}
	c.NoError(xos.WriteSafeFile(filename, func(w io.Writer) error {
		_, err := io.WriteString(w, "replacement")
		return err
	}))
	data, err := os.ReadFile(filename)
	c.NoError(err)
	c.Equal("replacement", string(data))
	gotUID, gotGID := owner()
	c.Equal(uid, gotUID, "the owner must be kept")
	c.Equal(gid, gotGID, "the group must be kept")
	if xattrErr == nil {
		value := make([]byte, 16)
		n, getErr := unix.Getxattr(filename, name, value)
		c.NoError(getErr, "the extended attribute must be kept")
		c.Equal("kept", string(value[:max(n, 0)]))
	}
	c.Equal(acl, aclOf(t, filename), "the ACL must be kept")
}

// aclOf returns the entries of the ACL of path, as ls lists them on macOS, by GUID, as it may fail to look up a name,
// or "" elsewhere or if it has none.
func aclOf(t *testing.T, path string) string {
	t.Helper()
	if runtime.GOOS != xos.MacOS {
		return ""
	}
	out, err := exec.Command("/bin/ls", "-lend", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	// After the line describing the file.
	_, entries, _ := strings.Cut(string(out), "\n")
	return entries
}
