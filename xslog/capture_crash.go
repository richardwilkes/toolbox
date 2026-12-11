// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xslog

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/richardwilkes/toolbox/v2/errs"
)

// CaptureCrashOutput has the Go runtime write its crash report (the message and goroutine dump from an unrecovered
// panic or fatal runtime error) to a "-crash" file beside the log as well as to standard error, which is discarded for
// an application launched from the Finder or its equivalent. The file is appended to and, when this is called, rotated
// on the same terms as the log; see RotateCrashOutput.
func CaptureCrashOutput(cfg Rotator) {
	cfg.Normalize()
	base := strings.TrimSuffix(cfg.Path, LogFileExt) + "-crash"
	path := base + LogFileExt
	if err := os.MkdirAll(filepath.Dir(path), cfg.DirMode); err != nil {
		errs.Log(errs.NewWithCause("unable to create the directory for the crash output file", err), "path", path)
		return
	}
	RotateCrashOutput(base, cfg)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, cfg.FileMode)
	if err != nil {
		errs.Log(errs.NewWithCause("unable to create the crash output file", err), "path", path)
		return
	}
	// SetCrashOutput duplicates the descriptor, so ours is no longer needed once it returns.
	defer func() {
		if err = f.Close(); err != nil {
			errs.Log(errs.NewWithCause("unable to close the crash output file", err), "path", path)
		}
	}()
	if err = debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
		errs.Log(errs.NewWithCause("unable to direct crash output to a file", err), "path", path)
	}
}

// RotateCrashOutput moves the crash output file for base aside once it has reached cfg.MaxSize, keeping at most
// cfg.MaxBackups backups. The runtime writes a crash report straight to the file descriptor as the process dies, so
// rotation can only happen when the file is opened; as a run appends at most one report, that suffices. cfg is
// normalized first; its Path is not used.
func RotateCrashOutput(base string, cfg Rotator) {
	cfg.Normalize()
	fi, err := os.Stat(CrashOutputPathFor(base, 0))
	if err != nil || fi.Size() < cfg.MaxSize {
		return
	}
	// Remove the oldest backup and any higher-numbered ones left by a previous run with a larger MaxBackups. Backups
	// are consecutive, so the first missing slot ends the sweep.
	for n := cfg.MaxBackups; ; n++ {
		if err = os.Remove(CrashOutputPathFor(base, n)); err != nil {
			if !os.IsNotExist(err) {
				errs.Log(errs.NewWithCause("unable to prune a crash output backup", err), "path",
					CrashOutputPathFor(base, n))
			}
			break
		}
	}
	for i := cfg.MaxBackups; i > 0; i-- {
		if err = os.Rename(CrashOutputPathFor(base, i-1), CrashOutputPathFor(base, i)); err != nil &&
			!os.IsNotExist(err) {
			errs.Log(errs.NewWithCause("unable to rotate the crash output file", err), "path",
				CrashOutputPathFor(base, i-1))
			return
		}
	}
}

// CrashOutputPathFor returns the path of the crash output file for base when n <= 0, or of its n-th backup otherwise,
// named as the log's rotating writer names its own.
func CrashOutputPathFor(base string, n int) string {
	if n <= 0 {
		return base + LogFileExt
	}
	return fmt.Sprintf("%s-%d%s", base, n, LogFileExt)
}
