// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

// Package xterm provides terminal utilities.
package xterm

import (
	"io"
	"os"

	"github.com/richardwilkes/toolbox/v2/errs"
	"golang.org/x/term"
)

// IsTerminal returns true if 'w' is an *os.File, or an *AnsiWriter wrapping one, that refers to a terminal.
func IsTerminal(w io.Writer) bool {
	switch t := w.(type) {
	case *os.File:
		var isTerminal bool
		err := withFd(t, func(fd uintptr) error {
			isTerminal = term.IsTerminal(int(fd))
			return nil
		})
		return err == nil && isTerminal
	case *AnsiWriter:
		return IsTerminal(t.w)
	default:
		return false
	}
}

// Size returns the number of columns and rows of the terminal 'w' refers to, substituting 80 columns or 24 rows for a
// dimension that can't be determined.
func Size(w io.Writer) (columns, rows int) {
	switch t := w.(type) {
	case *os.File:
		if err := withFd(t, func(fd uintptr) (err error) {
			columns, rows, err = term.GetSize(int(fd))
			return err
		}); err != nil {
			columns, rows = 0, 0
		}
	case *AnsiWriter:
		return Size(t.w)
	}
	if columns < 1 {
		columns = 80
	}
	if rows < 1 {
		rows = 24
	}
	return columns, rows
}

// DetectKind returns the Kind of terminal 'w' refers to, or Dumb if 'w' is not a terminal.
func DetectKind(w io.Writer) Kind {
	if a, ok := w.(*AnsiWriter); ok {
		return DetectKind(a.w)
	}
	if f, ok := w.(*os.File); ok && IsTerminal(f) {
		envTerm := os.Getenv("TERM")
		if envTerm == "dumb" {
			return Dumb
		}
		var enabled bool
		if err := withFd(f, func(fd uintptr) error {
			enabled = enableColor(fd)
			return nil
		}); err != nil || !enabled {
			return Dumb
		}
		return colorSupport(envTerm)
	}
	return Dumb
}

// RawRead reads a single byte from 'r', temporarily placing it in raw mode if it is a terminal so the enter/return key
// need not be pressed. 'ok' is false if nothing could be read.
func RawRead(r io.Reader) (ch byte, ok bool) {
	if f, isFile := r.(*os.File); isFile {
		var state *term.State
		if err := withFd(f, func(fd uintptr) (err error) {
			if term.IsTerminal(int(fd)) {
				state, err = term.MakeRaw(int(fd))
			}
			return err
		}); err == nil && state != nil {
			defer func() {
				if err = withFd(f, func(fd uintptr) error { return term.Restore(int(fd), state) }); err != nil {
					errs.Log(errs.NewWithCause("unable to restore terminal state", err))
				}
			}()
		}
	}
	data := make([]byte, 1)
	if numRead, _ := r.Read(data); numRead == 0 { //nolint:errcheck // A byte may arrive with an error, such as io.EOF
		return 0, false
	}
	return data[0], true
}

// withFd calls fn with f's file descriptor and returns fn's error, or an error if f is closed. Unlike (*os.File).Fd, it
// leaves a non-blocking f in non-blocking mode, so f's deadlines keep working.
func withFd(f *os.File, fn func(fd uintptr) error) error {
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	if ctlErr := rc.Control(func(fd uintptr) { err = fn(fd) }); ctlErr != nil {
		return ctlErr
	}
	return err
}
