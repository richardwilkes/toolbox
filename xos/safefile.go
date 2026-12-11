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
	"bufio"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/richardwilkes/toolbox/v2/errs"
)

// openOp is the Op of an *fs.PathError from opening a file, as os gives it.
const openOp = "open"

// SafeFile provides safe overwriting of files. Data is written to a temporary file in the same directory, which is
// renamed to the target name when Commit is called. If Close is called without Commit, or Commit fails, the original
// file is left untouched.
type SafeFile struct {
	*os.File
	commitErr error
	// What describes the file target names, if keepMetadata found it, and groupACL and namedACL hold what aclGroup gives
	// of it, on Linux and macOS.
	found     os.FileInfo
	dir       dirHandle // the directory that target and temp are named in
	name      string
	target    string
	temp      string
	created   string // the file temp is a stream of, if created for it, to remove if not committed and empty
	groupACL  os.FileMode
	namedACL  os.FileMode
	committed bool
	closed    bool
	private   bool // whether temp was created with a DACL giving only its owner access, which Commit replaces
}

// WriteSafeFile is WriteSafeFileWithMode with a mode of 0666, the mode os.Create uses.
func WriteSafeFile(filename string, writer func(io.Writer) error) error {
	return WriteSafeFileWithMode(filename, 0o666, writer)
}

// WriteSafeFileWithMode creates a SafeFile via CreateSafeFileWithMode, calls 'writer' to write data into it, then
// commits it.
func WriteSafeFileWithMode(filename string, mode os.FileMode, writer func(io.Writer) error) (err error) {
	var f *SafeFile
	if f, err = CreateSafeFileWithMode(filename, mode); err != nil {
		return err
	}
	w := bufio.NewWriterSize(f, 1<<16)
	defer func() {
		if closeErr := f.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}()
	if err = writer(w); err != nil {
		return err
	}
	if err = w.Flush(); err != nil {
		return err
	}
	if err = f.Commit(); err != nil { //nolint:revive // Can't return directly here so defer will work correctly
		return err
	}
	return nil
}

// CreateSafeFile is CreateSafeFileWithMode with a mode of 0666, the mode os.Create uses.
func CreateSafeFile(filename string) (*SafeFile, error) {
	return CreateSafeFileWithMode(filename, 0o666)
}

// CreateSafeFileWithMode creates a temporary file in the same directory as filename, which Commit will rename to
// filename. If filename is a symbolic link, the file it points to is used in its place, so the link itself is
// preserved; an error is returned if the links form a loop. If the file does not exist, it is created with the given
// mode (before umask); an existing file keeps the mode it has. Returns os.ErrInvalid if filename is empty, ends in a
// path separator, or has "." or ".." as its final element, an error wrapping it if filename leads to a special file,
// such as a device or FIFO, which Commit would replace with a regular file rather than write to, and one wrapping
// syscall.EISDIR if filename leads to a directory, which Commit could not replace.
//
// On Linux and macOS, an existing file also keeps its owner and group, its extended attributes, which on Linux include
// its POSIX ACL, though not security.capability, security.evm or security.ima, which grant privileges to or vouch for
// its old content, and on macOS its ACL. Of these, any the OS doesn't let the temporary file be given is left off it,
// and Commit fails, leaving the file as it was, if it can't read them. If the temporary file can't be given the file's
// group, its group is given no permission that others lack, nor others any that the file's group lacks, and if it
// can't be given the file's POSIX ACL, its group is given none that the ACL's entry for the file's group or one of its
// entries for a named user lacks, nor others any that one of its entries for a named user or group lacks, as its mask
// limits them.
//
// On Windows, an existing file also keeps its DACL as it is, inherited ACEs included, its owner, unless Windows doesn't
// let the temporary file be given that owner, its hidden, system, not-content-indexed and temporary attributes, its
// alternate data streams and extended attributes, and its encryption, for whoever can decrypt it, or compression, and
// its sparseness, which the temporary file has from the start, or if the file is created or replaced before Commit, is
// given by Commit; Commit fails, leaving the file as it was, if it can't read these or give the temporary file any but
// the owner. Until Commit, the temporary file is shared with no one for reading or writing, and if the file exists, has
// a DACL that gives only its owner access; if the file no longer exists by then, Commit gives it the DACL a new file
// there gets instead. If filename picks an alternate data stream of a file, such as "file.txt:s", the temporary file is
// a new stream of that file instead; if that file doesn't exist, it is created with the given mode, and removed again
// if not committed, unless anything has been put in it by then. As Windows can't rename a stream onto one that exists,
// Commit renames any stream filename picks aside first, so for a moment, neither is in place.
func CreateSafeFileWithMode(filename string, mode os.FileMode) (_ *SafeFile, err error) {
	if filename == "" || os.IsPathSeparator(filename[len(filename)-1]) {
		return nil, os.ErrInvalid
	}
	if base := filepath.Base(filename); base == "." || base == ".." {
		return nil, os.ErrInvalid
	}
	dir, target, err := openTarget(filename)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = dir.Close() //nolint:errcheck // no need to report this error, too
		}
	}()
	temp := filepath.Join(filepath.Dir(target), "safe"+rand.Text())
	var created *os.File
	if file, stream, found := cutStream(target); found {
		if strings.EqualFold(stream, ":$DATA") {
			// The file's default stream is the file itself.
			target = file
		} else {
			// A file can't be renamed onto a stream of another, so the temporary file is a new stream of the same file.
			// That would create the file if it doesn't exist, without telling whether it did, so it is created first
			// with O_EXCL, which tells, as only a file created here may be removed. It is created writable, as no
			// stream of a read-only file can be created, and kept open until the stream exists, which keeps it from
			// being replaced.
			temp = file + ":safe" + rand.Text()
			if created, err = dir.OpenFile(file, os.O_RDONLY|os.O_CREATE|os.O_EXCL, 0o600); err != nil &&
				!errors.Is(err, os.ErrExist) {
				return nil, err
			}
		}
	}
	// A new file gets the requested mode. Commit gives the temporary file an existing file's mode, so until then it is
	// 0600, keeping the data private, except on Windows, where a mode sets only the read-only attribute, and createTemp
	// keeps the data private instead.
	perm := os.FileMode(0o600)
	var f *os.File
	var fi os.FileInfo
	var isDir, private bool
	_, _, isStream := cutStream(target)
	if fi, err = dir.Lstat(target); err == nil && !isStream {
		// A junction is a directory, though Lstat doesn't report it as one. A stream of a directory is not.
		if isDir, err = isJunction(joinPath(dir.path, target), fi); err != nil {
			return nil, err
		}
		isDir = isDir || fi.IsDir()
	}
	switch {
	case err == nil && fi.Mode()&(os.ModeDevice|os.ModeNamedPipe|os.ModeSocket) != 0:
		// Renaming over a special file would replace it, rather than write to it as os.WriteFile does.
		err = errs.NewWithCausef(os.ErrInvalid, "cannot replace special file %s", filename)
	case isDir:
		// Renaming over a directory would fail, but only once everything had been written.
		err = &fs.PathError{Op: openOp, Path: filename, Err: syscall.EISDIR}
	default:
		var replaced os.FileInfo
		if err == nil {
			replaced = fi
		} else if errors.Is(err, os.ErrNotExist) {
			perm = mode
		}
		var pathErr *fs.PathError
		f, private, err = dir.createTemp(temp, joinPath(dir.path, target), perm, replaced)
		if errors.As(err, &pathErr) {
			// Named as the file asked for, as by os.WriteFile, rather than by the temporary file's random name.
			err = &fs.PathError{Op: pathErr.Op, Path: filename, Err: pathErr.Err}
		}
	}
	if created != nil {
		if err == nil {
			// Creating a stream of a file that exists ignores perm, so the file created above gets it here.
			err = f.Chmod(perm)
		}
		if closeErr := created.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
		if err != nil {
			if f != nil {
				_ = f.Close()        //nolint:errcheck // no need to report this error, too
				_ = dir.Remove(temp) //nolint:errcheck // no need to report this error, too
			}
			_ = removeIfEmpty(created.Name()) //nolint:errcheck // no need to report this error, too
			return nil, err
		}
	}
	if err != nil {
		return nil, err
	}
	sf := &SafeFile{
		File:    f,
		dir:     dir,
		name:    filename,
		target:  target,
		temp:    temp,
		private: private,
	}
	if created != nil {
		sf.created = created.Name()
	}
	return sf, nil
}

// OriginalName returns the original filename passed into CreateSafeFile() or CreateSafeFileWithMode().
func (f *SafeFile) OriginalName() string {
	return f.name
}

// Commit renames the temporary file over the original file. If already called, it does nothing but return that call's
// result again; it returns os.ErrInvalid if Close was called first. Close may still be called afterward, but does
// nothing.
func (f *SafeFile) Commit() error {
	return f.commit(func() error {
		if _, err := f.keepMode(); err != nil {
			return err
		}
		// Sync before the rename so a crash right after it cannot leave a correctly-named but empty or partial file.
		return errs.Wrap(f.Sync())
	})
}

// commit is Commit, calling prepare to ready the temporary file to be renamed.
func (f *SafeFile) commit(prepare func() error) (err error) {
	if f.committed {
		return f.commitErr
	}
	if f.closed {
		return os.ErrInvalid
	}
	f.committed = true
	f.closed = true
	defer func() {
		if err != nil {
			f.commitErr = err
			_ = f.File.Close()       //nolint:errcheck // may already be closed; no need to report this error, too
			_ = f.dir.Remove(f.temp) //nolint:errcheck // no need to report this error, too
			if f.created != "" {
				_ = removeIfEmpty(f.created) //nolint:errcheck // no need to report this error, too
			}
		}
		_ = f.dir.Close() //nolint:errcheck // the rename is done, or has failed, by now
	}()
	if err = f.keepMetadata(); err != nil {
		return errs.Wrap(err)
	}
	if err = prepare(); err != nil {
		return err
	}
	if err = f.File.Close(); err != nil {
		return errs.Wrap(err)
	}
	if err = f.dir.replace(f.temp, f.target, f.private); err != nil {
		return errs.Wrap(err)
	}
	return nil
}

// keepMode gives the temporary file the permission bits of the file it is to replace, as found describes it, or if
// that is nil, as findTarget finds it, if there is one, which it was not created with, less those limitGroup clears,
// and reports whether it does.
func (f *SafeFile) keepMode() (bool, error) {
	if f.found == nil {
		if err := f.findTarget(); err != nil || f.found == nil {
			return false, err
		}
	}
	// Limited before it is set, so that the temporary file's group never has access only the file's group had.
	mode, err := limitGroup(f.File, f.found, f.groupACL, f.namedACL, f.found.Mode().Perm())
	if err != nil {
		return true, errs.Wrap(err)
	}
	return true, f.chmod(mode)
}

// chmod changes the mode of the temporary file. This is best-effort, since some filesystems (e.g. certain SMB/CIFS
// mounts) don't support chmod.
func (f *SafeFile) chmod(mode os.FileMode) error {
	if err := f.Chmod(mode); err != nil && !errors.Is(err, syscall.ENOTSUP) && !errors.Is(err, syscall.EOPNOTSUPP) {
		return errs.Wrap(err)
	}
	return nil
}

// Close closes and removes the temporary file. It does nothing if Commit was already called, and returns os.ErrInvalid
// if Close was already called.
func (f *SafeFile) Close() error {
	if f.committed {
		return nil
	}
	if f.closed {
		return os.ErrInvalid
	}
	f.closed = true
	err := f.File.Close()
	if removeErr := f.dir.Remove(f.temp); removeErr != nil && err == nil {
		err = removeErr
	}
	if f.created != "" {
		if removeErr := removeIfEmpty(f.created); removeErr != nil && err == nil {
			err = removeErr
		}
	}
	if closeErr := f.dir.Close(); closeErr != nil && err == nil {
		err = closeErr
	}
	return err
}
