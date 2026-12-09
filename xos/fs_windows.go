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
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/richardwilkes/toolbox/v2/errs"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	symlinkFlagRelative                     = 1 // SYMLINK_FLAG_RELATIVE
	symbolicLinkFlagAllowUnprivilegedCreate = 2 // SYMBOLIC_LINK_FLAG_ALLOW_UNPRIVILEGED_CREATE
	readlinkOp                              = "readlink"
)

// isCrossDevice reports whether err is from a rename that failed because it would cross volumes.
func isCrossDevice(err error) bool {
	return errors.Is(err, windows.ERROR_NOT_SAME_DEVICE)
}

// absPath returns path made absolute, cleaning it as Windows does before following any symlink in it, in the \\?\ form,
// so that a name looked up on its own keeps what Win32 removes only from the last name of a path, such as a trailing
// space. A path already in the \\?\ or \??\ form, which Win32 passes on unchanged, isn't cleaned, but fails if it has
// an empty element other than a trailing one, a "." or ".." element, or a "/", none of which Windows can look up.
func absPath(path string) (string, error) {
	if strings.HasPrefix(path, `\\?\`) || strings.HasPrefix(path, `\??\`) {
		elems := strings.Split(path[4:], `\`)
		for i, e := range elems {
			if (e == "" && i != len(elems)-1) || e == "." || e == ".." || strings.Contains(e, "/") {
				return "", errs.Newf(`path %s has an empty, "." or ".." element, or a "/"`, path)
			}
		}
		return verbatimPath(path), nil
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return verbatimPath(abs), nil
}

// readSymlink returns the target of the symlink at path in a form that symlink passes to CreateSymbolicLink for the new
// symlink to lead where this one does, rather than normalized, as by os.Readlink and os.Symlink, into one that may lead
// elsewhere. A relative target is returned as stored, which CreateSymbolicLink stores unchanged, failing if it would
// take it as absolute instead, as it does one with a ":" second, as after a drive letter, or starting with two
// separators. An absolute target, an NT path, fails if it doesn't start with "\". One in \??\ is returned as a drive or
// UNC path, such as C:\x for \??\C:\x, if CreateSymbolicLink converts that back to the same NT path, keeping it as the
// print name, as for a symlink os.Symlink creates, or else in the \\?\ form, which it stores as \??\ followed by the
// rest unchanged. Any other is returned after \\?\GLOBALROOT, which CreateSymbolicLink stores as \??\GLOBALROOT
// followed by the target, leading to the same place.
func readSymlink(path string) (string, error) {
	name, tag, relative, err := readSubstituteName(path)
	if err != nil {
		return "", &fs.PathError{Op: readlinkOp, Path: path, Err: err}
	}
	if tag != windows.IO_REPARSE_TAG_SYMLINK {
		return "", errs.Newf("%s is not a symlink", path)
	}
	if relative {
		// CreateSymbolicLink decides this from the first two UTF-16 code units, taking a "/" as a separator, unlike
		// Windows following the link. A name with a NUL, which Windows can't take, is left for symlink to fail on.
		if u, encodeErr := windows.UTF16FromString(name); encodeErr == nil && len(u) > 2 &&
			(u[1] == ':' || ((u[0] == '\\' || u[0] == '/') && (u[1] == '\\' || u[1] == '/'))) {
			return "", errs.Newf("symlink %s has a relative target that can only be created as absolute", path)
		}
		return name, nil
	}
	if ntPath, ok := strings.CutPrefix(name, `\??\`); ok {
		plain := ntPath
		if share, unc := strings.CutPrefix(ntPath, `UNC\`); unc {
			plain = `\\` + share
		}
		// A failure to convert it means only that it can't be used.
		if converted, convertErr := ntPathName(plain); convertErr == nil && converted == name {
			return plain, nil
		}
		return `\\?\` + ntPath, nil
	}
	if !strings.HasPrefix(name, `\`) {
		return "", errs.Newf("symlink %s has an absolute target that is not an NT path", path)
	}
	return `\\?\GLOBALROOT` + name, nil
}

// rtlFreeUnicodeString frees the buffer of a string RtlDosPathNameToNtPathName returns.
var rtlFreeUnicodeString = windows.NewLazySystemDLL("ntdll.dll").NewProc("RtlFreeUnicodeString")

// ntPathName returns the NT path that Win32 converts path to, as CreateSymbolicLink does an absolute target.
func ntPathName(path string) (string, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	var nt windows.NTUnicodeString
	if err = windows.RtlDosPathNameToNtPathName(p, &nt, nil, nil); err != nil {
		return "", err
	}
	defer rtlFreeUnicodeString.Call(uintptr(unsafe.Pointer(&nt))) //nolint:errcheck // it returns nothing
	return nt.String(), nil
}

// symlink creates a symlink at newname to target, which, unlike os.Symlink, it passes to CreateSymbolicLink as given,
// and creates as a directory symlink if like, from Lstat, describes one, rather than if target leads to a directory
// now, as Windows won't open a file symlink to a directory, or a directory symlink to a file, as what it leads to.
func symlink(target, newname string, like fs.FileInfo) (err error) {
	defer func() {
		if err != nil {
			err = &os.LinkError{Op: "symlink", Old: target, New: newname, Err: err}
		}
	}()
	t, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	link, err := windows.UTF16PtrFromString(fixLongPath(newname))
	if err != nil {
		return err
	}
	var flags uint32 = symbolicLinkFlagAllowUnprivilegedCreate
	if d, ok := like.Sys().(*syscall.Win32FileAttributeData); ok &&
		d.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
		flags |= windows.SYMBOLIC_LINK_FLAG_DIRECTORY
	}
	if err = windows.CreateSymbolicLink(link, t, flags); err != nil {
		// As os.Symlink does, for Windows before 10 1703, which doesn't know the flag that allows it unprivileged.
		err = windows.CreateSymbolicLink(link, t, flags&^symbolicLinkFlagAllowUnprivilegedCreate)
	}
	return err
}

// dirHandle is a directory, in which files are made, renamed and removed by their paths, the directory's joined to
// their names, as os gives Windows a path of any length in a form it takes.
type dirHandle struct {
	path string
}

// openDir returns the directory at path, or the working directory if path is "".
func openDir(path string) (dirHandle, error) {
	return dirHandle{path: path}, nil
}

// Close does nothing, as nothing is open.
func (d dirHandle) Close() error {
	return nil
}

// OpenFile is os.OpenFile for name in the directory.
func (d dirHandle) OpenFile(name string, flag int, perm fs.FileMode) (*os.File, error) {
	return os.OpenFile(joinPath(d.path, name), flag, perm)
}

// Lstat is os.Lstat for name in the directory.
func (d dirHandle) Lstat(name string) (fs.FileInfo, error) {
	return os.Lstat(joinPath(d.path, name))
}

// Stat is os.Stat for name in the directory.
func (d dirHandle) Stat(name string) (fs.FileInfo, error) {
	return os.Stat(joinPath(d.path, name))
}

// Remove is os.Remove for name in the directory.
func (d dirHandle) Remove(name string) error {
	return os.Remove(joinPath(d.path, name))
}

// Rename is os.Rename for names in the directory.
func (d dirHandle) Rename(oldname, newname string) error {
	return os.Rename(joinPath(d.path, oldname), joinPath(d.path, newname))
}

// symlink is symlink for name in the directory.
func (d dirHandle) symlink(target, name string, like fs.FileInfo) error {
	return symlink(target, joinPath(d.path, name), like)
}

// replace is rename for names in the directory.
func (d dirHandle) replace(from, to string) error {
	return rename(joinPath(d.path, from), joinPath(d.path, to))
}

// openTarget returns the absolute path of the file that opening filename to write to it, creating the file if need be,
// leads to, and a dirHandle that takes the path as it is.
func openTarget(filename string) (dirHandle, string, error) {
	// Unlike filepath.Clean and filepath.EvalSymlinks, walkPath applies ".." elements after symlinks as the OS does and
	// resolves a dangling symlink to the file it would create.
	target, _, err := walkPath(filename, false, nil)
	return dirHandle{}, target, err
}

// cutStream cuts path, absolute and in the \\?\ form, at the first ":" in its last name, into the file and what picks a
// stream of it, such as "s", "s:$DATA", or ":$DATA" for its default stream, the file itself, or returns false if there
// is no ":" there.
func cutStream(path string) (file, stream string, found bool) {
	i := max(strings.LastIndexByte(path, '\\'), len(volumeName(path)))
	j := strings.IndexByte(path[i:], ':')
	if j < 0 {
		return path, "", false
	}
	return path[:i+j], path[i+j+1:], true
}

// rename is os.Rename, except that if to names an alternate data stream of a file, which os.Rename can't rename onto,
// from must name another stream of the same file, which it renames to the one to names. Windows can't rename a stream
// onto one that exists, so any stream to names is renamed aside first, then removed once from has taken its place, or
// renamed back if from can't.
func rename(from, to string) error {
	file, stream, found := cutStream(to)
	if !found || strings.EqualFold(stream, ":$DATA") {
		return os.Rename(from, to)
	}
	aside := "safe" + rand.Text()
	err := renameStream(to, aside)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	moved := err == nil
	if err = renameStream(from, stream); err != nil {
		if moved {
			_ = renameStream(file+":"+aside, stream) //nolint:errcheck // best-effort restore; err is what matters
		}
		return err
	}
	if moved {
		return os.Remove(file + ":" + aside)
	}
	return nil
}

// renameStream renames the alternate data stream of a file at path to stream, the name of another stream of the same
// file, which must not exist.
func renameStream(path, stream string) (err error) {
	defer func() {
		if err != nil {
			err = &os.LinkError{Op: "rename", Old: path, New: ":" + stream, Err: err}
		}
	}()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.DELETE|windows.SYNCHRONIZE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h) //nolint:errcheck // the rename is done, or has failed, by now
	name, err := windows.UTF16FromString(":" + stream)
	if err != nil {
		return err
	}
	name = name[:len(name)-1] // without its NUL
	// FILE_RENAME_INFO, as a struct rather than bytes, since Windows rejects a buffer that isn't aligned, with room for
	// a ":", the longest stream name, and a ":$DATA" type.
	var info struct {
		flags  uint32
		root   windows.Handle
		length uint32
		name   [1 + 255 + 6]uint16
	}
	if len(name) > len(info.name) {
		return windows.ERROR_INVALID_NAME
	}
	info.length = uint32(2 * len(name))
	copy(info.name[:], name)
	return windows.SetFileInformationByHandle(h, windows.FileRenameInfo, (*byte)(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)))
}

// removeIfEmpty removes the file at path if it is empty: not a directory or link, with no data in its default stream
// and no other stream. It is checked through a handle that keeps anyone else from writing to its default stream, and
// checked again once marked for deletion through it, which keeps anyone else from opening it, so nothing can be put in
// it between the check and its removal. A file that isn't empty, or that someone else has open for writing or without
// sharing deletion, is left in place, which isn't an error.
func removeIfEmpty(path string) (err error) {
	defer func() {
		if err != nil {
			err = &fs.PathError{Op: "remove", Path: path, Err: err}
		}
	}()
	p, err := windows.UTF16PtrFromString(fixLongPath(path))
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.DELETE|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE,
		windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			return nil
		}
		return err
	}
	defer windows.CloseHandle(h) //nolint:errcheck // which deletes a marked file, but can't report failing to
	// Checked before it is marked, so that no one is kept from opening a file that isn't empty, and again after, as
	// until then, a stream can still be added to it by someone sharing deletion.
	empty, err := isEmptyFile(h)
	if err != nil || !empty {
		return err
	}
	if err = setDeletePending(h, true); err != nil {
		return err
	}
	if empty, err = isEmptyFile(h); err != nil || !empty {
		if undoErr := setDeletePending(h, false); undoErr != nil && err == nil {
			err = undoErr
		}
	}
	return err
}

// isEmptyFile reports whether h is open on a file that is not a directory or link, with no data in its default stream
// and no other stream.
func isEmptyFile(h windows.Handle) (bool, error) {
	var d windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &d); err != nil {
		return false, err
	}
	if d.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0 ||
		d.FileSizeHigh != 0 || d.FileSizeLow != 0 {
		return false, nil
	}
	var flags uint32
	if err := windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, &flags, nil, 0); err != nil {
		return false, err
	}
	if flags&windows.FILE_NAMED_STREAMS == 0 {
		return true, nil
	}
	// FILE_STREAM_INFO with room for the default stream alone, so that listing the streams fails if there are others.
	var info struct {
		next, nameLength     uint32
		size, allocationSize int64
		name                 [len("::$DATA")]uint16
	}
	err := windows.GetFileInformationByHandleEx(h, windows.FileStreamInfo, (*byte)(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)))
	if errors.Is(err, windows.ERROR_MORE_DATA) {
		return false, nil
	}
	return err == nil && info.next == 0 && windows.UTF16ToString(info.name[:]) == "::$DATA", err
}

// setDeletePending marks the file h is open on to be deleted once all its handles are closed, which keeps it from being
// opened until then, or unmarks it.
func setDeletePending(h windows.Handle, pending bool) error {
	// FILE_DISPOSITION_INFO, a BOOLEAN.
	return windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, (*byte)(unsafe.Pointer(&pending)), 1)
}

// isJunction reports whether path, which fi, from Lstat, describes, is a junction or another link that is a directory,
// which Lstat reports as irregular rather than as a directory or symlink. With GODEBUG winsymlink=0, Lstat reports a
// junction as a symlink instead, which only its reparse tag tells apart from a symlink to a directory.
func isJunction(path string, fi fs.FileInfo) (bool, error) {
	d, ok := fi.Sys().(*syscall.Win32FileAttributeData)
	if !ok || fi.IsDir() || d.FileAttributes&syscall.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return false, nil
	}
	if fi.Mode()&fs.ModeIrregular != 0 {
		return true, nil
	}
	if fi.Mode()&fs.ModeSymlink == 0 {
		return false, nil
	}
	_, tag, _, err := readSubstituteName(path)
	if err != nil {
		return false, &fs.PathError{Op: readlinkOp, Path: path, Err: err}
	}
	return tag == windows.IO_REPARSE_TAG_MOUNT_POINT, nil
}

// volumeName is filepath.VolumeName, except that for a \\?\GLOBALROOT path, which goes on as an NT path, it gives the
// volume whose file system Windows hands the rest to: the drive, UNC share or other volume after a directory of DOS
// device names, such as \GLOBAL??\, the UNC share after \Device\Mup\ or the device of a network redirector, such as
// \Device\LanmanRedirector\, and any names starting with ";" that pick a redirector or connection, or else the device
// after \Device\.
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
		i := strings.IndexByte(nt[len(device):], '\\')
		if i < 0 {
			return path
		}
		end := len(device) + i
		if slices.ContainsFunc(redirectors(), func(r string) bool { return strings.EqualFold(r, nt[:end]) }) {
			share := end + 1
			for strings.HasPrefix(nt[share:], ";") {
				if i = strings.IndexByte(nt[share:], '\\'); i < 0 {
					return path
				}
				share += i + 1
			}
			if v := filepath.VolumeName(`\\` + nt[share:]); len(v) > 2 {
				return path[:len(root)+share+len(v)-2]
			}
		}
		return path[:len(root)+end]
	}
	return filepath.VolumeName(path)
}

// redirectors returns the NT names of \Device\Mup and of the devices of the network redirectors registered with it,
// such as \Device\LanmanRedirector, each of which takes a UNC path, or only \Device\Mup if the registry can't be read.
var redirectors = sync.OnceValue(func() []string {
	devices := []string{`\Device\Mup`}
	order, err := registryString(`SYSTEM\CurrentControlSet\Control\NetworkProvider\Order`, "ProviderOrder")
	if err != nil {
		return devices
	}
	for provider := range strings.SplitSeq(order, ",") {
		var device string
		if device, err = registryString(`SYSTEM\CurrentControlSet\Services\`+provider+`\NetworkProvider`,
			"DeviceName"); err == nil {
			devices = append(devices, device)
		}
	}
	return devices
})

// registryString returns the string value name of the key at path under HKEY_LOCAL_MACHINE.
func registryString(path, name string) (string, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer k.Close() //nolint:errcheck // nothing was written, so there is nothing to lose
	s, _, err := k.GetStringValue(name)
	return s, err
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
		return "", false, false, &fs.PathError{Op: readlinkOp, Path: path, Err: err}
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
	if p, err = windows.UTF16PtrFromString(fixLongPath(path)); err != nil {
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
	// UTF16ToString, unlike utf16.Decode, keeps an unpaired surrogate, in the WTF-8 that os and UTF16FromString take
	// back, but stops at a NUL, which is kept, so that passing the name on fails rather than drops what follows it.
	parts := make([]string, 0, 1)
	for i := slices.Index(u, 0); i >= 0; i = slices.Index(u, 0) {
		parts = append(parts, windows.UTF16ToString(u[:i]))
		u = u[i+1:]
	}
	return strings.Join(append(parts, windows.UTF16ToString(u)), "\x00"), tag, relative, nil
}

// fixLongPath returns path as os passes it to Win32: as it is, unless it is too long for Win32 to take that way and
// not in the \\?\ or \??\ form already, when it is made absolute in the \\?\ form.
func fixLongPath(path string) string {
	if strings.HasPrefix(path, `\\?\`) || strings.HasPrefix(path, `\??\`) {
		return path
	}
	// As os does, leave path for Win32 to fail on if it can't be made absolute.
	if abs, err := filepath.Abs(path); err == nil && len(abs) >= 248 {
		return longPath(abs)
	}
	return path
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
