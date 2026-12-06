// Copyright (c) 2021-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package uti_test

import (
	"testing"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/uti"
)

func TestConformsTo(t *testing.T) {
	c := check.New(t)

	c.True(uti.PlainText.ConformsTo(uti.Content))
	c.False(uti.Content.ConformsTo(uti.PlainText))
	c.True(uti.UTF8PlainText.ConformsTo(uti.Content))
	c.True(uti.UTF8PlainText.ConformsTo(uti.PlainText))
	c.False(uti.PlainText.ConformsTo(uti.UTF8PlainText))

	// UTIs compare case-insensitively.
	c.True(uti.PlainText.ConformsTo(&uti.DataType{UTI: "PUBLIC.TEXT"}))

	// Cyclic parents terminate.
	a := &uti.DataType{UTI: "test.uti.cycle-a"}
	b := &uti.DataType{UTI: "test.uti.cycle-b", Parents: []*uti.DataType{a}}
	a.Parents = []*uti.DataType{b}
	c.False(a.ConformsTo(uti.Text))
	c.True(a.ConformsTo(b))
}

func TestByExtension(t *testing.T) {
	c := check.New(t)

	// Regression check: byExtension was once mistakenly populated from MimeTypes rather than Extensions.
	c.Equal([]*uti.DataType{uti.JSON}, uti.ByExtension(".json"))
	c.Equal([]*uti.DataType{uti.PlainText}, uti.ByExtension(".txt"))
	c.Equal([]*uti.DataType{uti.PNG}, uti.ByExtension(".png"))

	// Lookup is case-insensitive.
	c.Equal([]*uti.DataType{uti.JSON}, uti.ByExtension(".JSON"))

	// Unknown extensions, including MIME-type strings, return nil.
	c.Nil(uti.ByExtension(".no-such-extension"))
	c.Nil(uti.ByExtension("application/json"))
}

func TestRegisterUnregisterExtension(t *testing.T) {
	c := check.New(t)

	c.Nil(uti.ByExtension(".uti-test-ext"))

	dt := uti.Register(&uti.DataType{
		UTI:        "test.uti.custom",
		Parents:    []*uti.DataType{uti.Data},
		MimeTypes:  []string{"application/x-uti-test", "Application/X-UTI-Test"},
		Extensions: []string{".uti-test-ext", ".UTI-TEST-EXT"},
	})
	c.Equal([]*uti.DataType{dt}, uti.ByExtension(".uti-test-ext"))
	c.Equal([]*uti.DataType{dt}, uti.ByMimeType("application/x-uti-test"))
	c.Equal(dt, uti.ByUTI("test.uti.custom"))

	other := uti.Register(&uti.DataType{
		UTI:        "test.uti.other",
		MimeTypes:  []string{"application/x-uti-test"},
		Extensions: []string{".uti-test-ext"},
	})
	byExt := uti.ByExtension(".uti-test-ext")
	byMime := uti.ByMimeType("application/x-uti-test")
	c.Equal([]*uti.DataType{dt, other}, byExt)
	c.Equal([]*uti.DataType{dt, other}, byMime)

	// Slices returned by lookups are unaffected by later registry changes.
	uti.Unregister(dt)
	c.Equal([]*uti.DataType{dt, other}, byExt)
	c.Equal([]*uti.DataType{dt, other}, byMime)
	c.Equal([]*uti.DataType{other}, uti.ByExtension(".uti-test-ext"))
	c.Equal([]*uti.DataType{other}, uti.ByMimeType("application/x-uti-test"))

	// Unregistering a replaced DataType leaves its replacement registered.
	replacement := uti.Register(&uti.DataType{
		UTI:        "test.uti.other",
		MimeTypes:  []string{"application/x-uti-test"},
		Extensions: []string{".uti-test-ext"},
	})
	uti.Unregister(other)
	c.Equal(replacement, uti.ByUTI("test.uti.other"))
	c.Equal([]*uti.DataType{replacement}, uti.ByExtension(".uti-test-ext"))
	c.Equal([]*uti.DataType{replacement}, uti.ByMimeType("application/x-uti-test"))

	uti.Unregister(replacement)
	c.Nil(uti.ByExtension(".uti-test-ext"))
	c.Nil(uti.ByMimeType("application/x-uti-test"))
	c.Nil(uti.ByUTI("test.uti.custom"))
	c.Nil(uti.ByUTI("test.uti.other"))
}
