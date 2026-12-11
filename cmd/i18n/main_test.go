// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package main

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/richardwilkes/toolbox/v3/check"
	"github.com/richardwilkes/toolbox/v3/xos"
)

const runMainEnv = "I18N_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	// The tests run the tool by re-executing the test binary with this variable set.
	if os.Getenv(runMainEnv) == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

func TestTemplateGeneration(t *testing.T) {
	textFile := func(text string) string {
		return "package p\n\nimport \"github.com/richardwilkes/toolbox/v3/i18n\"\n\nvar _ = i18n.Text(" +
			strconv.Quote(text) + ")\n"
	}
	kept := textFile("Kept")
	for _, tc := range []struct {
		name       string
		files      map[string]string
		links      map[string]string // link name to target
		previous   string            // content of the output file before the run
		output     string
		paths      []string
		keys       []string
		stderr     []string
		exitCode   int
		writesFail bool // run with a file size limit of zero, so every write to a regular file fails
	}{
		{
			name:     "fails without writing a template when a path is missing",
			files:    map[string]string{"pkg/a.go": kept},
			paths:    []string{"pkg", "doesnotexist"},
			exitCode: 1,
			stderr:   []string{"doesnotexist"},
		},
		{
			name:     "fails without writing a template when a path is a dangling symlink",
			links:    map[string]string{"dangling": "missing"},
			paths:    []string{"dangling"},
			exitCode: 1,
			stderr:   []string{"dangling"},
		},
		{
			name: "skips directories the go tool ignores",
			files: map[string]string{
				"a.go":               kept,
				"testdata/broken.go": "package broken\n\nfunc {\n",
				"vendor/v/v.go":      textFile("Vendored"),
				".hidden/h.go":       textFile("Hidden"),
				"_skip/s.go":         textFile("Skipped"),
			},
			paths: []string{"."},
			keys:  []string{"Kept"},
		},
		{
			name:  "scans an explicitly named directory the go tool ignores",
			files: map[string]string{"testdata/a.go": kept},
			paths: []string{"testdata"},
			keys:  []string{"Kept"},
		},
		{
			name:  "scans a symlink to a directory named on the command line",
			files: map[string]string{"pkg/a.go": kept},
			links: map[string]string{"link": "pkg"},
			paths: []string{"link"},
			keys:  []string{"Kept"},
		},
		{
			name: "extracts concatenated literals and calls through renamed imports",
			files: map[string]string{
				"pkg/a.go": `package pkg

import (
	other "example.com/other"
	tr "github.com/richardwilkes/toolbox/v3/i18n"
)

var (
	_ = tr.Text("Aliased")
	_ = tr.Text("Concatenated " + ("string"))
	_ = other.Text("Other")
)
`,
				"pkg/b.go": `package pkg

import . "github.com/richardwilkes/toolbox/v3/i18n"

var _ = Text("Dot")
`,
			},
			paths: []string{"pkg"},
			keys:  []string{"Aliased", "Concatenated string", "Dot"},
		},
		{
			name: "warns about text that is not a string literal",
			files: map[string]string{
				"pkg/a.go": `package pkg

import "github.com/richardwilkes/toolbox/v3/i18n"

const label = "Label"

var _ = i18n.Text(label)
`,
			},
			paths:  []string{"pkg"},
			stderr: []string{filepath.Join("pkg", "a.go") + ":7:19: "},
		},
		{
			name:     "reports why the output file cannot be created",
			files:    map[string]string{"pkg/a.go": kept},
			output:   "nodir/x.i18n",
			paths:    []string{"pkg"},
			exitCode: 1,
			stderr:   []string{"Unable to write 'nodir/x.i18n': ", syscall.ENOENT.Error()},
		},
		{
			name:       "keeps the previous template when writing fails",
			files:      map[string]string{"pkg/a.go": "package pkg\n"},
			previous:   "previous template\n",
			paths:      []string{"pkg"},
			exitCode:   1,
			writesFail: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.writesFail && runtime.GOOS == xos.WindowsOS {
				t.Skip("Windows has no file size limit to make writes fail")
			}
			c := check.New(t)
			dir := t.TempDir()
			for name, content := range tc.files {
				p := filepath.Join(dir, filepath.FromSlash(name))
				c.NoError(os.MkdirAll(filepath.Dir(p), 0o755))
				c.NoError(os.WriteFile(p, []byte(content), 0o644))
			}
			for name, target := range tc.links {
				c.NoError(os.Symlink(filepath.FromSlash(target), filepath.Join(dir, filepath.FromSlash(name))))
			}
			output := tc.output
			if output == "" {
				output = "out.i18n"
			}
			if tc.previous != "" {
				c.NoError(os.WriteFile(filepath.Join(dir, filepath.FromSlash(output)), []byte(tc.previous), 0o644))
			}
			exe, err := os.Executable()
			c.NoError(err)
			args := append([]string{"-output", output}, tc.paths...)
			cmd := exec.Command(exe, args...)
			if tc.writesFail {
				cmd = exec.Command("/bin/sh", append([]string{"-c", `ulimit -f 0 && exec "$0" "$@"`, exe}, args...)...)
			}
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), runMainEnv+"=1")
			var stderr strings.Builder
			cmd.Stderr = &stderr
			err = cmd.Run()
			exitCode := 0
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				exitCode = exitErr.ExitCode()
			} else {
				c.NoError(err)
			}
			c.Equal(tc.exitCode, exitCode, "stderr: %s", stderr.String())
			for _, s := range tc.stderr {
				c.Contains(stderr.String(), s)
			}
			data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(output)))
			if tc.exitCode != 0 {
				if tc.previous == "" {
					c.True(errors.Is(err, fs.ErrNotExist), "template should not have been written")
				} else {
					c.NoError(err)
					c.Equal(tc.previous, string(data), "previous template should have been kept")
				}
				return
			}
			c.NoError(err)
			var keys []string
			for line := range strings.Lines(string(data)) {
				if k, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), "k:"); ok {
					k, err = strconv.Unquote(k)
					c.NoError(err)
					keys = append(keys, k)
				}
			}
			c.Equal(tc.keys, keys)
		})
	}
}
