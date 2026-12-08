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
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/richardwilkes/toolbox/v2/errs"
	"github.com/richardwilkes/toolbox/v2/xio"
)

// IsDir returns true if the specified path exists and is a directory.
func IsDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

// FileExists returns true if the path points to a regular file.
func FileExists(path string) bool {
	if fi, err := os.Stat(path); err == nil {
		mode := fi.Mode()
		return !mode.IsDir() && mode.IsRegular()
	}
	return false
}

// FileIsReadable returns true if the path points to a regular file whose owner-read permission bit is set.
func FileIsReadable(path string) bool {
	if fi, err := os.Stat(path); err == nil {
		mode := fi.Mode()
		return !mode.IsDir() && mode.IsRegular() && mode.Perm()&0o400 != 0
	}
	return false
}

// MoveFile moves src to dst, creating any missing parent directories of dst. It uses rename, falling back to
// copy-then-remove when src and dst are on different devices. It errors if src, or an existing dst, is not a regular
// file. If src and dst are the same file, nothing is done.
func MoveFile(src, dst string) error {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return errs.Wrap(err)
	}
	if !srcInfo.Mode().IsRegular() {
		return errs.Newf("%s is not a regular file", src)
	}
	var dstInfo os.FileInfo
	dstInfo, err = os.Stat(dst)
	if err != nil {
		if !os.IsNotExist(err) {
			return errs.Wrap(err)
		}
	} else {
		if !dstInfo.Mode().IsRegular() {
			return errs.Newf("%s is not a regular file", dst)
		}
		if os.SameFile(srcInfo, dstInfo) {
			return nil
		}
	}
	if err = mkdirParents(dst, 0o777); err != nil {
		return err
	}
	if err = os.Rename(src, dst); err == nil {
		return nil
	}
	if !isCrossDevice(err) {
		return errs.Wrap(err)
	}
	if err = Copy(src, dst); err != nil {
		return err
	}
	if err = os.Remove(src); err != nil {
		// Undo the copy so the file isn't left in both places, unless src is gone and dst is now its only copy.
		if !errors.Is(err, fs.ErrNotExist) {
			_ = os.Remove(dst) //nolint:errcheck // best-effort cleanup; the original error is what matters
		}
		return errs.Wrap(err)
	}
	return nil
}

// Copy src to dst, as CopyWithMask does with a mask of 0o777.
func Copy(src, dst string) error {
	return CopyWithMask(src, dst, 0o777)
}

// CopyWithMask copies src to dst, masking the permission bits of everything it creates with mask. src may be a
// directory, regular file, or symlink. It is an error to copy a special file, such as a device or FIFO; a directory
// into its own subtree; a subdirectory or nested file onto a symlink already in the destination; or a symlink onto
// anything it resolves through, such as its target. A destination file that is already the source file is left
// untouched.
func CopyWithMask(src, dst string, mask fs.FileMode) error {
	info, err := os.Lstat(src)
	if err != nil {
		return errs.Wrap(err)
	}
	if info.IsDir() {
		var beneath bool
		if beneath, err = isBeneath(dst, info); err != nil {
			return err
		}
		if beneath {
			return errs.Newf("cannot copy %s into its own subtree at %s", src, dst)
		}
	}
	return generalCopy(src, dst, info.Mode(), mask)
}

// isBeneath reports whether path, as walkPath resolves it, lies strictly beneath the directory dirInfo describes,
// comparing directories by identity rather than by name.
func isBeneath(path string, dirInfo fs.FileInfo) (bool, error) {
	p, err := walkPath(path, true, nil)
	if err != nil {
		return false, err
	}
	for {
		parent := filepath.Dir(p)
		if parent == p {
			return false, nil
		}
		p = parent
		if fi, statErr := os.Stat(p); statErr == nil && os.SameFile(fi, dirInfo) {
			return true, nil
		}
	}
}

func generalCopy(src, dst string, srcMode, mask fs.FileMode) error {
	if srcMode&os.ModeSymlink != 0 {
		return linkCopy(src, dst, mask)
	}
	if srcMode.IsDir() {
		return dirCopy(src, dst, srcMode, mask)
	}
	// Reading these may block forever (FIFO), never end (device), or be impossible (socket).
	if srcMode&(os.ModeNamedPipe|os.ModeSocket|os.ModeDevice) != 0 {
		return errs.Newf("cannot copy special file %s", src)
	}
	return fileCopy(src, dst, srcMode, mask)
}

func fileCopy(src, dst string, srcMode, mask fs.FileMode) (err error) {
	// dst is truncated when opened, which would leave nothing to copy if it is src itself.
	if dstInfo, statErr := os.Stat(dst); statErr == nil {
		var srcInfo os.FileInfo
		if srcInfo, err = os.Stat(src); err != nil {
			return errs.Wrap(err)
		}
		if os.SameFile(srcInfo, dstInfo) {
			return nil
		}
	}
	if err = mkdirParents(dst, mask); err != nil {
		return err
	}
	var f *os.File
	if f, err = os.OpenFile(dst, os.O_RDWR|os.O_CREATE|os.O_TRUNC, (srcMode&mask)|0o200); err != nil {
		return errs.Wrap(err)
	}
	// Registered first so it runs last, after the defer below has closed f: on failure, remove the destination rather
	// than leave a truncated, empty, or incorrectly-permissioned file behind.
	defer func() {
		if err != nil {
			_ = os.Remove(dst) //nolint:errcheck // best-effort cleanup; the original error is what matters
		}
	}()
	defer func() {
		if closeErr := f.Close(); closeErr != nil && err == nil {
			err = errs.Wrap(closeErr)
		}
		if err == nil {
			if (srcMode&mask)|0o200 != srcMode&mask {
				err = chmodIfSupported(dst, srcMode&mask)
			}
		}
	}()
	var s *os.File
	if s, err = os.Open(src); err != nil {
		err = errs.Wrap(err)
		return err
	}
	if _, err = io.Copy(f, s); err != nil {
		err = errs.Wrap(err)
	}
	xio.CloseIgnoringErrors(s)
	return err
}

func dirCopy(srcDir, dstDir string, srcMode, mask fs.FileMode) (err error) {
	dstMode := srcMode & mask
	// Force owner rwx while populating the directory so children can be created even when the mask clears the owner's
	// write or execute bits, then restore the intended mode, as fileCopy does with owner write.
	if err = os.MkdirAll(dstDir, dstMode|0o700); err != nil {
		return errs.Wrap(err)
	}
	if dstMode|0o700 != dstMode {
		defer func() {
			if chmodErr := chmodIfSupported(dstDir, dstMode); chmodErr != nil && err == nil {
				err = chmodErr
			}
		}()
	}
	var list []os.DirEntry
	if list, err = os.ReadDir(srcDir); err != nil {
		return errs.Wrap(err)
	}
	for _, one := range list {
		name := one.Name()
		var fi os.FileInfo
		if fi, err = one.Info(); err != nil {
			return errs.Wrap(err)
		}
		src := joinPath(srcDir, name)
		dst := joinPath(dstDir, name)
		// Unlike the top-level destination, a symlink here wasn't chosen by the caller and could lead anywhere, even
		// into the source, overwriting its files or copying a directory into its own subtree without end.
		if fi.Mode()&os.ModeSymlink == 0 {
			if dstInfo, dstErr := os.Lstat(dst); dstErr == nil && dstInfo.Mode()&os.ModeSymlink != 0 {
				return errs.Newf("cannot copy %s onto symlink %s", src, dst)
			}
		}
		if err = generalCopy(src, dst, fi.Mode(), mask); err != nil {
			return err
		}
	}
	return nil
}

func linkCopy(src, dst string, mask fs.FileMode) error {
	s, err := os.Readlink(src)
	if err != nil {
		return errs.Wrap(err)
	}
	if dstInfo, dstErr := os.Lstat(dst); dstErr == nil {
		var srcInfo os.FileInfo
		if srcInfo, err = os.Lstat(src); err != nil {
			return errs.Wrap(err)
		}
		if !os.SameFile(srcInfo, dstInfo) && resolvesThrough(src, dstInfo) {
			return errs.Newf("cannot copy symlink %s onto %s, which it resolves through", src, dst)
		}
	}
	if err = mkdirParents(dst, mask); err != nil {
		return err
	}
	// os.Symlink fails with EEXIST if dst exists, so remove it first to match the overwrite behavior of the
	// regular-file path (which opens with O_TRUNC).
	if err = os.Remove(dst); err != nil && !os.IsNotExist(err) {
		return errs.Wrap(err)
	}
	if err = os.Symlink(s, dst); err != nil {
		return errs.Wrap(err)
	}
	return nil
}

// resolvesThrough reports whether resolving path visits the file info describes, as a directory or symlink on the way
// or as the file path ends at.
func resolvesThrough(path string, info fs.FileInfo) bool {
	found := false
	_, err := walkPath(path, false, func(fi fs.FileInfo) bool {
		found = fi != nil && os.SameFile(fi, info)
		return fi == nil || found
	})
	return err == nil && found
}

// walkPath follows path as the OS does, resolving its symlinks and applying each ".." to the directory reached so far
// rather than lexically, which differ when a symlink precedes it. Windows, though, removes ".." elements lexically,
// from path and from each symlink's target, before following any symlink in them. If mkdirs is true, anything not
// found is taken to be a directory still to be created; otherwise, the walk fails, as the OS would, when more of the
// path follows anything not found or known not to be a directory. visit, if not nil, is called with what is found at
// each step, symlinks included, or nil if nothing is, and stops the walk by returning true. Otherwise, the absolute,
// symlink-free path that path leads to is returned.
func walkPath(path string, mkdirs bool, visit func(fs.FileInfo) bool) (string, error) {
	abs, err := absPath(path)
	if err != nil {
		return "", errs.Wrap(err)
	}
	sep := string(filepath.Separator)
	vol := filepath.VolumeName(abs)
	done, rest := vol+sep, abs[len(vol):] // the resolved, symlink-free part of the path and the part still to resolve
	for links := 0; rest != ""; {
		var name string
		name, rest, _ = strings.Cut(rest, sep)
		switch name {
		case "", ".":
			continue
		case "..":
			done = filepath.Dir(done)
			continue
		}
		p := filepath.Join(done, name)
		fi, lstatErr := os.Lstat(p)
		if lstatErr != nil {
			fi = nil
		}
		if visit != nil && visit(fi) {
			return p, nil
		}
		if fi == nil || fi.Mode()&os.ModeSymlink == 0 {
			// Lstat reports a Windows junction as irregular rather than as a directory.
			if !mkdirs && rest != "" && (fi == nil || (!fi.IsDir() && fi.Mode()&os.ModeIrregular == 0)) {
				if lstatErr == nil {
					lstatErr = &fs.PathError{Op: "lstat", Path: p + sep + rest, Err: syscall.ENOTDIR}
				}
				return "", errs.Wrap(lstatErr)
			}
			done = p
			continue
		}
		links++
		if links > 255 {
			return "", errs.Newf("too many symlinks in %s", path)
		}
		var target string
		if target, err = os.Readlink(p); err != nil {
			return "", errs.Wrap(err)
		}
		if runtime.GOOS == WindowsOS {
			target = filepath.Clean(target)
		}
		// A target rooted without a volume, as Windows allows, stays on the volume reached so far.
		if v := filepath.VolumeName(target); v != "" || (target != "" && os.IsPathSeparator(target[0])) {
			if v != "" {
				vol = v
			}
			done, target = vol+sep, target[len(v):]
		}
		rest = target + sep + rest
	}
	return done, nil
}

// joinPath is filepath.Join for a single name without cleaning the result, so a ".." in dir still applies to wherever
// a symlink before it leads.
func joinPath(dir, name string) string {
	if dir == filepath.VolumeName(dir) || os.IsPathSeparator(dir[len(dir)-1]) {
		return dir + name
	}
	return dir + string(filepath.Separator) + name
}

// mkdirParents creates any missing parent directories of path, forcing owner rwx on them as dirCopy does for the
// parents it creates, so a mask clearing those bits can't keep path itself from being created.
func mkdirParents(path string, mask fs.FileMode) error {
	// Unlike filepath.Dir, this doesn't clean the parent, so a ".." in it still applies to wherever a symlink before it
	// leads.
	i := len(path) - 1
	for i >= 0 && os.IsPathSeparator(path[i]) {
		i--
	}
	for i >= 0 && !os.IsPathSeparator(path[i]) {
		i--
	}
	if i <= len(filepath.VolumeName(path)) {
		return nil // the parent is the current directory or a root, which already exists
	}
	if err := os.MkdirAll(path[:i], (0o755&mask)|0o700); err != nil {
		return errs.Wrap(err)
	}
	return nil
}

// chmodIfSupported changes the mode of the named path, treating an "operation not supported" error as success, since
// some filesystems (e.g. certain SMB/CIFS mounts) don't support chmod and that shouldn't abort an otherwise-valid copy.
func chmodIfSupported(name string, mode fs.FileMode) error {
	if err := os.Chmod(name, mode); err != nil && !errors.Is(err, syscall.ENOTSUP) &&
		!errors.Is(err, syscall.EOPNOTSUPP) {
		return errs.Wrap(err)
	}
	return nil
}
