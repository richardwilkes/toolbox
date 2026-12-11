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
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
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
	removeOp                                = "remove"
	chmodOp                                 = "chmod"
	statOp                                  = "stat"
	chtimesOp                               = "chtimes"
)

// isCrossDevice reports whether err is from a rename that failed because it would cross volumes.
func isCrossDevice(err error) bool {
	return errors.Is(err, windows.ERROR_NOT_SAME_DEVICE)
}

// absPath returns path made absolute, cleaning it as Windows does before following any symlink in it, in the \\?\ form,
// so that a name looked up on its own keeps what Win32 removes only from the last name of a path, such as a trailing
// space. A path already in the \\?\ or \??\ form, which Win32 passes on unchanged, isn't cleaned, but fails if it has
// an empty element other than a trailing one, a "." or ".." element, or a "/", none of which Windows can look up. It
// returns "" for the working directory, as Windows looks up even a relative path by its absolute path, as walkPath
// does.
func absPath(path string) (abs, wd string, err error) {
	if strings.HasPrefix(path, `\\?\`) || strings.HasPrefix(path, `\??\`) {
		elems := strings.Split(path[4:], `\`)
		for i, e := range elems {
			if (e == "" && i != len(elems)-1) || e == "." || e == ".." || strings.Contains(e, "/") {
				return "", "", errs.Newf(`path %s has an empty, "." or ".." element, or a "/"`, path)
			}
		}
		return verbatimPath(path), "", nil
	}
	if abs, err = filepath.Abs(path); err != nil {
		return "", "", err
	}
	return verbatimPath(abs), "", nil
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

// Remove is os.Remove for name in the directory, except that it removes a stream of a file as removeStream does,
// leaving the file read-only if it is, rather than as os.Remove does, clearing that to remove the stream.
func (d dirHandle) Remove(name string) error {
	path := joinPath(d.path, name)
	if file, stream, found := cutStream(path); found && !strings.EqualFold(stream, ":$DATA") {
		return removeStream(file, stream)
	}
	return os.Remove(path)
}

// Rename is os.Rename for names in the directory.
func (d dirHandle) Rename(oldname, newname string) error {
	return os.Rename(joinPath(d.path, oldname), joinPath(d.path, newname))
}

// symlink is symlink for name in the directory.
func (d dirHandle) symlink(target, name string, like fs.FileInfo) error {
	return symlink(target, joinPath(d.path, name), like)
}

// keepLinkMetadata gives the symlink name in the directory, a copy of the symlink src, which fi, from os.Lstat,
// describes, what copyStreamsAndAttributes gives it of src, then src's modification time, which giving it a stream
// changes, leaving its owner and DACL for renameCopy to give it, as they may not let its time be set, nor it be renamed
// or removed by name.
func (d dirHandle) keepLinkMetadata(name, src string, fi fs.FileInfo) error {
	from, err := openAsGranted(src, windows.FILE_READ_ATTRIBUTES, windows.FILE_READ_EA,
		windows.FILE_FLAG_OPEN_REPARSE_POINT)
	if err != nil {
		return &fs.PathError{Op: openOp, Path: src, Err: err}
	}
	defer windows.CloseHandle(from) //nolint:errcheck // nothing was written, so there is nothing to lose
	path := joinPath(d.path, name)
	h, err := openAsGranted(path, windows.FILE_WRITE_ATTRIBUTES, windows.FILE_WRITE_EA,
		windows.FILE_FLAG_OPEN_REPARSE_POINT)
	if err != nil {
		return &fs.PathError{Op: chtimesOp, Path: path, Err: err}
	}
	to := os.NewFile(uintptr(h), path)
	defer to.Close() //nolint:errcheck // what was given is given, or has failed to be, by now
	if err = copyStreamsAndAttributes(from, src, to); err != nil {
		return err
	}
	mtime := windows.NsecToFiletime(fi.ModTime().UnixNano())
	if err = windows.SetFileTime(h, nil, nil, &mtime); err != nil {
		return &fs.PathError{Op: chtimesOp, Path: path, Err: err}
	}
	return nil
}

// replace is rename for names in the directory.
func (d dirHandle) replace(from, to string, private bool) error {
	return rename(joinPath(d.path, from), joinPath(d.path, to), private)
}

// privateDACL is a DACL giving only a file's owner access to it.
const privateDACL = "D:P(A;;FA;;;OW)"

// duplicateEncryptionInfoFile creates a file with the EFS metadata of another, encrypted for whoever can decrypt that.
var duplicateEncryptionInfoFile = windows.NewLazySystemDLL("advapi32.dll").NewProc("DuplicateEncryptionInfoFile")

// decryptFile is DecryptFileW, which decrypts a file no one has open.
var decryptFile = windows.NewLazySystemDLL("advapi32.dll").NewProc("DecryptFileW")

// createTemp creates temp in the directory, to replace, or be a copy of, the file at the path like, which likeInfo,
// from Lstat, describes, or is nil if like doesn't exist, as OpenFile does with O_RDWR|O_CREATE|O_EXCL and perm, but
// without sharing it for reading or writing. Unless temp is a stream of a file, sharing that file's DACL, encryption,
// compression and sparseness, then if like exists, temp is encrypted, for whoever can decrypt like, or compressed, and
// sparse, as like is, unless its volume can't compress it or make it sparse, and unencrypted if like is, even where its
// directory encrypts new files, and given a DACL that gives only its owner access, which it reports, so that nothing
// written to it is readable by others, or on disk unencrypted, before Commit or renameCopy gives it another.
func (d dirHandle) createTemp(temp, like string, perm fs.FileMode, likeInfo fs.FileInfo) (_ *os.File, private bool,
	err error,
) {
	path := joinPath(d.path, temp)
	if _, _, isStream := cutStream(path); isStream {
		likeInfo = nil
	}
	defer func() {
		if err != nil {
			err = &fs.PathError{Op: openOp, Path: path, Err: err}
		}
	}()
	p, err := windows.UTF16PtrFromString(fixLongPath(path))
	if err != nil {
		return nil, false, err
	}
	attrs := uint32(windows.FILE_ATTRIBUTE_NORMAL)
	if perm&0o200 == 0 {
		attrs = windows.FILE_ATTRIBUTE_READONLY
	}
	sa := &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{}))}
	var likeAttrs uint32
	if likeInfo != nil {
		if data, ok := likeInfo.Sys().(*syscall.Win32FileAttributeData); ok {
			likeAttrs = data.FileAttributes
		}
		if sa.SecurityDescriptor, err = windows.SecurityDescriptorFromString(privateDACL); err != nil {
			return nil, false, err
		}
	}
	disposition := uint32(windows.CREATE_NEW)
	if likeAttrs&windows.FILE_ATTRIBUTE_ENCRYPTED != 0 {
		if err = duplicateEncryption(like, path, attrs, sa); err != nil {
			return nil, false, err
		}
		disposition = windows.OPEN_EXISTING
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, sa, disposition,
		attrs|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err == nil && disposition == windows.OPEN_EXISTING {
		h, err = checkPrivate(h)
	}
	if err != nil {
		if disposition == windows.OPEN_EXISTING {
			_ = os.Remove(path) //nolint:errcheck // no need to report this error, too
		}
		return nil, false, err
	}
	if likeInfo != nil && likeAttrs&windows.FILE_ATTRIBUTE_ENCRYPTED == 0 {
		if h, err = decryptCreated(h, p); err != nil {
			_ = os.Remove(path) //nolint:errcheck // no need to report this error, too
			return nil, false, err
		}
	}
	f := os.NewFile(uintptr(h), path)
	if likeInfo != nil {
		var flags uint32
		if flags, err = compressLike(h, likeAttrs); err != nil {
			_ = f.Close()       //nolint:errcheck // no need to report this error, too
			_ = os.Remove(path) //nolint:errcheck // no need to report this error, too
			return nil, false, err
		}
		// A volume without ACLs ignores the DACL.
		private = flags&windows.FILE_PERSISTENT_ACLS != 0
	}
	return f, private, nil
}

// compressLike compresses the file h is open on, with read and write access, or decompresses it, as attrs, the
// attributes of another file, show that file to be, and makes it sparse if that file is, unless its volume can't, and
// returns the flags of its volume.
func compressLike(h windows.Handle, attrs uint32) (flags uint32, err error) {
	if err = windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, &flags, nil, 0); err != nil {
		return 0, err
	}
	if flags&windows.FILE_FILE_COMPRESSION != 0 {
		if err = setCompressed(h, attrs&windows.FILE_ATTRIBUTE_COMPRESSED != 0); err != nil {
			return 0, err
		}
	}
	if flags&windows.FILE_SUPPORTS_SPARSE_FILES != 0 && attrs&windows.FILE_ATTRIBUTE_SPARSE_FILE != 0 {
		var n uint32
		if err = windows.DeviceIoControl(h, windows.FSCTL_SET_SPARSE, nil, 0, nil, 0, &n, nil); err != nil {
			return 0, err
		}
	}
	return flags, nil
}

// duplicateEncryption creates the file to, with attrs and sa, encrypted for whoever can decrypt the file from.
func duplicateEncryption(from, to string, attrs uint32, sa *windows.SecurityAttributes) error {
	if err := duplicateEncryptionInfoFile.Find(); err != nil {
		return err
	}
	f, err := windows.UTF16PtrFromString(fixLongPath(from))
	if err != nil {
		return err
	}
	t, err := windows.UTF16PtrFromString(fixLongPath(to))
	if err != nil {
		return err
	}
	r, _, _ := duplicateEncryptionInfoFile.Call( //nolint:errcheck // the error code it returns tells
		uintptr(unsafe.Pointer(f)), uintptr(unsafe.Pointer(t)), windows.CREATE_NEW, uintptr(attrs),
		uintptr(unsafe.Pointer(sa)),
	)
	if r != 0 {
		return windows.Errno(r)
	}
	return nil
}

// decryptCreated returns h, open with GENERIC_READ and GENERIC_WRITE access and no sharing on the file just created at
// p with privateDACL, unless its directory encrypted it, as one that encrypts new files does, for the process's user
// alone, in which case it closes h, decrypts the file, as only one no one has open can be, and opens it again as h was,
// checked by checkPrivate.
func decryptCreated(h windows.Handle, p *uint16) (windows.Handle, error) {
	var d windows.ByHandleFileInformation
	err := windows.GetFileInformationByHandle(h, &d)
	if err == nil && d.FileAttributes&windows.FILE_ATTRIBUTE_ENCRYPTED == 0 {
		return h, nil
	}
	_ = windows.CloseHandle(h) //nolint:errcheck // nothing was written to it
	if err != nil {
		return windows.InvalidHandle, err
	}
	if err = decryptFile.Find(); err != nil {
		return windows.InvalidHandle, err
	}
	if r, _, callErr := decryptFile.Call(uintptr(unsafe.Pointer(p)), 0); r == 0 {
		return windows.InvalidHandle, callErr
	}
	if h, err = windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT, 0); err != nil {
		return windows.InvalidHandle, err
	}
	return checkPrivate(h)
}

// checkPrivate returns h, open on a file the process created with privateDACL, then closed and opened again by name,
// unless its volume keeps ACLs and the DACL of the file h is open on differs in its ACEs from privateDACL, as another
// user able to remove files from its directory may have put one of their own in its place meanwhile, in which case it
// closes h and fails. A file with only privateDACL's ACEs gives access to no one without its owner among their SIDs,
// which the process, having opened it, has. A volume without ACLs, whose files any user can open, has no DACL to check.
func checkPrivate(h windows.Handle) (windows.Handle, error) {
	var flags uint32
	err := windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, &flags, nil, 0)
	if err == nil && flags&windows.FILE_PERSISTENT_ACLS != 0 {
		var private bool
		if private, err = hasACEs(h, privateDACL); err == nil && !private {
			err = errors.New("replaced by another file")
		}
	}
	if err != nil {
		_ = windows.CloseHandle(h) //nolint:errcheck // nothing was written to it
		return windows.InvalidHandle, err
	}
	return h, nil
}

// hasACEs reports whether the DACL of the file h is open on has the ACEs of the DACL sddl gives, and no others.
func hasACEs(h windows.Handle, sddl string) (bool, error) {
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false, err
	}
	want, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return false, err
	}
	haveACL, _, err := sd.DACL()
	if err != nil {
		return false, err
	}
	wantACL, _, err := want.DACL()
	if err != nil {
		return false, err
	}
	// A NULL DACL, which gives everyone access.
	if haveACL == nil || haveACL.AceCount != wantACL.AceCount {
		return false, nil
	}
	for i := range uint32(wantACL.AceCount) {
		var have, wantACE *windows.ACCESS_ALLOWED_ACE
		if err = windows.GetAce(haveACL, i, &have); err != nil {
			return false, err
		}
		if err = windows.GetAce(wantACL, i, &wantACE); err != nil {
			return false, err
		}
		if !bytes.Equal(unsafe.Slice((*byte)(unsafe.Pointer(have)), have.Header.AceSize),
			unsafe.Slice((*byte)(unsafe.Pointer(wantACE)), wantACE.Header.AceSize)) {
			return false, nil
		}
	}
	return true, nil
}

// setCompressed compresses the file h is open on, with read and write access, or decompresses it, unless it is already
// as asked, as a new file is as its directory is, or is encrypted, which excludes compression.
func setCompressed(h windows.Handle, compressed bool) error {
	var d windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &d); err != nil {
		return err
	}
	if d.FileAttributes&windows.FILE_ATTRIBUTE_ENCRYPTED != 0 ||
		(d.FileAttributes&windows.FILE_ATTRIBUTE_COMPRESSED != 0) == compressed {
		return nil
	}
	var format uint16 // COMPRESSION_FORMAT_NONE
	if compressed {
		format = 1 // COMPRESSION_FORMAT_DEFAULT
	}
	var n uint32
	return windows.DeviceIoControl(h, windows.FSCTL_SET_COMPRESSION, (*byte)(unsafe.Pointer(&format)),
		uint32(unsafe.Sizeof(format)), nil, 0, &n, nil)
}

// newFileSecurity returns the owner and DACL that a new file in the directory dir, a path ending in a separator, or a
// drive or "" for a working directory, gets, from one it creates there and removes again.
func newFileSecurity(dir string) (*windows.SECURITY_DESCRIPTOR, error) {
	path := dir + "safe" + rand.Text()
	p, err := windows.UTF16PtrFromString(fixLongPath(path))
	if err != nil {
		return nil, &fs.PathError{Op: openOp, Path: path, Err: err}
	}
	h, err := windows.CreateFile(p, windows.READ_CONTROL|windows.DELETE, 0, nil, windows.CREATE_NEW,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_DELETE_ON_CLOSE, 0)
	if err != nil {
		return nil, &fs.PathError{Op: openOp, Path: path, Err: err}
	}
	defer windows.CloseHandle(h) //nolint:errcheck // which removes it, as nothing else can have it open
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return nil, &fs.PathError{Op: statOp, Path: path, Err: err}
	}
	return sd, nil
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

// rename is replaceFile, except that if to names an alternate data stream of a file, which a file can't be renamed
// onto, from must name another stream of the same file, which it renames to the one to names, ignoring private, as
// such a stream has its file's DACL. Windows can't rename a stream onto one that exists, so any stream to names is
// renamed aside first, then removed once from has taken its place, or renamed back if from can't.
func rename(from, to string, private bool) error {
	file, stream, found := cutStream(to)
	if !found || strings.EqualFold(stream, ":$DATA") {
		return replaceFile(from, to, private)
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
		return removeStream(file, aside)
	}
	return nil
}

// removeStream removes the alternate data stream of file named stream, leaving file read-only if it is, as os.Remove
// doesn't, clearing that to remove the stream of a read-only file.
func removeStream(file, stream string) error {
	p, err := windows.UTF16PtrFromString(fixLongPath(file))
	if err != nil {
		return &fs.PathError{Op: removeOp, Path: file, Err: err}
	}
	attrs, err := windows.GetFileAttributes(p)
	if err != nil {
		return &fs.PathError{Op: removeOp, Path: file, Err: err}
	}
	if err = os.Remove(file + ":" + stream); err != nil || attrs&windows.FILE_ATTRIBUTE_READONLY == 0 {
		return err
	}
	if err = windows.SetFileAttributes(p, attrs); err != nil {
		return &fs.PathError{Op: chmodOp, Path: file, Err: err}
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

// removeIfEmpty removes the file at path, even if it is read-only, if it is empty: not a directory or link, with no
// data in its default stream and no other stream. It is checked through a handle that keeps anyone else from writing to
// its default stream, and checked again once marked for deletion through it, which keeps anyone else from opening it,
// so nothing can be put in it between the check and its removal. A file that isn't empty, or that someone else has open
// for writing or without sharing deletion, is left in place, which isn't an error.
func removeIfEmpty(path string) (err error) {
	defer func() {
		if err != nil {
			err = &fs.PathError{Op: removeOp, Path: path, Err: err}
		}
	}()
	p, err := windows.UTF16PtrFromString(fixLongPath(path))
	if err != nil {
		return err
	}
	// FILE_WRITE_ATTRIBUTES lets removeByHandle remove a read-only file where setDispositionInfoEx fails, so it is
	// asked for too, as far as it is granted.
	const access = windows.DELETE | windows.FILE_READ_ATTRIBUTES | windows.SYNCHRONIZE
	var h windows.Handle
	for _, extra := range [...]uint32{windows.FILE_WRITE_ATTRIBUTES, 0} {
		h, err = windows.CreateFile(p, access|extra, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING,
			windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			break
		}
	}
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
	var attrs uint32
	if attrs, err = removeByHandle(h); err != nil {
		return err
	}
	if empty, err = isEmptyFile(h); err != nil || !empty {
		undoErr := setDeletePending(h, false)
		// Only if removeByHandle cleared the read-only attribute, which h may lack the access to set.
		if undoErr == nil && attrs != 0 {
			undoErr = setAttributes(h, attrs)
		}
		if undoErr != nil && err == nil {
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

// sameOwner reports false for both, as Windows gives an fs.FileInfo no owner or group, nor a setuid or setgid bit for
// them to matter to.
func sameOwner(_, _ fs.FileInfo) (owner, group bool) {
	return false, false
}

// limitGroup returns mode, as Windows gives a file no group permission bits.
func limitGroup(_ *os.File, _ fs.FileInfo, _, _, mode fs.FileMode) (fs.FileMode, error) {
	return mode, nil
}

// aclGroup returns 0o7 for both, as Windows gives a file no group.
func aclGroup(*os.File) (group, named fs.FileMode, err error) {
	return 0o7, 0o7, nil
}

// keptAttributes are the attributes of a file that copyStreamsAndAttributes gives another. The archive attribute isn't
// one, as NTFS sets it on a file that is renamed, as on a new one.
const keptAttributes = windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM |
	windows.FILE_ATTRIBUTE_NOT_CONTENT_INDEXED | windows.FILE_ATTRIBUTE_TEMPORARY

// keepMetadata gives the temporary file what storeLike and copyStreamsAndAttributes give it of the file it is to
// replace, if that exists and isn't a stream of a file, which is replaced within the file, and keeps what describes
// that file, or stream, in found, for keepMode, which gives the temporary file its mode. Of the rest of what describes
// it, replaceFile, renaming the temporary file onto it, gives it its DACL and owner.
func (f *SafeFile) keepMetadata() error {
	target := joinPath(f.dir.path, f.target)
	if _, _, isStream := cutStream(target); isStream {
		if fi, err := f.dir.Stat(f.target); err == nil {
			f.found = fi
		}
		return nil
	}
	h, err := openAsGranted(target, windows.FILE_READ_ATTRIBUTES, windows.FILE_READ_EA, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return &fs.PathError{Op: openOp, Path: target, Err: err}
	}
	file := os.NewFile(uintptr(h), target)
	defer file.Close() //nolint:errcheck // nothing was written, so there is nothing to lose
	fi, err := file.Stat()
	if err != nil {
		return err
	}
	// Before the streams are copied, as storeLike may replace the temporary file.
	if err = f.storeLike(target, fi); err != nil {
		return err
	}
	if err = copyStreamsAndAttributes(h, target, f.File); err != nil {
		return err
	}
	f.found = fi
	return nil
}

// storeLike gives the temporary file the compression and sparseness createTemp gives one for the file at target, which
// fi describes, as that may have been created or replaced since the temporary file was, and if either file is
// encrypted, replaces the temporary file with a copy of it that createTemp creates, encrypted as that file now is, if
// at all, for whoever can decrypt it now.
func (f *SafeFile) storeLike(target string, fi fs.FileInfo) (err error) {
	var attrs uint32
	if data, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok {
		attrs = data.FileAttributes
	}
	h := windows.Handle(f.Fd())
	var d windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &d); err != nil {
		return &fs.PathError{Op: statOp, Path: f.Name(), Err: err}
	}
	if (attrs|d.FileAttributes)&windows.FILE_ATTRIBUTE_ENCRYPTED == 0 {
		if _, err = compressLike(h, attrs); err != nil {
			return &fs.PathError{Op: chmodOp, Path: f.Name(), Err: err}
		}
		return nil
	}
	temp := filepath.Join(filepath.Dir(f.temp), "safe"+rand.Text())
	to, private, err := f.dir.createTemp(temp, target, 0o600, fi)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = to.Close()         //nolint:errcheck // no need to report this error, too
			_ = f.dir.Remove(temp) //nolint:errcheck // no need to report this error, too
		}
	}()
	// Sparse if the temporary file is, too, so that its holes are kept.
	if err = makeSparseLike(to, f.File); err != nil {
		return err
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err = copyData(to, f.File); err != nil {
		return err
	}
	if err = f.File.Close(); err != nil {
		return err
	}
	if err = f.dir.Remove(f.temp); err != nil {
		return err
	}
	f.File, f.temp, f.private = to, temp, private
	return nil
}

// findTarget is keepMetadata, for a file to replace created since keepMetadata found none, which the temporary file is
// then given what keepMetadata gives of it, as well as its mode.
func (f *SafeFile) findTarget() error {
	return errs.Wrap(f.keepMetadata())
}

// openAsGranted opens the file at path, shared with all, with flags and access, and extra too, if it is granted, as for
// FILE_READ_EA or FILE_WRITE_EA, which only a file with extended attributes needs.
func openAsGranted(path string, access, extra, flags uint32) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(fixLongPath(path))
	if err != nil {
		return 0, err
	}
	var h windows.Handle
	for _, extra = range [...]uint32{extra, 0} {
		if h, err = windows.CreateFile(p, access|extra,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
			windows.FILE_FLAG_BACKUP_SEMANTICS|flags, 0); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			break
		}
	}
	return h, err
}

// copyMetadata gives the file to what copyStreamsAndAttributes gives it of the file from, leaving its DACL and owner
// for renameCopy to give it, as they may not let the copy's times be set, nor the copy be renamed or removed by name.
func copyMetadata(from, to *os.File) error {
	return copyStreamsAndAttributes(windows.Handle(from.Fd()), from.Name(), to)
}

// copyStreamsAndAttributes gives the file to the alternate data streams and extended attributes of the file h is open
// on, at path, each unless the volume of either has none, and the attributes of it in keptAttributes. Either file may
// be a symlink, open as itself, whose own are copied.
func copyStreamsAndAttributes(h windows.Handle, path string, to *os.File) error {
	temp := to.Name()
	var flags, toFlags uint32
	if err := windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, &flags, nil, 0); err != nil {
		return &fs.PathError{Op: statOp, Path: path, Err: err}
	}
	if err := windows.GetVolumeInformationByHandle(windows.Handle(to.Fd()), nil, 0, nil, nil, &toFlags, nil,
		0); err != nil {
		return &fs.PathError{Op: statOp, Path: temp, Err: err}
	}
	tp, err := windows.UTF16PtrFromString(fixLongPath(temp))
	if err != nil {
		return &fs.PathError{Op: chmodOp, Path: temp, Err: err}
	}
	var readOnly uint32
	if flags&toFlags&windows.FILE_NAMED_STREAMS != 0 {
		// No stream of a read-only file can be created, so to is made writable until given its attributes below.
		var attrs uint32
		if attrs, err = windows.GetFileAttributes(tp); err != nil {
			return &fs.PathError{Op: chmodOp, Path: temp, Err: err}
		}
		if readOnly = attrs & windows.FILE_ATTRIBUTE_READONLY; readOnly != 0 {
			if err = windows.SetFileAttributes(tp, attrs&^readOnly); err != nil {
				return &fs.PathError{Op: chmodOp, Path: temp, Err: err}
			}
		}
		if err = copyStreams(h, path, temp); err != nil {
			return err
		}
	}
	if flags&toFlags&windows.FILE_SUPPORTS_EXTENDED_ATTRIBUTES != 0 {
		if err = copyEAs(h, path, to); err != nil {
			return err
		}
	}
	var d windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &d); err != nil {
		return &fs.PathError{Op: statOp, Path: path, Err: err}
	}
	attrs, err := windows.GetFileAttributes(tp)
	if err != nil {
		return &fs.PathError{Op: chmodOp, Path: temp, Err: err}
	}
	if kept := (attrs|readOnly)&^keptAttributes | d.FileAttributes&keptAttributes; kept != attrs {
		if err = windows.SetFileAttributes(tp, kept); err != nil {
			return &fs.PathError{Op: chmodOp, Path: temp, Err: err}
		}
	}
	return nil
}

// copyEAs gives the file to the extended attributes of the file h is open on, at path, which h needs FILE_READ_EA
// access to read if there are any.
func copyEAs(h windows.Handle, path string, to *os.File) error {
	// FILE_EA_INFORMATION, the size of the FILE_FULL_EA_INFORMATION entries NtQueryEaFile gives.
	var size uint32
	var iosb windows.IO_STATUS_BLOCK
	if err := windows.NtQueryInformationFile(h, &iosb, (*byte)(unsafe.Pointer(&size)), uint32(unsafe.Sizeof(size)),
		windows.FileEaInformation); err != nil {
		return &fs.PathError{Op: statOp, Path: path, Err: ntErrno(err)}
	}
	if size == 0 {
		return nil
	}
	// The entries, in uint32s to align them, as many as it takes to hold them all, should more be added meanwhile.
	buf := make([]uint32, (size+3)/4)
	for {
		err := windows.NtQueryEaFile(h, &iosb, (*byte)(unsafe.Pointer(&buf[0])), uint32(4*len(buf)), false, nil, 0,
			nil, true)
		if err == nil {
			break
		}
		if errors.Is(err, windows.STATUS_NO_EAS_ON_FILE) {
			return nil
		}
		if !errors.Is(err, windows.STATUS_BUFFER_OVERFLOW) && !errors.Is(err, windows.STATUS_BUFFER_TOO_SMALL) {
			return &fs.PathError{Op: statOp, Path: path, Err: ntErrno(err)}
		}
		buf = make([]uint32, 2*len(buf))
	}
	n := uint32(iosb.Information)
	if err := windows.NtSetEaFile(windows.Handle(to.Fd()), &iosb, (*byte)(unsafe.Pointer(&buf[0])), n); err != nil {
		return &fs.PathError{Op: chmodOp, Path: to.Name(), Err: ntErrno(err)}
	}
	return nil
}

// ntErrno returns err, if an NTSTATUS, as the Win32 error it stands for.
func ntErrno(err error) error {
	if status, ok := errors.AsType[windows.NTStatus](err); ok {
		return status.Errno()
	}
	return err
}

// copyStreams copies the alternate data streams of the file h is open on, at target, to the file temp.
func copyStreams(h windows.Handle, target, temp string) error {
	// FILE_STREAM_INFO entries, which hold 64-bit sizes, in uint64s to align them, as many as it takes to hold them all.
	buf := make([]uint64, 64)
	for {
		err := windows.GetFileInformationByHandleEx(h, windows.FileStreamInfo, (*byte)(unsafe.Pointer(&buf[0])),
			uint32(8*len(buf)))
		if err == nil {
			break
		}
		if errors.Is(err, windows.ERROR_HANDLE_EOF) {
			return nil // it has no streams at all
		}
		if !errors.Is(err, windows.ERROR_MORE_DATA) {
			return &fs.PathError{Op: statOp, Path: target, Err: err}
		}
		buf = make([]uint64, 2*len(buf))
	}
	b := unsafe.Slice((*byte)(unsafe.Pointer(&buf[0])), 8*len(buf))
	le := binary.LittleEndian
	for i := 0; ; {
		// After the offset of the next entry and the length of the name come the stream's sizes, then its name, such
		// as ":s:$DATA", or "::$DATA" for the file's default stream.
		size := int(le.Uint32(b[i+4:]))
		name := windows.UTF16ToString(unsafe.Slice((*uint16)(unsafe.Pointer(&b[i+24])), size/2))
		if name != "::$DATA" && len(name) > len(":$DATA") &&
			strings.EqualFold(name[len(name)-len(":$DATA"):], ":$DATA") {
			if err := copyStream(h, target, name, temp+name); err != nil {
				return err
			}
		}
		next := int(le.Uint32(b[i:]))
		if next == 0 {
			return nil
		}
		i += next
	}
}

// copyStream copies the stream name, such as ":s:$DATA", of the file h is open on, at path, to a new file to, syncing
// it. It opens the stream through h, as path with name added may lead elsewhere: from a path such as "a", to a drive,
// or from one ending in a dot or space, which Win32 strips only from the end of a path, to another file.
func copyStream(h windows.Handle, path, name, to string) (err error) {
	s, err := openStream(h, name)
	if err != nil {
		return &fs.PathError{Op: openOp, Path: path + name, Err: err}
	}
	f := os.NewFile(uintptr(s), path+name)
	defer f.Close() //nolint:errcheck // nothing was written, so there is nothing to lose
	p, err := windows.UTF16PtrFromString(fixLongPath(to))
	if err != nil {
		return &fs.PathError{Op: openOp, Path: to, Err: err}
	}
	// As os.OpenFile creates it with O_EXCL, but without reparse processing, so that if to is a stream of a symlink, it
	// is the symlink's own.
	th, err := windows.CreateFile(p, windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil,
		windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return &fs.PathError{Op: openOp, Path: to, Err: err}
	}
	t := os.NewFile(uintptr(th), to)
	defer func() {
		if closeErr := t.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}()
	if _, err = io.Copy(t, f); err != nil {
		return err
	}
	return t.Sync()
}

// openStream opens the stream name, such as ":s:$DATA", of the file h is open on, for reading, as os.Open does, but
// without reparse processing, so that if h is open on a symlink itself, the stream is the symlink's own.
func openStream(h windows.Handle, name string) (windows.Handle, error) {
	n, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return 0, err
	}
	// Relative to a file, rather than a directory, a name picks a stream of it.
	oa := windows.OBJECT_ATTRIBUTES{RootDirectory: h, ObjectName: n, Attributes: windows.OBJ_CASE_INSENSITIVE}
	oa.Length = uint32(unsafe.Sizeof(oa))
	var s windows.Handle
	var iosb windows.IO_STATUS_BLOCK
	if err = windows.NtCreateFile(&s, windows.GENERIC_READ|windows.SYNCHRONIZE, &oa, &iosb, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, windows.FILE_OPEN,
		windows.FILE_NON_DIRECTORY_FILE|windows.FILE_SYNCHRONOUS_IO_NONALERT|windows.FILE_OPEN_REPARSE_POINT, 0,
		0); err != nil {
		if status, ok := errors.AsType[windows.NTStatus](err); ok {
			err = status.Errno()
		}
		return 0, err
	}
	return s, nil
}

// replaceFile is os.Rename, except that if to is a file on a volume with ACLs, from is first given its DACL as it is,
// inherited ACEs and all, and its owner, unless Windows doesn't let from be given that owner, or if to doesn't exist
// and private, as from has a DACL giving only its owner access, the owner and DACL a new file there gets, either as
// renameWithSecurity gives them.
func replaceFile(from, to string, private bool) error {
	sd, err := securityOf(to)
	switch {
	case err == nil:
	case !errors.Is(err, fs.ErrNotExist):
		return err
	case private:
		if sd, err = newFileSecurity(to[:strings.LastIndexByte(to, '\\')+1]); err != nil {
			return err
		}
	}
	if sd == nil {
		return os.Rename(from, to)
	}
	return renameWithSecurity(from, to, sd)
}

// securityOf returns the owner and DACL of the file at path, or nil if its volume has no ACLs. The file isn't left
// open, as a rename onto it would then fail.
func securityOf(path string) (*windows.SECURITY_DESCRIPTOR, error) {
	p, err := windows.UTF16PtrFromString(fixLongPath(path))
	if err != nil {
		return nil, &fs.PathError{Op: openOp, Path: path, Err: err}
	}
	h, err := windows.CreateFile(p, windows.READ_CONTROL,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, &fs.PathError{Op: openOp, Path: path, Err: err}
	}
	defer windows.CloseHandle(h) //nolint:errcheck // nothing was written, so there is nothing to lose
	var flags uint32
	var sd *windows.SECURITY_DESCRIPTOR
	if err = windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, &flags, nil, 0); err == nil &&
		flags&windows.FILE_PERSISTENT_ACLS != 0 {
		sd, err = windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT,
			windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	}
	if err != nil {
		return nil, &fs.PathError{Op: statOp, Path: path, Err: err}
	}
	return sd, nil
}

// renameWithSecurity renames from to to, replacing any file there, giving from first, if its volume has ACLs, the DACL
// in sd as it is, and the owner in sd, unless Windows doesn't let from be given that owner. As that DACL may not let
// from be renamed or removed, from is renamed through a handle opened before it is given the DACL, and removed through
// it if giving it the DACL or renaming it fails.
func renameWithSecurity(from, to string, sd *windows.SECURITY_DESCRIPTOR) (err error) {
	p, err := windows.UTF16PtrFromString(fixLongPath(from))
	if err != nil {
		return &fs.PathError{Op: openOp, Path: from, Err: err}
	}
	// WRITE_OWNER lets from be given the owner, and attrAccess lets removeByHandle remove it even if it is read-only, so
	// they are asked for too, as far as they are granted.
	const access = windows.DELETE | windows.WRITE_DAC
	const attrAccess = windows.FILE_READ_ATTRIBUTES | windows.FILE_WRITE_ATTRIBUTES
	share := uint32(windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE)
	var h windows.Handle
	var extra uint32
	for _, extra = range [...]uint32{windows.WRITE_OWNER | attrAccess, attrAccess, windows.WRITE_OWNER, 0} {
		if h, err = windows.CreateFile(p, access|extra, share, nil, windows.OPEN_EXISTING,
			windows.FILE_FLAG_OPEN_REPARSE_POINT, 0); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			break
		}
	}
	if err != nil {
		return &fs.PathError{Op: openOp, Path: from, Err: err}
	}
	canOwn := extra&windows.WRITE_OWNER != 0
	defer windows.CloseHandle(h) //nolint:errcheck // the rename is done, or has failed, by now
	defer func() {
		if err != nil {
			_, _ = removeByHandle(h) //nolint:errcheck // no need to report this error, too
		}
	}()
	var flags uint32
	if err = windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, &flags, nil, 0); err != nil {
		return &fs.PathError{Op: statOp, Path: from, Err: err}
	}
	if flags&windows.FILE_PERSISTENT_ACLS != 0 {
		if err = keepSecurity(h, sd, canOwn); err != nil {
			return &fs.PathError{Op: chmodOp, Path: from, Err: err}
		}
	}
	if err = renameByHandle(h, to); err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}

// renameCopy renames tmp onto name in the directory, giving tmp first, as renameWithSecurity does, the DACL and owner
// of the file or symlink like, which tmp is a copy of, or if like's volume has no ACLs but tmp's has, those a new file
// in the directory gets, in place of the DACL tmp has, which for a file createTemp made gives only its owner access.
func (d dirHandle) renameCopy(tmp, name, like string) error {
	from := joinPath(d.path, tmp)
	sd, err := securityOf(like)
	if err == nil && sd == nil {
		if sd, err = securityOf(from); err == nil && sd != nil {
			sd, err = newFileSecurity(d.path)
		}
	}
	if err != nil {
		return err
	}
	if sd == nil {
		return d.Rename(tmp, name)
	}
	return renameWithSecurity(from, joinPath(d.path, name), sd)
}

// keepSecurity gives the file h is open on, with WRITE_DAC access, the DACL in sd as it is, and if canOwn, as h also
// has WRITE_OWNER access, the owner in sd, unless Windows doesn't let the file be given that owner.
func keepSecurity(h windows.Handle, sd *windows.SECURITY_DESCRIPTOR, canOwn bool) error {
	control, _, err := sd.Control()
	if err != nil {
		return err
	}
	// Windows sets the DACL as given, but clears SE_DACL_AUTO_INHERITED, which marks it as taking part in inheritance,
	// unless asked with SE_DACL_AUTO_INHERIT_REQ to set it.
	if control&windows.SE_DACL_AUTO_INHERITED != 0 {
		if err = sd.SetControl(windows.SE_DACL_AUTO_INHERIT_REQ, windows.SE_DACL_AUTO_INHERIT_REQ); err != nil {
			return err
		}
	}
	if err = windows.SetKernelObjectSecurity(h, windows.DACL_SECURITY_INFORMATION, sd); err != nil || !canOwn {
		return err
	}
	// Only one with the privilege to restore files may make just any account the owner.
	if err = windows.SetKernelObjectSecurity(h, windows.OWNER_SECURITY_INFORMATION, sd); err != nil &&
		!errors.Is(err, windows.ERROR_INVALID_OWNER) {
		return err
	}
	return nil
}

// renameByHandle renames the file h is open on, with DELETE access, to path, replacing any file there.
func renameByHandle(h windows.Handle, path string) error {
	name, err := windows.UTF16FromString(fixLongPath(path))
	if err != nil {
		return err
	}
	name = name[:len(name)-1] // without its NUL
	// FILE_RENAME_INFO, which ends in the name, in uint64s, since Windows rejects a buffer that isn't aligned.
	type renameInfo struct {
		flags  uint32
		root   windows.Handle
		length uint32
		name   [1]uint16
	}
	size := unsafe.Sizeof(renameInfo{}) + 2*uintptr(len(name))
	buf := make([]uint64, (size+7)/8)
	info := (*renameInfo)(unsafe.Pointer(&buf[0]))
	info.flags = 1 // ReplaceIfExists
	info.length = uint32(2 * len(name))
	copy(unsafe.Slice(&info.name[0], len(name)), name)
	return windows.SetFileInformationByHandle(h, windows.FileRenameInfo, (*byte)(unsafe.Pointer(info)), uint32(size))
}

// removeByHandle marks the file h is open on, with DELETE access, to be deleted once all its handles are closed, even
// if it is read-only, which, where setDispositionInfoEx fails, needs h to have FILE_READ_ATTRIBUTES and
// FILE_WRITE_ATTRIBUTES access too, to clear that attribute first. If it does, it returns the attributes the file had,
// to restore should the file be unmarked, or else 0.
func removeByHandle(h windows.Handle) (attrs uint32, err error) {
	const flags = windows.FILE_DISPOSITION_DELETE | windows.FILE_DISPOSITION_IGNORE_READONLY_ATTRIBUTE
	if setDispositionInfoEx(h, flags) == nil {
		return 0, nil
	}
	// FILE_DISPOSITION_INFO can't mark a read-only file, so that attribute is cleared first, then restored if the file
	// still can't be marked.
	var d windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &d) != nil || d.FileAttributes&windows.FILE_ATTRIBUTE_READONLY == 0 {
		return 0, setDeletePending(h, true)
	}
	if err = setAttributes(h, d.FileAttributes&^windows.FILE_ATTRIBUTE_READONLY); err != nil {
		return 0, err
	}
	if err = setDeletePending(h, true); err != nil {
		_ = setAttributes(h, d.FileAttributes) //nolint:errcheck // best-effort restore; err is what matters
		return 0, err
	}
	return d.FileAttributes, nil
}

// setAttributes gives the file h is open on, with FILE_WRITE_ATTRIBUTES access, the attributes attrs.
func setAttributes(h windows.Handle, attrs uint32) error {
	// FILE_BASIC_INFO, whose times, left 0, are left as they are, as are its attributes if 0.
	var info struct {
		times      [4]int64
		attributes uint32
		_          uint32
	}
	info.attributes = attrs
	if attrs == 0 {
		info.attributes = windows.FILE_ATTRIBUTE_NORMAL
	}
	return windows.SetFileInformationByHandle(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)))
}

// setDispositionInfoEx gives the file h is open on FILE_DISPOSITION_INFO_EX, its flags, which Windows before 10 1809
// doesn't take, nor do some file systems. It is a variable so that tests can have it fail as they do.
var setDispositionInfoEx = func(h windows.Handle, flags uint32) error {
	return windows.SetFileInformationByHandle(h, windows.FileDispositionInfoEx, (*byte)(unsafe.Pointer(&flags)),
		uint32(unsafe.Sizeof(flags)))
}

// setDeletePending marks the file h is open on to be deleted once all its handles are closed, which keeps it from being
// opened until then, or unmarks it.
func setDeletePending(h windows.Handle, pending bool) error {
	// FILE_DISPOSITION_INFO, a BOOLEAN.
	return windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, (*byte)(unsafe.Pointer(&pending)), 1)
}

// nextData returns where the first range of the file f at or after off and before size that may hold data, as
// FSCTL_QUERY_ALLOCATED_RANGES finds it, starts and ends, or size for both if there is none, or off and size if f's
// file system can't tell, leaving f's offset where it is.
func nextData(f *os.File, off, size int64) (start, end int64, err error) {
	// FILE_ALLOCATED_RANGE_BUFFERs: an offset and a length.
	query := [2]int64{off, size - off}
	var found [2]int64
	var n uint32
	err = windows.DeviceIoControl(windows.Handle(f.Fd()), windows.FSCTL_QUERY_ALLOCATED_RANGES,
		(*byte)(unsafe.Pointer(&query[0])), uint32(unsafe.Sizeof(query)), (*byte)(unsafe.Pointer(&found[0])),
		uint32(unsafe.Sizeof(found)), &n, nil)
	switch {
	case (err == nil || errors.Is(err, windows.ERROR_MORE_DATA)) && n >= uint32(unsafe.Sizeof(found)):
		return max(found[0], off), min(found[0]+found[1], size), nil
	case err == nil:
		return size, size, nil
	case errors.Is(err, windows.ERROR_INVALID_FUNCTION) || errors.Is(err, windows.ERROR_NOT_SUPPORTED):
		return off, size, nil
	default:
		return 0, 0, &fs.PathError{Op: "read", Path: f.Name(), Err: err}
	}
}

// makeSparseLike makes the file to, open for writing, sparse if the file from is, unless to's volume can't make it so,
// so that copyData can leave holes in it.
func makeSparseLike(to, from *os.File) error {
	var d windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(from.Fd()), &d); err != nil {
		return &fs.PathError{Op: statOp, Path: from.Name(), Err: err}
	}
	if d.FileAttributes&windows.FILE_ATTRIBUTE_SPARSE_FILE == 0 {
		return nil
	}
	h := windows.Handle(to.Fd())
	var flags uint32
	if err := windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, &flags, nil, 0); err != nil {
		return &fs.PathError{Op: statOp, Path: to.Name(), Err: err}
	}
	if flags&windows.FILE_SUPPORTS_SPARSE_FILES == 0 {
		return nil
	}
	var n uint32
	if err := windows.DeviceIoControl(h, windows.FSCTL_SET_SPARSE, nil, 0, nil, 0, &n, nil); err != nil {
		return &fs.PathError{Op: chmodOp, Path: to.Name(), Err: err}
	}
	return nil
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
			// volumeName itself, as the name after the directory may be GLOBALROOT, leading on as an NT path.
			if v := volumeName(prefix[1] + nt[len(prefix[0]):]); len(v) > len(prefix[1]) {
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

// maxLinks is the number of symlinks and junctions after which walkPath fails, more than any Windows is taken to follow
// in a path. It ends a walk that tooManyLinks doesn't: one with visit, or one whose links change after it is asked.
const maxLinks = 255

// tooManyLinks reports whether Windows fails to open path, absolute and in the \\?\ form, for having more reparse
// points than it follows. Only Windows can tell, as it counts more than the symlinks and junctions themselves, such as
// one more for each absolute target, and its versions differ in how many they follow.
func tooManyLinks(path string) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	h, err := windows.CreateFile(p, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err == nil {
		windows.CloseHandle(h) //nolint:errcheck // nothing was written, so there is nothing to lose
		return false
	}
	return errors.Is(err, windows.ERROR_CANT_RESOLVE_FILENAME)
}

// isTooLong returns false, as Windows looks up even a relative path by its absolute path, as walkPath does.
func isTooLong(string, error) bool {
	return false
}

// readLink returns the target of the symlink or junction at path, which fi describes, as Windows follows it, and
// whether it is a junction, or false for isLink if it is neither, or is a junction on a remote volume, which its server
// follows rather than Windows here, so walkPath takes it as a directory. It fails for a symlink Windows won't follow,
// as its symlink evaluation policy disables links of its kind, such as one on a remote volume to a local target.
// Windows splits a target into names at each `\` alone, and fails to look up a name with a "/". A relative target has
// its empty, "." and ".." elements removed lexically, keeping any trailing separator, and fails if it is empty or has a
// "/" in a name left in it; with a leading separator, it starts at the root of path's volume and is returned as an
// absolute target. An absolute target, stored as an NT path, fails if it has an empty element other than a trailing
// one, a "." or ".." element, or a "/". It is returned in the \\?\ form, which Win32 passes on unchanged, with \\?\
// standing for \??\ and \\?\GLOBALROOT for the NT root.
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
	if junction {
		var remote bool
		if remote, err = isRemote(path); err != nil {
			return "", false, false, &fs.PathError{Op: readlinkOp, Path: path, Err: err}
		}
		if remote {
			return "", false, true, nil
		}
	} else if err = checkSymlinkClass(path); err != nil {
		return "", false, false, &fs.PathError{Op: openOp, Path: path, Err: err}
	}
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

// isRemote reports whether path is on a remote volume, whose server follows any junction in a path on it.
func isRemote(path string) (bool, error) {
	p, err := windows.UTF16PtrFromString(fixLongPath(path))
	if err != nil {
		return false, err
	}
	h, err := windows.CreateFile(p, 0, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(h) //nolint:errcheck // nothing was written, so there is nothing to lose
	// FILE_FS_DEVICE_INFORMATION: the device type, then its characteristics.
	var info struct {
		deviceType      uint32
		characteristics uint32
	}
	var iosb windows.IO_STATUS_BLOCK
	r, _, _ := ntQueryVolumeInformationFile.Call( //nolint:errcheck // the NTSTATUS it returns tells
		uintptr(h), uintptr(unsafe.Pointer(&iosb)), uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info),
		fileFsDeviceInformation,
	)
	if status := windows.NTStatus(r); status != windows.STATUS_SUCCESS {
		return false, status.Errno()
	}
	return info.characteristics&fileRemoteDevice != 0, nil
}

const (
	fileFsDeviceInformation = 4    // FileFsDeviceInformation
	fileRemoteDevice        = 0x10 // FILE_REMOTE_DEVICE
)

// ntQueryVolumeInformationFile returns information about the volume a handle is open on.
var ntQueryVolumeInformationFile = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQueryVolumeInformationFile")

// checkSymlinkClass returns ERROR_SYMLINK_CLASS_DISABLED if Windows won't follow the symlink at path, as its symlink
// evaluation policy disables links of its kind, such as one on a remote volume to a local target, which it checks only
// in following the link.
func checkSymlinkClass(path string) error {
	p, err := windows.UTF16PtrFromString(fixLongPath(path))
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err == nil {
		windows.CloseHandle(h) //nolint:errcheck // nothing was written, so there is nothing to lose
		return nil
	}
	if errors.Is(err, windows.ERROR_SYMLINK_CLASS_DISABLED) {
		return err
	}
	// Any other failure, such as of a target that doesn't exist, is for walkPath to find as it follows the link.
	return nil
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
