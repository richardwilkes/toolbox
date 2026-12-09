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
	"os"
	"syscall"
	"testing"
)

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
