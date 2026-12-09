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
	"path/filepath"
	"runtime"
	"testing"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/xos"
)

// TestFontDirsMatchFontconfigOnLinux verifies that the per-user directories fontconfig searches precede the system
// ones, with $XDG_DATA_HOME falling back to ~/.local/share when unset or relative.
func TestFontDirsMatchFontconfigOnLinux(t *testing.T) {
	if runtime.GOOS != xos.LinuxOS {
		t.Skip("covers the Linux directory list")
	}
	c := check.New(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, dataHome := range []string{"", "data", filepath.Join(t.TempDir(), "data")} {
		t.Setenv("XDG_DATA_HOME", dataHome)
		userFonts := filepath.Join(home, ".local", "share", "fonts")
		if filepath.IsAbs(dataHome) {
			userFonts = filepath.Join(dataHome, "fonts")
		}
		c.Equal([]string{userFonts, filepath.Join(home, ".fonts"), "/usr/local/share/fonts", "/usr/share/fonts"},
			xos.FontDirs(), "XDG_DATA_HOME=%q", dataHome)
	}
}
