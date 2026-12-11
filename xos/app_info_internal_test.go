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
	"testing"

	"github.com/richardwilkes/toolbox/v2/check"
)

// TestModuleVersion verifies that AppVersion is taken from the main module's version without the "+dirty" suffix that
// go build adds for a modified checkout, as VCSModified tells that instead, and not from the pseudo-version of a commit
// with no tagged version before it.
func TestModuleVersion(t *testing.T) {
	c := check.New(t)
	for version, want := range map[string]string{
		"(devel)":      "",
		"v1.2.3":       "1.2.3",
		"v1.2.3+dirty": "1.2.3",
		"v1.2.4-0.20261209165841-a6b0c12ab5eb+dirty": "1.2.4-0.20261209165841-a6b0c12ab5eb",
		"v0.0.0-20261209165841-a6b0c12ab5eb":         "",
		"v0.0.0-20261209165841-a6b0c12ab5eb+dirty":   "",
		"v2.0.0-20261209165841-a6b0c12ab5eb":         "",
		"v2.0.0-rc.1":                                "2.0.0-rc.1",
	} {
		c.Equal(want, moduleVersion(version), version)
	}
}
