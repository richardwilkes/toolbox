// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

//go:build windows

package xos

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/richardwilkes/toolbox/v2/check"
	"golang.org/x/sys/windows"
)

// TestSafeFileOverRemovedFileGetsNewFileDACL verifies that a SafeFile committed after the file it was to replace was
// removed, before Commit or during it, gets the DACL a new file gets in its directory, rather than the one that kept
// its data private until then, leaving nothing else behind.
func TestSafeFileOverRemovedFileGetsNewFileDACL(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	me := user.User.Sid.String()
	for _, tc := range []struct {
		name   string
		dir    string // If not "", the DACL given the directory, which inherits ACEs from above unless it is protected.
		during bool   // Whether the file is removed during Commit, once the temporary file has been given its metadata.
	}{
		{name: "inheriting"},
		{name: "removed during Commit", during: true},
		// As icacls /reset leaves it, marked as taking part in inheritance, which a new file in it is too.
		{name: "auto-inheriting", dir: "D:"},
		// A new file gets the DACL of the creator's token instead.
		{name: "passing nothing on", dir: "D:P(A;;FA;;;" + me + ")"},
	} {
		c := check.New(t)
		dir := c.TempDir()
		if tc.dir != "" {
			sd, sdErr := windows.SecurityDescriptorFromString(tc.dir)
			c.NoError(sdErr)
			dacl, _, daclErr := sd.DACL()
			c.NoError(daclErr)
			info := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION |
				windows.UNPROTECTED_DACL_SECURITY_INFORMATION)
			if strings.HasPrefix(tc.dir, "D:P") {
				info = windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION
			}
			c.NoError(windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, info, nil, nil, dacl, nil))
		}
		filename := filepath.Join(dir, "removed.txt")
		c.NoError(os.WriteFile(filename, []byte("original"), 0o644))
		f, createErr := CreateSafeFile(filename)
		c.NoError(createErr, tc.name)
		if tc.during {
			c.NoError(f.commit(func() error { return os.Remove(filename) }), tc.name)
		} else {
			c.NoError(os.Remove(filename))
			c.NoError(f.Commit(), tc.name)
		}
		entries, readErr := os.ReadDir(dir)
		c.NoError(readErr)
		c.Equal(1, len(entries), "%s: nothing else may be left behind", tc.name)
		created := filepath.Join(dir, "created.txt")
		c.NoError(os.WriteFile(created, nil, 0o644))
		c.Equal(daclOf(t, created), daclOf(t, filename), tc.name)
	}
}

// daclOf returns the DACL of path as a security descriptor string.
func daclOf(t *testing.T, path string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	// Windows may give the owner and group too, though not asked for.
	s := sd.String()
	return s[max(strings.Index(s, "D:"), 0):]
}
