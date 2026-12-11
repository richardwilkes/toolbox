// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

//go:build !windows

package xterm

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/richardwilkes/toolbox/v3/check"
	"golang.org/x/sys/unix"
)

func TestSizeSubstitutesDefaultForUnknownDimension(t *testing.T) {
	c := check.New(t)
	master, slave, err := openPTY()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { c.NoError(master.Close()) }()
	defer func() { c.NoError(slave.Close()) }()
	for _, tc := range []struct {
		wantCols, wantRows int
		cols, rows         uint16
	}{
		{cols: 0, rows: 0, wantCols: 80, wantRows: 24},
		{cols: 100, rows: 0, wantCols: 100, wantRows: 24},
		{cols: 0, rows: 50, wantCols: 80, wantRows: 50},
	} {
		c.NoError(unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: tc.rows, Col: tc.cols}))
		cols, rows := Size(slave)
		c.Equal(tc.wantCols, cols, "columns for a %dx%d terminal", tc.cols, tc.rows)
		c.Equal(tc.wantRows, rows, "rows for a %dx%d terminal", tc.cols, tc.rows)
	}
}

func TestFileReadDeadlineSurvivesTerminalQueries(t *testing.T) {
	t.Setenv("TERM", "xterm")
	for _, tc := range []struct {
		call func(*os.File)
		name string
	}{
		{name: "IsTerminal", call: func(f *os.File) { IsTerminal(f) }},
		{name: "Size", call: func(f *os.File) { Size(f) }},
		{name: "DetectKind", call: func(f *os.File) { DetectKind(f) }},
		{name: "RawRead", call: func(f *os.File) { RawRead(f) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			master, slave, err := openPTY()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { c.NoError(master.Close()) }()
			defer func() { c.NoError(slave.Close()) }()
			c.NoError(slave.SetReadDeadline(time.Now().Add(10 * time.Millisecond)))
			var readErr error
			done := make(chan struct{})
			go func() {
				defer close(done)
				tc.call(slave)
				_, readErr = slave.Read(make([]byte, 1))
			}()
			select {
			case <-done:
				c.True(errors.Is(readErr, os.ErrDeadlineExceeded), "expected the read deadline to expire, got %v",
					readErr)
			case <-time.After(5 * time.Second):
				c.Error("the read deadline was ignored")
				_, err = master.WriteString("\n\n") // Unblock the reads.
				c.NoError(err)
				<-done
			}
		})
	}
}

//nolint:goconst // The tests are more readable without constants for duplicated string
func TestColorSupport(t *testing.T) {
	for _, tc := range []struct {
		name        string
		colorTerm   string
		termProgram string
		termVersion string
		term        string
		want        Kind
	}{
		{name: "COLORTERM=truecolor", colorTerm: "truecolor", term: "xterm", want: Color24},
		{name: "COLORTERM=24bit", colorTerm: "24bit", term: "xterm", want: Color24},
		{name: "COLORTERM=24bit not downgraded by 256 TERM", colorTerm: "24bit", term: "xterm-256color", want: Color24},
		{name: "COLORTERM hint with 256 TERM stays 256", colorTerm: "yes", term: "xterm-256color", want: Color8},
		{name: "COLORTERM hint with 16 TERM", colorTerm: "yes", term: "xterm", want: Color4},
		{name: "COLORTERM hint with unknown TERM", colorTerm: "1", term: "frobozz", want: Color4},
		{name: "empty COLORTERM is not a hint", colorTerm: "", term: "frobozz", want: Dumb},
		{name: "empty COLORTERM with 256 TERM", colorTerm: "", term: "xterm-256color", want: Color8},
		{name: "256 TERM with feature suffix", colorTerm: "", term: "screen-256color-bce", want: Color8},
		{name: "empty COLORTERM with 16 TERM", colorTerm: "", term: "xterm", want: Color4},
		{name: "empty COLORTERM and empty TERM", colorTerm: "", term: "", want: Dumb},
		{name: "vt100 is monochrome", colorTerm: "", term: "vt100", want: Mono},
		{name: "vt220 is monochrome", colorTerm: "", term: "vt220", want: Mono},
		{name: "COLORTERM hint with monochrome TERM", colorTerm: "yes", term: "vt100", want: Color4},
		{name: "iTerm.app v3 is truecolor", termProgram: "iTerm.app", termVersion: "3.4.1", term: "frobozz", want: Color24},
		{name: "iTerm.app v2 is 256", termProgram: "iTerm.app", termVersion: "2.9", term: "frobozz", want: Color8},
		{name: "Apple_Terminal is 256", termProgram: "Apple_Terminal", term: "frobozz", want: Color8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			t.Setenv("COLORTERM", tc.colorTerm)
			t.Setenv("TERM_PROGRAM", tc.termProgram)
			t.Setenv("TERM_PROGRAM_VERSION", tc.termVersion)
			c.Equal(tc.want, colorSupport(tc.term))
		})
	}
}
