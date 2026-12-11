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
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/xos"
)

func TestIsDir(t *testing.T) {
	c := check.New(t)

	tmpDir := t.TempDir()
	c.True(xos.IsDir(tmpDir))

	file := filepath.Join(tmpDir, "isdir-regular.txt")
	c.False(xos.IsDir(file))

	c.NoError(os.WriteFile(file, []byte("test content"), 0o644))
	c.False(xos.IsDir(file))
}

func TestFileExists(t *testing.T) {
	c := check.New(t)

	tmpDir := t.TempDir()
	c.False(xos.FileExists(tmpDir))

	file := filepath.Join(tmpDir, "fileexists-regular.txt")
	c.False(xos.FileExists(file))

	c.NoError(os.WriteFile(file, []byte("test content"), 0o644))
	c.True(xos.FileExists(file))
}

func TestFileIsReadable(t *testing.T) {
	c := check.New(t)

	tmpDir := t.TempDir()
	c.False(xos.FileIsReadable(tmpDir))

	file := filepath.Join(tmpDir, "readable-regular.txt")
	c.False(xos.FileIsReadable(file))

	c.NoError(os.WriteFile(file, []byte("test content"), 0o644))
	c.True(xos.FileIsReadable(file))

	if runtime.GOOS != xos.WindowsOS { // Windows seems to ignore the write-only permission and give it read access too
		noReadFile := filepath.Join(tmpDir, "not-readable.txt")
		c.NoError(os.WriteFile(noReadFile, []byte("test content"), 0o200))
		c.False(xos.FileIsReadable(noReadFile))
	}
}

func TestMoveFile(t *testing.T) {
	c := check.New(t)

	tmpDir := t.TempDir()
	srcFile := filepath.Join(tmpDir, "source.txt")
	dstFile := filepath.Join(tmpDir, "dest.txt")
	c.HasError(xos.MoveFile(srcFile, dstFile))

	c.HasError(xos.MoveFile(tmpDir, dstFile))

	c.NoError(os.WriteFile(srcFile, []byte("test content"), 0o644))
	dstDir := filepath.Join(tmpDir, "destdir")
	c.NoError(os.MkdirAll(dstDir, 0o755))
	c.HasError(xos.MoveFile(srcFile, dstDir))

	dstFile = filepath.Join(tmpDir, "dest.txt")
	c.NoError(xos.MoveFile(srcFile, dstFile))
	c.False(xos.FileExists(srcFile))
	c.True(xos.FileExists(dstFile))
	content, err := os.ReadFile(dstFile)
	c.NoError(err)
	c.Equal("test content", string(content))

	srcFile = filepath.Join(tmpDir, "same.txt")
	c.NoError(os.WriteFile(srcFile, []byte("same content"), 0o644))
	c.NoError(xos.MoveFile(srcFile, srcFile))
	c.True(xos.FileExists(srcFile))

	// A name differing only in case, which on a file system that ignores case names the same file, is given to it.
	caseFile := filepath.Join(tmpDir, "case.txt")
	c.NoError(os.WriteFile(caseFile, []byte("case"), 0o644))
	c.NoError(xos.MoveFile(caseFile, filepath.Join(tmpDir, "CASE.txt")))
	entries, err := os.ReadDir(tmpDir)
	c.NoError(err)
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	c.True(slices.Contains(names, "CASE.txt") && !slices.Contains(names, "case.txt"), "names: %v", names)

	// Moving a file onto another of its streams, which share its file ID, fails, as rename can't, rather than doing
	// nothing.
	if runtime.GOOS == xos.WindowsOS {
		c.NoError(os.WriteFile(srcFile+":s", []byte("stream"), 0o644))
		c.HasError(xos.MoveFile(srcFile, srcFile+":s"))
		content, err = os.ReadFile(srcFile + ":s")
		c.NoError(err)
		c.Equal("stream", string(content))
	}

	dstFile = filepath.Join(tmpDir, "missing", "parent", "dest.txt")
	c.NoError(xos.MoveFile(srcFile, dstFile))
	c.False(xos.FileExists(srcFile))
	c.True(xos.FileExists(dstFile))

	if runtime.GOOS != xos.WindowsOS && os.Geteuid() != 0 { // Root and Windows ignore the read-only directory
		roDir := filepath.Join(tmpDir, "read-only")
		c.NoError(os.Mkdir(roDir, 0o755))
		srcFile = filepath.Join(roDir, "src.txt")
		c.NoError(os.WriteFile(srcFile, []byte("content"), 0o644))
		c.NoError(os.Chmod(roDir, 0o555))

		// A rename that fails for a reason other than crossing devices is reported rather than retried as
		// copy-then-remove, which would replace dst.
		dstFile = filepath.Join(tmpDir, "from-read-only.txt")
		c.NoError(os.WriteFile(dstFile, []byte("existing"), 0o644))
		c.HasError(xos.MoveFile(srcFile, dstFile))
		c.True(xos.FileExists(srcFile))
		content, err = os.ReadFile(dstFile)
		c.NoError(err)
		c.Equal("existing", string(content))

		// Nor are any missing parent directories of dst it creates left behind.
		c.HasError(xos.MoveFile(srcFile, filepath.Join(tmpDir, "new-parent", "sub", "dest.txt")))
		c.False(xos.IsDir(filepath.Join(tmpDir, "new-parent")), "the parent directories created must be removed")

		// A source that can't be removed after a cross-device copy has its copy removed. Only exercised where /dev/shm
		// or /tmp is on another filesystem; otherwise, the rename fails as above.
		for _, dir := range []string{"/dev/shm", "/tmp"} {
			otherDir, mkErr := os.MkdirTemp(dir, "xos-test-")
			if mkErr != nil {
				continue
			}
			t.Cleanup(func() { c.NoError(os.RemoveAll(otherDir)) })
			dstFile = filepath.Join(otherDir, "from-read-only.txt")
			c.HasError(xos.MoveFile(srcFile, dstFile), dir)
			c.True(xos.FileExists(srcFile), dir)
			c.False(xos.FileExists(dstFile), dir)
		}
		c.NoError(os.Chmod(roDir, 0o755))
	}
}

func TestCopy(t *testing.T) {
	c := check.New(t)

	tmpDir := t.TempDir()
	srcFile := filepath.Join(tmpDir, "src.txt")
	dstFile := filepath.Join(tmpDir, "dst.txt")
	content := []byte("test content")
	c.NoError(os.WriteFile(srcFile, content, 0o644))
	c.NoError(xos.Copy(srcFile, dstFile))
	copiedContent, err := os.ReadFile(dstFile)
	c.NoError(err)
	c.Equal(string(content), string(copiedContent))

	// Copying a file onto itself, by its own path or through a link to it, leaves it intact.
	sameFiles := []string{srcFile, filepath.Join(tmpDir, "src-hardlink.txt"), filepath.Join(tmpDir, "src-symlink.txt")}
	c.NoError(os.Link(srcFile, sameFiles[1]))
	symlinkOrSkip(t, srcFile, sameFiles[2])
	for _, same := range sameFiles {
		c.NoError(xos.Copy(srcFile, same))
		copiedContent, err = os.ReadFile(srcFile)
		c.NoError(err)
		c.Equal(string(content), string(copiedContent), same)
	}

	// Copying a file onto another of its streams, which share its file ID, copies it.
	if runtime.GOOS == xos.WindowsOS {
		c.NoError(os.WriteFile(srcFile+":s", []byte("stream"), 0o644))
		c.NoError(xos.Copy(srcFile, srcFile+":s"))
		copiedContent, err = os.ReadFile(srcFile + ":s")
		c.NoError(err)
		c.Equal(string(content), string(copiedContent))
	}

	srcDir := filepath.Join(tmpDir, "srcdir")
	dstDir := filepath.Join(tmpDir, "dstdir")
	c.NoError(os.MkdirAll(srcDir, 0o755))
	c.NoError(os.WriteFile(filepath.Join(srcDir, "file.txt"), content, 0o644))
	c.NoError(xos.Copy(srcDir, dstDir))
	copiedContent, err = os.ReadFile(filepath.Join(dstDir, "file.txt"))
	c.NoError(err)
	c.Equal(string(content), string(copiedContent))

	// A ".." after a symlink in src or dst applies to where the symlink leads, as it does for the OS.
	if runtime.GOOS != xos.WindowsOS {
		realDir := filepath.Join(tmpDir, "real")
		c.NoError(os.MkdirAll(filepath.Join(realDir, "deep"), 0o755))
		c.NoError(xos.Copy(srcDir, filepath.Join(realDir, "in")))
		deepLink := filepath.Join(tmpDir, "deep-link")
		c.NoError(os.Symlink(filepath.Join(realDir, "deep"), deepLink))
		c.NoError(xos.Copy(deepLink+"/../in", deepLink+"/../out"))
		copiedContent, err = os.ReadFile(filepath.Join(realDir, "out", "file.txt"))
		c.NoError(err)
		c.Equal(string(content), string(copiedContent))
		c.False(xos.IsDir(filepath.Join(tmpDir, "out")))
	}

	// Copying a directory into its own subtree, directly or through a symlink, fails without creating anything.
	srcDirLink := filepath.Join(tmpDir, "srcdir-link")
	c.NoError(os.Symlink(srcDir, srcDirLink))
	intoSelf := []string{filepath.Join(srcDir, "sub"), filepath.Join(srcDirLink, "sub")}
	if runtime.GOOS != xos.WindowsOS { // Windows removes the ".." lexically
		c.NoError(os.Mkdir(filepath.Join(srcDir, "deep"), 0o755))
		srcDeepLink := filepath.Join(tmpDir, "srcdir-deep-link")
		c.NoError(os.Symlink(filepath.Join(srcDir, "deep"), srcDeepLink))
		intoSelf = append(intoSelf, srcDeepLink+"/../sub")
	}
	for _, dst := range intoSelf {
		c.HasError(xos.Copy(srcDir, dst), dst)
		c.False(xos.IsDir(filepath.Join(srcDir, "sub")), dst)
	}

	// A symlink nested in an existing destination is not copied through, as it may lead back into the source.
	c.NoError(os.MkdirAll(filepath.Join(srcDir, "x", "y"), 0o755))
	c.NoError(os.WriteFile(filepath.Join(srcDir, "y.txt"), []byte("y"), 0o644))
	for _, one := range []struct{ name, target string }{
		{name: "x", target: filepath.Join("x", "y")},
		{name: "file.txt", target: "y.txt"},
	} {
		linkedDst := filepath.Join(tmpDir, "linked-dst-"+one.name)
		c.NoError(os.Mkdir(linkedDst, 0o755))
		c.NoError(os.Symlink(filepath.Join(srcDir, one.target), filepath.Join(linkedDst, one.name)))
		c.HasError(xos.Copy(srcDir, linkedDst), one.name)
	}
	c.False(xos.IsDir(filepath.Join(srcDir, "x", "y", "y")))
	copiedContent, err = os.ReadFile(filepath.Join(srcDir, "y.txt"))
	c.NoError(err)
	c.Equal("y", string(copiedContent))

	// A junction is not copied, leaving the file it would replace intact, and one nested in an existing destination is
	// not copied through, leaving what it leads to intact.
	if runtime.GOOS == xos.WindowsOS {
		outside := filepath.Join(tmpDir, "outside")
		c.NoError(os.Mkdir(outside, 0o755))
		c.NoError(os.WriteFile(filepath.Join(outside, "f.txt"), []byte("outside"), 0o644))
		junction := filepath.Join(tmpDir, "junction")
		createJunction(t, junction, `\??\`+outside)
		dstFile = filepath.Join(tmpDir, "junction-copy.txt")
		c.NoError(os.WriteFile(dstFile, content, 0o644))
		c.HasError(xos.Copy(junction, dstFile))
		copiedContent, err = os.ReadFile(dstFile)
		c.NoError(err)
		c.Equal(string(content), string(copiedContent))
		// With this setting, Lstat reports a junction as a symlink rather than as irregular.
		t.Run("winsymlink=0", func(t *testing.T) {
			t.Setenv("GODEBUG", "winsymlink=0")
			sc := check.New(t)
			sc.HasError(xos.Copy(junction, dstFile))
			data, readErr := os.ReadFile(dstFile)
			sc.NoError(readErr)
			sc.Equal(string(content), string(data))
		})

		junctionSrc := filepath.Join(tmpDir, "junction-src")
		c.NoError(os.MkdirAll(filepath.Join(junctionSrc, "a"), 0o755))
		c.NoError(os.WriteFile(filepath.Join(junctionSrc, "a", "f.txt"), []byte("new"), 0o644))
		junctionDst := filepath.Join(tmpDir, "junction-dst")
		c.NoError(os.Mkdir(junctionDst, 0o755))
		createJunction(t, filepath.Join(junctionDst, "a"), `\??\`+outside)
		c.HasError(xos.Copy(junctionSrc, junctionDst))
		copiedContent, err = os.ReadFile(filepath.Join(outside, "f.txt"))
		c.NoError(err)
		c.Equal("outside", string(copiedContent))

		// Copying a directory into its own subtree through a junction leading below its top fails without creating
		// anything.
		srcDirJunction := filepath.Join(tmpDir, "srcdir-x-junction")
		createJunction(t, srcDirJunction, `\??\`+filepath.Join(srcDir, "x"))
		c.HasError(xos.Copy(srcDir, filepath.Join(srcDirJunction, "sub")))
		c.False(xos.IsDir(filepath.Join(srcDir, "x", "sub")))

		// Copying a volume's root into its own subtree on the NT device behind it fails as such. The destination is
		// beneath a file, so that if this isn't detected, the copy fails at once rather than copying the volume.
		root := filepath.VolumeName(tmpDir) + `\`
		err = xos.Copy(root, `\\?\GLOBALROOT`+ntDevicePath(t, srcFile)+`\sub`)
		c.True(err != nil && strings.Contains(err.Error(), "own subtree"), "copying %s into itself must be refused: %v",
			root, err)

		// Names Win32 would strip a trailing dot or space from are copied as they are.
		dotSrc := filepath.Join(tmpDir, "dot-src")
		c.NoError(os.Mkdir(dotSrc, 0o755))
		dotNames := []string{"a", "a.", "a "}
		for _, name := range dotNames {
			c.NoError(os.WriteFile(`\\?\`+filepath.Join(dotSrc, name), []byte(name), 0o644))
		}
		dotDst := filepath.Join(tmpDir, "dot-dst")
		c.NoError(xos.Copy(dotSrc, dotDst))
		for _, name := range dotNames {
			copiedContent, err = os.ReadFile(`\\?\` + filepath.Join(dotDst, name))
			c.NoError(err, "%q", name)
			c.Equal(name, string(copiedContent))
		}

		// A symlink is not copied onto a symlink or directory it resolves through on the way to where a junction leads,
		// which would be replaced by a link through itself.
		throughDir := filepath.Join(tmpDir, "through")
		c.NoError(os.MkdirAll(filepath.Join(throughDir, "real", "deep"), 0o755))
		dirLink := filepath.Join(throughDir, "dir-link")
		c.NoError(os.Symlink("real", dirLink))
		createJunction(t, filepath.Join(tmpDir, "deep-junction"), `\??\`+filepath.Join(dirLink, "deep"))
		deepJunctionLink := filepath.Join(tmpDir, "deep-junction-link")
		c.NoError(os.Symlink(filepath.Join("deep-junction", "f.txt"), deepJunctionLink))
		c.HasError(xos.Copy(deepJunctionLink, dirLink))
		var linkTarget string
		linkTarget, err = os.Readlink(dirLink)
		c.NoError(err)
		c.Equal("real", linkTarget)

		emptyDir := filepath.Join(throughDir, "empty")
		c.NoError(os.Mkdir(emptyDir, 0o755))
		createJunction(t, filepath.Join(tmpDir, "empty-junction"), `\??\`+emptyDir)
		emptyJunctionLink := filepath.Join(tmpDir, "empty-junction-link")
		c.NoError(os.Symlink(filepath.Join("empty-junction", "f.txt"), emptyJunctionLink))
		c.HasError(xos.Copy(emptyJunctionLink, emptyDir))
		var emptyInfo os.FileInfo
		emptyInfo, err = os.Lstat(emptyDir)
		c.NoError(err)
		c.True(err == nil && emptyInfo.IsDir())

		// Nor where the junction is on a remote volume, whose server follows it.
		err = xos.Copy(adminSharePath(t, emptyJunctionLink), adminSharePath(t, emptyDir))
		c.True(err != nil && strings.Contains(err.Error(), "resolves through"),
			"copying a symlink onto a directory it resolves through on a share must be refused: %v", err)
		emptyInfo, err = os.Lstat(emptyDir)
		c.NoError(err)
		c.True(err == nil && emptyInfo.IsDir())
	}

	// A copy of a symlink to a directory that doesn't exist yet leads to the directory once it does, though Windows
	// creates a symlink to a directory differently from one to a file.
	laterDir := filepath.Join(tmpDir, "later")
	c.NoError(os.Mkdir(laterDir, 0o755))
	laterLink := filepath.Join(tmpDir, "later-link")
	c.NoError(os.Symlink("later", laterLink))
	c.NoError(os.Remove(laterDir))
	laterCopy := filepath.Join(tmpDir, "later-link-copy")
	c.NoError(xos.Copy(laterLink, laterCopy))
	c.NoError(os.Mkdir(laterDir, 0o755))
	c.True(xos.IsDir(laterCopy), "the copy must lead to the directory")

	if runtime.GOOS != xos.WindowsOS { // TestCopySymlinkReplacesDestinationAndCreatesParents covers this on Windows
		srcLink := filepath.Join(tmpDir, "link.txt")
		dstLink := filepath.Join(tmpDir, "copylink.txt")
		c.NoError(os.Symlink(srcFile, srcLink))
		c.NoError(xos.Copy(srcLink, dstLink))
		var linkTarget, origTarget string
		linkTarget, err = os.Readlink(dstLink)
		c.NoError(err)
		origTarget, err = os.Readlink(srcLink)
		c.NoError(err)
		c.Equal(origTarget, linkTarget)
	}

	c.HasError(xos.Copy(filepath.Join(tmpDir, "nonexistent"), dstFile))

	if runtime.GOOS != xos.WindowsOS { // Special files, such as devices and FIFOs, are rejected rather than read
		c.HasError(xos.Copy(os.DevNull, filepath.Join(tmpDir, "devnull")))
	}

	// A file whose size isn't that of what reading it gives, as in /proc and /sys, or that can't seek, whatever its size,
	// as in debugfs and efivarfs, is copied as reading it gives.
	if runtime.GOOS == xos.LinuxOS {
		for _, src := range []string{
			"/proc/version",
			"/sys/devices/system/cpu/possible",
			"/sys/kernel/debug/fault_around_bytes",
			"/sys/firmware/efi/efivars/BootCurrent-8be4df61-93ca-11d2-aa0d-00e098032b8c",
		} {
			want, readErr := os.ReadFile(src)
			if errors.Is(readErr, fs.ErrNotExist) || errors.Is(readErr, fs.ErrPermission) {
				continue // as its file system isn't mounted, or, as for debugfs, the process isn't root
			}
			c.NoError(readErr)
			dstFile = filepath.Join(tmpDir, filepath.Base(src))
			c.NoError(xos.Copy(src, dstFile), src)
			copiedContent, err = os.ReadFile(dstFile)
			c.NoError(err)
			c.Equal(string(want), string(copiedContent), src)
		}
	}

	setUmask(t, 0o022) // which leaves a new file the mode asked for, but for group and others' write
	srcFile = filepath.Join(tmpDir, "src-no-write.txt")
	dstFile = filepath.Join(tmpDir, "dst-no-write.txt")
	c.NoError(os.WriteFile(srcFile, content, 0o444))
	c.NoError(xos.Copy(srcFile, dstFile))
	copiedContent, err = os.ReadFile(dstFile)
	c.NoError(err)
	c.Equal(string(content), string(copiedContent))
	var fi os.FileInfo
	fi, err = os.Stat(dstFile)
	c.NoError(err)
	c.Equal(fs.FileMode(0o444), fi.Mode())

	// A special file, such as a device or FIFO, is neither replaced as the destination, nor given the copy's mode.
	if runtime.GOOS != xos.WindowsOS {
		fifo := filepath.Join(tmpDir, "fifo")
		c.NoError(exec.Command("mkfifo", fifo).Run())
		c.NoError(os.Chmod(fifo, 0o644))
		c.HasError(xos.Copy(srcFile, fifo))
		fi, err = os.Lstat(fifo)
		c.NoError(err)
		c.Equal(fs.ModeNamedPipe|0o644, fi.Mode())
	}
}

// TestCopyWithMaskClearingOwnerWrite verifies that a mask which strips the owner's write bit does not abort a copy
// partway. Before the fix, destination directories were created without owner write, so creating files inside them
// failed with a permission error.
func TestCopyWithMaskClearingOwnerWrite(t *testing.T) {
	if runtime.GOOS == xos.WindowsOS {
		t.Skip("POSIX permission semantics not applicable on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root bypasses permission checks, so the masked-copy scenario cannot be exercised")
	}
	c := check.New(t)
	setUmask(t, 0o022) // which leaves the copies the modes asked for, as the source tree has no group or other write

	// Build a small source tree and normalize its modes so the assertions are deterministic regardless of umask.
	srcDir := filepath.Join(t.TempDir(), "src")
	c.NoError(os.MkdirAll(filepath.Join(srcDir, "sub"), 0o755))
	content := []byte("payload")
	c.NoError(os.WriteFile(filepath.Join(srcDir, "file.txt"), content, 0o644))
	c.NoError(os.WriteFile(filepath.Join(srcDir, "sub", "nested.txt"), content, 0o644))
	c.NoError(os.Chmod(filepath.Join(srcDir, "sub"), 0o755))
	c.NoError(os.Chmod(srcDir, 0o755))

	dstDir := filepath.Join(t.TempDir(), "dst")
	// Restore owner write on the copied directories so t.TempDir cleanup can remove the tree. Registered after
	// t.TempDir, so it runs before the temp dir removal (cleanups run in LIFO order).
	t.Cleanup(func() {
		c.NoError(os.Chmod(dstDir, 0o700))
		c.NoError(os.Chmod(filepath.Join(dstDir, "sub"), 0o700))
	})

	// Mask 0o577 clears the owner write bit (0o755 & 0o577 == 0o555 for dirs, 0o644 & 0o577 == 0o444 for files).
	c.NoError(xos.CopyWithMask(srcDir, dstDir, 0o577))

	got, err := os.ReadFile(filepath.Join(dstDir, "file.txt"))
	c.NoError(err)
	c.Equal(string(content), string(got))
	got, err = os.ReadFile(filepath.Join(dstDir, "sub", "nested.txt"))
	c.NoError(err)
	c.Equal(string(content), string(got))

	fi, err := os.Stat(dstDir)
	c.NoError(err)
	c.Equal(fs.FileMode(0o555), fi.Mode().Perm())
	fi, err = os.Stat(filepath.Join(dstDir, "sub"))
	c.NoError(err)
	c.Equal(fs.FileMode(0o555), fi.Mode().Perm())

	fi, err = os.Stat(filepath.Join(dstDir, "file.txt"))
	c.NoError(err)
	c.Equal(fs.FileMode(0o444), fi.Mode().Perm())

	// Missing parents of a file or symlink destination must also remain usable.
	parentsDir := t.TempDir()
	dstFile := filepath.Join(parentsDir, "out", "new", "file.txt")
	c.NoError(xos.CopyWithMask(filepath.Join(srcDir, "file.txt"), dstFile, 0o577))
	got, err = os.ReadFile(dstFile)
	c.NoError(err)
	c.Equal(string(content), string(got))
	srcLink := filepath.Join(parentsDir, "link")
	c.NoError(os.Symlink("file.txt", srcLink))
	dstLink := filepath.Join(parentsDir, "out-link", "new", "link")
	c.NoError(xos.CopyWithMask(srcLink, dstLink, 0o577))
	var target string
	target, err = os.Readlink(dstLink)
	c.NoError(err)
	c.Equal("file.txt", target)
}

// TestFailedCopyLeavesDestination verifies that a file copy that fails, as its source can't be opened or partway
// through, creates no destination, and leaves an existing one intact, along with any symlink it is reached through.
func TestFailedCopyLeavesDestination(t *testing.T) {
	for _, failure := range []struct {
		copy func(t *testing.T, src, dst string) error
		name string
	}{
		{
			name: "unreadable source",
			copy: func(t *testing.T, src, dst string) error {
				makeUnreadable(t, src)
				return xos.Copy(src, dst)
			},
		},
		{
			name: "copy failing partway",
			copy: func(t *testing.T, src, dst string) (err error) {
				limit := fileSizeLimit(t)
				if err = os.WriteFile(src, make([]byte, limit+1), 0o644); err != nil {
					t.Fatal(err)
				}
				limitFileSize(t, limit, func() { err = xos.Copy(src, dst) })
				return err
			},
		},
	} {
		for _, dst := range []struct {
			name     string
			link     string // If not "", the destination is a symlink to this.
			parent   string // If not "", the destination is in this directory, missing, beneath another one.
			existing bool   // Whether what the destination leads to exists.
		}{
			{name: "missing destination"},
			{name: "missing destination in missing directories", parent: "sub"},
			{name: "existing destination", existing: true},
			{name: "symlink", link: "target.txt", existing: true},
			{name: "dangling symlink", link: "target.txt"},
		} {
			t.Run(failure.name+" onto "+dst.name, func(t *testing.T) {
				c := check.New(t)
				dir := c.TempDir()
				src := filepath.Join(dir, "src.txt")
				c.NoError(os.WriteFile(src, []byte("payload"), 0o644))
				dstFile := filepath.Join(dir, "dst.txt")
				if dst.parent != "" {
					dstFile = filepath.Join(dir, "missing", dst.parent, "dst.txt")
				}
				target := dstFile
				if dst.link != "" {
					symlinkOrSkip(t, dst.link, dstFile)
					target = filepath.Join(dir, dst.link)
				}
				if dst.existing {
					c.NoError(os.WriteFile(target, []byte("existing content"), 0o644))
				}
				c.HasError(failure.copy(t, src, dstFile))
				if dst.link != "" {
					link, err := os.Readlink(dstFile)
					c.NoError(err, "the symlink must be left in place")
					c.Equal(dst.link, link)
				}
				// Checked by length, as a partial copy is too long to show.
				content, err := os.ReadFile(target)
				if dst.existing {
					c.NoError(err)
					c.True(string(content) == "existing content", "it must be left intact, not %d bytes", len(content))
				} else {
					c.True(errors.Is(err, fs.ErrNotExist), "nothing may be created, not %d bytes: %v", len(content),
						err)
				}
				if dst.parent != "" {
					c.False(xos.IsDir(filepath.Join(dir, "missing")), "no directory may be created")
				}
			})
		}
	}
}

// TestCopySymlinkReplacesDestinationAndCreatesParents verifies that copying a symlink overwrites an existing
// destination other than one it resolves through, matching the overwrite behavior of the regular-file path and making
// tree copies containing symlinks idempotent, that it leaves the destination in place if the link can't be created
// there, that it needs no path longer than the destination's, nor to read the destination's directory, and that it
// creates any missing parent directories of the destination.
func TestCopySymlinkReplacesDestinationAndCreatesParents(t *testing.T) {
	c := check.New(t)

	tmpDir := t.TempDir()
	target := filepath.Join(tmpDir, "target.txt")
	c.NoError(os.WriteFile(target, []byte("content"), 0o644))
	srcLink := filepath.Join(tmpDir, "src-link")
	symlinkOrSkip(t, target, srcLink)

	// Destination is an existing symlink pointing elsewhere (the re-copy / idempotency case).
	otherTarget := filepath.Join(tmpDir, "other.txt")
	c.NoError(os.WriteFile(otherTarget, []byte("other"), 0o644))
	dstLink := filepath.Join(tmpDir, "dst-link")
	c.NoError(os.Symlink(otherTarget, dstLink))
	c.NoError(xos.Copy(srcLink, dstLink))
	got, err := os.Readlink(dstLink)
	c.NoError(err)
	c.Equal(target, got)

	// Destination is an existing regular file.
	dstFile := filepath.Join(tmpDir, "dst-file")
	c.NoError(os.WriteFile(dstFile, []byte("existing"), 0o644))
	c.NoError(xos.Copy(srcLink, dstFile))
	got, err = os.Readlink(dstFile)
	c.NoError(err)
	c.Equal(target, got)

	// Destination is a file the source only appears to lead to, as the OS fails at the regular file before the "..".
	// Windows removes the ".." lexically, so there it does lead to the file, as TestCopySymlinkResolvesTargetAsOSDoes
	// checks.
	if runtime.GOOS != xos.WindowsOS {
		behindFile := filepath.Join(tmpDir, "behind-file")
		c.NoError(os.WriteFile(behindFile, []byte("existing"), 0o644))
		brokenLink := filepath.Join(tmpDir, "broken-link")
		c.NoError(os.Symlink("target.txt/../behind-file", brokenLink))
		c.NoError(xos.Copy(brokenLink, behindFile))
		got, err = os.Readlink(behindFile)
		c.NoError(err)
		c.Equal("target.txt/../behind-file", got)
	}

	// Destination is a file the source doesn't lead to, as the OS fails to resolve it at a directory it can't search.
	if runtime.GOOS != xos.WindowsOS && os.Geteuid() != 0 { // root searches a directory whatever its permissions
		unsearchable := filepath.Join(tmpDir, "unsearchable")
		c.NoError(os.Mkdir(unsearchable, 0o755))
		c.NoError(os.WriteFile(filepath.Join(unsearchable, "x"), nil, 0o644))
		unsearchableLink := filepath.Join(tmpDir, "unsearchable-link")
		c.NoError(os.Symlink(filepath.Join("unsearchable", "x"), unsearchableLink))
		beyondFile := filepath.Join(tmpDir, "beyond-file")
		c.NoError(os.WriteFile(beyondFile, []byte("existing"), 0o644))
		c.NoError(os.Chmod(unsearchable, 0))
		// Registered after t.TempDir, so it runs before tmpDir is removed, which needs it.
		t.Cleanup(func() { c.NoError(os.Chmod(unsearchable, 0o755)) })
		c.NoError(xos.Copy(unsearchableLink, beyondFile))
		got, err = os.Readlink(beyondFile)
		c.NoError(err)
		c.Equal(filepath.Join("unsearchable", "x"), got)
	}

	// Destination is an empty directory named with a trailing separator, where no link can be created.
	emptyDir := filepath.Join(tmpDir, "empty-dir")
	c.NoError(os.Mkdir(emptyDir, 0o755))
	c.HasError(xos.Copy(srcLink, emptyDir+string(filepath.Separator)))
	entries, err := os.ReadDir(emptyDir)
	c.NoError(err, "the destination must be left in place")
	c.Equal(0, len(entries), "the destination must be left as it was")

	// Destination is in missing directories, named with a trailing separator, where no link can be created, which
	// leaves none of the directories created for it.
	c.HasError(xos.Copy(srcLink, filepath.Join(tmpDir, "missing", "sub")+string(filepath.Separator)))
	c.False(xos.IsDir(filepath.Join(tmpDir, "missing")), "the parent directories created must be removed")

	// Destination is a file that can be removed, in a directory where no link can be created, which the test sets up
	// only on Windows.
	if runtime.GOOS == xos.WindowsOS {
		lockedDir := filepath.Join(tmpDir, "locked")
		c.NoError(os.Mkdir(lockedDir, 0o755))
		lockedFile := filepath.Join(lockedDir, "file.txt")
		c.NoError(os.WriteFile(lockedFile, []byte("existing"), 0o644))
		denyCreating(t, lockedDir)
		c.HasError(xos.Copy(srcLink, lockedFile))
		var data []byte
		data, err = os.ReadFile(lockedFile)
		c.NoError(err, "the destination must be left in place")
		c.Equal("existing", string(data), "the destination must be left as it was")

		// Destination is a stream of a file, which can't be made a symlink, or the file's default stream.
		streamFile := filepath.Join(tmpDir, "stream-file.txt")
		c.NoError(os.WriteFile(streamFile, []byte("file"), 0o644))
		c.NoError(os.WriteFile(streamFile+":s", []byte("stream"), 0o644))
		for stream, want := range map[string]string{":s": "stream", "::$DATA": "file"} {
			c.HasError(xos.Copy(srcLink, streamFile+stream), stream)
			data, err = os.ReadFile(streamFile + stream)
			c.NoError(err, "%s: the destination must be left in place", stream)
			c.Equal(want, string(data), "%s: the destination must be left as it was", stream)
		}
	}

	// Destination's parent directories do not exist yet.
	dstNested := filepath.Join(tmpDir, "sub", "nested", "dst-link")
	c.NoError(xos.Copy(srcLink, dstNested))
	got, err = os.Readlink(dstNested)
	c.NoError(err)
	c.Equal(target, got)

	// Destination's path is as long as the OS takes, with a short last name, leaving no room for a longer one.
	if runtime.GOOS != xos.WindowsOS { // Windows has no such limit for os to work within
		// Without symlinks, as macOS fails a path that would be too long with a symlink's target in place of its name.
		var realDir string
		realDir, err = filepath.EvalSymlinks(tmpDir)
		c.NoError(err)
		longDst := filepath.Join(realDir, longPath(maxPathLen(t)-len(realDir)-3), "a")
		c.NoError(os.MkdirAll(filepath.Dir(longDst), 0o755))
		c.NoError(xos.Copy(srcLink, longDst))
		got, err = os.Readlink(longDst)
		c.NoError(err)
		c.Equal(target, got)
	}

	// Destination is in a drop box, a directory that can be written and searched, but not read.
	if runtime.GOOS != xos.WindowsOS && os.Geteuid() != 0 { // root reads a directory whatever its permissions
		dropBox := filepath.Join(tmpDir, "drop-box")
		c.NoError(os.Mkdir(dropBox, 0o755))
		c.NoError(os.Chmod(dropBox, 0o300))
		// Registered after t.TempDir, so it runs before tmpDir is removed, which needs it.
		t.Cleanup(func() { c.NoError(os.Chmod(dropBox, 0o755)) })
		dropped := filepath.Join(dropBox, "dst-link")
		c.NoError(xos.Copy(srcLink, dropped))
		got, err = os.Readlink(dropped)
		c.NoError(err)
		c.Equal(target, got)
	}

	// Destination is the symlink itself.
	c.NoError(xos.Copy(srcLink, srcLink))
	got, err = os.Readlink(srcLink)
	c.NoError(err)
	c.Equal(target, got)

	// Destination is the symlink's own target, which would be lost if replaced.
	c.HasError(xos.Copy(srcLink, target))
	var content []byte
	content, err = os.ReadFile(target)
	c.NoError(err)
	c.Equal("content", string(content))

	// Destination is a symlink the source resolves through, in its chain or as a directory on the way, which would be
	// replaced by a link through itself.
	c.NoError(os.Symlink("target.txt", filepath.Join(tmpDir, "chain2")))
	c.NoError(os.Symlink("chain2", filepath.Join(tmpDir, "chain1")))
	c.NoError(os.Mkdir(filepath.Join(tmpDir, "real"), 0o755))
	c.NoError(os.WriteFile(filepath.Join(tmpDir, "real", "a.txt"), []byte("a"), 0o644))
	c.NoError(os.Symlink("real", filepath.Join(tmpDir, "dir-link")))
	c.NoError(os.Symlink(filepath.Join("dir-link", "a.txt"), filepath.Join(tmpDir, "via-dir-link")))
	c.NoError(os.Mkdir(filepath.Join(tmpDir, "real", "deep"), 0o755))
	c.NoError(os.Symlink(filepath.Join("real", "deep"), filepath.Join(tmpDir, "deep-link")))
	c.NoError(os.Symlink(filepath.Join("..", "chain2"), filepath.Join(tmpDir, "real", "up-link")))
	for _, one := range []struct {
		src, dst, dstTarget string
		posix               bool // Windows removes the ".." lexically, so src doesn't exist there.
	}{
		{src: "chain1", dst: "chain2", dstTarget: "target.txt"},
		{src: "via-dir-link", dst: "dir-link", dstTarget: "real"},
		// The ".." leads from real/deep to real.
		{src: "deep-link/../up-link", dst: "chain2", dstTarget: "target.txt", posix: true},
	} {
		if one.posix && runtime.GOOS == xos.WindowsOS {
			continue
		}
		c.HasError(xos.Copy(tmpDir+"/"+one.src, filepath.Join(tmpDir, one.dst)), one.src)
		got, err = os.Readlink(filepath.Join(tmpDir, one.dst))
		c.NoError(err, one.src)
		c.Equal(one.dstTarget, got, one.src)
	}
}

// TestCopySymlinkResolvesTargetAsOSDoes verifies that copying a symlink onto an existing file fails, leaving the file
// intact, if the OS resolves the symlink to that file, and otherwise replaces the file with a copy of the symlink.
func TestCopySymlinkResolvesTargetAsOSDoes(t *testing.T) {
	c := check.New(t)
	// Only Windows, which removes ".." elements from a symlink's target lexically, resolves these to dst.txt.
	through := runtime.GOOS == xos.WindowsOS
	for _, target := range []string{"missing/../dst.txt", "dir-link/../dst.txt"} {
		dir := c.TempDir()
		dst := filepath.Join(dir, "dst.txt")
		link := filepath.Join(dir, "link")
		c.NoError(os.MkdirAll(filepath.Join(dir, "sub", "inner"), 0o755))
		c.NoError(os.WriteFile(dst, []byte("original"), 0o644))
		symlinkOrSkip(t, filepath.Join("sub", "inner"), filepath.Join(dir, "dir-link"))
		c.NoError(os.Symlink(filepath.FromSlash(target), link), target)
		linkTarget, err := os.Readlink(link)
		c.NoError(err, target)
		c.Equal(filepath.FromSlash(target), linkTarget, "%s: the target link was created with", target)
		linkInfo, linkErr := os.Stat(link)
		dstInfo, err := os.Stat(dst)
		c.NoError(err, target)
		c.Equal(through, linkErr == nil && os.SameFile(linkInfo, dstInfo),
			"%s: whether the OS resolves link to dst.txt", target)
		err = xos.Copy(link, dst)
		if through {
			c.HasError(err, target)
			data, readErr := os.ReadFile(dst)
			c.NoError(readErr, target)
			c.Equal("original", string(data), target)
		} else {
			c.NoError(err, target)
			got, readErr := os.Readlink(dst)
			c.NoError(readErr, target)
			c.Equal(filepath.FromSlash(target), got, target)
		}
	}
}

// TestCopySymlinkLeadsWhereSymlinkDoes verifies that a copy of a symlink leads where Windows follows the symlink to, or
// nowhere if it fails to follow it, rather than wherever its target leads once normalized, and that the copy keeps the
// print name, which tools such as dir show as the target, of a symlink os.Symlink creates to a drive path.
func TestCopySymlinkLeadsWhereSymlinkDoes(t *testing.T) {
	if runtime.GOOS != xos.WindowsOS {
		t.Skip("only Windows stores a symlink's target in a form that os normalizes")
	}
	for _, tc := range []struct {
		name string
		// Stored as given, in which "{dir}" is the test directory, and "{device-dir}" is the test directory on the NT
		// device its drive stands for.
		target    string
		printName string // Stored as the print name, if not "", rather than target, and which the copy must keep.
		want      string // The file the symlink leads to, or "" if Windows fails to follow it.
		relative  bool   // Whether the symlink has SYMLINK_FLAG_RELATIVE set.
	}{
		{name: "dotdot in absolute target", target: `\??\{dir}\sub\inner\..\real.txt`},
		{name: "slash in relative target", target: "sub/real.txt", relative: true},
		{name: "NT device path as target", target: `{device-dir}\sub\real.txt`, want: "sub/real.txt"},
		// As os.Symlink creates a symlink to a drive path.
		{
			name:      "drive path as print name",
			target:    `\??\{dir}\sub\real.txt`,
			printName: `{dir}\sub\real.txt`,
			want:      "sub/real.txt",
		},
		// U+D800 in WTF-8, which os uses for a name NTFS allows but UTF-8 can't hold.
		{
			name:   "unpaired surrogate in target",
			target: `\??\{dir}\sub\` + "\xed\xa0\x80.txt",
			want:   "sub/\xed\xa0\x80.txt",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			dir, err := filepath.EvalSymlinks(c.TempDir())
			c.NoError(err)
			c.NoError(os.MkdirAll(filepath.Join(dir, "sub", "inner"), 0o755))
			c.NoError(os.WriteFile(filepath.Join(dir, "sub", "real.txt"), nil, 0o644))
			if tc.want != "" {
				c.NoError(os.WriteFile(filepath.Join(dir, filepath.FromSlash(tc.want)), nil, 0o644))
			}
			replacer := strings.NewReplacer("{dir}", dir, "{device-dir}", ntDevicePath(t, dir))
			printName := tc.printName
			if printName == "" {
				printName = tc.target
			}
			link := filepath.Join(dir, "link.txt")
			createSymlink(t, link, replacer.Replace(tc.target), replacer.Replace(printName), tc.relative)
			linkCopy := filepath.Join(dir, "copy.txt")
			c.NoError(xos.Copy(link, linkCopy))
			if tc.printName != "" {
				c.Equal(replacer.Replace(tc.printName), readPrintName(t, linkCopy), "the print name of the copy")
			}
			for _, one := range []string{link, linkCopy} {
				fi, statErr := os.Stat(one)
				if tc.want == "" {
					c.HasError(statErr, "Windows must fail to follow %s", one)
					continue
				}
				c.NoError(statErr, one)
				wantInfo, wantErr := os.Stat(filepath.Join(dir, filepath.FromSlash(tc.want)))
				c.NoError(wantErr)
				c.True(statErr == nil && os.SameFile(fi, wantInfo), "%s must lead to %s", one, tc.want)
			}
		})
	}
}

// TestCopyChecksFailWhenPathsCannotBeLookedUp verifies that Copy refuses to copy a directory or symlink when it can't
// look up what it checks to keep from copying it into itself, rather than taking what it can't look up to not be there,
// as for relative paths through symlinks to where the path from the working directory is longer than the OS takes, but
// not when that is beneath something that isn't there.
func TestCopyChecksFailWhenPathsCannotBeLookedUp(t *testing.T) {
	if runtime.GOOS == xos.WindowsOS {
		t.Skip("Windows has no limit on the length of a path for os to work within")
	}
	c := check.New(t)
	c.Chdir(c.TempDir())
	// "in" leads to dir, in which "link" can be looked up from the working directory, but not "source", where it leads,
	// nor "chain1". It leads there a name at a time, through a symlink "in" in each directory on the way, leading to the
	// next one's or, from the last, to dir, so that no symlink target is long, as XFS takes none of 1024 bytes or more,
	// and macOS fails a path that would be too long with a symlink's target in place of its name. That is 21 symlinks on
	// Linux, of the 40 it follows.
	dir := longPath(maxPathLen(t) - len("/link"))
	c.NoError(os.MkdirAll(dir, 0o755))
	names := strings.Split(dir, string(filepath.Separator))
	from := "."
	for i, name := range names {
		target := name
		if i < len(names)-1 {
			target = filepath.Join(name, "in")
		}
		c.NoError(os.Symlink(target, filepath.Join(from, "in")))
		from = filepath.Join(from, name)
	}
	c.NoError(os.Mkdir(filepath.Join("in", "source"), 0o755))
	c.NoError(os.Symlink("source", filepath.Join("in", "link")))
	c.HasError(xos.Copy(filepath.Join("in", "source"), filepath.Join("in", "link", "sub")))
	c.False(xos.IsDir(filepath.Join("in", "source", "sub")), "a directory must not be copied into itself")

	// Nothing need be looked up beneath "new", which isn't there, so it doesn't matter that "sub" can't be.
	c.NoError(xos.Copy(filepath.Join("in", "source"), filepath.Join("in", "new", "sub")))
	c.True(xos.IsDir(filepath.Join("in", "new", "sub")), "the directory must be copied")

	c.NoError(os.WriteFile(filepath.Join("in", "target.txt"), nil, 0o644))
	c.NoError(os.Symlink("target.txt", filepath.Join("in", "chain2")))
	c.NoError(os.Symlink("chain2", filepath.Join("in", "chain1")))
	c.HasError(xos.Copy(filepath.Join("in", "chain1"), filepath.Join("in", "chain2")))
	target, err := os.Readlink(filepath.Join("in", "chain2"))
	c.NoError(err)
	c.Equal("target.txt", target, "a symlink must not be replaced by a copy of one that resolves through it")
}

// TestCopyLooksUpRelativePathsFromWorkingDirectory verifies that Copy's checks look up a relative path as the OS does,
// from the working directory, through ".." for what is above it, rather than through the working directory's
// ancestors, which may not be searchable, or by its path, which may be longer than the OS takes, and take it to pass
// through the working directory and what a ".." leads to, so that Copy still refuses to copy a directory into itself,
// or a symlink onto one it resolves through, but copies a directory beside itself. If the working directory can't be
// found, as when its path is longer than the OS takes and a directory above it can't be read, the checks fail.
func TestCopyLooksUpRelativePathsFromWorkingDirectory(t *testing.T) {
	if runtime.GOOS == xos.WindowsOS {
		t.Skip("Windows looks up even a relative path by its absolute path")
	}
	for _, tc := range []struct {
		name   string
		long   bool // Whether the working directory's path is longer than the OS takes.
		locked bool // Whether a directory above the working directory's parent can't be searched or read.
	}{
		{name: "beneath a directory that can't be searched", locked: true},
		{name: "with a path longer than the OS takes", long: true},
		{name: "with a path longer than the OS takes beneath a directory that can't be read", long: true, locked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.locked && os.Geteuid() == 0 {
				t.Skip("root searches and reads a directory whatever its permissions")
			}
			c := check.New(t)
			locked := filepath.Join(c.TempDir(), "locked")
			if tc.long {
				// Entered a name at a time, as the OS takes no path to it.
				c.NoError(os.Mkdir(locked, 0o755))
				c.Chdir(locked)
				wd := filepath.Join(longPath(maxPathLen(t)), "parent", "wd")
				for name := range strings.SplitSeq(wd, string(filepath.Separator)) {
					c.NoError(os.Mkdir(name, 0o755))
					c.Chdir(name)
				}
			} else {
				wd := filepath.Join(locked, "parent", "wd")
				c.NoError(os.MkdirAll(wd, 0o755))
				c.Chdir(wd)
			}
			if tc.locked {
				c.NoError(os.Chmod(locked, 0))
				// Registered after c.TempDir, so it runs before the test directory is removed, which needs it.
				t.Cleanup(func() { c.NoError(os.Chmod(locked, 0o755)) })
			}

			// The working directory is empty, so it would be removed for the symlink.
			c.NoError(os.Symlink("target.txt", filepath.Join("..", "link.txt")))
			c.HasError(xos.Copy(filepath.Join("..", "link.txt"), filepath.Join("..", "wd")))
			c.True(xos.IsDir(filepath.Join("..", "wd")),
				"the working directory, which the symlink resolves through, must be kept")

			c.HasError(xos.Copy("..", "copy"))
			c.False(xos.IsDir("copy"), "a directory must not be copied into itself")
			if tc.long && tc.locked {
				return // without the working directory, Copy can check no relative path, so it copies nothing by one
			}

			// Beside the working directory, and in it.
			for _, dir := range []string{"..", "."} {
				c.NoError(os.Mkdir(filepath.Join(dir, "source"), 0o755))
				c.NoError(os.Symlink("source", filepath.Join(dir, "link")))
				c.NoError(os.WriteFile(filepath.Join(dir, "target.txt"), nil, 0o644))
				c.NoError(os.Symlink("target.txt", filepath.Join(dir, "chain2")))
				c.NoError(os.Symlink("chain2", filepath.Join(dir, "chain1")))
				c.HasError(xos.Copy(filepath.Join(dir, "source"), filepath.Join(dir, "link", "sub")), dir)
				c.False(xos.IsDir(filepath.Join(dir, "source", "sub")),
					"%s: a directory must not be copied into itself", dir)
				c.HasError(xos.Copy(filepath.Join(dir, "chain1"), filepath.Join(dir, "chain2")), dir)
				target, err := os.Readlink(filepath.Join(dir, "chain2"))
				c.NoError(err, dir)
				c.Equal("target.txt", target,
					"%s: a symlink must not be replaced by a copy of one that resolves through it", dir)
				c.NoError(xos.Copy(filepath.Join(dir, "source"), filepath.Join(dir, "beside")), dir)
				c.True(xos.IsDir(filepath.Join(dir, "beside")), "%s: a directory must be copied beside itself", dir)
			}
		})
	}
}

// maxPathLen returns the length of the longest path a POSIX OS takes, one less than its PATH_MAX, found by looking up
// runs of separators, each of which names the root.
func maxPathLen(t *testing.T) int {
	t.Helper()
	ok, tooLong := 1, 1<<16
	if _, err := os.Lstat(strings.Repeat("/", tooLong)); err == nil {
		t.Fatal("no limit on the length of a path found")
	}
	for tooLong-ok > 1 {
		n := (ok + tooLong) / 2
		if _, err := os.Lstat(strings.Repeat("/", n)); err == nil {
			ok = n
		} else {
			tooLong = n
		}
	}
	return ok
}

// longPath returns a relative path n bytes long, n > 0, of names short enough for any file system.
func longPath(n int) string {
	var names []string
	for n > 0 {
		k := min(n, 200)
		if n-k == 1 {
			k-- // to leave room for a separator and a name after it
		}
		names = append(names, strings.Repeat("x", k))
		n -= k + 1
	}
	return filepath.Join(names...)
}

// symlinkOrSkip creates a symlink or, if it cannot, skips the test. On Windows it fails the test instead, so that CI
// cannot pass there without having run it.
func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == xos.WindowsOS {
			t.Fatal("symlinks could not be created:", err)
		}
		t.Skip("symlinks unavailable:", err)
	}
}
