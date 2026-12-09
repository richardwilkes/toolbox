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
	"cmp"
	"os"
	"os/user"
	"runtime"
)

// CurrentUserName returns the current user's display name, falling back to the account name, then to the USER
// environment variable, or on Windows, which doesn't set that, USERNAME.
func CurrentUserName() string {
	if u, err := user.Current(); err == nil {
		return cmp.Or(u.Name, u.Username)
	}
	if runtime.GOOS == WindowsOS {
		return os.Getenv("USERNAME")
	}
	return os.Getenv("USER")
}
