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
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// testXattr is the extended attribute giveMetadata gives a file.
const testXattr = "user.xos-test"

// giveMetadata gives the file at path an extended attribute, which a new file lacks, or reports false if its file
// system doesn't support one.
func giveMetadata(t *testing.T, path string) bool {
	t.Helper()
	err := unix.Setxattr(path, testXattr, []byte("kept"), 0)
	if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EOPNOTSUPP) {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	return true
}

// giveLinkMetadata gives the symlink at path itself what a new one lacks: testLinkXattr, unless the process isn't root
// on Linux, which only then lets a symlink be given it, what giveLinkACL gives it, the mode 0o750, which only macOS
// lets a symlink have, and the modification time modTime.
func giveLinkMetadata(t *testing.T, path string, modTime time.Time) {
	t.Helper()
	if err := unix.Lsetxattr(path, testLinkXattr, []byte("kept"), 0); err != nil &&
		(runtime.GOOS != LinuxOS || os.Geteuid() == 0 || !errors.Is(err, unix.EPERM)) {
		t.Fatal(err)
	}
	giveLinkACL(t, path)
	if runtime.GOOS == MacOS {
		if err := unix.Fchmodat(unix.AT_FDCWD, path, 0o750, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			t.Fatal(err)
		}
	}
	ts := unix.NsecToTimespec(modTime.UnixNano())
	if err := unix.UtimesNanoAt(unix.AT_FDCWD, path, []unix.Timespec{ts, ts}, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		t.Fatal(err)
	}
}

// makeSparse does nothing, as on Linux and macOS, a file needs nothing to have holes.
func makeSparse(*testing.T, string) {}

// allocatedSize returns the bytes of storage the file at path takes.
func allocatedSize(t *testing.T, path string) int64 {
	t.Helper()
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		t.Fatal(err)
	}
	return st.Blocks * 512
}

// denyRemoving skips the test, as only on Windows can what a file grants decide whether it can be removed from its
// directory.
func denyRemoving(t *testing.T, _ string) {
	t.Helper()
	t.Skip("only on Windows can what a file grants decide whether it can be removed from its directory")
}

// setUmask sets the umask of the process to mask until the test ends.
func setUmask(t *testing.T, mask int) {
	t.Helper()
	old := unix.Umask(mask)
	t.Cleanup(func() { unix.Umask(old) })
}

// withoutDispositionInfoEx skips the test, as only Windows has FILE_DISPOSITION_INFO_EX.
func withoutDispositionInfoEx(t *testing.T) {
	t.Helper()
	t.Skip("only Windows has FILE_DISPOSITION_INFO_EX")
}

// metadataOf returns what giveMetadata or giveLinkMetadata gives the file or symlink at path itself: the values of
// testXattr and testLinkXattr it has, and its ACL, as linkACLOf gives it.
func metadataOf(t *testing.T, path string) string {
	t.Helper()
	names := make([]byte, 1<<16)
	n, err := unix.Llistxattr(path, names)
	if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EOPNOTSUPP) {
		n, err = 0, nil
	}
	if err != nil {
		t.Fatal(err)
	}
	have := strings.Split(string(names[:n]), "\x00")
	var values []string
	for _, name := range slices.Compact([]string{testXattr, testLinkXattr}) {
		if !slices.Contains(have, name) {
			continue
		}
		value := make([]byte, 64)
		if n, err = unix.Lgetxattr(path, name, value); err != nil {
			t.Fatal(err)
		}
		values = append(values, name+"="+string(value[:n]))
	}
	return fmt.Sprintf("%s, ACL %x", strings.Join(values, ", "), linkACLOf(t, path))
}
