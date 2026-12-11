// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xfilepath

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/richardwilkes/toolbox/v3/errs"
)

// UniquePaths returns the given paths made absolute with symlinks resolved, omitting duplicates and any path that lies
// within another. Paths are compared by the files they name rather than by their spelling, so, for example, paths that
// differ only in case on a case-insensitive file system are duplicates. The order of the result is unspecified.
func UniquePaths(paths ...string) ([]string, error) {
	type entry struct {
		path    string
		lineage []os.FileInfo
	}
	entries := make([]entry, 0, len(paths))
	for _, path := range paths {
		actual, err := filepath.Abs(path)
		if err != nil {
			return nil, errs.NewWithCause(path, err)
		}
		if actual, err = filepath.EvalSymlinks(actual); err != nil {
			return nil, errs.NewWithCause(path, err)
		}
		var lineage []os.FileInfo
		if lineage, err = statLineage(actual); err != nil {
			return nil, errs.NewWithCause(path, err)
		}
		add := true
		for i := 0; i < len(entries); {
			if containsSameFile(lineage, entries[i].lineage[0]) {
				// actual is, or lies within, an existing entry.
				add = false
				break
			}
			if containsSameFile(entries[i].lineage, lineage[0]) {
				// An existing entry lies within actual.
				entries = slices.Delete(entries, i, i+1)
			} else {
				i++
			}
		}
		if add {
			entries = append(entries, entry{path: actual, lineage: lineage})
		}
	}
	result := make([]string, len(entries))
	for i, one := range entries {
		result[i] = one.path
	}
	return result, nil
}

// statLineage returns the info for the path followed by that of each of its ancestors.
func statLineage(path string) ([]os.FileInfo, error) {
	var lineage []os.FileInfo
	for {
		fi, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		lineage = append(lineage, fi)
		parent := filepath.Dir(path)
		if parent == path {
			return lineage, nil
		}
		path = parent
	}
}

// containsSameFile reports whether any of the infos describes the same file as fi.
func containsSameFile(infos []os.FileInfo, fi os.FileInfo) bool {
	return slices.ContainsFunc(infos, func(one os.FileInfo) bool { return os.SameFile(one, fi) })
}
