// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

//go:build unix

package xos_test

import (
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/xos"
)

// TestCopyModeFollowsUmask verifies that Copy gives a new destination the source's mode as the umask leaves it, without
// any owner permission added for the copy to be made that the source lacks, and any missing parent directory 0o755 as
// the umask leaves it, while an existing destination keeps its mode, but for any permission for its group that others
// lack, if it has a group the process can't give the file that replaces it.
func TestCopyModeFollowsUmask(t *testing.T) {
	for _, tc := range []struct {
		name     string
		umask    int
		src      fs.FileMode // The mode of the source, a directory if ModeDir is set, else a file.
		existing fs.FileMode // If not 0, the mode of an existing destination, of the same type.
		foreign  bool        // Whether the existing destination has the group xos.ForeignGroupDir gives it.
		want     fs.FileMode
	}{
		{name: "read-only file", umask: 0o077, src: 0o444, want: 0o400},
		{name: "read-only file onto a file", umask: 0o077, src: 0o444, existing: 0o600, want: 0o600},
		{
			name:     "file onto a file of a group the process isn't in",
			umask:    0o022,
			src:      0o644,
			existing: 0o664,
			foreign:  true,
			want:     0o644,
		},
		{name: "private directory", umask: 0o022, src: fs.ModeDir | 0o700, want: fs.ModeDir | 0o700},
		{name: "directory without owner write", umask: 0o022, src: fs.ModeDir | 0o577, want: fs.ModeDir | 0o555},
		{
			name:     "read-only directory onto a directory",
			umask:    0o022,
			src:      fs.ModeDir | 0o555,
			existing: fs.ModeDir | 0o700,
			want:     fs.ModeDir | 0o700,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			dir := c.TempDir()
			src := filepath.Join(dir, "src")
			dst := filepath.Join(dir, "p", "a", "dst")
			setUmask(t, tc.umask)
			for path, mode := range map[string]fs.FileMode{src: tc.src, dst: tc.existing} {
				switch {
				case mode == 0:
					continue
				case mode.IsDir():
					c.NoError(os.MkdirAll(path, 0o700))
				default:
					c.NoError(os.MkdirAll(filepath.Dir(path), 0o700))
					c.NoError(os.WriteFile(path, nil, 0o600))
				}
				c.NoError(os.Chmod(path, mode))
			}
			run := func(f func()) { f() }
			if tc.foreign {
				var foreignDir string
				foreignDir, run = xos.ForeignGroupDir(t)
				moved := filepath.Join(foreignDir, "dst")
				c.NoError(os.WriteFile(moved, nil, 0o600))
				c.NoError(os.Chmod(moved, tc.existing))
				c.NoError(os.Rename(moved, dst))
			}
			var err error
			run(func() { err = xos.Copy(src, dst) })
			c.NoError(err)
			fi, err := os.Stat(dst)
			c.NoError(err)
			c.Equal(tc.want, fi.Mode())
			if tc.existing == 0 {
				for _, parent := range []string{filepath.Dir(dst), filepath.Dir(filepath.Dir(dst))} {
					fi, err = os.Stat(parent)
					c.NoError(err)
					c.Equal(fs.ModeDir|0o755&^fs.FileMode(tc.umask), fi.Mode(), parent)
				}
			}
		})
	}
}

// setUmask sets the umask of the process to mask until the test ends.
func setUmask(t *testing.T, mask int) {
	t.Helper()
	old := syscall.Umask(mask)
	t.Cleanup(func() { syscall.Umask(old) })
}

// fileSizeLimit returns a size for limitFileSize that leaves room for the log of the files the test opens, which the
// testing package writes as it goes, to grow while the limit is set.
func fileSizeLimit(t *testing.T) int64 {
	t.Helper()
	var size int64
	if f := flag.Lookup("test.testlogfile"); f != nil && f.Value.String() != "" {
		fi, err := os.Stat(f.Value.String())
		if err != nil {
			t.Fatal(err)
		}
		size = fi.Size()
	}
	return size + 1<<16
}

// limitFileSize calls f with the size of the files the process writes limited to n bytes, so that writing more fails.
func limitFileSize(t *testing.T, n int64, f func()) {
	t.Helper()
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		t.Fatal(err)
	}
	restore := limit
	limit.Cur = uint64(n)
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &restore); err != nil {
			t.Fatal(err)
		}
	}()
	f()
}
