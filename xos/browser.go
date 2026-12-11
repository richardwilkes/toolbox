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
	"runtime"
	"strings"
	"time"

	"github.com/richardwilkes/toolbox/v3/errs"
)

// openerFailureWindow is how long OpenBrowser waits for the opener to exit before assuming it succeeded.
const openerFailureWindow = 250 * time.Millisecond

// OpenBrowser asks the system to open the provided path or URL. It returns an error if the opener cannot be started or
// promptly exits with a failure status; an opener still running after a brief wait is assumed to have succeeded.
func OpenBrowser(pathOrURL string) error {
	cmd, args, err := browserCommand(runtime.GOOS, pathOrURL)
	if err != nil {
		return err
	}
	if cmd == "" {
		err = shellOpen(pathOrURL)
	} else {
		err = runOpener(exec.Command(cmd, args...))
	}
	if err != nil {
		return errs.NewWithCause("unable to open "+pathOrURL, err)
	}
	return nil
}

// runOpener starts c and returns its failure if it exits within openerFailureWindow.
func runOpener(c *exec.Cmd) error {
	if err := c.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	// Waiting also reaps the opener if it outlives the window.
	go func() { done <- c.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(openerFailureWindow):
		return nil
	}
}

// browserCommand returns the command and arguments that open pathOrURL on goos. An empty cmd means pathOrURL is to be
// passed to shellOpen instead.
func browserCommand(goos, pathOrURL string) (cmd string, args []string, err error) {
	switch goos {
	case MacOS:
		cmd = "open"
		args = append(args, "--", pathOrURL)
	case LinuxOS:
		cmd = "xdg-open"
		// xdg-open has no end-of-options marker, and a URL cannot start with "-", so such a value is a relative path.
		if strings.HasPrefix(pathOrURL, "-") {
			pathOrURL = "./" + pathOrURL
		}
		args = append(args, pathOrURL)
	case WindowsOS:
		// Left to shellOpen, as no opener takes its command line intact: cmd.exe re-parses characters such as & and |,
		// explorer splits at commas and reads a leading "/" as a switch, and rundll32 passes Go's quoting and escaping
		// through as part of the URL.
	default:
		return "", nil, errs.New("unsupported OS")
	}
	return cmd, args, nil
}
