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
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/richardwilkes/toolbox/v3/check"
)

func TestOpenBrowserReportsOpenerFailure(t *testing.T) {
	if runtime.GOOS != MacOS {
		t.Skip("other openers may report a missing file in a desktop dialog")
	}
	check.New(t).HasError(OpenBrowser(filepath.Join(t.TempDir(), "missing.txt")))
}

func TestRunOpenerReturnsWhileOpenerRuns(t *testing.T) {
	if runtime.GOOS == WindowsOS {
		t.Skip("no sleep command")
	}
	c := check.New(t)
	cmd := exec.Command("sleep", "60")
	start := time.Now()
	err := runOpener(cmd)
	elapsed := time.Since(start)
	c.NoError(err)
	if err == nil {
		c.NoError(cmd.Process.Kill())
	}
	c.True(elapsed < time.Second, "runOpener held the caller for %v", elapsed)
}

func TestBrowserCommand(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		goos   string
		target string
		cmd    string
		args   []string
	}{
		{goos: MacOS, target: "-aTerminal", cmd: "open", args: []string{"--", "-aTerminal"}},
		{goos: LinuxOS, target: "-notes.txt", cmd: "xdg-open", args: []string{"./-notes.txt"}},
		// Left to shellOpen, as cmd.exe would run "calc" and rundll32 would pass Go's quoting through in the URL.
		{goos: WindowsOS, target: `https://x.com/?q="a b"&calc`},
		// Left to shellOpen, as explorer would split it at the comma.
		{goos: WindowsOS, target: `C:\docs\a,b.pdf`},
	} {
		cmd, args, err := browserCommand(tc.goos, tc.target)
		c.NoError(err, "%s %q", tc.goos, tc.target)
		c.Equal(tc.cmd, cmd, "%s %q", tc.goos, tc.target)
		c.Equal(tc.args, args, "%s %q", tc.goos, tc.target)
	}
}
