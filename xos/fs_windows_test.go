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
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/xos"
	"golang.org/x/sys/windows"
)

// errTooManyLinks is the error Windows fails to open a path with for having more reparse points than it follows.
const errTooManyLinks = windows.ERROR_CANT_RESOLVE_FILENAME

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

// setDACL replaces the DACL of path with the one in sddl, a security descriptor string, which inherits ACEs from the
// directory holding path unless sddl protects it, with "P".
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
	control, _, err := sd.Control()
	if err != nil {
		t.Fatal(err)
	}
	var info windows.SECURITY_INFORMATION = windows.DACL_SECURITY_INFORMATION |
		windows.UNPROTECTED_DACL_SECURITY_INFORMATION
	if control&windows.SE_DACL_PROTECTED != 0 {
		info = windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION
	}
	if err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, info, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
}

// TestSafeFilePreservesExistingWindowsMetadata verifies that committing a SafeFile over an existing file keeps what
// describes that file on Windows besides its mode: its DACL as it is, whether protected or with ACEs inherited from its
// directory or from one it was moved from, its hidden, system and temporary attributes, its encryption or compression,
// its sparseness, its extended attributes and its other streams; that while written, the temporary file is encrypted
// or compressed, and sparse, as the file is, and readable by no one else; and that a commit that the DACL keeps from
// replacing the file leaves the file as it was and nothing else behind.
func TestSafeFilePreservesExistingWindowsMetadata(t *testing.T) {
	const attrs = windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM | windows.FILE_ATTRIBUTE_TEMPORARY
	user, userErr := windows.GetCurrentProcessToken().GetTokenUser()
	if userErr != nil {
		t.Fatal(userErr)
	}
	me := user.User.Sid.String()
	for _, tc := range []struct {
		name  string
		dir   string // If not "", the DACL given the directory, before the file is put in it.
		from  string // If not "", the DACL of another directory, which the file is created in and moved from.
		file  string // If not "", the DACL given the file.
		attr  uint32 // FILE_ATTRIBUTE_ENCRYPTED or FILE_ATTRIBUTE_COMPRESSED, if the file is to be either.
		fails bool   // Whether the commit fails, as the file can't be replaced.
	}{
		{name: "protected", file: "D:P(A;;FA;;;WD)"},
		{name: "explicit and inherited", file: "D:(A;;FR;;;AN)"},
		{name: "inherited from another directory", dir: "D:P(A;OICI;FA;;;WD)", from: "D:P(A;OICI;FA;;;{me})"},
		{name: "encrypted", attr: windows.FILE_ATTRIBUTE_ENCRYPTED},
		{name: "compressed", attr: windows.FILE_ATTRIBUTE_COMPRESSED},
		{
			// 0x1201bf is all but DELETE, WRITE_DAC, WRITE_OWNER and, for a directory, FILE_DELETE_CHILD.
			name:  "not replaceable",
			dir:   "D:P(A;;0x1201bf;;;{me})(A;OIIO;FA;;;{me})",
			file:  "D:P(A;;0x1201bf;;;{me})",
			fails: true,
		},
	} {
		c := check.New(t)
		dir := c.TempDir()
		if tc.dir != "" {
			setDACL(t, dir, strings.ReplaceAll(tc.dir, "{me}", me))
			// Registered after c.TempDir, so it runs before the test directory is removed, which needs it.
			t.Cleanup(func() { setDACL(t, dir, "D:P(A;OICI;FA;;;"+me+")") })
		}
		filename := filepath.Join(dir, "keep.txt")
		created := filename
		if tc.from != "" {
			from := c.TempDir()
			setDACL(t, from, strings.ReplaceAll(tc.from, "{me}", me))
			created = filepath.Join(from, "keep.txt")
		}
		c.NoError(os.WriteFile(created, []byte("original"), 0o644))
		c.NoError(os.WriteFile(created+":s", []byte("stream"), 0o644))
		if created != filename {
			c.NoError(os.Rename(created, filename))
		}
		if (tc.attr == windows.FILE_ATTRIBUTE_ENCRYPTED && !encryptFile(t, filename)) ||
			(tc.attr == windows.FILE_ATTRIBUTE_COMPRESSED && !compressFile(t, filename)) {
			t.Logf("%s: skipped", tc.name)
			continue
		}
		giveEAAndSparseness(t, filename)
		eas := easOf(t, filename)
		if tc.file != "" {
			setDACL(t, filename, strings.ReplaceAll(tc.file, "{me}", me))
		}
		name, err := windows.UTF16PtrFromString(filename)
		c.NoError(err)
		c.NoError(windows.SetFileAttributes(name, attrs))
		want := daclString(t, filename)
		f, err := xos.CreateSafeFile(filename)
		c.NoError(err, tc.name)
		_, err = f.WriteString("replacement")
		c.NoError(err, tc.name)
		_, err = os.ReadFile(f.Name())
		c.HasError(err, "%s: the temporary file must not be shared for reading", tc.name)
		c.Equal("", othersAccess(t, f.Name()), "%s: the temporary file must give only its owner access", tc.name)
		tempName, err := windows.UTF16PtrFromString(f.Name())
		c.NoError(err)
		got, err := windows.GetFileAttributes(tempName)
		c.NoError(err)
		c.Equal(tc.attr, got&tc.attr, "%s: the temporary file must be encrypted or compressed as the file is", tc.name)
		c.True(got&windows.FILE_ATTRIBUTE_SPARSE_FILE != 0, "%s: the temporary file must be sparse as the file is",
			tc.name)
		err = f.Commit()
		c.NoError(f.Close(), tc.name)
		content := "replacement"
		if tc.fails {
			c.HasError(err, tc.name)
			content = "original"
		} else {
			c.NoError(err, tc.name)
		}
		data, err := os.ReadFile(filename)
		c.NoError(err)
		c.Equal(content, string(data), tc.name)
		c.Equal(want, daclString(t, filename), "%s: the DACL must be kept", tc.name)
		got, err = windows.GetFileAttributes(name)
		c.NoError(err)
		c.Equal(uint32(attrs)|tc.attr|windows.FILE_ATTRIBUTE_SPARSE_FILE,
			got&(attrs|tc.attr|windows.FILE_ATTRIBUTE_SPARSE_FILE),
			"%s: the hidden, system and temporary attributes, encryption or compression, and sparseness must be kept",
			tc.name)
		c.Equal(eas, easOf(t, filename), "%s: the extended attributes must be kept", tc.name)
		data, err = os.ReadFile(filename + ":s")
		c.NoError(err, "%s: the other stream must be kept", tc.name)
		c.Equal("stream", string(data), tc.name)
		entries, err := os.ReadDir(dir)
		c.NoError(err)
		c.Equal(1, len(entries), "%s: nothing else may be left behind", tc.name)
	}
}

// giveEAAndSparseness gives the file at path the extended attribute $LXUID, as WSL gives a file it makes the uid of its
// Linux owner, and makes it sparse.
func giveEAAndSparseness(t *testing.T, path string) {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h) //nolint:errcheck // what was set is set, or has failed, by now
	var n uint32
	if err = windows.DeviceIoControl(h, windows.FSCTL_SET_SPARSE, nil, 0, nil, 0, &n, nil); err != nil {
		t.Fatal(err)
	}
	// FILE_FULL_EA_INFORMATION, in uint32s to align it: the offset of the next, none, then flags, the length of the
	// name and of the value, the name and a NUL, and the value, a uid of 1000.
	const name = "$LXUID"
	var ea [8]uint32
	b := unsafe.Slice((*byte)(unsafe.Pointer(&ea[0])), 4*len(ea))
	b[5], b[6] = byte(len(name)), 4
	copy(b[8:], name+"\x00\xe8\x03\x00\x00")
	var iosb windows.IO_STATUS_BLOCK
	if err = windows.NtSetEaFile(h, &iosb, &b[0], uint32(9+len(name)+4)); err != nil {
		t.Fatal(err)
	}
}

// easOf returns the extended attributes of the file at path, as NtQueryEaFile gives them, or nil if it has none.
func easOf(t *testing.T, path string) []byte {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_EA, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil,
		windows.OPEN_EXISTING, 0, 0)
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

// encryptFile encrypts the file at path with EFS, or reports false, logging why, if its volume or Windows doesn't offer
// EFS, as Windows Home, a ReFS volume or a policy disabling it doesn't.
func encryptFile(t *testing.T, path string) bool {
	t.Helper()
	if volumeFlags(t, path)&windows.FILE_SUPPORTS_ENCRYPTION == 0 {
		t.Logf("%s can't be encrypted, as its volume doesn't support EFS", path)
		return false
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	encrypt := windows.NewLazySystemDLL("advapi32.dll").NewProc("EncryptFileW")
	if r, _, callErr := encrypt.Call(uintptr(unsafe.Pointer(p))); r == 0 {
		if errors.Is(callErr, windows.ERROR_NOT_SUPPORTED) || errors.Is(callErr, windows.ERROR_EFS_DISABLED) {
			t.Logf("%s can't be encrypted, as Windows doesn't offer EFS here: %v", path, callErr)
			return false
		}
		t.Fatalf("%s could not be encrypted: %v", path, callErr)
	}
	return true
}

// compressFile compresses the file at path with NTFS compression, or reports false, logging why, if its volume doesn't
// support compression, as a ReFS volume doesn't.
func compressFile(t *testing.T, path string) bool {
	t.Helper()
	if volumeFlags(t, path)&windows.FILE_FILE_COMPRESSION == 0 {
		t.Logf("%s can't be compressed, as its volume doesn't support compression", path)
		return false
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h) //nolint:errcheck // the compression is set, or has failed, by now
	format := uint16(1)          // COMPRESSION_FORMAT_DEFAULT
	var n uint32
	if err = windows.DeviceIoControl(h, windows.FSCTL_SET_COMPRESSION, (*byte)(unsafe.Pointer(&format)),
		uint32(unsafe.Sizeof(format)), nil, 0, &n, nil); err != nil {
		t.Fatalf("%s could not be compressed: %v", path, err)
	}
	return true
}

// volumeFlags returns the flags of the file system of the volume holding path.
func volumeFlags(t *testing.T, path string) uint32 {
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
	var flags uint32
	if err = windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, &flags, nil, 0); err != nil {
		t.Fatal(err)
	}
	return flags
}

// othersAccess returns the SIDs, other than its owner's and OWNER RIGHTS, that the DACL of path allows access, or ""
// if there are none.
func othersAccess(t *testing.T, path string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	owner, _, err := sd.Owner()
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if dacl == nil {
		return "everyone, as there is no DACL"
	}
	ownerRights, err := windows.StringToSid("S-1-3-4")
	if err != nil {
		t.Fatal(err)
	}
	var others []string
	for i := range uint32(dacl.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err = windows.GetAce(dacl, i, &ace); err != nil {
			t.Fatal(err)
		}
		if sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)); ace.Header.AceType == windows.ACCESS_ALLOWED_ACE_TYPE &&
			!sid.Equals(owner) && !sid.Equals(ownerRights) {
			others = append(others, sid.String())
		}
	}
	return strings.Join(others, ", ")
}

// daclString returns the DACL of path as a security descriptor string.
func daclString(t *testing.T, path string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	// Windows may give the owner and group too, though not asked for.
	s := sd.String()
	return s[max(strings.Index(s, "D:"), 0):]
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
