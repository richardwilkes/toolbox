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
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/xos"
)

func TestCreateSafeFile_AbortExisting(t *testing.T) {
	c := check.New(t)
	filename := filepath.Join(c.TempDir(), "safe.txt")
	originalData := []byte("safe")
	c.NoError(os.WriteFile(filename, originalData, 0o640))
	f, err := xos.CreateSafeFile(filename)
	c.NoError(err)
	var n int
	n, err = f.WriteString("bad")
	c.NoError(err)
	c.Equal(3, n)
	err = f.Close()
	c.NoError(err)
	var data []byte
	data, err = os.ReadFile(filename)
	c.NoError(err)
	c.Equal(originalData, data)
	c.NoError(os.Remove(filename))
}

func TestCreateSafeFile_CommitExisting(t *testing.T) {
	c := check.New(t)
	filename := filepath.Join(c.TempDir(), "safe.txt")
	originalData := []byte("safe")
	replacement := []byte("replaced")
	c.NoError(os.WriteFile(filename, originalData, 0o640))
	f, err := xos.CreateSafeFile(filename)
	c.NoError(err)
	var n int
	n, err = f.Write(replacement)
	c.NoError(err)
	c.Equal(len(replacement), n)
	c.NoError(f.Commit())
	c.NoError(f.Close())
	var data []byte
	data, err = os.ReadFile(filename)
	c.NoError(err)
	c.Equal(replacement, data)
	c.NoError(os.Remove(filename))
}

func TestWriteSafeFile_Success(t *testing.T) {
	c := check.New(t)
	dir := c.TempDir()
	filename := filepath.Join(dir, "writesafe.txt")
	testData := "test data for WriteSafeFile"
	err := xos.WriteSafeFile(filename, func(w io.Writer) error {
		_, writeErr := w.Write([]byte(testData))
		return writeErr
	})
	c.NoError(err)
	data, err := os.ReadFile(filename)
	c.NoError(err)
	c.Equal(testData, string(data))
	ref, err := os.Create(filepath.Join(dir, "reference.txt"))
	c.NoError(err)
	c.NoError(ref.Close())
	refInfo, err := os.Stat(ref.Name())
	c.NoError(err)
	fi, err := os.Stat(filename)
	c.NoError(err)
	c.Equal(refInfo.Mode().Perm(), fi.Mode().Perm(), "a new file must get the mode os.Create gives it")
	c.NoError(os.Remove(filename))
}

func TestWriteSafeFile_WriterError(t *testing.T) {
	c := check.New(t)
	dir := c.TempDir()
	names := []string{"writesafe_error.txt"}
	if runtime.GOOS == "windows" {
		// Creating a stream of a file that doesn't exist creates the file.
		names = append(names, "writesafe_error_stream.txt:s")
	}
	expectedErr := errors.New("writer error")
	for _, name := range names {
		err := xos.WriteSafeFile(filepath.Join(dir, name), func(_ io.Writer) error {
			return expectedErr
		})
		c.HasError(err, name)
		c.Equal(expectedErr, err, name)
	}
	entries, err := os.ReadDir(dir)
	c.NoError(err)
	c.Equal(0, len(entries), "nothing may be left behind")
}

// TestSafeFileCloseKeepsOthersData verifies that Close doesn't remove the file it created for a stream of it once
// another writer has put data in that file, in its default stream or another.
func TestSafeFileCloseKeepsOthersData(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows has streams of a file")
	}
	c := check.New(t)
	for _, other := range []string{"", ":b"} {
		filename := filepath.Join(c.TempDir(), "new.txt")
		f, err := xos.CreateSafeFile(filename + ":a")
		c.NoError(err)
		c.NoError(os.WriteFile(filename+other, []byte("other"), 0o644))
		c.NoError(f.Close())
		data, err := os.ReadFile(filename + other)
		c.NoError(err, "%q", other)
		c.Equal("other", string(data), "%q", other)
	}
}

// TestSafeFilePreservesExistingMode verifies that committing a SafeFile over an existing file preserves that file's
// permission bits rather than leaving them at the 0600 the temporary file is created with to keep the data private.
func TestSafeFilePreservesExistingMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits are not meaningful on Windows")
	}
	c := check.New(t)
	for _, mode := range []os.FileMode{0o640, 0o644, 0o600, 0o664} {
		filename := filepath.Join(c.TempDir(), "modes.txt")
		c.NoError(os.WriteFile(filename, []byte("original"), 0o600))
		c.NoError(os.Chmod(filename, mode)) // Force the exact mode regardless of the process umask.
		f, err := xos.CreateSafeFile(filename)
		c.NoError(err)
		fi, err := f.Stat()
		c.NoError(err)
		c.Equal(os.FileMode(0o600), fi.Mode().Perm(), "data must stay private until Commit applies the existing mode")
		_, err = f.WriteString("replacement")
		c.NoError(err)
		c.NoError(f.Commit())
		fi, err = os.Stat(filename)
		c.NoError(err)
		c.Equal(mode, fi.Mode().Perm(), "permission bits must be preserved across a safe overwrite")
		data, err := os.ReadFile(filename)
		c.NoError(err)
		c.Equal("replacement", string(data))
	}
}

func TestWriteSafeFileWithModeSetsNewFileMode(t *testing.T) {
	c := check.New(t)
	names := []string{"new.txt"}
	if runtime.GOOS == "windows" {
		// Of the permission bits, Windows keeps only the owner's write bit, as one read-only flag for a file and all
		// its streams.
		names = append(names, "new.txt:s")
	}
	for _, mode := range []os.FileMode{0o444, 0o600, 0o640, 0o664} {
		for _, name := range names {
			dir := c.TempDir()
			filename := filepath.Join(dir, name)
			c.NoError(xos.WriteSafeFileWithMode(filename, mode, func(w io.Writer) error {
				_, writeErr := io.WriteString(w, "data")
				return writeErr
			}))
			// The reference file shows what the mode becomes under the process umask.
			ref, err := os.OpenFile(filepath.Join(dir, "reference.txt"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
			c.NoError(err)
			c.NoError(ref.Close())
			refInfo, err := os.Stat(ref.Name())
			c.NoError(err)
			fi, err := os.Stat(filename)
			c.NoError(err)
			c.Equal(refInfo.Mode().Perm(), fi.Mode().Perm(), "%s with mode %#o: a new file must get the requested mode",
				name, mode)
		}
	}
}

func TestSafeFileCommitFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("relies on fsync failing for a pipe")
	}
	c := check.New(t)
	c.Chdir(c.TempDir())
	f, err := xos.CreateSafeFile("new.txt")
	c.NoError(err)
	temp := f.File
	r, w, err := os.Pipe()
	c.NoError(err)
	f.File = w // Makes Commit's Sync fail.
	c.HasError(f.Commit())
	c.True(errors.Is(w.Close(), os.ErrClosed), "a failed Commit must close the file")
	c.HasError(f.Commit(), "a retry of a failed Commit must not report success")
	c.NoError(r.Close())
	c.NoError(temp.Close())
}

// TestWriteSafeFileResolvesPathAsOSDoes verifies that WriteSafeFile writes the file os.WriteFile would, failing where
// it fails, and leaves any symlinks on the way in place. Each expectation is also checked against os.WriteFile in an
// identical layout, so it holds for the OS the test runs on rather than for an assumption about it.
func TestWriteSafeFileResolvesPathAsOSDoes(t *testing.T) {
	writers := []struct {
		write func(path string) error
		name  string
	}{
		{
			name: "xos.WriteSafeFile",
			write: func(path string) error {
				return xos.WriteSafeFile(path, func(w io.Writer) error {
					_, writeErr := io.WriteString(w, "replacement")
					return writeErr
				})
			},
		},
		{
			name:  "os.WriteFile",
			write: func(path string) error { return os.WriteFile(path, []byte("replacement"), 0o644) },
		},
	}
	symlinks := 0
	if runtime.GOOS != "windows" { // Windows counts reparse points instead
		symlinks = maxSymlinks(t)
	}
	// Each link but the first leads through the directory link d, which the OS counts too.
	viaDirLinks := linkChain((symlinks+1)/2+1, "", "sub/real.txt", "d/")
	viaDirLinks["d"] = "."
	for _, tc := range []struct {
		name string
		// Symlinks to create, mapped to their targets, in which "{above-root}" is a relative path leading from the test
		// directory to one level above its volume root, then back down to the test directory.
		links map[string]string
		// Junctions to create, only on Windows, mapped to the substitute names stored in them, in which "{dir}" is the
		// test directory.
		junctions map[string]string
		// Symlinks to files to create, only on Windows, from raw reparse data, mapped to the substitute names stored in
		// them, in which "{dir}" is as for junctions, "{device-dir}" is the test directory on the NT device its drive
		// stands for, "{drive}" and "{dir-from-root}" are its drive and its path from the root, and "{share-dir}" is
		// its UNC path through its drive's admin share on localhost, without the leading `\\`.
		rawLinks map[string]string
		fifo     string // A FIFO to create, if not "".
		stream   string // Windows only: an alternate data stream to create before any link, holding "original".
		write    string // The path to write, in which "{dir-from-root}" is the test directory's path from the root.
		prefix   string // Windows only: a prefix for the path to write, such as \\?\, which Win32 passes on unchanged.
		want     string // The file that must receive the data, or "" if the write must fail.
		windows  string // If not "", want on Windows, such as where it removes ".." from a symlink's target lexically.
		// POSIX only: directories, created if missing, to leave writable and searchable, but not readable.
		dropBoxes []string
		posix     bool // Windows removes ".." elements lexically, and counts reparse points rather than symlinks.
		winFail   bool // Windows fails a link target that leads above the volume root.
		relative  bool // Whether rawLinks have SYMLINK_FLAG_RELATIVE set.
		// rawLinks use "{share-dir}", or remote is set, so the case fails if the admin share can't be reached.
		share  bool
		remote bool // Windows only: the path is written through its drive's admin share on localhost.
		// POSIX only: "{long}" in links, write and want is a path of directories to create, relative to the test
		// directory, without symlinks, after which "/a" makes as long a path as the OS takes.
		long bool
	}{
		{
			name:  "existing",
			links: map[string]string{"link.txt": "sub/real.txt"},
			write: "link.txt",
			want:  "sub/real.txt",
		},
		{name: "dangling", links: map[string]string{"link.txt": "sub/new.txt"}, write: "link.txt", want: "sub/new.txt"},
		{
			name:  "dotdot after dir link",
			links: map[string]string{"link": "sub/inner"},
			write: "link/../new.txt",
			want:  "sub/new.txt",
			posix: true,
		},
		{name: "loop", links: map[string]string{"link.txt": "link.txt"}, write: "link.txt"},
		{name: "dotdot after missing dir", write: "missing/../new.txt", posix: true},
		{name: "dotdot after file", write: "sub/real.txt/../new.txt", posix: true},
		{name: "dotdot after fifo", fifo: "sub/fifo", write: "sub/fifo/../new.txt", posix: true},
		{
			name:    "dotdot after dir link in link target",
			links:   map[string]string{"link.txt": "inner-link/../new.txt", "inner-link": "sub/inner"},
			write:   "link.txt",
			want:    "sub/new.txt",
			windows: "new.txt",
		},
		{
			name:    "dotdot after missing dir in link target",
			links:   map[string]string{"link.txt": "missing/../new.txt"},
			write:   "link.txt",
			windows: "new.txt",
		},
		{
			name:    "dotdot after file in link target",
			links:   map[string]string{"link.txt": "sub/real.txt/../new.txt"},
			write:   "link.txt",
			windows: "sub/new.txt",
		},
		{
			name:    "dotdot above root in link target",
			links:   map[string]string{"link.txt": "{above-root}/new.txt"},
			write:   "link.txt",
			want:    "new.txt",
			winFail: true,
		},
		{
			name:  "trailing separator in link target",
			links: map[string]string{"link.txt": "sub/real.txt/"},
			write: "link.txt",
		},
		{
			name:  "trailing separator in dir link target",
			links: map[string]string{"link": "sub/"},
			write: "link/real.txt",
			want:  "sub/real.txt",
		},
		{
			name:  "volume root as link target",
			links: map[string]string{"link": "/"},
			write: "link/{dir-from-root}/new.txt",
			want:  "new.txt",
		},
		{
			name:  "empty element in link target",
			links: map[string]string{"link.txt": "sub//real.txt"},
			write: "link.txt",
			want:  "sub/real.txt",
		},
		{
			name:  "dotdot in link target after dir link",
			links: map[string]string{"link": "sub/inner", "sub/inner/link.txt": "../new.txt"},
			write: "link/link.txt",
			want:  "sub/new.txt",
		},
		{
			name:      "dotdot in link target after junction",
			junctions: map[string]string{"junction": `\??\{dir}\sub\inner`},
			links:     map[string]string{"sub/inner/link.txt": "../new.txt"},
			write:     "junction/link.txt",
			want:      "new.txt", // Windows applies the link's target to the path through the junction
		},
		{
			name:      "junction target without NT prefix",
			junctions: map[string]string{"junction": `{dir}\sub`},
			write:     "junction/real.txt",
		},
		{
			name:      "junction target with Win32 prefix",
			junctions: map[string]string{"junction": `\\?\{dir}\sub`},
			write:     "junction/real.txt",
		},
		{
			name:      "trailing separator in junction target",
			junctions: map[string]string{"junction": `\??\{dir}\sub\`},
			write:     "junction/real.txt",
			want:      "sub/real.txt",
		},
		{
			name:     "empty element in absolute link target",
			rawLinks: map[string]string{"link.txt": `\??\{dir}\sub\\real.txt`},
			write:    "link.txt",
		},
		{
			name:     "dotdot in absolute link target",
			rawLinks: map[string]string{"link.txt": `\??\{dir}\sub\inner\..\real.txt`},
			write:    "link.txt",
		},
		{
			name:     "dot in absolute link target",
			rawLinks: map[string]string{"link.txt": `\??\{dir}\sub\.\real.txt`},
			write:    "link.txt",
		},
		{
			name:     "NT device path as link target",
			rawLinks: map[string]string{"link.txt": `{device-dir}\sub\real.txt`},
			write:    "link.txt",
			want:     "sub/real.txt",
		},
		{
			name:     "NT path under GLOBAL?? as link target",
			rawLinks: map[string]string{"link.txt": `\GLOBAL??\{dir}\sub\real.txt`},
			write:    "link.txt",
			want:     "sub/real.txt",
		},
		{
			name:     "NT path under DosDevices as link target",
			rawLinks: map[string]string{"link.txt": `\DosDevices\{dir}\sub\real.txt`},
			write:    "link.txt",
			want:     "sub/real.txt",
		},
		{
			name:     "UNC share on the NT device Mup as link target",
			rawLinks: map[string]string{"link.txt": `\Device\Mup\{share-dir}\sub\real.txt`},
			share:    true,
			write:    "link.txt",
			want:     "sub/real.txt",
		},
		{
			name:     "UNC share on the NT device of a redirector as link target",
			rawLinks: map[string]string{"link.txt": `\Device\LanmanRedirector\{share-dir}\sub\real.txt`},
			share:    true,
			write:    "link.txt",
			want:     "sub/real.txt",
		},
		{
			name: "UNC share of a mapped drive on the NT device Mup as link target",
			rawLinks: map[string]string{
				"link.txt": `\Device\Mup\;LanmanRedirector\;Z:0000000000000000\{share-dir}\sub\real.txt`,
			},
			share: true,
			write: "link.txt",
			want:  "sub/real.txt",
		},
		{
			name:     "NT path as relative link target",
			rawLinks: map[string]string{"link.txt": `\??\{dir}\sub\real.txt`},
			relative: true,
			write:    "link.txt",
		},
		{
			name:     "drive-like first name in relative link target",
			rawLinks: map[string]string{"link.txt": `{drive}{dir-from-root}\sub\real.txt`},
			relative: true,
			write:    "link.txt",
		},
		{
			name:     "stream of a file as relative link target",
			rawLinks: map[string]string{"link.txt": `sub\real.txt:s`},
			relative: true,
			write:    "link.txt",
			want:     "sub/real.txt:s",
		},
		{name: "existing stream of a file", stream: "sub/real.txt:s", write: "sub/real.txt:s", want: "sub/real.txt:s"},
		{
			name:    "stream of a link",
			links:   map[string]string{"link.txt": "sub/real.txt"},
			write:   "link.txt:s",
			want:    "link.txt:s",
			windows: "sub/real.txt:s",
		},
		{
			name:     "stream of a link with that stream of its own",
			stream:   "link.txt:s",
			rawLinks: map[string]string{"link.txt": `sub\real.txt`},
			relative: true,
			write:    "link.txt:s",
			want:     "sub/real.txt:s",
		},
		{
			name:      "existing stream of a junction",
			stream:    "sub:s",
			junctions: map[string]string{"junction": `\??\{dir}\sub`},
			write:     "junction:s",
			want:      "sub:s",
		},
		{
			name:    "default stream of a file",
			write:   "sub/real.txt::$DATA",
			want:    "sub/real.txt::$DATA",
			windows: "sub/real.txt",
		},
		{
			name:     "slash in relative link target",
			rawLinks: map[string]string{"link.txt": "sub/real.txt"},
			relative: true,
			write:    "link.txt",
		},
		{
			name:     "slash in relative link target name removed by dotdot",
			rawLinks: map[string]string{"link.txt": `x/y\..\sub\real.txt`},
			relative: true,
			write:    "link.txt",
			want:     "sub/real.txt",
		},
		{
			name:  "trailing space in a name before the last",
			links: map[string]string{"link": "sub"},
			write: "link /real.txt",
		},
		{
			name:  "trailing dot in link target",
			links: map[string]string{"link.txt": "sub/real.txt."},
			write: "link.txt",
			want:  "sub/real.txt.",
		},
		{name: "path as long as the OS takes", long: true, write: "{long}/a", want: "{long}/a"},
		{
			name:  "dir link to a path that would be too long",
			long:  true,
			links: map[string]string{"link": "{long}"},
			write: "link/ab",
			want:  "link/ab",
		},
		{
			name: "dir in link target from a path as long as the OS takes",
			long: true,
			// Names of 1 byte, as {long} leaves room for no longer one.
			links: map[string]string{"{long}/l": "d/f", "{long}/d": "."},
			write: "{long}/l",
			want:  "{long}/f",
		},
		{name: "in a drop box", dropBoxes: []string{"sub"}, write: "sub/real.txt", want: "sub/real.txt"},
		{
			name:      "in a drop box as long as the OS takes",
			long:      true,
			dropBoxes: []string{"{long}"},
			write:     "{long}/a",
			want:      "{long}/a",
		},
		{
			name:      "link in a drop box",
			links:     map[string]string{"sub/link.txt": "new.txt"},
			dropBoxes: []string{"sub"},
			write:     "sub/link.txt",
			want:      "sub/new.txt",
		},
		{
			name: "link to a drop box in a drop box as long as the OS takes",
			long: true,
			// The data is read back through alias, as {long}/i/f is too long a path for the OS.
			links:     map[string]string{"{long}/l": "i/f", "alias": "{long}/i"},
			dropBoxes: []string{"{long}", "{long}/i"},
			write:     "{long}/l",
			want:      "alias/f",
		},
		{
			name:  "links as many as the OS follows",
			links: linkChain(symlinks, "", "sub/real.txt", ""),
			write: "l" + strconv.Itoa(symlinks),
			want:  "sub/real.txt",
			posix: true,
		},
		{
			name:  "links more than the OS follows",
			links: linkChain(symlinks+1, "", "sub/real.txt", ""),
			write: "l" + strconv.Itoa(symlinks+1),
			posix: true,
		},
		{
			name:  "links with dir links more than the OS follows",
			links: viaDirLinks,
			write: "l" + strconv.Itoa(len(viaDirLinks)-1),
			posix: true,
		},
		{name: "dotdot in verbatim path", prefix: `\\?\`, write: "sub/inner/../new.txt"},
		{name: "NT path", prefix: `\??\`, write: "sub/real.txt", want: "sub/real.txt"},
		{
			name:     "NT device path under a GLOBALROOT alias as link target",
			rawLinks: map[string]string{"link.txt": `\GLOBAL??\GLOBALROOT{device-dir}\sub\real.txt`},
			write:    "link.txt",
			want:     "sub/real.txt",
		},
		// Windows counts the reparse points it follows: \??\C: in the path and in an absolute target, each link, and
		// to apply a relative target, each junction in the path to the link's directory again, with its \??\C:.
		{
			name:     "relative links as many as Windows follows",
			rawLinks: linkChain(62, "", `sub\real.txt`, ""),
			relative: true,
			write:    "l62",
			want:     "sub/real.txt",
		},
		{
			name:     "relative links more than Windows follows",
			rawLinks: linkChain(63, "", `sub\real.txt`, ""),
			relative: true,
			write:    "l63",
		},
		{
			name:     "absolute links as many as Windows follows",
			rawLinks: linkChain(31, "", `\??\{dir}\sub\real.txt`, `\??\{dir}\`),
			write:    "l31",
			want:     "sub/real.txt",
		},
		{
			name:     "absolute links more than Windows follows",
			rawLinks: linkChain(32, "", `\??\{dir}\sub\real.txt`, `\??\{dir}\`),
			write:    "l32",
		},
		{
			name:      "relative links through a junction as many as Windows follows",
			junctions: map[string]string{"junction": `\??\{dir}\sub`},
			rawLinks:  linkChain(20, "sub/", "real.txt", ""),
			relative:  true,
			write:     "junction/l20",
			want:      "sub/real.txt",
		},
		{
			name:      "relative links through a junction more than Windows follows",
			junctions: map[string]string{"junction": `\??\{dir}\sub`},
			rawLinks:  linkChain(21, "sub/", "real.txt", ""),
			relative:  true,
			write:     "junction/l21",
		},
		{
			// Windows leaves the junction to the server, so following it again costs none of the reparse points it
			// follows itself.
			name:      "relative links through a junction on an SMB share",
			junctions: map[string]string{"junction": `\??\{dir}\sub`},
			rawLinks:  linkChain(21, "sub/", "real.txt", ""),
			relative:  true,
			share:     true,
			remote:    true,
			write:     "junction/l21",
			want:      "sub/real.txt",
		},
	} {
		if ((tc.posix || tc.long || tc.dropBoxes != nil) && runtime.GOOS == "windows") ||
			((tc.junctions != nil || tc.rawLinks != nil || tc.prefix != "" || tc.stream != "" || tc.remote) &&
				runtime.GOOS != "windows") {
			continue
		}
		want := tc.want
		if tc.windows != "" && runtime.GOOS == "windows" {
			want = tc.windows
		}
		if tc.winFail && runtime.GOOS == "windows" {
			want = ""
		}
		for _, writer := range writers {
			// A subtest, so that a case that can't be set up fails by name without stopping the others.
			t.Run(tc.name+" with "+writer.name, func(t *testing.T) {
				c := check.New(t)
				dir := c.TempDir()
				resolved, err := filepath.EvalSymlinks(dir)
				if err != nil {
					t.Fatal(err)
				}
				base, long := dir, ""
				if tc.long {
					// macOS fails a path that would be too long with a symlink's target in place of its name.
					base = resolved
					long = longPath(maxPathLen(t) - len(base) - 3)
				}
				// Built without filepath.Join, which would remove ".." elements.
				path := func(rel string) string {
					rel = strings.ReplaceAll(rel, "{long}", long)
					return base + string(filepath.Separator) + filepath.FromSlash(rel)
				}
				rel := resolved[len(filepath.VolumeName(resolved))+1:]
				aboveRoot := strings.Repeat("../", strings.Count(rel, string(filepath.Separator))+2) +
					filepath.ToSlash(rel)
				if tc.share {
					if _, statErr := os.Stat(adminSharePath(t, resolved)); statErr != nil {
						t.Fatal("the admin share could not be reached:", statErr)
					}
				}
				c.NoError(os.MkdirAll(path("sub/inner"), 0o755))
				c.NoError(os.WriteFile(path("sub/real.txt"), []byte("original"), 0o644))
				if tc.long {
					c.NoError(os.MkdirAll(path("{long}"), 0o755))
				}
				if tc.fifo != "" {
					c.NoError(exec.Command("mkfifo", path(tc.fifo)).Run())
				}
				if tc.stream != "" {
					c.NoError(os.WriteFile(path(tc.stream), []byte("original"), 0o644))
				}
				for link, target := range tc.links {
					target = strings.NewReplacer("{above-root}", aboveRoot, "{long}", long).Replace(target)
					symlinkOrSkip(t, filepath.FromSlash(target), path(link))
					got, readErr := os.Readlink(path(link))
					c.NoError(readErr)
					c.Equal(filepath.FromSlash(target), got, "the target %s was created with", link)
				}
				for junction, target := range tc.junctions {
					createJunction(t, path(junction), strings.ReplaceAll(target, "{dir}", resolved))
				}
				for link, target := range tc.rawLinks {
					replacer := strings.NewReplacer("{dir}", resolved, "{device-dir}", ntDevicePath(t, resolved),
						"{drive}", filepath.VolumeName(resolved), "{dir-from-root}", rel,
						"{share-dir}", adminSharePath(t, resolved)[2:])
					createSymlink(t, path(link), replacer.Replace(target), replacer.Replace(target), tc.relative)
				}
				if tc.dropBoxes != nil && os.Geteuid() == 0 {
					t.Skip("root reads a directory whatever its permissions")
				}
				for _, dropBox := range tc.dropBoxes {
					c.NoError(os.MkdirAll(path(dropBox), 0o755))
					c.NoError(os.Chmod(path(dropBox), 0o300))
					// Registered after c.TempDir, so it runs before the test directory is removed, which needs it.
					t.Cleanup(func() { c.NoError(os.Chmod(path(dropBox), 0o755)) })
				}
				written := tc.prefix + path(strings.ReplaceAll(tc.write, "{dir-from-root}", rel))
				if tc.remote {
					written = adminSharePath(t, written)
				}
				switch err = writer.write(written); {
				case want == "" && err == nil:
					t.Errorf("Expected an error; the files in the test directory holding the data: %v",
						filesHolding(dir, "replacement"))
				case want != "" && err != nil:
					t.Errorf("Expected no error, got %v", err)
				case want != "":
					wantPath := path(want)
					if runtime.GOOS == "windows" {
						wantPath = `\\?\` + wantPath // so Win32 doesn't remove a trailing dot from the name
					}
					if data, readErr := os.ReadFile(wantPath); readErr != nil || string(data) != "replacement" {
						t.Errorf("Expected the data in %s; the files in the test directory holding it: %v", want,
							filesHolding(dir, "replacement"))
					}
				}
				for link := range tc.links {
					fi, lstatErr := os.Lstat(path(link))
					c.NoError(lstatErr)
					c.True(lstatErr == nil && fi.Mode()&os.ModeSymlink != 0, "the symlink %s must be left in place",
						link)
				}
			})
		}
	}
}

// linkChain returns n links for rawLinks, dir+"l1" to the first target and each later one, dir+"l2" to dir+"l<n>", to
// prefix followed by the name of the one before it.
func linkChain(n int, dir, first, prefix string) map[string]string {
	links := map[string]string{dir + "l1": first}
	for i := 2; i <= n; i++ {
		links[dir+"l"+strconv.Itoa(i)] = prefix + "l" + strconv.Itoa(i-1)
	}
	return links
}

// maxSymlinks returns the length of the longest chain of symlinks in a test directory that a POSIX OS follows, which is
// less than the number it follows in a path by those in the test directory's own path.
func maxSymlinks(t *testing.T) int {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "l0"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= 1000; n++ {
		link := filepath.Join(dir, "l"+strconv.Itoa(n))
		if err := os.Symlink("l"+strconv.Itoa(n-1), link); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(link); err != nil {
			if !errors.Is(err, syscall.ELOOP) {
				t.Fatal(err)
			}
			return n - 1
		}
	}
	t.Fatal("no limit on the symlinks followed found")
	return 0
}

// filesHolding returns the regular files in dir, found without following links, that hold data, as slash-separated
// paths relative to dir.
func filesHolding(dir, data string) []string {
	var found []string
	//nolint:errcheck // WalkDir returns only what the callback does, which is nil
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		name := path
		if runtime.GOOS == "windows" {
			name = `\\?\` + path // so Win32 doesn't remove a trailing dot from the name
		}
		//nolint:gosec // the test owns dir, so nothing can swap a link in during the walk
		if content, readErr := os.ReadFile(name); readErr == nil && string(content) == data {
			if rel, relErr := filepath.Rel(dir, path); relErr == nil {
				found = append(found, filepath.ToSlash(rel))
			}
		}
		return nil
	})
	return found
}

func TestWriteSafeFile_InvalidFilename(t *testing.T) {
	c := check.New(t)
	dir := c.TempDir()
	c.Chdir(dir)
	sep := string(filepath.Separator)
	// The names refused, mapped to the error each is refused with.
	names := map[string]error{
		"":                   os.ErrInvalid,
		".":                  os.ErrInvalid,
		"..":                 os.ErrInvalid,
		"newdir" + sep:       os.ErrInvalid,
		"newdir" + sep + ".": os.ErrInvalid,
		// A directory, which a file can't be renamed over.
		"dir": syscall.EISDIR,
	}
	// What is in the directory, mapped to its type.
	types := map[string]fs.FileMode{"dir": fs.ModeDir}
	c.NoError(os.Mkdir("dir", 0o755))
	if runtime.GOOS == "windows" {
		createJunction(t, filepath.Join(dir, "junction"), `\??\`+filepath.Join(dir, "dir"))
		names["junction"] = syscall.EISDIR
		types["junction"] = fs.ModeIrregular
	} else {
		// A special file, which would be replaced with a regular file rather than written to.
		c.NoError(exec.Command("mkfifo", "fifo").Run())
		names["fifo"] = os.ErrInvalid
		types["fifo"] = fs.ModeNamedPipe
	}
	for name, want := range names {
		written := false
		err := xos.WriteSafeFile(name, func(_ io.Writer) error {
			written = true
			return nil
		})
		c.True(errors.Is(err, want), "%q: expected %v, got %v", name, want, err)
		c.False(written, "%q must be refused before anything is written", name)
	}
	entries, err := os.ReadDir(dir)
	c.NoError(err)
	c.Equal(len(types), len(entries), "no file may be created for an invalid name")
	for _, entry := range entries {
		c.Equal(types[entry.Name()], entry.Type(), "%s must be left as it was", entry.Name())
	}
}
