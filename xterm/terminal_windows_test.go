// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xterm_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/richardwilkes/toolbox/v3/check"
	"github.com/richardwilkes/toolbox/v3/xterm"
	"golang.org/x/sys/windows"
)

func TestDetectKindEnablesVirtualTerminalOnGivenConsole(t *testing.T) {
	c := check.New(t)
	conOut, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no console attached: %v", err)
	}
	defer func() { c.NoError(conOut.Close()) }()
	handle := windows.Handle(conOut.Fd())
	var savedMode uint32
	c.NoError(windows.GetConsoleMode(handle, &savedMode))
	defer func() { c.NoError(windows.SetConsoleMode(handle, savedMode)) }()
	c.NoError(windows.SetConsoleMode(handle, savedMode&^windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING))

	// Make standard output a file, so the console is reachable only through the writer given to DetectKind.
	redirect, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	c.NoError(err)
	defer func() { c.NoError(redirect.Close()) }()
	stdout, err := windows.GetStdHandle(windows.STD_OUTPUT_HANDLE)
	c.NoError(err)
	c.NoError(windows.SetStdHandle(windows.STD_OUTPUT_HANDLE, windows.Handle(redirect.Fd())))
	defer func() { c.NoError(windows.SetStdHandle(windows.STD_OUTPUT_HANDLE, stdout)) }()

	t.Setenv("TERM", "")
	c.NotEqual(xterm.Dumb, xterm.DetectKind(conOut))
	var mode uint32
	c.NoError(windows.GetConsoleMode(handle, &mode))
	c.True(mode&windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING != 0, "virtual terminal processing not enabled")
}
