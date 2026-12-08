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

	"github.com/richardwilkes/toolbox/v2/check"
)

// TestOpenBrowserReportsOpenerFailure verifies that OpenBrowser returns an error when the opener exits with a failure
// status.
func TestOpenBrowserReportsOpenerFailure(t *testing.T) {
	if runtime.GOOS != MacOS {
		t.Skip("other openers may report a missing file in a desktop dialog")
	}
	check.New(t).HasError(OpenBrowser(filepath.Join(t.TempDir(), "missing.txt")))
}

// TestRunOpenerReturnsWhileOpenerRuns verifies that an opener that keeps running does not hold the caller for a second
// or more.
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

// TestBrowserCommand verifies that a target resembling an option, or containing characters cmd.exe or explorer would
// re-parse, reaches the opener as a single argument it cannot read as an option, or is left to shellOpen.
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
		// No command: OpenBrowser hands the URL to the shell, as cmd.exe would run "calc" and rundll32 would pass Go's
		// quoting and escaping through as part of the URL.
		{goos: WindowsOS, target: `https://x.com/?q="a b"&calc`},
		// No command: OpenBrowser hands the path to the shell, as explorer would split it at the comma.
		{goos: WindowsOS, target: `C:\docs\a,b.pdf`},
	} {
		cmd, args, err := browserCommand(tc.goos, tc.target)
		c.NoError(err, "%s %q", tc.goos, tc.target)
		c.Equal(tc.cmd, cmd, "%s %q", tc.goos, tc.target)
		c.Equal(tc.args, args, "%s %q", tc.goos, tc.target)
	}
}
