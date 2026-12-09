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
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"github.com/richardwilkes/toolbox/v2/errs"
	"golang.org/x/sys/windows"
)

const symlinkFlagRelative = 1 // SYMLINK_FLAG_RELATIVE

// isCrossDevice reports whether err is from a rename that failed because it would cross volumes.
func isCrossDevice(err error) bool {
	return errors.Is(err, windows.ERROR_NOT_SAME_DEVICE)
}

// absPath returns path made absolute, cleaning it as Windows does before following any symlink in it, in the \\?\ form,
// so that a name looked up on its own keeps what Win32 removes only from the last name of a path, such as a trailing
// space.
func absPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return verbatimPath(abs), nil
}

// isJunction reports whether fi, from Lstat, describes a junction or another link that is a directory, which Lstat
// reports as irregular rather than as a directory or symlink.
func isJunction(fi fs.FileInfo) bool {
	d, ok := fi.Sys().(*syscall.Win32FileAttributeData)
	return ok && fi.Mode()&fs.ModeIrregular != 0 && !fi.IsDir() &&
		d.FileAttributes&syscall.FILE_ATTRIBUTE_DIRECTORY != 0
}

// volumeName is filepath.VolumeName, except that for a \\?\GLOBALROOT path, which goes on as an NT path, it gives the
// volume whose file system Windows hands the rest to: the drive, UNC share or other volume after a directory of DOS
// device names, such as \GLOBAL??\, the UNC share after \Device\Mup\, or else the device after \Device\.
func volumeName(path string) string {
	const root = `\\?\GLOBALROOT`
	if len(path) <= len(root) || !strings.EqualFold(path[:len(root)], root) || path[len(root)] != '\\' {
		return filepath.VolumeName(path)
	}
	nt := path[len(root):]
	// Each NT directory is paired with the Win32 prefix after which filepath.VolumeName finds the same volume.
	const dosDevices = `\\?\`
	for _, prefix := range [...][2]string{
		{`\??\`, dosDevices},
		{`\DosDevices\`, dosDevices},
		{`\GLOBAL??\`, dosDevices},
		{`\Device\Mup\`, `\\`},
	} {
		if len(nt) > len(prefix[0]) && strings.EqualFold(nt[:len(prefix[0])], prefix[0]) {
			if v := filepath.VolumeName(prefix[1] + nt[len(prefix[0]):]); len(v) > len(prefix[1]) {
				return path[:len(root)+len(prefix[0])+len(v)-len(prefix[1])]
			}
			break
		}
	}
	const device = `\Device\`
	if len(nt) > len(device) && strings.EqualFold(nt[:len(device)], device) {
		if i := strings.IndexByte(nt[len(device):], '\\'); i >= 0 {
			return path[:len(root)+len(device)+i]
		}
		return path
	}
	return filepath.VolumeName(path)
}

// verbatimPath returns path, which is absolute and clean, in the \\?\ form, which Win32 passes on unchanged, rather
// than, for instance, removing a trailing dot or space from a name in it.
func verbatimPath(path string) string {
	switch {
	case strings.HasPrefix(path, `\\?\`):
		return path
	case strings.HasPrefix(path, `\??\`), strings.HasPrefix(path, `\\.\`):
		return `\\?\` + path[4:]
	case strings.HasPrefix(path, `\\`):
		return `\\?\UNC` + path[1:]
	default:
		return `\\?\` + path
	}
}

// readLink returns the target of the symlink or junction at path, which fi describes, as Windows follows it, and
// whether it is a junction, or false if it is neither. Windows splits a target into names at each `\` alone, and fails
// to look up a name with a "/". A relative target has its empty, "." and ".." elements removed lexically, keeping any
// trailing separator, and fails if it is empty or has a "/" in a name left in it; with a leading separator, it starts
// at the root of path's volume and is returned as an absolute target. An absolute target, stored as an NT path, fails
// if it has an empty element other than a trailing one, a "." or ".." element, or a "/". It is returned in the \\?\
// form, which Win32 passes on unchanged, with \\?\ standing for \??\ and \\?\GLOBALROOT for the NT root.
func readLink(path string, fi fs.FileInfo) (target string, isLink, junction bool, err error) {
	// Lstat reports a junction as irregular rather than as a directory, or with GODEBUG winsymlink=0, as a symlink.
	if fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) == 0 || fi.IsDir() {
		return "", false, false, nil
	}
	var tag uint32
	var relative bool
	if target, tag, relative, err = readSubstituteName(path); err != nil {
		return "", false, false, &fs.PathError{Op: "readlink", Path: path, Err: err}
	}
	if tag == 0 {
		return "", false, false, nil
	}
	junction = tag == windows.IO_REPARSE_TAG_MOUNT_POINT
	elems := strings.Split(target, `\`)
	last := len(elems) - 1
	if relative {
		if target == "" {
			return "", false, false, errs.Newf("link %s has an empty relative target", path)
		}
		var names []string
		for _, e := range elems {
			switch {
			case e == "", e == ".":
				// A leading or trailing separator, handled below, or an element Windows skips.
			case e == ".." && len(names) != 0 && names[len(names)-1] != "..":
				names = names[:len(names)-1]
			default:
				names = append(names, e)
			}
		}
		if slices.ContainsFunc(names, func(name string) bool { return strings.Contains(name, "/") }) {
			return "", false, false, errs.Newf(`link %s has a relative target with a "/" in a name`, path)
		}
		target = strings.Join(names, `\`)
		// A trailing separator, kept, makes walkPath require what the target names to be a directory, as Windows does.
		if elems[last] == "" && target != "" {
			target += `\`
		}
		switch {
		case elems[0] == "":
			target = verbatimPath(volumeName(path)) + `\` + target
		case target == "":
			target = "."
		}
		return target, true, false, nil
	}
	if elems[0] != "" || last == 0 {
		return "", false, false, errs.Newf("link %s has an absolute target that is not an NT path", path)
	}
	for i, e := range elems[1:] {
		if (e == "" && i != last-1) || e == "." || e == ".." || strings.Contains(e, "/") {
			return "", false, false, errs.Newf(
				`link %s has an absolute target with an empty, "." or ".." element, or a "/"`, path,
			)
		}
	}
	if ntPath, ok := strings.CutPrefix(target, `\??\`); ok {
		return `\\?\` + ntPath, true, junction, nil
	}
	return `\\?\GLOBALROOT` + target, true, junction, nil
}

// readSubstituteName returns the substitute name of the symlink or junction at path, as stored, the tag of its reparse
// point, and whether it is that of a relative symlink, or a tag of 0 if path is neither.
func readSubstituteName(path string) (name string, tag uint32, relative bool, err error) {
	var p *uint16
	if p, err = windows.UTF16PtrFromString(longPath(path)); err != nil {
		return "", 0, false, err
	}
	// As os.Lstat and os.Readlink do, open the reparse point itself without asking for any access, such as the read
	// access a directory that denies listing would refuse.
	h, err := windows.CreateFile(p, 0, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return "", 0, false, err
	}
	defer windows.CloseHandle(h) //nolint:errcheck // nothing was written, so there is nothing to lose
	// FILE_ATTRIBUTE_TAG_INFO, as a struct rather than bytes, since Windows rejects a buffer that isn't 4-byte aligned.
	var tagInfo struct {
		attributes uint32
		reparseTag uint32
	}
	if err = windows.GetFileInformationByHandleEx(h, windows.FileAttributeTagInfo, (*byte)(unsafe.Pointer(&tagInfo)),
		uint32(unsafe.Sizeof(tagInfo))); err != nil {
		return "", 0, false, err
	}
	tag = tagInfo.reparseTag
	if tag != windows.IO_REPARSE_TAG_SYMLINK && tag != windows.IO_REPARSE_TAG_MOUNT_POINT {
		return "", 0, false, nil
	}
	le := binary.LittleEndian
	data := make([]byte, windows.MAXIMUM_REPARSE_DATA_BUFFER_SIZE)
	var n uint32
	if err = windows.DeviceIoControl(h, windows.FSCTL_GET_REPARSE_POINT, nil, 0, &data[0], uint32(len(data)), &n,
		nil); err != nil {
		return "", 0, false, err
	}
	data = data[:n]
	// After the 8-byte header come the offset into the path buffer and the length of the substitute name, the same for
	// the print name, then, for a symlink only, its flags, and finally the path buffer.
	start := 16
	if tag == windows.IO_REPARSE_TAG_SYMLINK {
		start = 20
	}
	if len(data) < start {
		return "", 0, false, windows.ERROR_INVALID_REPARSE_DATA
	}
	offset, size := start+int(le.Uint16(data[8:])), int(le.Uint16(data[10:]))
	if offset+size > len(data) {
		return "", 0, false, windows.ERROR_INVALID_REPARSE_DATA
	}
	u := make([]uint16, size/2)
	for i := range u {
		u[i] = le.Uint16(data[offset+2*i:])
	}
	relative = tag == windows.IO_REPARSE_TAG_SYMLINK && le.Uint32(data[16:])&symlinkFlagRelative != 0
	return string(utf16.Decode(u)), tag, relative, nil
}

// longPath returns path, which is absolute and clean, in the \\?\ form if it is too long for Win32 to take otherwise,
// as os functions do.
func longPath(path string) string {
	switch {
	case len(path) < 248 || strings.HasPrefix(path, `\\?\`) || strings.HasPrefix(path, `\??\`) ||
		strings.HasPrefix(path, `\\.\`):
		return path
	case strings.HasPrefix(path, `\\`):
		return `\\?\UNC` + path[1:]
	default:
		return `\\?\` + path
	}
}
