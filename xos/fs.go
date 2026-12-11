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
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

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
		return fi.Mode().IsRegular()
	}
	return false
}

// FileIsReadable returns true if the path points to a regular file whose owner-read permission bit is set.
func FileIsReadable(path string) bool {
	if fi, err := os.Stat(path); err == nil {
		mode := fi.Mode()
		return mode.IsRegular() && mode.Perm()&0o400 != 0
	}
	return false
}

// MoveFile moves src to dst, creating any missing parent directories of dst, which are removed again if it fails. It
// uses rename, falling back, when src and dst are on different devices, to leaving what rename would: dst, even a
// symlink, replaced by a copy of src that keeps its holes as far as both file systems can, with its modification time
// and mode, and on Linux and macOS its owner and group, as far as the OS lets the copy be given them, and the extended
// attributes and ACL CreateSafeFileWithMode keeps, or on Windows all else CreateSafeFileWithMode keeps, except any
// alternate data streams, extended attributes, compression or sparseness dst's volume doesn't support, without the
// setuid or setgid bit unless the copy has src's owner or group respectively, nor, unless it has src's group, any
// permission for its group that others lack, or for others that src's group lacks, nor, if it can't be given src's
// POSIX ACL, any for its group that the ACL's entry for src's group or any of its entries for a named user lacks, or
// for others that any of its entries for a named user or group lacks, as its mask limits them, and src removed. src is
// renamed aside before dst is replaced, so that if src can't be removed, both are left as they were. It errors if src,
// or an existing dst, is not a regular file, or on Windows, if src is encrypted and dst is on another volume that can't
// encrypt it. If src and dst are the same file, and on Windows the same stream of it, nothing is done, unless dst is
// src's name in another case in the same directory, as on a file system that ignores case, which src is given.
func MoveFile(src, dst string) (err error) {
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
		var same bool
		if same, err = sameFile(src, dst, srcInfo, dstInfo); err != nil {
			return err
		}
		if same {
			if !isCaseRename(src, dst) {
				return nil
			}
			return errs.Wrap(os.Rename(src, dst))
		}
	}
	var undo func()
	if undo, err = mkdirParents(dst, 0o777); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			undo()
		}
	}()
	if err = os.Rename(src, dst); err == nil {
		return nil
	}
	if !isCrossDevice(err) {
		return errs.Wrap(err)
	}
	return moveAcross(src, dst)
}

// isCaseRename reports whether dst, the same file as src, is src's name in another case, as a file system that ignores
// case takes it, rather than another link to the file: either of them a symlink, which a rename could replace the file
// with, or a hard link in another directory, for which Windows, unlike POSIX, would remove src's link.
func isCaseRename(src, dst string) bool {
	srcDir, srcName := splitName(src)
	dstDir, dstName := splitName(dst)
	// On Windows, a ":" picks a stream of a file, which is renamed differently.
	if srcName == dstName || !strings.EqualFold(srcName, dstName) ||
		(runtime.GOOS == WindowsOS && strings.Contains(srcName, ":")) {
		return false
	}
	same := func(a, b string, stat func(string) (fs.FileInfo, error)) bool {
		aInfo, aErr := stat(a)
		bInfo, bErr := stat(b)
		return aErr == nil && bErr == nil && os.SameFile(aInfo, bInfo)
	}
	if srcDir == "" {
		srcDir = "."
	}
	if dstDir == "" {
		dstDir = "."
	}
	return same(src, dst, os.Lstat) && same(srcDir, dstDir, os.Stat)
}

// moveAcross is MoveFile for src and dst on different devices. The copy of src is made beside dst under a temporary
// name, then renamed over it once src has been renamed aside, which shows that src can be removed.
func moveAcross(src, dst string) (err error) {
	srcInfo, err := os.Lstat(src)
	if err != nil {
		return errs.Wrap(err)
	}
	dstDir, dstName := splitName(dst)
	var dir dirHandle
	if dir, err = openDir(dstDir); err != nil {
		return errs.Wrap(err)
	}
	defer xio.CloseIgnoringErrors(dir)
	tmp := "move" + rand.Text()
	link := srcInfo.Mode()&os.ModeSymlink != 0
	if link {
		// As rename moves the symlink itself.
		var target string
		if target, err = readSymlink(src); err != nil {
			return errs.Wrap(err)
		}
		err = errs.Wrap(dir.symlink(target, tmp, srcInfo))
	} else {
		err = copyFileTo(src, srcInfo, dir, tmp)
	}
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = dir.Remove(tmp) //nolint:errcheck // best-effort cleanup; the original error is what matters
		}
	}()
	if link {
		// As rename keeps the symlink's modification time and metadata.
		if err = dir.keepLinkMetadata(tmp, src, srcInfo); err != nil {
			return errs.Wrap(err)
		}
	}
	srcDir, _ := splitName(src)
	aside := srcDir + "move" + rand.Text()
	if err = os.Rename(src, aside); err != nil {
		return errs.Wrap(err)
	}
	// Only now, on Windows, is the copy given src's DACL and owner, which may not let it be renamed or removed by name.
	if err = dir.renameCopy(tmp, dstName, aside); err == nil {
		err = os.Remove(aside)
	}
	if err != nil {
		// Back where it was, rather than under a name nobody knows, even if dst has been replaced.
		_ = os.Rename(aside, src) //nolint:errcheck // best-effort restore; the original error is what matters
		return errs.Wrap(err)
	}
	return nil
}

// copyFileTo copies the regular file src, which srcInfo describes, to a new file in dir named name, created by
// createTemp, like src, with its data as copyData copies it, synced to disk, with srcInfo's modification time and mode,
// and what copyMetadata gives it of src, without the setuid or setgid bit unless the copy has src's owner or group
// respectively, nor the permissions limitGroup clears.
func copyFileTo(src string, srcInfo fs.FileInfo, dir dirHandle, name string) (err error) {
	s, err := os.Open(src)
	if err != nil {
		return errs.Wrap(err)
	}
	defer xio.CloseIgnoringErrors(s)
	// Private until it has src's mode, or on Windows, until renameCopy gives it another DACL.
	f, _, err := dir.createTemp(name, src, 0o600, srcInfo)
	if err != nil {
		return errs.Wrap(err)
	}
	defer func() {
		if f != nil {
			_ = f.Close() //nolint:errcheck // the error that kept it from being closed below is what matters
		}
		if err != nil {
			_ = dir.Remove(name) //nolint:errcheck // best-effort cleanup; the original error is what matters
		}
	}()
	if err = copyData(f, s); err != nil {
		return errs.Wrap(err)
	}
	// With owner write, which the umask or a default ACL may have denied it, as Linux and macOS let an unprivileged
	// process give user extended attributes only to a file it may write.
	if err = f.Chmod(0o600); err != nil && !errors.Is(err, syscall.ENOTSUP) && !errors.Is(err, syscall.EOPNOTSUPP) {
		return errs.Wrap(err)
	}
	// Before the mode is set, as giving a file another owner or group may clear its setuid and setgid bits.
	if err = copyMetadata(s, f); err != nil {
		return errs.Wrap(err)
	}
	// src's setuid or setgid bit is kept only if the copy could be given src's owner or group respectively, as by mv,
	// so that it can't run as a user or group src doesn't.
	mode := srcInfo.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
	if mode&(fs.ModeSetuid|fs.ModeSetgid) != 0 {
		var fi fs.FileInfo
		if fi, err = f.Stat(); err != nil {
			return errs.Wrap(err)
		}
		owner, group := sameOwner(srcInfo, fi)
		if !owner {
			mode &^= fs.ModeSetuid
		}
		if !group {
			mode &^= fs.ModeSetgid
		}
	}
	var groupACL, namedACL fs.FileMode
	if groupACL, namedACL, err = aclGroup(s); err != nil {
		return errs.Wrap(err)
	}
	// Before it is set, so that the copy's group never has access only src's group had.
	if mode, err = limitGroup(f, srcInfo, groupACL, namedACL, mode); err != nil {
		return errs.Wrap(err)
	}
	if err = f.Chmod(mode); err != nil && !errors.Is(err, syscall.ENOTSUP) && !errors.Is(err, syscall.EOPNOTSUPP) {
		return errs.Wrap(err)
	}
	if err = f.Sync(); err != nil {
		return errs.Wrap(err)
	}
	// Closed first, as Windows won't open it to set its times while it is open for reading.
	err = f.Close()
	f = nil
	if err != nil {
		return errs.Wrap(err)
	}
	return errs.Wrap(os.Chtimes(joinPath(dir.path, name), time.Time{}, srcInfo.ModTime()))
}

// copyData copies to the file to, which is empty, all that reading the file from gives, both being at offset 0,
// leaving as holes in to, as far as its file system can, the ranges of from before the size its Stat reports that
// nextData finds hold no data, rather than writing the zeros they read as. It seeks the files only to pass over such a
// range, so that one that can't seek, in which nextData finds none, is copied as io.Copy would copy it.
func copyData(to, from *os.File) error {
	fi, err := from.Stat()
	if err != nil {
		return err
	}
	size := fi.Size()
	var off int64 // where both files are
	for off < size {
		var start, end int64
		if start, end, err = nextData(from, off, size); err != nil {
			return err
		}
		if start >= end {
			// from ends in a hole, which to is extended over, unless from no longer reaches size.
			var b [1]byte
			if _, err = from.ReadAt(b[:], size-1); errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return err
			}
			if err = to.Truncate(size); err != nil {
				return err
			}
		}
		if start > off {
			if _, err = from.Seek(start, io.SeekStart); err != nil {
				return err
			}
			if _, err = to.Seek(start, io.SeekStart); err != nil {
				return err
			}
			off = start
		}
		var n int64
		n, err = io.CopyN(to, from, end-start)
		off += n
		if errors.Is(err, io.EOF) {
			// from ends before size, as it does in /sys, or as it has shrunk.
			return nil
		}
		if err != nil {
			return err
		}
	}
	// The rest of what reading from gives: nothing, unless its size isn't that of its data, as in /proc, or has changed.
	_, err = io.Copy(to, from)
	return err
}

// Copy src to dst, as CopyWithMask does with a mask of 0o777.
func Copy(src, dst string) error {
	return CopyWithMask(src, dst, 0o777)
}

// CopyWithMask copies src to dst, masking the permission bits of everything it creates with mask. src may be a
// directory, regular file, or symlink. It is an error to copy a special file, such as a device or FIFO, a Windows
// junction, or a Windows symlink whose relative target Windows can only create as absolute, such as one starting with
// two separators, or whose absolute target isn't an NT path; a directory into its own subtree; a file onto a special
// file; a subdirectory or nested file onto a symlink or junction already in the destination; or a symlink onto anything
// it resolves through, such as its target, or on Windows, onto a stream of a file. A file is copied under a temporary
// name beside the destination, or for a destination that is a symlink, beside the file it leads to, then renamed over
// that, leaving the symlink in place, so a destination file is left as it was if the copy fails, and one that is
// already the source file is left untouched. A file's copy keeps its holes as far as the source's and destination's
// file systems can. A new file or directory gets the source's mode, masked, as the umask leaves it, while an existing
// one keeps its mode, a file's as far as CreateSafeFileWithMode keeps it. Any missing parent directory of the
// destination is created with 0o755, masked, with owner rwx, as the umask leaves it, and for a file or symlink, removed
// again if the copy fails.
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
	return generalCopy(src, dst, info, mask)
}

// isBeneath reports whether path, resolved by walkPath to where it leads with every junction followed, lies strictly
// beneath the directory dirInfo describes, comparing directories by identity rather than by name.
func isBeneath(path string, dirInfo fs.FileInfo) (bool, error) {
	w := pathWalker{path: path, mkdirs: true}
	_, p, err := w.walkPath()
	if err != nil {
		return false, err
	}
	// Climbed to the root of the volume volumeName gives, as filepath.Dir takes \\?\GLOBALROOT as the volume of an NT
	// device path, and so stops at the device rather than its root directory.
	root := len(volumeName(p)) + 1
	for len(p) > root {
		p = p[:max(strings.LastIndexByte(p, filepath.Separator), root)]
		if fi, statErr := w.stat(p); statErr == nil && os.SameFile(fi, dirInfo) {
			return true, nil
		}
	}
	return false, nil
}

// sameFile reports whether a and b, which aInfo and bInfo, from Stat, describe, are the same file, and on Windows the
// same stream of it, as os.SameFile is true for any two streams of one file, which share its file ID.
func sameFile(a, b string, aInfo, bInfo fs.FileInfo) (bool, error) {
	if same := os.SameFile(aInfo, bInfo); !same || runtime.GOOS != WindowsOS {
		return same, nil
	}
	aStream, err := streamName(a)
	if err != nil {
		return false, err
	}
	bStream, err := streamName(b)
	if err != nil {
		return false, err
	}
	return strings.EqualFold(aStream, bStream), nil
}

// streamName returns the name of the stream of a file that path leads to, without its type, or "" for the file's
// default stream.
func streamName(path string) (string, error) {
	named, _, err := walkPath(path, false, nil)
	if err != nil {
		return "", err
	}
	_, stream, _ := cutStream(named)
	name, _, _ := strings.Cut(stream, ":")
	return name, nil
}

func generalCopy(src, dst string, srcInfo fs.FileInfo, mask fs.FileMode) error {
	// A junction can't be read as a file, as it is a directory, and os has no way to create one. This comes first, as
	// with GODEBUG winsymlink=0, Lstat reports a junction as a symlink.
	junction, err := isJunction(src, srcInfo)
	if err != nil {
		return errs.Wrap(err)
	}
	if junction {
		return errs.Newf("cannot copy junction %s", src)
	}
	srcMode := srcInfo.Mode()
	if srcMode&os.ModeSymlink != 0 {
		return linkCopy(src, dst, srcInfo, mask)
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
	// A dst that is src is left untouched, rather than replaced by a copy of itself.
	if dstInfo, statErr := os.Stat(dst); statErr == nil {
		var srcInfo os.FileInfo
		if srcInfo, err = os.Stat(src); err != nil {
			return errs.Wrap(err)
		}
		var same bool
		if same, err = sameFile(src, dst, srcInfo, dstInfo); err != nil || same {
			return err
		}
	}
	// Open src first, so nothing is created if it can't be.
	var s *os.File
	if s, err = os.Open(src); err != nil {
		return errs.Wrap(err)
	}
	defer xio.CloseIgnoringErrors(s)
	var undo func()
	if undo, err = mkdirParents(dst, mask); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			undo()
		}
	}()
	// The copy is written beside dst, with owner write added so it can be, then renamed over it.
	mode := srcMode & mask
	var f *SafeFile
	if f, err = CreateSafeFileWithMode(dst, mode|0o200); err != nil {
		return errs.Wrap(err)
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil && err == nil {
			err = errs.Wrap(closeErr)
		}
	}()
	if err = makeSparseLike(f.File, s); err != nil {
		return errs.Wrap(err)
	}
	if err = copyData(f.File, s); err != nil {
		return errs.Wrap(err)
	}
	return f.commit(func() error {
		// An existing dst keeps its mode, as Commit gives it. A new one keeps the mode it was created with, as the
		// umask left it, but for the owner write added, unless the masked mode has that too.
		kept, modeErr := f.keepMode()
		if modeErr == nil && !kept && mode&0o200 == 0 {
			var fi os.FileInfo
			if fi, modeErr = f.Stat(); modeErr != nil {
				return errs.Wrap(modeErr)
			}
			modeErr = f.chmod(fi.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky) &^ 0o200)
		}
		if modeErr != nil {
			return modeErr
		}
		// Synced before the rename, as by Commit, so a crash right after it can't leave dst empty or partial.
		return errs.Wrap(f.Sync())
	})
}

func dirCopy(srcDir, dstDir string, srcMode, mask fs.FileMode) (err error) {
	// Win32 strips a trailing dot or space from the last name of a path that isn't in the \\?\ form, which absPath
	// gives, so the names joined to these are kept as they are.
	if runtime.GOOS == WindowsOS {
		if srcDir, _, err = absPath(srcDir); err != nil {
			return errs.Wrap(err)
		}
		if dstDir, _, err = absPath(dstDir); err != nil {
			return errs.Wrap(err)
		}
	}
	// An existing directory keeps its mode. A new one is created with owner rwx forced, so that children can be created
	// in it even when the mask clears the owner's write or execute bits, then given the mode it was created with, as
	// the umask left it, without those of them the masked mode lacks, as fileCopy does with owner write.
	if fi, statErr := os.Stat(dstDir); statErr != nil || !fi.IsDir() {
		var undo func()
		if undo, err = mkdirParents(dstDir, mask); err != nil {
			return err
		}
		dstMode := srcMode & mask
		if err = os.Mkdir(dstDir, dstMode|0o700); err != nil {
			undo()
			return errs.Wrap(err)
		}
		if lacking := 0o700 &^ dstMode; lacking != 0 {
			if fi, err = os.Stat(dstDir); err != nil {
				return errs.Wrap(err)
			}
			mode := fi.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky) &^ lacking
			defer func() {
				if chmodErr := chmodIfSupported(dstDir, mode); chmodErr != nil && err == nil {
					err = chmodErr
				}
			}()
		}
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
		// Unlike the top-level destination, a link here wasn't chosen by the caller and could lead anywhere, even into
		// the source, overwriting its files or copying a directory into its own subtree without end.
		if fi.Mode()&os.ModeSymlink == 0 {
			if dstInfo, dstErr := os.Lstat(dst); dstErr == nil {
				link := dstInfo.Mode()&os.ModeSymlink != 0
				if !link {
					if link, err = isJunction(dst, dstInfo); err != nil {
						return errs.Wrap(err)
					}
				}
				if link {
					return errs.Newf("cannot copy %s onto link %s", src, dst)
				}
			}
		}
		if err = generalCopy(src, dst, fi, mask); err != nil {
			return err
		}
	}
	return nil
}

func linkCopy(src, dst string, srcInfo fs.FileInfo, mask fs.FileMode) (err error) {
	// Windows takes a ":" in the last name as picking a stream of a file, which can't be made a symlink, so the rename
	// below would fail once removing dst had removed the stream, or for "::$DATA", the file.
	if runtime.GOOS == WindowsOS && strings.Contains(filepath.Base(dst), ":") {
		return errs.Newf("cannot copy symlink %s onto stream %s", src, dst)
	}
	s, err := readSymlink(src)
	if err != nil {
		return errs.Wrap(err)
	}
	if dstInfo, dstErr := os.Lstat(dst); dstErr == nil {
		var linkInfo os.FileInfo
		if linkInfo, err = os.Lstat(src); err != nil {
			return errs.Wrap(err)
		}
		if !os.SameFile(linkInfo, dstInfo) {
			var through bool
			if through, err = resolvesThrough(src, dstInfo); err != nil {
				return err
			}
			if through {
				return errs.Newf("cannot copy symlink %s onto %s, which it resolves through", src, dst)
			}
		}
	}
	var undo func()
	if undo, err = mkdirParents(dst, mask); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			undo()
		}
	}()
	// Create the link under a temporary name in dst's directory first, so dst is left in place if the link can't be
	// created, as on Windows without the symlink privilege or Developer Mode. Then rename it over dst, which replaces a
	// file or link in one step, matching the overwrite behavior of the regular-file path, removing dst first only if
	// os.Rename can't replace it, as it can't a directory, or on Windows a link to one.
	dirPath, name := splitName(dst)
	var dir dirHandle
	if dir, err = openDir(dirPath); err != nil {
		return errs.Wrap(err)
	}
	defer xio.CloseIgnoringErrors(dir)
	tmp := "link" + rand.Text()
	if err = dir.symlink(s, tmp, srcInfo); err != nil {
		return errs.Wrap(err)
	}
	if err = dir.Rename(tmp, name); err != nil {
		if fi, lstatErr := dir.Lstat(name); lstatErr == nil && (fi.IsDir() || runtime.GOOS == WindowsOS) {
			if err = dir.Remove(name); err == nil {
				err = dir.Rename(tmp, name)
			}
		}
	}
	if err != nil {
		_ = dir.Remove(tmp) //nolint:errcheck // best-effort cleanup; the original error is what matters
		return errs.Wrap(err)
	}
	return nil
}

// resolvesThrough reports whether resolving path visits the file info describes, as a directory or link on the way,
// including on the way to where a junction leads, or for one its server follows, where that ends, or as the file path
// ends at. It fails if walkPath fails with a *lookupError, as it then can't tell what path leads through.
func resolvesThrough(path string, info fs.FileInfo) (bool, error) {
	found := false
	_, _, err := walkPath(path, false, func(fi fs.FileInfo) bool {
		found = fi != nil && os.SameFile(fi, info)
		return fi == nil || found
	})
	// Any other failure is where the OS fails to resolve path, which then leads through nothing more.
	var lookupErr *lookupError
	if errors.As(err, &lookupErr) {
		return false, err
	}
	return err == nil && found, nil
}

// lookupError is a failure of walkPath to look up something on the way, as the path it looks it up by is longer than
// the OS takes, or absPath fails, as for a working directory it can't find.
type lookupError struct {
	err error
}

func (e *lookupError) Error() string {
	return e.err.Error()
}

func (e *lookupError) Unwrap() error {
	return e.err
}

// walkPath follows path as the OS does, resolving its symlinks to the targets readLink gives, and applying each ".." to
// the directory reached so far rather than lexically, which differ when a symlink precedes it. Windows, though, removes
// ".." elements lexically, from path, unless it is in the \\?\ or \??\ form, which fails with one, and from each
// relative symlink target, before following any symlink in them, failing if one in a target leads above the volume
// root. It also applies a relative symlink target beneath a junction to the path through the junction rather than to
// where the junction leads, which it finds by walking the junction's target as a path of its own. It follows a link
// named with a stream suffix, such as "link.txt:s", by adding the suffix to the link's target. If mkdirs is true,
// anything not found is taken to be a directory still to be created; otherwise, the walk fails, as the OS would, when
// more of the path follows anything not found or known not to be a directory. A relative path is walked as the OS
// walks it, from the working directory absPath gives for it, unless that is "", as on Windows: until a symlink's
// absolute target restarts the walk at a root, what it finds is looked up from there, through ".." for what is above
// it, rather than by its absolute path, which, unlike the OS, needs each directory from the root to be searchable. The
// walk also fails, with a *lookupError, if absPath does, or if the path it looks something up by is longer than the OS
// takes. visit, if not nil, is called with what is found at each step, links included, the steps through each
// junction's target too, or for a junction its server follows, where that ends, the file itself for a last name with a
// stream suffix, and for a relative path, the working directory, first, and each directory a ".." leads to above it, or
// with nil if nothing is found, and stops the walk by returning true. Otherwise, the absolute, symlink-free path that
// path leads to is returned, both named, with any junction in it left for the OS to follow, except one with a stream
// suffix, and resolved, with every junction replaced by where it leads. A junction on a remote volume, which its server
// follows, is taken as a directory. The walk fails once it has followed more than maxLinks links, and at the first of
// them if tooManyLinks reports that path has more than the OS follows, unless visit is given, which is to see what path
// leads through even then. On Windows, the walk is in the \\?\ form absPath gives, which keeps Win32 from stripping a
// trailing dot or space from the last name of each path looked up.
func walkPath(path string, mkdirs bool, visit func(fs.FileInfo) bool) (named, resolved string, err error) {
	w := pathWalker{visit: visit, path: path, mkdirs: mkdirs}
	return w.walkPath()
}

// pathWalker is the state of a walkPath call, shared by the walks through the targets of the junctions it meets.
type pathWalker struct {
	visit   func(fs.FileInfo) bool
	path    string // the path walkPath was given
	abs     string // path made absolute
	wd      string // the working directory a relative path is walked from, or "" if path is walked from its root
	links   int    // the symlinks and junctions followed so far
	mkdirs  bool
	stopped bool // whether visit has stopped the walk
}

// walkPath is walkPath for w.path.
func (w *pathWalker) walkPath() (named, resolved string, err error) {
	if w.abs, w.wd, err = absPath(w.path); err != nil {
		return "", "", errs.Wrap(&lookupError{err: err})
	}
	if w.wd == "" {
		return w.walkAbs(w.abs)
	}
	if w.visit != nil {
		var stopped bool
		if stopped, err = w.visitDir("."); err != nil || stopped {
			return "", "", err
		}
	}
	return w.walk(w.wd, w.path, true)
}

// visitDir calls visit with what is at lookup, a directory the walk passes through without having found it on the way,
// or with nil if nothing is found there, failing with a *lookupError if lookup is longer than the OS takes, and reports
// whether visit stops the walk.
func (w *pathWalker) visitDir(lookup string) (bool, error) {
	fi, err := os.Lstat(lookup)
	if err != nil {
		if isTooLong(lookup, err) {
			return false, errs.Wrap(&lookupError{err: err})
		}
		fi = nil
	}
	w.stopped = w.visit(fi)
	return w.stopped, nil
}

// relPath returns path, absolute and symlink-free, relative to the working directory, through ".." for what is above
// it, as the OS looks it up from there.
func (w *pathWalker) relPath(path string) string {
	sep := string(filepath.Separator)
	dir, up := w.wd, ""
	for path != dir {
		if rest, ok := strings.CutPrefix(path, strings.TrimSuffix(dir, sep)+sep); ok {
			return up + rest
		}
		dir = dir[:max(strings.LastIndex(dir, sep), 1)]
		up += ".." + sep
	}
	if up == "" {
		return "."
	}
	return up[:len(up)-1]
}

// stat is os.Stat for dir, an absolute, symlink-free directory, looked up from the working directory, as the OS looks
// up what a relative path leads to, if w walked one, and failing that from the root, which reaches a directory above
// one that can't be searched, where ".." can't lead.
func (w *pathWalker) stat(dir string) (fs.FileInfo, error) {
	if w.wd != "" {
		if fi, err := os.Stat(w.relPath(dir)); err == nil {
			return fi, nil
		}
	}
	return os.Stat(dir)
}

// walkAbs is walk for abs, an absolute path in the form absPath gives, from its root.
func (w *pathWalker) walkAbs(abs string) (named, resolved string, err error) {
	vol := volumeName(abs)
	return w.walk(vol+string(filepath.Separator), abs[len(vol):], false)
}

// walk walks rest from dir, an absolute, symlink-free directory, as walkPath describes, returning empty paths if visit
// stops it. If fromWD, dir is the working directory, from which what the walk finds is looked up until it restarts at a
// root.
func (w *pathWalker) walk(dir, rest string, fromWD bool) (named, resolved string, err error) {
	sep := string(filepath.Separator)
	vol := volumeName(dir)
	lookupPath := func(path string) string {
		if fromWD {
			return w.relPath(path)
		}
		return path
	}
	// done is the symlink-free part of the path walked so far, named through any junction in it, and rest is the part
	// still to walk. resolved is where done leads, and parents holds what resolved was before each name in done was
	// added. missing is how many names done had before one that isn't there was added, or -1 if all of them are there.
	done := dir
	resolved = done
	var parents []string
	missing := -1
	for rest != "" {
		var name string
		name, rest, _ = strings.Cut(rest, sep)
		switch name {
		case "", ".":
			continue
		case "..":
			if len(done) > len(vol)+1 {
				done = done[:max(strings.LastIndex(done, sep), len(vol)+1)]
				if n := len(parents); n > 0 {
					resolved, parents = parents[n-1], parents[:n-1]
				} else {
					// Above where the walk started, which only a walk from the working directory climbs: to one of its
					// ancestors, which leads where it is named, and which the OS passes through.
					resolved = done
					if w.visit != nil {
						var stopped bool
						if stopped, err = w.visitDir(lookupPath(done)); err != nil || stopped {
							return "", "", err
						}
					}
				}
				if len(parents) <= missing {
					missing = -1
				}
			} else if runtime.GOOS == WindowsOS {
				// This ".." is from a relative link target, as absPath leaves none in path.
				return "", "", errs.Newf("a symlink in %s leads above the volume root", w.path)
			}
			continue
		}
		p := filepath.Join(done, name)
		// Windows adds the stream suffix of a link's name to its target, so the last name is looked up without it, and
		// as given only if it isn't a link. A name before it leads on only if it picks a directory's index stream,
		// which Lstat reports as the directory or link itself.
		file, stream, hasStream := cutStream(p)
		if !hasStream || rest != "" {
			file, hasStream = p, false
		}
		var fi fs.FileInfo
		var lstatErr error
		lookup := lookupPath(file)
		if missing >= 0 {
			// Nothing is beneath what isn't there, so file, whose path may be too long, isn't looked up.
			lstatErr = &fs.PathError{Op: "lstat", Path: file, Err: syscall.ENOENT}
		} else if fi, lstatErr = os.Lstat(lookup); lstatErr != nil {
			// The path looked up may be longer than the OS takes, though path, which the OS resolves a name at a time,
			// is not, so what is there can't be told. Any other failure is where the OS fails to resolve path too,
			// such as at a directory it can't search, so that path leads no further.
			if isTooLong(lookup, lstatErr) {
				return "", "", errs.Wrap(&lookupError{err: lstatErr})
			}
			fi = nil
		}
		if w.visit != nil && w.visit(fi) {
			w.stopped = true
			return "", "", nil
		}
		var target string
		var isLink, junction bool
		if fi != nil {
			if target, isLink, junction, err = readLink(lookup, fi); err != nil {
				return "", "", errs.Wrap(err)
			}
		}
		if !isLink {
			if junction && w.visit != nil {
				// Its server follows it, so of what it leads through, only where that ends can be seen.
				end, statErr := os.Stat(lookup)
				if statErr != nil {
					end = nil
				}
				if w.visit(end) {
					w.stopped = true
					return "", "", nil
				}
			}
			// Lstat reports some Windows reparse points as irregular rather than as directories, even when they are,
			// and with GODEBUG winsymlink=0, a junction, such as one readLink leaves for its server to follow, as a
			// symlink.
			if !w.mkdirs && rest != "" &&
				(fi == nil || (!fi.IsDir() && fi.Mode()&os.ModeIrregular == 0 && !junction)) {
				if lstatErr == nil {
					next, _, _ := strings.Cut(rest, sep)
					lstatErr = &fs.PathError{Op: "lstat", Path: p + sep + next, Err: syscall.ENOTDIR}
				}
				return "", "", errs.Wrap(lstatErr)
			}
			if missing < 0 && errors.Is(lstatErr, fs.ErrNotExist) {
				missing = len(parents)
			}
			parents = append(parents, resolved)
			done, resolved = p, filepath.Join(resolved, name)
			continue
		}
		w.links++
		if w.links > maxLinks || (w.links == 1 && w.visit == nil && tooManyLinks(w.abs)) {
			return "", "", errs.Newf("too many symlinks in %s", w.path)
		}
		if hasStream {
			target += ":" + stream
		}
		if junction {
			// Windows applies a relative symlink target beneath the junction to the path through it, so done goes on
			// through the junction's name, and only resolved from where its target leads. A stream of the junction is
			// named where it leads instead, as Windows opens one of the junction's own when not following links, and
			// fails to open it with FILE_FLAG_BACKUP_SEMANTICS.
			parents = append(parents, resolved)
			var through string
			if through, resolved, err = w.walkAbs(target); err != nil || w.stopped {
				return "", "", err
			}
			done = p
			if hasStream {
				done = through
			}
			continue
		}
		// readLink gives an absolute target with a leading separator, which restarts the walk at its root, from where the
		// OS too looks up what follows. A relative one goes on from the link's directory, even if its first name looks
		// like a drive, such as "C:x".
		if target != "" && os.IsPathSeparator(target[0]) {
			v := volumeName(target)
			if v != "" {
				vol = v
			}
			done, target = vol+sep, target[len(v):]
			resolved, parents = done, nil
			fromWD = false
		}
		rest = target + sep + rest
	}
	return done, resolved, nil
}

// joinPath is filepath.Join for a single name without cleaning the result, so a ".." in dir still applies to wherever
// a symlink before it leads.
func joinPath(dir, name string) string {
	if dir == filepath.VolumeName(dir) || os.IsPathSeparator(dir[len(dir)-1]) {
		return dir + name
	}
	return dir + string(filepath.Separator) + name
}

// splitName splits path after its last separator, without cleaning it, into the directory, "" for the current one, and
// the name in it.
func splitName(path string) (dir, name string) {
	i := len(path)
	for i > len(filepath.VolumeName(path)) && !os.IsPathSeparator(path[i-1]) {
		i--
	}
	return path[:i], path[i:]
}

// parentDir returns the directory holding path, or "" if that is the current directory or a root, which already
// exists. Unlike filepath.Dir, it doesn't clean the result, so a ".." in it still applies to wherever a symlink before
// it leads.
func parentDir(path string) string {
	i := len(path) - 1
	for i >= 0 && os.IsPathSeparator(path[i]) {
		i--
	}
	for i >= 0 && !os.IsPathSeparator(path[i]) {
		i--
	}
	if i <= len(filepath.VolumeName(path)) {
		return ""
	}
	return path[:i]
}

// mkdirParents creates any missing parent directories of path with the mode 0o755, masked, with owner rwx forced, so a
// mask clearing those bits can't keep path itself from being created. It returns a function that removes those it
// created, any that are still empty, for when path can't be created after all.
func mkdirParents(path string, mask fs.FileMode) (undo func(), err error) {
	var missing, created []string
	for dir := parentDir(path); dir != ""; dir = parentDir(dir) {
		if _, statErr := os.Stat(dir); !errors.Is(statErr, fs.ErrNotExist) {
			break
		}
		missing = append(missing, dir)
	}
	undo = func() {
		for i := len(created) - 1; i >= 0; i-- {
			_ = os.Remove(created[i]) //nolint:errcheck // best-effort cleanup; one no longer empty is kept
		}
	}
	// From the top down, as by os.MkdirAll. One there by then, as one through a ".." after another just created may be,
	// wasn't created here.
	for i := len(missing) - 1; i >= 0; i-- {
		if err = os.Mkdir(missing[i], (0o755&mask)|0o700); err == nil {
			created = append(created, missing[i])
			continue
		}
		if fi, statErr := os.Stat(missing[i]); statErr != nil || !fi.IsDir() {
			undo()
			return nil, errs.Wrap(err)
		}
	}
	return undo, nil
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
