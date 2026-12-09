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
		return term.IsTerminal(int(t.Fd()))
	case *AnsiWriter:
		return IsTerminal(t.w)
	default:
		return false
	}
}

// Size returns the number of columns and rows of the terminal 'w' refers to, or 80 and 24 if that can't be determined.
func Size(w io.Writer) (columns, rows int) {
	switch t := w.(type) {
	case *os.File:
		var err error
		if columns, rows, err = term.GetSize(int(t.Fd())); err == nil {
			return columns, rows
		}
	case *AnsiWriter:
		return Size(t.w)
	}
	return 80, 24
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
		if !enableColor(f.Fd()) {
			return Dumb
		}
		return colorSupport(envTerm)
	}
	return Dumb
}

// RawRead reads a single byte from 'r', temporarily placing it in raw mode if it is a terminal so the enter/return key
// need not be pressed. 'ok' is false if nothing could be read.
func RawRead(r io.Reader) (ch byte, ok bool) {
	var f *os.File
	if f, ok = r.(*os.File); ok {
		fd := int(f.Fd())
		if term.IsTerminal(fd) {
			if state, err := term.MakeRaw(fd); err == nil {
				defer func() {
					if err = term.Restore(fd, state); err != nil {
						errs.Log(errs.NewWithCause("unable to restore terminal state", err))
					}
				}()
			}
		}
	}
	data := make([]byte, 1)
	if numRead, err := r.Read(data); err != nil || numRead == 0 {
		return 0, false
	}
	return data[0], true
}
