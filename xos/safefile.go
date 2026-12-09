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
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/richardwilkes/toolbox/v2/errs"
)

// SafeFile provides safe overwriting of files. Data is written to a temporary file in the same directory, which is
// renamed to the target name when Commit is called. If Close is called without Commit, or Commit fails, the original
// file is left untouched.
type SafeFile struct {
	*os.File
	commitErr error
	name      string
	target    string
	created   string // the file the temporary file is a stream of, if created for it, to remove if not committed and empty
	committed bool
	closed    bool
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
// filename. If filename is a symbolic link, the file it points to is used in its place, so the link itself is preserved;
// an error is returned if the links form a loop. If the file does not exist, it is created with the given mode (before
// umask); an existing file keeps the mode it has. Returns os.ErrInvalid if filename is empty, ends in a path separator,
// or has "." or ".." as its final element.
//
// On Windows, if filename picks an alternate data stream of a file, such as "file.txt:s", the temporary file is a new
// stream of that file instead; if that file doesn't exist, it is created with the given mode, and removed again if not
// committed, unless anything has been put in it by then. As Windows can't rename a stream onto one that exists, Commit
// renames any stream filename picks aside first, so for a moment, neither is in place.
func CreateSafeFileWithMode(filename string, mode os.FileMode) (*SafeFile, error) {
	if filename == "" || os.IsPathSeparator(filename[len(filename)-1]) {
		return nil, os.ErrInvalid
	}
	if base := filepath.Base(filename); base == "." || base == ".." {
		return nil, os.ErrInvalid
	}
	// Unlike filepath.Clean and filepath.EvalSymlinks, walkPath applies ".." elements after symlinks as the OS does and
	// resolves a dangling symlink to the file it would create.
	target, _, err := walkPath(filename, false, nil)
	if err != nil {
		return nil, err
	}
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
			if created, err = os.OpenFile(file, os.O_RDONLY|os.O_CREATE|os.O_EXCL, 0o600); err != nil &&
				!errors.Is(err, os.ErrExist) {
				return nil, err
			}
		}
	}
	// A new file gets the requested mode. Commit copies an existing file's mode, so until then the data is kept
	// private.
	perm := os.FileMode(0o600)
	if _, err = os.Lstat(target); errors.Is(err, os.ErrNotExist) {
		perm = mode
	}
	f, err := os.OpenFile(temp, os.O_RDWR|os.O_CREATE|os.O_EXCL, perm)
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
				_ = f.Close()       //nolint:errcheck // no need to report this error, too
				_ = os.Remove(temp) //nolint:errcheck // no need to report this error, too
			}
			_ = removeIfEmpty(created.Name()) //nolint:errcheck // no need to report this error, too
			return nil, err
		}
	}
	if err != nil {
		return nil, err
	}
	sf := &SafeFile{
		File:   f,
		name:   filename,
		target: target,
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
func (f *SafeFile) Commit() (err error) {
	if f.committed {
		return f.commitErr
	}
	if f.closed {
		return os.ErrInvalid
	}
	f.committed = true
	f.closed = true
	name := f.Name()
	defer func() {
		if err != nil {
			f.commitErr = err
			_ = f.File.Close()  //nolint:errcheck // may already be closed; no need to report this error, too
			_ = os.Remove(name) //nolint:errcheck // no need to report this error, too
			if f.created != "" {
				_ = removeIfEmpty(f.created) //nolint:errcheck // no need to report this error, too
			}
		}
	}()
	// Preserve an existing file's permission bits, which the temporary file was not created with. This is best-effort,
	// since some filesystems (e.g. certain SMB/CIFS mounts) don't support chmod.
	var fi os.FileInfo
	if fi, err = os.Stat(f.target); err == nil {
		if err = f.Chmod(fi.Mode().Perm()); err != nil && !errors.Is(err, syscall.ENOTSUP) &&
			!errors.Is(err, syscall.EOPNOTSUPP) {
			return errs.Wrap(err)
		}
	}
	// Sync before the rename so a crash right after it cannot leave a correctly-named but empty or partial file.
	if err = f.Sync(); err != nil {
		return errs.Wrap(err)
	}
	if err = f.File.Close(); err != nil {
		return errs.Wrap(err)
	}
	if err = rename(name, f.target); err != nil {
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
	if removeErr := os.Remove(f.Name()); removeErr != nil && err == nil {
		err = removeErr
	}
	if f.created != "" {
		if removeErr := removeIfEmpty(f.created); removeErr != nil && err == nil {
			err = removeErr
		}
	}
	return err
}
