// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xos_test

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func openPTY() (master, slave *os.File, err error) {
	if master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0); err != nil {
		return nil, nil, err
	}
	fd := int(master.Fd())
	if err = unix.IoctlSetInt(fd, unix.TIOCPTYGRANT, 0); err == nil {
		if err = unix.IoctlSetInt(fd, unix.TIOCPTYUNLK, 0); err == nil {
			var st unix.Stat_t
			if err = unix.Fstat(fd, &st); err == nil {
				// XNU names the slave after the master's minor device number.
				name := fmt.Sprintf("/dev/ttys%03d", unix.Minor(uint64(st.Rdev)))
				slave, err = os.OpenFile(name, os.O_RDWR|unix.O_NOCTTY, 0)
			}
		}
	}
	if err != nil {
		_ = master.Close() //nolint:errcheck // Already failing
		return nil, nil, err
	}
	return master, slave, nil
}
