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
// file. If src and dst are the same file, and on Windows the same stream of it, nothing is done.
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
		var same bool
		if same, err = sameFile(src, dst, srcInfo, dstInfo); err != nil || same {
			return err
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
// directory, regular file, or symlink. It is an error to copy a special file, such as a device or FIFO, a Windows
// junction, or a Windows symlink whose relative target Windows can only create as absolute, such as one starting with
// two separators, or whose absolute target isn't an NT path; a directory into its own subtree; a file onto a special
// file; a subdirectory or nested file onto a symlink or junction already in the destination; or a symlink onto anything
// it resolves through, such as its target, or on Windows, onto a stream of a file. A file is copied under a temporary
// name beside the destination, then renamed over it, so a destination file is left as it was if the copy fails, and one
// that is already the source file is left untouched.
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
	_, p, err := walkPath(path, true, nil)
	if err != nil {
		return false, err
	}
	// Climbed to the root of the volume volumeName gives, as filepath.Dir takes \\?\GLOBALROOT as the volume of an NT
	// device path, and so stops at the device rather than its root directory.
	root := len(volumeName(p)) + 1
	for len(p) > root {
		p = p[:max(strings.LastIndexByte(p, filepath.Separator), root)]
		if fi, statErr := os.Stat(p); statErr == nil && os.SameFile(fi, dirInfo) {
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
	if err = mkdirParents(dst, mask); err != nil {
		return err
	}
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
	if _, err = io.Copy(f, s); err != nil {
		return errs.Wrap(err)
	}
	return f.commit(func() error {
		// Without the owner write added, the copy gets the masked mode even over an existing dst, whose mode it
		// otherwise keeps, as Commit does.
		if mode|0o200 != mode {
			return f.chmod(mode)
		}
		return f.keepMode()
	})
}

func dirCopy(srcDir, dstDir string, srcMode, mask fs.FileMode) (err error) {
	// Win32 strips a trailing dot or space from the last name of a path that isn't in the \\?\ form, which absPath
	// gives, so the names joined to these are kept as they are.
	if runtime.GOOS == WindowsOS {
		if srcDir, err = absPath(srcDir); err != nil {
			return errs.Wrap(err)
		}
		if dstDir, err = absPath(dstDir); err != nil {
			return errs.Wrap(err)
		}
	}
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

func linkCopy(src, dst string, srcInfo fs.FileInfo, mask fs.FileMode) error {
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
		if !os.SameFile(linkInfo, dstInfo) && resolvesThrough(src, dstInfo) {
			return errs.Newf("cannot copy symlink %s onto %s, which it resolves through", src, dst)
		}
	}
	if err = mkdirParents(dst, mask); err != nil {
		return err
	}
	// Create the link under a temporary name in dst's directory first, so dst is left in place if the link can't be
	// created, as on Windows without the symlink privilege or Developer Mode. Then replace dst, matching the overwrite
	// behavior of the regular-file path, removing it first, as os.Rename can't replace a directory, or on Windows a
	// link to one.
	i := len(dst)
	for i > len(filepath.VolumeName(dst)) && !os.IsPathSeparator(dst[i-1]) {
		i--
	}
	var dir dirHandle
	if dir, err = openDir(dst[:i]); err != nil {
		return errs.Wrap(err)
	}
	defer xio.CloseIgnoringErrors(dir)
	name := dst[i:]
	tmp := "link" + rand.Text()
	if err = dir.symlink(s, tmp, srcInfo); err != nil {
		return errs.Wrap(err)
	}
	if err = dir.Remove(name); err == nil || os.IsNotExist(err) {
		err = dir.Rename(tmp, name)
	}
	if err != nil {
		_ = dir.Remove(tmp) //nolint:errcheck // best-effort cleanup; the original error is what matters
		return errs.Wrap(err)
	}
	return nil
}

// resolvesThrough reports whether resolving path visits the file info describes, as a directory or link on the way,
// including on the way to where a junction leads, or for one its server follows, where that ends, or as the file path
// ends at.
func resolvesThrough(path string, info fs.FileInfo) bool {
	found := false
	_, _, err := walkPath(path, false, func(fi fs.FileInfo) bool {
		found = fi != nil && os.SameFile(fi, info)
		return fi == nil || found
	})
	return err == nil && found
}

// walkPath follows path as the OS does, resolving its symlinks to the targets readLink gives, and applying each ".." to
// the directory reached so far rather than lexically, which differ when a symlink precedes it. Windows, though, removes
// ".." elements lexically, from path, unless it is in the \\?\ or \??\ form, which fails with one, and from each
// relative symlink target, before following any symlink in them, failing if one in a target leads above the volume
// root. It also applies a relative symlink target beneath a junction to the path through the junction rather than to
// where the junction leads, which it finds by walking the junction's target as a path of its own. It follows a link
// named with a stream suffix, such as "link.txt:s", by adding the suffix to the link's target. If mkdirs is true,
// anything not found is taken to be a directory still to be created; otherwise, the walk fails, as the OS would, when
// more of the path follows anything not found or known not to be a directory. visit, if not nil, is called with what is
// found at each step, links included, the steps through each junction's target too, or for a junction its server
// follows, where that ends, the file itself for a last name with a stream suffix, or with nil if nothing is found, and
// stops the walk by returning true. Otherwise, the absolute, symlink-free path that path leads to is returned, both
// named, with any junction in it left for the OS to follow, except one with a stream suffix, and resolved, with every
// junction replaced by where it leads. A junction on a remote volume, which its server follows, is taken as a
// directory. The walk fails, as the OS would, once it has followed more links than the OS does, which on Windows counts
// reparse points: the object manager symbolic links reaching the volume of path and of each absolute target, each
// symlink and junction, and to apply a relative symlink target, the reparse points of the junctions in the path to its
// directory, which Windows follows again. On Windows, the walk is in the \\?\ form absPath gives, which keeps Win32
// from stripping a trailing dot or space from the last name of each path looked up.
func walkPath(path string, mkdirs bool, visit func(fs.FileInfo) bool) (named, resolved string, err error) {
	abs, err := absPath(path)
	if err != nil {
		return "", "", errs.Wrap(err)
	}
	w := pathWalker{visit: visit, path: path, mkdirs: mkdirs, reparses: volumeReparses(abs)}
	return w.walk(abs)
}

// pathWalker is the state of a walkPath call, shared by the walks through the targets of the junctions it meets.
type pathWalker struct {
	visit    func(fs.FileInfo) bool
	path     string // the path walkPath was given
	reparses int    // the links followed so far, counted as walkPath describes
	mkdirs   bool
	stopped  bool // whether visit has stopped the walk
}

// walkStep is what a pathWalker's walk had reached before a name was added to the path walked.
type walkStep struct {
	resolved string // where the path walked led
	again    int    // the reparse points Windows counts in following the path walked again
}

// walk walks abs, an absolute path in the form absPath gives, as walkPath describes, returning empty paths if visit
// stops it.
func (w *pathWalker) walk(abs string) (named, resolved string, err error) {
	sep := string(filepath.Separator)
	vol := volumeName(abs)
	// done is the symlink-free part of the path walked so far, named through any junction in it, and rest is the part
	// still to walk. resolved is where done leads, and again is the number of reparse points of the junctions in done,
	// and in the paths to where they lead, which Windows follows again from the root of done's volume to apply a
	// relative symlink target. parents holds what these were before each name in done was added.
	done, rest := vol+sep, abs[len(vol):]
	resolved = done
	again := 0
	var parents []walkStep
	for rest != "" {
		var name string
		name, rest, _ = strings.Cut(rest, sep)
		switch name {
		case "", ".":
			continue
		case "..":
			if len(done) > len(vol)+1 {
				done = done[:max(strings.LastIndex(done, sep), len(vol)+1)]
				last := parents[len(parents)-1]
				resolved, again, parents = last.resolved, last.again, parents[:len(parents)-1]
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
		fi, lstatErr := os.Lstat(file)
		if lstatErr != nil {
			fi = nil
		}
		if w.visit != nil && w.visit(fi) {
			w.stopped = true
			return "", "", nil
		}
		var target string
		var reparses int
		var junction bool
		if fi != nil {
			if target, reparses, junction, err = readLink(file, fi); err != nil {
				return "", "", errs.Wrap(err)
			}
		}
		if reparses == 0 {
			if junction && w.visit != nil {
				// Its server follows it, so of what it leads through, only where that ends can be seen.
				end, statErr := os.Stat(file)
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
			parents = append(parents, walkStep{resolved: resolved, again: again})
			done, resolved = p, filepath.Join(resolved, name)
			continue
		}
		// readLink gives a target with a leading separator if it starts at a root, and without if it goes on from the
		// link's directory, which Windows follows again to apply it.
		relative := target == "" || !os.IsPathSeparator(target[0])
		w.reparses += reparses
		if relative {
			w.reparses += again
		}
		if w.reparses > maxReparses {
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
			parents = append(parents, walkStep{resolved: resolved, again: again})
			before := w.reparses
			var through string
			if through, resolved, err = w.walk(target); err != nil || w.stopped {
				return "", "", err
			}
			again += reparses + w.reparses - before
			done = p
			if hasStream {
				done = through
			}
			continue
		}
		// A target with a leading separator restarts the walk at its root. A relative one goes on from the link's
		// directory, even if its first name looks like a drive, such as "C:x".
		if !relative {
			v := volumeName(target)
			if v != "" {
				vol = v
			}
			done, target = vol+sep, target[len(v):]
			resolved, parents, again = done, nil, 0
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
