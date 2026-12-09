// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xos_test

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// createJunction creates a junction at link whose substitute name is target, an NT path stored as given, with an empty
// print name.
func createJunction(t *testing.T, link, target string) {
	t.Helper()
	if err := os.Mkdir(link, 0o755); err != nil {
		t.Fatal(err)
	}
	setReparsePoint(t, link, windows.IO_REPARSE_TAG_MOUNT_POINT, 0, target, "")
}

// createSymlink creates a symlink to a file at link whose substitute name is target and whose print name is printName,
// both stored as given, with SYMLINK_FLAG_RELATIVE set if relative is true.
func createSymlink(t *testing.T, link, target, printName string, relative bool) {
	t.Helper()
	// Setting a symlink's reparse data directly needs this privilege enabled.
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES, &token); err != nil {
		t.Fatal(err)
	}
	defer token.Close() //nolint:errcheck // nothing was written, so there is nothing to lose
	privileges := windows.Tokenprivileges{PrivilegeCount: 1}
	privileges.Privileges[0].Attributes = windows.SE_PRIVILEGE_ENABLED
	name, err := windows.UTF16PtrFromString("SeCreateSymbolicLinkPrivilege")
	if err != nil {
		t.Fatal(err)
	}
	if err = windows.LookupPrivilegeValue(nil, name, &privileges.Privileges[0].Luid); err != nil {
		t.Fatal(err)
	}
	if err = windows.AdjustTokenPrivileges(token, false, &privileges, 0, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(link, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var flags uint32
	if relative {
		flags = 1 // SYMLINK_FLAG_RELATIVE
	}
	setReparsePoint(t, link, windows.IO_REPARSE_TAG_SYMLINK, flags, target, printName)
}

// readPrintName returns the print name of the symlink at link, which tools such as dir show as its target.
func readPrintName(t *testing.T, link string) string {
	t.Helper()
	name, err := windows.UTF16PtrFromString(link)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, 0, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h) //nolint:errcheck // nothing was written, so there is nothing to lose
	buf := make([]byte, windows.MAXIMUM_REPARSE_DATA_BUFFER_SIZE)
	var n uint32
	if err = windows.DeviceIoControl(h, windows.FSCTL_GET_REPARSE_POINT, nil, 0, &buf[0], uint32(len(buf)), &n,
		nil); err != nil {
		t.Fatal(err)
	}
	// The offset into the path buffer, which follows a symlink's flags, and the length of the print name.
	le := binary.LittleEndian
	offset, size := 20+int(le.Uint16(buf[12:])), int(le.Uint16(buf[14:]))
	if le.Uint32(buf) != windows.IO_REPARSE_TAG_SYMLINK || offset+size > int(n) {
		t.Fatalf("%s is not a symlink", link)
	}
	u := make([]uint16, size/2)
	for i := range u {
		u[i] = le.Uint16(buf[offset+2*i:])
	}
	return windows.UTF16ToString(u)
}

// setReparsePoint makes link, an empty file or directory, a reparse point with the given tag whose substitute name is
// target and whose print name is printName, both stored as given, and whose flags, for a symlink only, are flags.
func setReparsePoint(t *testing.T, link string, tag, flags uint32, target, printName string) {
	t.Helper()
	name, err := windows.UTF16FromString(target)
	if err != nil {
		t.Fatal(err)
	}
	display, err := windows.UTF16FromString(printName)
	if err != nil {
		t.Fatal(err)
	}
	// After the tag and the length of what follows the 8-byte header come the offset into the path buffer and the
	// length of the substitute name and of the print name, then, for a symlink only, its flags, and finally the path
	// buffer, holding each name with a terminating NUL.
	start := 16
	if tag == windows.IO_REPARSE_TAG_SYMLINK {
		start = 20
	}
	buf := make([]byte, start+2*len(name)+2*len(display))
	le := binary.LittleEndian
	le.PutUint32(buf, tag)
	le.PutUint16(buf[4:], uint16(len(buf)-8))
	le.PutUint16(buf[10:], uint16(2*len(name)-2))
	le.PutUint16(buf[12:], uint16(2*len(name)))
	le.PutUint16(buf[14:], uint16(2*len(display)-2))
	if tag == windows.IO_REPARSE_TAG_SYMLINK {
		le.PutUint32(buf[16:], flags)
	}
	for i, u := range append(name, display...) {
		le.PutUint16(buf[start+2*i:], u)
	}
	if err = setReparseData(link, buf); err != nil {
		t.Fatalf("reparse point with substitute name %s could not be set at %s: %v", target, link, err)
	}
}

// setReparseData makes path, a file or an empty directory, a reparse point holding data, a whole reparse data buffer.
func setReparseData(path string, data []byte) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h) //nolint:errcheck // the reparse point is set, or the call has failed, by now
	var n uint32
	return windows.DeviceIoControl(h, windows.FSCTL_SET_REPARSE_POINT, &data[0], uint32(len(data)), nil, 0, &n, nil)
}

// makeUnreadable keeps the file at path from being opened by making it a reparse point with a tag that nothing handles,
// and fails the test if it still can be. Neither a DACL denying the access nor holding the file open without sharing
// would do, as neither keeps os.Open from opening the file on a CI runner.
func makeUnreadable(t *testing.T, path string) {
	t.Helper()
	// A REPARSE_GUID_DATA_BUFFER, as a tag that isn't Microsoft's needs: the tag, the length of the data after the
	// 24-byte header, here none, and from offset 8, the GUID of the tag's owner, here arbitrary.
	buf := make([]byte, 24)
	binary.LittleEndian.PutUint32(buf, 0x7abc)
	copy(buf[8:], "xos.makeUnreadab")
	if err := setReparseData(path, buf); err != nil {
		t.Fatalf("reparse point could not be set at %s: %v", path, err)
	}
	if f, err := os.Open(path); err == nil {
		f.Close() //nolint:errcheck // nothing was written, so there is nothing to lose
		t.Fatalf("%s is still readable", path)
	}
}

// denyCreating replaces the DACL of dir with one that denies everyone FILE_ADD_FILE and FILE_ADD_SUBDIRECTORY, so
// nothing can be created in it, and grants them all other access to it and, by inheritance, to what is in it.
func denyCreating(t *testing.T, dir string) {
	t.Helper()
	setDACL(t, dir, "D:P(D;;0x6;;;WD)(A;OICI;FA;;;WD)")
}

// setDACL replaces the DACL of path with the one in sddl, a security descriptor string, keeping it from inheriting any
// ACEs.
func setDACL(t *testing.T, path, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	const info = windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION
	if err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, info, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
}

// adminSharePath returns path, an absolute path on a drive, as a UNC path through the drive's admin share on
// localhost.
func adminSharePath(t *testing.T, path string) string {
	t.Helper()
	drive := filepath.VolumeName(path)
	if len(drive) != 2 {
		t.Fatalf("%s is not on a drive", path)
	}
	return `\\localhost\` + drive[:1] + "$" + path[len(drive):]
}

// ntDevicePath returns path, an absolute path on a drive, with the drive replaced by the NT device it stands for.
func ntDevicePath(t *testing.T, path string) string {
	t.Helper()
	drive := filepath.VolumeName(path)
	name, err := windows.UTF16PtrFromString(drive)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, windows.MAX_PATH)
	if _, err = windows.QueryDosDevice(name, &buf[0], uint32(len(buf))); err != nil {
		t.Fatal(err)
	}
	return windows.UTF16ToString(buf) + path[len(drive):]
}
