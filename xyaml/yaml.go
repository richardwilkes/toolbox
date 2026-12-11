// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xyaml

import (
	"bufio"
	"io"
	"io/fs"
	"os"

	"github.com/richardwilkes/toolbox/v3/errs"
	"github.com/richardwilkes/toolbox/v3/xio"
	"github.com/richardwilkes/toolbox/v3/xos"

	"go.yaml.in/yaml/v3"
)

// Load decodes the YAML file at 'path' into 'data'.
func Load(path string, data any) error {
	f, err := os.Open(path)
	if err != nil {
		return errs.NewWithCause(path, err)
	}
	return load(f, path, data)
}

// LoadFS decodes the YAML file at 'path' within 'fsys' into 'data'.
func LoadFS(fsys fs.FS, path string, data any) error {
	f, err := fsys.Open(path)
	if err != nil {
		return errs.NewWithCause(path, err)
	}
	return load(f, path, data)
}

func load(r io.ReadCloser, path string, data any) error {
	defer xio.CloseIgnoringErrors(r)
	if err := yaml.NewDecoder(bufio.NewReader(r)).Decode(data); err != nil {
		return errs.NewWithCause(path, err)
	}
	return nil
}

// Save is SaveWithMode with a mode of 0666, the mode os.Create uses.
func Save(path string, data any) error {
	return SaveWithMode(path, data, 0o666)
}

// SaveWithMode encodes 'data' as YAML to 'path' via xos.WriteSafeFileWithMode, so a failure does not overwrite an
// existing file. If the file does not exist, it is created with 'mode' (before umask); an existing file keeps the mode
// it has.
func SaveWithMode(path string, data any, mode fs.FileMode) error {
	if err := xos.WriteSafeFileWithMode(path, mode, func(w io.Writer) error {
		encoder := yaml.NewEncoder(w)
		encoder.SetIndent(2)
		if err := encoder.Encode(data); err != nil {
			return errs.Wrap(err)
		}
		return errs.Wrap(encoder.Close())
	}); err != nil {
		return errs.NewWithCause(path, err)
	}
	return nil
}
