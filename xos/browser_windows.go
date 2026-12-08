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
	"errors"
	"runtime"
	"syscall"

	"golang.org/x/sys/windows"
)

// shellOpen opens pathOrURL with ShellExecuteW, which takes it as a single unparsed string.
func shellOpen(pathOrURL string) error {
	file, err := windows.UTF16PtrFromString(pathOrURL)
	if err != nil {
		return err
	}
	// ShellExecuteW may delegate to shell extensions that require a COM single-threaded apartment.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err = windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err == nil ||
		errors.Is(err, syscall.Errno(windows.S_FALSE)) {
		defer windows.CoUninitialize()
	}
	return windows.ShellExecute(0, nil, file, nil, nil, windows.SW_SHOWNORMAL)
}
