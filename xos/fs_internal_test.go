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
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/richardwilkes/toolbox/v2/check"
)

// holeSize is the size of the hole the tests give a file, more than the 16 MiB up to which APFS fills a hole with zeros
// as it writes a file to disk.
const holeSize = 32 << 20

// TestCopyKeepsHoles verifies that Copy leaves the holes of a file, even one it ends in, as holes in its copy, rather
// than writing the zeros they read as.
func TestCopyKeepsHoles(t *testing.T) {
	c := check.New(t)
	dir := c.TempDir()
	src := filepath.Join(dir, "src.txt")
	c.NoError(os.WriteFile(src, []byte("data"), 0o644))
	makeSparse(t, src)
	f, err := os.OpenFile(src, os.O_WRONLY, 0)
	c.NoError(err)
	_, err = f.WriteAt([]byte("data"), 4+holeSize)
	c.NoError(err)
	c.NoError(f.Truncate(8 + 2*holeSize))
	// Synced, as a file system may fill a hole only as it writes the file to disk.
	c.NoError(f.Sync())
	c.NoError(f.Close())
	if allocatedSize(t, src) >= holeSize {
		t.Skip("the file system doesn't support holes")
	}
	dst := filepath.Join(dir, "dst.txt")
	c.NoError(Copy(src, dst))
	data, err := os.ReadFile(dst)
	c.NoError(err)
	hole := strings.Repeat("\x00", holeSize)
	c.True(string(data) == "data"+hole+"data"+hole, "dst must have src's data, not %d bytes", len(data))
	size := allocatedSize(t, dst)
	c.True(size < holeSize, "dst must keep src's hole, rather than take %d bytes of storage", size)
}

// TestMoveAcrossDevicesActsAsRename verifies that MoveFile's fallback for src and dst on different devices, run here on
// one, leaves what a rename would: dst, even a symlink, replaced by src, even a symlink, with its holes, modification
// time, mode, owner and group, and what metadataOf reports of it, and src gone, or if src can't be removed, or dst
// replaced, both as they were, leaving nothing else behind. Only if src has a group the process can't give dst does dst
// have another, with no permission for it that others lack, but for the mask of a POSIX ACL in its mode, if src has
// one that dst can be given, as the ACL's entry for that group grants it none, nor any for others that src's group
// lacks, as its members are among them for dst. If dst can't be given src's ACL, its group permission bits, then not
// the ACL's mask, lack those that the ACL's entry for its group or for a named user lacks, and its other permission
// bits those that the ACL's entry for a named user lacks, as the mask limits each.
func TestMoveAcrossDevicesActsAsRename(t *testing.T) {
	modTime := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	setIDs := fs.ModeSetuid | fs.ModeSetgid
	// data, with the zeros a hole of holeSize bytes in it reads as shown as "<hole>".
	shown := func(data []byte) string {
		if len(data) < holeSize {
			return string(data)
		}
		return strings.Replace(string(data), strings.Repeat("\x00", holeSize), "<hole>", 1)
	}
	for _, tc := range []struct {
		name       string
		dst        string      // What dst is before the move: "" for nothing, "file", or "link", a symlink to other.txt.
		src        string      // If not "", the name moveAcross is given src by, from its directory as working directory.
		acl        string      // If not "", the POSIX ACL dst must have, src having what giveGroupACL gives it.
		umask      int         // If not 0, the umask the move is made under.
		mode       fs.FileMode // The mode src, or the file it leads to, is given.
		link       bool        // Whether src is a symlink, given what giveLinkMetadata gives it, to a file elsewhere.
		otherOwner bool        // Whether src is given another owner than the process's.
		otherGroup bool        // Whether src is given another group than the process's.
		foreign    bool        // Whether src has what ForeignGroupDir gives it, a group the process may not give.
		metadata   bool        // Whether src is given what giveMetadata gives it.
		locked     bool        // Whether dst's directory is given what denyRemoving gives it.
		pinned     bool        // Whether dst is given what giveMetadata gives it, which, with locked, keeps it in place.
		before1809 bool        // Whether withoutDispositionInfoEx removes files as Windows before 10 1809 does.
		stuck      bool        // Whether src is in a directory it can't be removed from.
		sparse     bool        // Whether src has a hole of holeSize bytes, then its data again.
		noACL      bool        // Whether src has what giveGroupACL gives it, and dst is in what noACLDir gives.
		denyUser   bool        // Whether the ACL giveGroupACL gives src grants user 1 nothing, rather than r--.
		noProc     bool        // Whether the move is made with /proc detached by withoutProc.
		want       fs.FileMode // If not 0, the mode dst must have rather than src's, for a symlink only on macOS.
	}{
		{name: "to a new name", mode: 0o664},
		{name: "onto a file", dst: "file", mode: 0o600},
		{name: "onto a symlink", dst: "link", mode: 0o644},
		{name: "with setuid and setgid", mode: setIDs | 0o755},
		{name: "with setuid of another owner", mode: setIDs | 0o755, otherOwner: true},
		{name: "with setgid of another group", mode: setIDs | 0o755, otherGroup: true},
		{name: "with metadata a new file lacks", mode: 0o640, metadata: true},
		// The copy is created read-only, but the OS gives an extended attribute only to a file the process may write.
		{
			name:     "with metadata a new file lacks, under a umask denying the owner write",
			mode:     0o640,
			metadata: true,
			umask:    0o277,
		},
		{name: "with metadata that alone decides its removal", mode: 0o640, metadata: true, locked: true},
		{
			name:       "with a read-only copy that can't replace dst, as before Windows 10 1809",
			dst:        "file",
			mode:       0o444,
			metadata:   true,
			locked:     true,
			pinned:     true,
			before1809: true,
		},
		{name: "with a source that can't be removed", dst: "file", mode: 0o644, stuck: true},
		{name: "by a relative name of one letter", mode: 0o640, metadata: true, src: "a"},
		{name: "by a relative name ending in a dot", mode: 0o640, metadata: true, src: "a."},
		{name: "with a hole", mode: 0o644, sparse: true},
		{name: "a symlink", mode: 0o644, link: true},
		{name: "a symlink of another owner", mode: 0o644, link: true, otherOwner: true},
		{name: "a symlink of another group", mode: 0o644, link: true, otherGroup: true},
		{name: "a symlink, where procfs isn't mounted", mode: 0o644, link: true, noProc: true},
		{
			name:    "a symlink of a group the process isn't in",
			mode:    0o644,
			link:    true,
			foreign: true,
			want:    fs.ModeSymlink | 0o700,
		},
		{name: "of a group the process isn't in", mode: 0o664, foreign: true, want: 0o644},
		{
			name:    "of a group the process isn't in, which may read it less than others",
			mode:    0o604,
			foreign: true,
			want:    0o600,
		},
		{
			name:    "with an ACL, of a group the process isn't in",
			mode:    0o640,
			foreign: true,
			acl:     "user::rw-,user:1:r--,group::---,mask::r--,other::---",
		},
		{
			name:    "with an ACL, of a group the process isn't in, which may read it less than others",
			mode:    0o604,
			foreign: true,
			acl:     "user::rw-,user:1:r--,group::r--,mask::---,other::---",
			want:    0o600,
		},
		{
			name:     "read-only, with an ACL and metadata a new file lacks",
			mode:     0o444,
			metadata: true,
			acl:      "user::r--,user:1:r--,group::r--,mask::r--,other::r--",
		},
		{
			// The ACL's mask, as which the mode has rw- for the group, grants it more than the ACL's entry for it.
			name:    "with an ACL, of a group the process isn't in, onto a file system without ACLs",
			mode:    0o666,
			foreign: true,
			noACL:   true,
			want:    0o644,
		},
		// As above, but with src's group, which the ACL's entry for it grants only r--.
		{name: "with an ACL, onto a file system without ACLs", mode: 0o660, noACL: true, want: 0o640},
		// As above, but with others granted rw-, which the ACL's entry for user 1, then one of them, grants only r--.
		{
			name:  "with an ACL that grants a user less than others, onto a file system without ACLs",
			mode:  0o666,
			noACL: true,
			want:  0o644,
		},
		// The ACL's entry for user 1, who may be in src's group, grants nothing, though the one for that group grants r--.
		{
			name:     "with an ACL that grants a user less than its group, onto a file system without ACLs",
			mode:     0o640,
			noACL:    true,
			denyUser: true,
			want:     0o600,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.stuck && (runtime.GOOS == WindowsOS || os.Geteuid() == 0) {
				t.Skip("root and Windows ignore the read-only directory")
			}
			if tc.mode&setIDs != 0 && runtime.GOOS == WindowsOS {
				t.Skip("Windows has no setuid or setgid bits")
			}
			if tc.otherGroup && runtime.GOOS == WindowsOS {
				t.Skip("Windows gives a file no group")
			}
			if tc.otherOwner && os.Geteuid() != 0 {
				t.Skip("only root can give a file another owner")
			}
			var dstDir string
			if tc.noACL {
				if dstDir = noACLDir(t); dstDir == "" {
					return // as the test has run in another process
				}
			}
			if tc.noProc && !withoutProc(t) {
				return // as the test has run in another process
			}
			c := check.New(t)
			dir := c.TempDir()
			run := func(f func()) { f() }
			if tc.foreign {
				dir, run = ForeignGroupDir(t)
			}
			if dstDir == "" {
				dstDir = dir
			}
			if tc.locked {
				denyRemoving(t, dir)
			}
			if tc.before1809 {
				withoutDispositionInfoEx(t)
			}
			if tc.mode&setIDs != 0 {
				// So that the files created in it get the process's group, as on macOS they get the directory's.
				c.NoError(os.Chown(dir, -1, os.Getegid()))
			}
			srcDir := filepath.Join(dir, "src")
			c.NoError(os.Mkdir(srcDir, 0o755))
			if tc.foreign {
				// So that only srcDir, and src in it, have the group ForeignGroupDir gave dir.
				c.NoError(os.Chown(dir, -1, os.Getegid()))
			}
			name := "src.txt"
			if tc.src != "" {
				name = tc.src
				if runtime.GOOS == WindowsOS {
					// As Windows names it, so that giveMetadata can add a stream name to it.
					name = strings.TrimRight(name, ".")
				}
			}
			src := filepath.Join(srcDir, name)
			if tc.link {
				file := filepath.Join(c.TempDir(), "file.txt")
				c.NoError(os.WriteFile(file, []byte("moved"), 0o600))
				c.NoError(os.Symlink(file, src))
				giveLinkMetadata(t, src, modTime.Add(-time.Hour))
			} else {
				c.NoError(os.WriteFile(src, []byte("moved"), 0o600))
			}
			content := "moved"
			if tc.sparse {
				makeSparse(t, src)
				f, openErr := os.OpenFile(src, os.O_WRONLY, 0)
				c.NoError(openErr)
				_, writeErr := f.WriteAt([]byte(content), int64(len(content))+holeSize)
				c.NoError(writeErr)
				// Synced, as a file system may fill a hole only as it writes the file to disk.
				c.NoError(f.Sync())
				c.NoError(f.Close())
				if allocatedSize(t, src) >= holeSize {
					t.Skip("the file system doesn't support holes")
				}
				content += "<hole>" + content
			}
			if tc.otherOwner {
				c.NoError(os.Lchown(src, 1, -1))
			}
			if tc.otherGroup {
				groups, groupsErr := os.Getgroups()
				c.NoError(groupsErr)
				if os.Geteuid() == 0 {
					groups = append(groups, 1, 2) // as root can give a file any group
				}
				i := slices.IndexFunc(groups, func(gid int) bool { return gid != os.Getegid() })
				if i < 0 {
					t.Skip("the process is in no other group to give a file")
				}
				c.NoError(os.Lchown(src, -1, groups[i]))
			}
			if tc.acl != "" || tc.noACL {
				user := uint16(4)
				if tc.denyUser {
					user = 0
				}
				giveGroupACL(t, src, user)
			}
			// After the ACL, so that a file system listing extended attributes in the order given, as ext4 lists those
			// in an inode, lists the ACL first.
			if tc.metadata && !giveMetadata(t, src) {
				t.Skip("the file system has no such metadata")
			}
			c.NoError(os.Chmod(src, tc.mode))
			c.NoError(os.Chtimes(src, modTime, modTime))
			srcInfo, err := os.Lstat(src)
			c.NoError(err)
			srcMetadata := metadataOf(t, src)
			if tc.mode&setIDs != 0 {
				c.Equal(tc.mode, srcInfo.Mode(), "src's mode")
			}
			other := filepath.Join(dir, "other.txt")
			c.NoError(os.WriteFile(other, []byte("other"), 0o644))
			dst := filepath.Join(dstDir, "dst.txt")
			switch tc.dst {
			case "file":
				c.NoError(os.WriteFile(dst, []byte("existing"), 0o644))
				if tc.pinned && !giveMetadata(t, dst) {
					t.Skip("the file system has no such metadata")
				}
			case "link":
				c.NoError(os.Symlink("other.txt", dst))
			}
			if tc.stuck {
				c.NoError(os.Chmod(srcDir, 0o555))
				// Registered after c.TempDir, so it runs before the test directory is removed, which needs it.
				t.Cleanup(func() { c.NoError(os.Chmod(srcDir, 0o755)) })
			}
			if tc.umask != 0 {
				setUmask(t, tc.umask)
			}
			if tc.src == "" {
				run(func() { err = moveAcross(src, dst) })
			} else {
				t.Chdir(srcDir)
				run(func() { err = moveAcross(tc.src, dst) })
			}
			data, readErr := os.ReadFile(other)
			c.NoError(readErr)
			c.Equal("other", string(data), "what a symlink at dst leads to must be left as it was")
			fails := tc.stuck || tc.pinned
			if fails {
				c.HasError(err)
				data, readErr = os.ReadFile(src)
				c.NoError(readErr, "src must be left in place")
				c.Equal(content, shown(data))
				data, readErr = os.ReadFile(dst)
				c.NoError(readErr, "dst must be left in place")
				c.Equal("existing", string(data), "dst must be left as it was")
			} else {
				if err != nil {
					// What follows needs dst.
					t.Fatalf("Expected no error, got %v", err)
				}
				_, err = os.Lstat(src)
				c.True(errors.Is(err, fs.ErrNotExist), "src must be gone: %v", err)
				var fi fs.FileInfo
				fi, err = os.Lstat(dst)
				c.NoError(err)
				mode := srcInfo.Mode()
				if tc.want != 0 && (!tc.link || runtime.GOOS == MacOS) {
					mode = tc.want
				}
				c.Equal(mode, fi.Mode(), "dst must be what src is, with its mode")
				c.True(fi.ModTime().Equal(srcInfo.ModTime()), "dst itself must have src's modification time, not %v",
					fi.ModTime())
				if runtime.GOOS != WindowsOS {
					owner, group := sameOwner(srcInfo, fi)
					c.True(owner, "dst must have src's owner")
					c.Equal(!tc.foreign, group, "dst must have src's group, if the process may give it")
				}
				if tc.acl != "" {
					c.Equal(tc.acl, posixACLOf(t, dst), "dst must have src's ACL, with no permission for its group that "+
						"others lack, nor for others that src's group lacks")
				}
				c.Equal(srcMetadata, metadataOf(t, dst), "dst must have src's metadata")
				// Of the file a symlink leads to.
				fi, err = os.Stat(dst)
				c.NoError(err)
				c.True(fi.ModTime().Equal(modTime), "dst must have src's modification time, not %v", fi.ModTime())
				data, readErr = os.ReadFile(dst)
				c.NoError(readErr)
				c.Equal(content, shown(data))
				if tc.sparse {
					size := allocatedSize(t, dst)
					c.True(size < holeSize, "dst must keep src's hole, rather than take %d bytes of storage", size)
				}
			}
			// srcDir and other.txt in dir, and dst in dstDir.
			counts := map[string]int{dir: 2, srcDir: 0}
			counts[dstDir]++
			for d, want := range counts {
				entries, dirErr := os.ReadDir(d)
				c.NoError(dirErr)
				if fails && d == srcDir {
					want = 1
				}
				c.Equal(want, len(entries), "nothing may be left behind in %s", d)
			}
		})
	}
}

// TestSafeFileKeepsMetadataOfFileCreatedDuringCommit verifies that a SafeFile created where there was no file, then
// committed over a file created during Commit, once Commit found no file there to give the temporary file the metadata
// of, gets that file's mode, and what metadataOf reports of it too, including, on Windows, its compression and
// sparseness, even if the SafeFile was created read-only.
func TestSafeFileKeepsMetadataOfFileCreatedDuringCommit(t *testing.T) {
	// Read-only too, as the temporary file then is, though Windows lets no stream of a read-only file be created, nor
	// Linux or macOS such a file be given an extended attribute like the one giveMetadata gives.
	for _, mode := range []fs.FileMode{0o666, 0o444} {
		c := check.New(t)
		filename := filepath.Join(c.TempDir(), "created.txt")
		create := func() error {
			if err := os.WriteFile(filename, nil, 0o600); err != nil {
				return err
			}
			giveMetadata(t, filename)
			return os.Chmod(filename, 0o640)
		}
		f, err := CreateSafeFileWithMode(filename, mode)
		c.NoError(err)
		var metadata string
		c.NoError(f.commit(func() error {
			if createErr := create(); createErr != nil {
				return createErr
			}
			metadata = metadataOf(t, filename)
			_, keepErr := f.keepMode()
			return keepErr
		}), "created with mode %v", mode)
		fi, err := os.Stat(filename)
		c.NoError(err)
		want := fs.FileMode(0o640)
		if runtime.GOOS == WindowsOS {
			want = 0o666 // as Windows gives a file only a read-only attribute
		}
		c.Equal(want, fi.Mode(), "created with mode %v: the file must keep the mode it was created with", mode)
		c.Equal(metadata, metadataOf(t, filename),
			"created with mode %v: the file must keep the metadata it was created with", mode)
	}
}
