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
	"os"

	"golang.org/x/sys/unix"
)

// syncBeforeRename writes f out with F_BARRIERFSYNC, which has the drive keep whatever is written later, such as a
// rename of f over another file, from reaching the disk before f's content, without waiting, as f.Sync does at many
// times the cost, for the drive to write out all it holds. A drive that can't order its writes so is flushed in full
// instead, and f.Sync is used where the file system has no such call.
func syncBeforeRename(f *os.File) error {
	if _, err := unix.FcntlInt(f.Fd(), unix.F_BARRIERFSYNC, 0); err != nil {
		return f.Sync()
	}
	return nil
}
