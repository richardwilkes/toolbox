// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xyaml_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/richardwilkes/toolbox/v3/check"
	"github.com/richardwilkes/toolbox/v3/xyaml"
)

func TestLoadSaveYAML(t *testing.T) {
	type data struct {
		Name  string
		Count int
	}
	value := &data{
		Name:  "Ziggy",
		Count: 12345,
	}
	c := check.New(t)
	p := filepath.Join(t.TempDir(), "test1.yaml")
	c.NoError(xyaml.Save(p, value))
	var value2 data
	c.NoError(xyaml.Load(p, &value2))
	c.Equal(value, &value2)
	var value3 data
	c.NoError(xyaml.LoadFS(os.DirFS(filepath.Dir(p)), "test1.yaml", &value3))
	c.Equal(value, &value3)
}

func TestSaveWithModeSetsNewFileMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits are not meaningful on Windows")
	}
	c := check.New(t)
	p := filepath.Join(t.TempDir(), "private.yaml")
	c.NoError(xyaml.SaveWithMode(p, map[string]int{"a": 1}, 0o600))
	fi, err := os.Stat(p)
	c.NoError(err)
	c.Equal(os.FileMode(0o600), fi.Mode().Perm())
}
