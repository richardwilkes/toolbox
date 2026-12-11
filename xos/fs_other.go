// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

//go:build !windows

package xos

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/richardwilkes/toolbox/v2/errs"
	"golang.org/x/sys/unix"
)

// isCrossDevice reports whether err is from a rename that failed because it would cross filesystems.
func isCrossDevice(err error) bool {
	return errors.Is(err, syscall.EXDEV)
}

// absPath returns path made absolute without cleaning it, as the OS applies a ".." in it to wherever a symlink before
// it leads, and for a relative path, the working directory it is joined to, symlink-free as the OS gives it, unlike the
// $PWD os.Getwd may give, or as wdByParents finds it if it is longer than the OS gives, or else "".
func absPath(path string) (abs, wd string, err error) {
	if filepath.IsAbs(path) {
		return path, "", nil
	}
	if wd, err = syscall.Getwd(); err != nil {
		// Linux fails with ENAMETOOLONG, and macOS with EINVAL, for a working directory longer than PATH_MAX.
		if !errors.Is(err, syscall.ENAMETOOLONG) && !errors.Is(err, syscall.EINVAL) {
			return "", "", os.NewSyscallError("getwd", err)
		}
		var parentsErr error
		if wd, parentsErr = wdByParents(); parentsErr != nil {
			return "", "", os.NewSyscallError("getwd", err)
		}
	}
	return joinPath(wd, path), wd, nil
}

// wdByParents returns the working directory, symlink-free, found a name at a time, as the name of each directory in the
// one its ".." leads to, so that no path to it need fit in PATH_MAX. Each directory above it must be readable.
func wdByParents() (string, error) {
	var dot unix.Stat_t
	if err := unix.Stat(".", &dot); err != nil {
		return "", &fs.PathError{Op: "stat", Path: ".", Err: err}
	}
	var names []string
	var dir *os.File // the directory above the last one named, or nil for the working directory
	defer func() {
		if dir != nil {
			_ = dir.Close() //nolint:errcheck // nothing was written, so there is nothing to lose
		}
	}()
	for up := ".."; ; up += "/.." {
		dirfd := unix.AT_FDCWD
		if dir != nil {
			dirfd = int(dir.Fd())
		}
		fd, err := unix.Openat(dirfd, "..", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			return "", &fs.PathError{Op: openOp, Path: up, Err: err}
		}
		if dir != nil {
			_ = dir.Close() //nolint:errcheck // nothing was written, so there is nothing to lose
		}
		dir = os.NewFile(uintptr(fd), up)
		var parent unix.Stat_t
		if err = unix.Fstat(fd, &parent); err != nil {
			return "", &fs.PathError{Op: "stat", Path: up, Err: err}
		}
		if parent.Dev == dot.Dev && parent.Ino == dot.Ino {
			break // the root, which is its own parent
		}
		var name string
		if name, err = nameIn(dir, &dot); err != nil {
			return "", err
		}
		names = append(names, name)
		dot = parent
	}
	slices.Reverse(names)
	return "/" + strings.Join(names, "/"), nil
}

// nameIn returns the name in the directory dir, as open, of the file want describes.
func nameIn(dir *os.File, want *unix.Stat_t) (string, error) {
	for {
		names, err := dir.Readdirnames(256)
		for _, name := range names {
			var st unix.Stat_t
			if unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW) == nil && st.Dev == want.Dev &&
				st.Ino == want.Ino {
				return name, nil
			}
		}
		if errors.Is(err, io.EOF) {
			return "", &fs.PathError{Op: "readdirent", Path: dir.Name(), Err: syscall.ENOENT}
		}
		if err != nil {
			return "", err
		}
	}
}

// volumeName is filepath.VolumeName.
func volumeName(path string) string {
	return filepath.VolumeName(path)
}

// cutStream returns false, as only Windows has streams of a file picked by a ":" in its name.
func cutStream(string) (file, stream string, found bool) {
	return "", "", false
}

// keepMetadata gives the temporary file what copyMetadata gives it of the file it is to replace, if that exists, first
// giving it the mode 0o600, as it may have been created read-only for a missing file, and the OS lets an unprivileged
// process give user extended attributes only to a file it may write, and keeps what describes that file in found, and
// what aclGroup gives of it, for keepMode, which, of the rest of what describes it, gives the temporary file its mode.
func (f *SafeFile) keepMetadata() error {
	// Not through a symlink, as only the name is replaced, nor waiting for a writer, should it be a FIFO by now.
	target, err := f.dir.OpenFile(f.target, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	defer target.Close() //nolint:errcheck // nothing was written, so there is nothing to lose
	fi, err := target.Stat()
	if err != nil {
		return err
	}
	if err = f.chmod(0o600); err != nil {
		return err
	}
	if err = copyMetadata(target, f.File); err != nil {
		return err
	}
	if f.groupACL, f.namedACL, err = aclGroup(target); err != nil {
		return err
	}
	f.found = fi
	return nil
}

// findTarget is keepMetadata, for a file to replace created since keepMetadata found none, which the temporary file is
// then given what keepMetadata gives of it, as well as its mode.
func (f *SafeFile) findTarget() error {
	return errs.Wrap(f.keepMetadata())
}

// copyMetadata gives the file to the owner and group of the file from, as far as the OS lets it, and the extended
// attributes and ACL that keepXattrs and keepACL give it, which keepXattrs limits as limitACL does, more so if to can't
// be given from's group.
func copyMetadata(from, to *os.File) error {
	fi, err := from.Stat()
	if err != nil {
		return err
	}
	if err = keepOwner(fi, to); err != nil {
		return err
	}
	var group bool
	if group, err = hasGroupOf(to, fi); err != nil {
		return err
	}
	if err = keepXattrs(xattrFile{f: from}, xattrFile{f: to}, !group); err != nil {
		return err
	}
	return keepACL(from, to)
}

// keepOwner gives the file to the owner and group of the file fi describes, as far as the OS lets it. Only what differs
// is changed, as to usually has both already.
func keepOwner(fi fs.FileInfo, to *os.File) error {
	want, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	toInfo, err := to.Stat()
	if err != nil {
		return err
	}
	have, ok := toInfo.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	uid, gid := -1, -1
	if have.Uid != want.Uid {
		uid = int(want.Uid)
	}
	if have.Gid != want.Gid {
		gid = int(want.Gid)
	}
	if uid == -1 && gid == -1 {
		return nil
	}
	return chownAsAllowed(uid, gid, to.Chown)
}

// chownAsAllowed gives a file, by chown, the owner uid and group gid, either of which may be -1 to leave it as it is,
// as far as the OS lets it.
func chownAsAllowed(uid, gid int, chown func(uid, gid int) error) error {
	// Only a privileged process may give a file away, and any other only a group it is in, nor may any give an ID that
	// isn't valid there, such as in a user namespace.
	err := chown(uid, gid)
	if uid != -1 && gid != -1 && (isDenied(err) || errors.Is(err, syscall.EINVAL)) {
		err = chown(-1, gid)
	}
	if isDenied(err) || errors.Is(err, syscall.EINVAL) {
		return nil
	}
	return err
}

// sameOwner reports whether the files a and b, as os or a dirHandle describes them, have the same owner, and whether
// they have the same group.
func sameOwner(a, b fs.FileInfo) (owner, group bool) {
	aUID, aGID, aOK := ownerOf(a)
	bUID, bGID, bOK := ownerOf(b)
	if !aOK || !bOK {
		return false, false
	}
	return aUID == bUID, aGID == bGID
}

// ownerOf returns the owner and group of the file fi, as os or a dirHandle describes it, or false if fi has neither.
func ownerOf(fi fs.FileInfo) (uid, gid uint32, ok bool) {
	switch st := fi.Sys().(type) {
	case *syscall.Stat_t:
		return st.Uid, st.Gid, true
	case *unix.Stat_t:
		return st.Uid, st.Gid, true
	default:
		return 0, 0, false
	}
}

// hasGroupOf reports whether the file f has the group of the file fi, from os or a dirHandle, describes.
func hasGroupOf(f *os.File, fi fs.FileInfo) (bool, error) {
	have, err := f.Stat()
	if err != nil {
		return false, err
	}
	_, group := sameOwner(fi, have)
	return group, nil
}

// limitGroup returns mode, which the file f, given what copyMetadata gives it of the file fi, from os or a dirHandle,
// describes, is to be given, with its group and other permission bits limited as follows. If f's group permission bits
// are the mask of a POSIX ACL, they are kept, to restore the mask, and unless f has fi's group, its other permission
// bits are limited to those of the ACL's entry for others, as keepXattrs limited that and the ACL's entry for f's group
// instead. Otherwise, f's group permission bits, which are then all its group's, lack those that groupACL lacks, and
// its other permission bits those that namedACL lacks, as the users and groups that the ACL's named entries name are
// then others to f, but for its group's members, groupACL and namedACL being what aclGroup gives of fi's file, and
// unless f has fi's group, they and its other permission bits lack those either lacks, so that neither the group f has
// instead, as the OS didn't let keepOwner give it fi's, nor fi's group, whose members are others to f, gains access to
// f that mode denies it.
func limitGroup(f *os.File, fi fs.FileInfo, groupACL, namedACL, mode fs.FileMode) (fs.FileMode, error) {
	group, err := hasGroupOf(f, fi)
	if err != nil {
		return mode, err
	}
	masked, other, err := aclMaskAndOther(f)
	if err != nil || (masked && group) {
		return mode, err
	}
	if masked {
		return mode&^0o007 | mode&other, nil
	}
	mode &^= 0o7 &^ namedACL
	if group {
		return mode &^ ((0o7 &^ groupACL) << 3), nil
	}
	both := mode >> 3 & groupACL & mode & 0o007
	return mode&^0o077 | both<<3 | both, nil
}

// isDenied reports whether err is from the OS not letting a file be changed as asked, or not supporting the change, as
// a FUSE file system that doesn't implement chown reports with ENOSYS.
func isDenied(err error) bool {
	return errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.ENOTSUP) ||
		errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.ENOSYS)
}

// removeIfEmpty leaves path in place, as only on Windows does a SafeFile create a file, for a stream of it, to remove.
func removeIfEmpty(string) error {
	return nil
}

// readSymlink is os.Readlink, as only on Windows does it normalize the target it reads.
func readSymlink(path string) (string, error) {
	return os.Readlink(path)
}

// openDir opens the directory at path, or the working directory if path is "".
func openDir(path string) (dirHandle, error) {
	return dirHandle{}.openDir(path)
}

// openTarget opens the directory holding the file that opening filename to write to it, creating the file if need be,
// leads to, and returns the file's name in it: filename's last name or, if that is a symlink, its target's, and so on.
// Unlike walkPath, it leaves the directories in each path for the OS to follow, from the directory holding the symlink
// for a relative target, rather than making the path absolute and replacing each symlink in it with its target, any of
// which can make it too long for the OS.
func openTarget(filename string) (dir dirHandle, name string, err error) {
	// The OS counts the symlinks it follows in those directories toward its limit for the whole of filename, so only it
	// can tell whether that is exceeded.
	if _, statErr := os.Stat(filename); errors.Is(statErr, syscall.ELOOP) {
		return dirHandle{}, "", errs.Wrap(statErr)
	}
	path := filename
	for links := 0; ; links++ {
		i := strings.LastIndexByte(path, '/') + 1
		// dir is the working directory at first, and after that the one holding the symlink, in which a target with no
		// directory in it names a file.
		if links == 0 || i > 0 {
			next, openErr := dir.openDir(path[:i])
			_ = dir.Close() //nolint:errcheck // nothing was made in it
			if openErr != nil {
				return dirHandle{}, "", errs.Wrap(openErr)
			}
			dir = next
		}
		name = path[i:]
		switch {
		case name == "" || name == "." || name == "..": // from a symlink's target
			err = &fs.PathError{Op: openOp, Path: filename, Err: syscall.EISDIR}
		case links > maxLinks:
			err = errs.Newf("too many symlinks in %s", filename)
		default:
			var fi fs.FileInfo
			if fi, err = dir.Lstat(name); errors.Is(err, fs.ErrNotExist) ||
				(err == nil && fi.Mode()&fs.ModeSymlink == 0) {
				return dir, name, nil
			}
			if err == nil {
				path, err = dir.Readlink(name)
			}
		}
		if err != nil {
			_ = dir.Close() //nolint:errcheck // nothing was made in it
			return dirHandle{}, "", errs.Wrap(err)
		}
	}
}

// nextData returns where the first range of the file f at or after off and before size that holds data, as SEEK_DATA
// and SEEK_HOLE find it, starts and ends, or size for both if there is none, or off and size if they can't tell, as for
// a file that can't seek. f's offset, which must be off, is left there.
func nextData(f *os.File, off, size int64) (start, end int64, err error) {
	if start, err = f.Seek(off, unix.SEEK_DATA); err == nil {
		end, err = f.Seek(start, unix.SEEK_HOLE)
		if _, seekErr := f.Seek(off, io.SeekStart); seekErr != nil {
			return 0, 0, seekErr
		}
	}
	switch {
	case err == nil && off <= start && start < end:
		return min(start, size), min(end, size), nil
	case err == nil: // not a range, as from a file whose seeks ignore SEEK_DATA and SEEK_HOLE
		return off, size, nil
	case errors.Is(err, syscall.ENXIO): // only a hole is left
		return size, size, nil
	case errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) ||
		errors.Is(err, syscall.ENOTTY) || errors.Is(err, syscall.ESPIPE):
		return off, size, nil
	default:
		return 0, 0, err
	}
}

// makeSparseLike does nothing, as on Linux and macOS, a file needs nothing to have holes.
func makeSparseLike(_, _ *os.File) error {
	return nil
}

// isJunction returns false, as only Windows has junctions.
func isJunction(string, fs.FileInfo) (bool, error) {
	return false, nil
}

// maxLinks is the number of symlinks the OS follows in a path before failing with ELOOP, its MAXSYMLINKS: 40 on Linux
// and 32 on macOS.
var maxLinks = func() int {
	if runtime.GOOS == LinuxOS {
		return 40
	}
	return 32
}()

// tooManyLinks returns false, as walkPath, in failing after maxLinks, already stops where the OS does.
func tooManyLinks(string) bool {
	return false
}

// isTooLong reports whether err is from path as a whole, rather than a name in it, being longer than the OS takes.
func isTooLong(path string, err error) bool {
	return errors.Is(err, syscall.ENAMETOOLONG) && len(path) >= unix.PathMax
}

// readLink returns the target of the symlink at path, which fi describes, or false if it is not one. It never reports a
// junction, as only Windows has junctions.
func readLink(path string, fi fs.FileInfo) (target string, isLink, junction bool, err error) {
	if fi.Mode()&fs.ModeSymlink == 0 {
		return "", false, false, nil
	}
	if target, err = os.Readlink(path); err != nil {
		return "", false, false, err
	}
	return target, true, false, nil
}
