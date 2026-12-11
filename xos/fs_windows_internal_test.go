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
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/richardwilkes/toolbox/v3/check"
	"golang.org/x/sys/windows"
)

// TestSafeFileOverRemovedFileGetsNewFileDACL verifies that a SafeFile whose target is removed before or during Commit
// gets the DACL a new file in its directory gets, not privateDACL, and leaves nothing else behind.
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

// TestCrossDeviceCopyIsPrivate verifies that the copy MoveFile makes of a file for another device gives only its owner
// access while it is written, whatever its directory passes on.
func TestCrossDeviceCopyIsPrivate(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	me := user.User.Sid.String()
	c := check.New(t)
	dir := c.TempDir()
	setProtectedDACL(t, dir, "D:P(A;OICI;FA;;;"+me+")(A;OICI;FR;;;WD)")
	src := filepath.Join(dir, "src.txt")
	c.NoError(os.WriteFile(src, []byte("private"), 0o644))
	setProtectedDACL(t, src, "D:P(A;;FA;;;"+me+")")
	srcInfo, err := os.Lstat(src)
	c.NoError(err)
	d, err := openDir(dir)
	c.NoError(err)
	c.NoError(copyFileTo(src, srcInfo, d, "copy.txt"))
	c.Equal(privateDACL, daclOf(t, filepath.Join(dir, "copy.txt")), "the copy must give only its owner access")
	// The directory by its index stream, before a "/", so the path's ":" isn't in the copy's name.
	d, err = openDir(dir + "::$INDEX_ALLOCATION/")
	c.NoError(err)
	c.NoError(copyFileTo(src, srcInfo, d, "slash.txt"))
	c.Equal(privateDACL, daclOf(t, filepath.Join(dir, "slash.txt")), "the copy in a directory named with \"/\" too")
}

// TestRemoveIfEmptyKeepsFileGivenStream verifies that removeIfEmpty, without failing, leaves in place and read-only a
// read-only file whose attributes it may not change, when another process gives it a stream after it is found empty.
func TestRemoveIfEmptyKeepsFileGivenStream(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	me := user.User.Sid.String()
	c := check.New(t)
	path := filepath.Join(c.TempDir(), "file.txt")
	c.NoError(os.WriteFile(path, nil, 0o444))
	// 0x100 is FILE_WRITE_ATTRIBUTES.
	setProtectedDACL(t, path, "D:P(D;;0x100;;;"+me+")(A;;FA;;;"+me+")")
	// Registered after c.TempDir, so it runs before the test directory is removed, which needs it.
	t.Cleanup(func() {
		if _, statErr := os.Lstat(path); statErr == nil {
			setProtectedDACL(t, path, "D:P(A;;FA;;;"+me+")")
		}
	})
	p, err := windows.UTF16PtrFromString(path)
	c.NoError(err)
	saved := setDispositionInfoEx
	t.Cleanup(func() { setDispositionInfoEx = saved })
	setDispositionInfoEx = func(h windows.Handle, flags uint32) error {
		// As another process might, with access that removeIfEmpty lacks.
		setProtectedDACL(t, path, "D:P(A;;FA;;;"+me+")")
		c.NoError(windows.SetFileAttributes(p, windows.FILE_ATTRIBUTE_NORMAL))
		s, streamErr := windows.UTF16PtrFromString(path + ":s")
		c.NoError(streamErr)
		sh, streamErr := windows.CreateFile(s, windows.GENERIC_WRITE,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.CREATE_NEW, 0, 0)
		c.NoError(streamErr)
		if streamErr == nil {
			c.NoError(windows.CloseHandle(sh))
		}
		c.NoError(windows.SetFileAttributes(p, windows.FILE_ATTRIBUTE_READONLY))
		return saved(h, flags)
	}
	c.NoError(removeIfEmpty(path))
	attrs, err := windows.GetFileAttributes(p)
	c.NoError(err, "the file must be left in place")
	c.True(attrs&windows.FILE_ATTRIBUTE_READONLY != 0, "the file must be left read-only")
	_, err = os.Lstat(path + ":s")
	c.NoError(err, "the stream must be left in place")
}

// testStream is the alternate data stream giveMetadata gives a file, as a browser gives one it downloads.
const testStream = ":Zone.Identifier"

// testAttributes are the attributes giveMetadata gives a file, and of which metadataOf reports those it has.
const testAttributes = windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM |
	windows.FILE_ATTRIBUTE_NOT_CONTENT_INDEXED | windows.FILE_ATTRIBUTE_TEMPORARY | windows.FILE_ATTRIBUTE_COMPRESSED |
	windows.FILE_ATTRIBUTE_SPARSE_FILE

// testEA is the extended attribute giveMetadata gives a file, as WSL gives one the Linux owner of a file it makes.
const testEA = "$LXUID"

// giveMetadata gives the file at path what a new file inheriting its directory's ACEs lacks: testStream, testAttributes
// and testEA, as far as its volume supports them, and a protected DACL without DELETE, so that only its directory lets
// it be renamed or removed. It reports true.
func giveMetadata(t *testing.T, path string) bool {
	t.Helper()
	if err := os.WriteFile(path+testStream, []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var flags, n uint32
	err = windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, &flags, nil, 0)
	if err == nil && flags&windows.FILE_FILE_COMPRESSION != 0 {
		format := uint16(1) // COMPRESSION_FORMAT_DEFAULT
		err = windows.DeviceIoControl(h, windows.FSCTL_SET_COMPRESSION, (*byte)(unsafe.Pointer(&format)),
			uint32(unsafe.Sizeof(format)), nil, 0, &n, nil)
	}
	if err == nil && flags&windows.FILE_SUPPORTS_SPARSE_FILES != 0 {
		err = windows.DeviceIoControl(h, windows.FSCTL_SET_SPARSE, nil, 0, nil, 0, &n, nil)
	}
	if err == nil && flags&windows.FILE_SUPPORTS_EXTENDED_ATTRIBUTES != 0 {
		err = setTestEA(h)
	}
	if closeErr := windows.CloseHandle(h); closeErr != nil && err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
	if err = windows.SetFileAttributes(p, testAttributes&^(windows.FILE_ATTRIBUTE_COMPRESSED|
		windows.FILE_ATTRIBUTE_SPARSE_FILE)); err != nil {
		t.Fatal(err)
	}
	// 0x1201bf is all but DELETE, WRITE_DAC, WRITE_OWNER and, for a directory, FILE_DELETE_CHILD.
	setProtectedDACL(t, path, "D:P(A;;0x1201bf;;;WD)")
	return true
}

// setTestEA gives the file h is open on, with FILE_WRITE_EA access, testEA.
func setTestEA(h windows.Handle) error {
	// FILE_FULL_EA_INFORMATION, in uint32s to align it: the offset of the next, none, then flags, the length of the
	// name and of the value, the name and a NUL, and the value, a uid of 1000.
	var ea [8]uint32
	b := unsafe.Slice((*byte)(unsafe.Pointer(&ea[0])), 4*len(ea))
	b[5], b[6] = byte(len(testEA)), 4
	copy(b[8:], testEA+"\x00\xe8\x03\x00\x00")
	var iosb windows.IO_STATUS_BLOCK
	return windows.NtSetEaFile(h, &iosb, &b[0], uint32(9+len(testEA)+4))
}

// giveLinkMetadata gives the symlink at path itself what a new one lacks: testStream, testEA, the hidden, system,
// not-content-indexed and temporary attributes, the modification time modTime, and a protected DACL granting everyone
// read access.
func giveLinkMetadata(t *testing.T, path string, modTime time.Time) {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")(A;;FR;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	s, err := windows.UTF16PtrFromString(path + testStream)
	if err != nil {
		t.Fatal(err)
	}
	// Not through the symlink, which would give the file it leads to the stream.
	sh, err := windows.CreateFile(s, windows.GENERIC_WRITE, 0, nil, windows.CREATE_NEW,
		windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		t.Fatal(err)
	}
	var n uint32
	err = windows.WriteFile(sh, []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), &n, nil)
	if closeErr := windows.CloseHandle(sh); closeErr != nil && err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	// READ_CONTROL too, as SetSecurityInfo reads the DACL it replaces.
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES|windows.FILE_WRITE_ATTRIBUTES|windows.FILE_WRITE_EA|
		windows.READ_CONTROL|windows.WRITE_DAC, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h) //nolint:errcheck // what was set is set by now
	if err = setTestEA(h); err != nil {
		t.Fatal(err)
	}
	var d windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &d); err != nil {
		t.Fatal(err)
	}
	if err = setAttributes(h, d.FileAttributes|testAttributes&^(windows.FILE_ATTRIBUTE_COMPRESSED|
		windows.FILE_ATTRIBUTE_SPARSE_FILE)); err != nil {
		t.Fatal(err)
	}
	// After the stream, which changes it.
	mtime := windows.NsecToFiletime(modTime.UnixNano())
	if err = windows.SetFileTime(h, nil, nil, &mtime); err != nil {
		t.Fatal(err)
	}
	if err = windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
}

// makeSparse makes the file at path sparse, so that it can have holes.
func makeSparse(t *testing.T, path string) {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h) //nolint:errcheck // what was set is set by now
	var n uint32
	if err = windows.DeviceIoControl(h, windows.FSCTL_SET_SPARSE, nil, 0, nil, 0, &n, nil); err != nil {
		t.Fatal(err)
	}
}

// allocatedSize returns the bytes of storage the file at path takes.
func allocatedSize(t *testing.T, path string) int64 {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h) //nolint:errcheck // nothing was written, so there is nothing to lose
	// FILE_STANDARD_INFO, which starts with the allocation size.
	var info struct {
		allocationSize, endOfFile int64
		links                     uint32
		deletePending, directory  bool
	}
	if err = windows.GetFileInformationByHandleEx(h, windows.FileStandardInfo, (*byte)(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info))); err != nil {
		t.Fatal(err)
	}
	return info.allocationSize
}

// ForeignGroupDir skips the test, as Windows gives a file no group.
func ForeignGroupDir(t *testing.T) (dir string, run func(func())) {
	t.Helper()
	t.Skip("Windows gives a file no group")
	return "", nil
}

// giveGroupACL skips the test, as Windows gives a file no group.
func giveGroupACL(t *testing.T, _ string, _ uint16) {
	t.Helper()
	t.Skip("Windows gives a file no group")
}

// noACLDir skips the test, as Windows gives a file no POSIX ACL.
func noACLDir(t *testing.T) string {
	t.Helper()
	t.Skip("Windows gives a file no POSIX ACL")
	return ""
}

// withoutProc skips the test, as Windows has no /proc.
func withoutProc(t *testing.T) bool {
	t.Helper()
	t.Skip("Windows has no /proc")
	return false
}

// setUmask skips the test, as Windows has no umask.
func setUmask(t *testing.T, _ int) {
	t.Helper()
	t.Skip("Windows has no umask")
}

// posixACLOf returns "", as Windows gives a file no POSIX ACL.
func posixACLOf(*testing.T, string) string {
	return ""
}

// denyRemoving gives the directory dir, until the test ends, a protected DACL that grants the process all but DELETE,
// WRITE_DAC, WRITE_OWNER and FILE_DELETE_CHILD, so that only what a file in it grants decides whether it can be renamed
// or removed, and full access to what is created in it.
func denyRemoving(t *testing.T, dir string) {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	me := user.User.Sid.String()
	setProtectedDACL(t, dir, "D:P(A;;0x1201bf;;;"+me+")(A;OICIIO;FA;;;"+me+")")
	// Registered after the test directory, so it runs before that is removed, which needs it.
	t.Cleanup(func() { setProtectedDACL(t, dir, "D:P(A;OICI;FA;;;"+me+")") })
}

// withoutDispositionInfoEx has removeByHandle, until the test ends, fail to set FILE_DISPOSITION_INFO_EX, as on Windows
// before 10 1809.
func withoutDispositionInfoEx(t *testing.T) {
	t.Helper()
	saved := setDispositionInfoEx
	setDispositionInfoEx = func(windows.Handle, uint32) error { return windows.ERROR_INVALID_PARAMETER }
	t.Cleanup(func() { setDispositionInfoEx = saved })
}

// setProtectedDACL replaces the DACL of path with the protected one in sddl, a security descriptor string.
func setProtectedDACL(t *testing.T, path, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	info := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION |
		windows.PROTECTED_DACL_SECURITY_INFORMATION)
	if err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, info, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
}

// metadataOf returns what giveMetadata or giveLinkMetadata gives the file or symlink at path itself: its DACL, as
// daclOf does, which of testAttributes it has, the content of testStream, and its extended attributes.
func metadataOf(t *testing.T, path string) string {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	attrs, err := windows.GetFileAttributes(p)
	if err != nil {
		t.Fatal(err)
	}
	s, err := windows.UTF16PtrFromString(path + testStream)
	if err != nil {
		t.Fatal(err)
	}
	var stream []byte
	h, err := windows.CreateFile(s, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err == nil {
		f := os.NewFile(uintptr(h), path+testStream)
		stream, err = io.ReadAll(f)
		if closeErr := f.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return fmt.Sprintf("%s, attributes %#x, stream %q, EAs %x", daclOf(t, path), attrs&testAttributes, stream,
		easOf(t, path))
}

// easOf returns the extended attributes of the file or symlink at path itself, as NtQueryEaFile gives them, or nil if
// it has none.
func easOf(t *testing.T, path string) []byte {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_EA, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h) //nolint:errcheck // nothing was written, so there is nothing to lose
	// In uint64s to align the FILE_FULL_EA_INFORMATION entries, as many as a file may have on NTFS.
	buf := make([]uint64, 1<<13)
	var iosb windows.IO_STATUS_BLOCK
	err = windows.NtQueryEaFile(h, &iosb, (*byte)(unsafe.Pointer(&buf[0])), uint32(8*len(buf)), false, nil, 0, nil,
		true)
	if errors.Is(err, windows.STATUS_NO_EAS_ON_FILE) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(&buf[0])), iosb.Information)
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
