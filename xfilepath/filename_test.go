// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xfilepath_test

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/xfilepath"
	"github.com/richardwilkes/toolbox/v2/xos"
)

func TestSanitizeName(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		name      string
		sanitized string
	}{
		{name: "", sanitized: "@0"},
		{name: ".", sanitized: "@1"},
		{name: "..", sanitized: "@2"},
		{name: "@", sanitized: "@3"},
		{name: "/", sanitized: "@4"},
		{name: "\\", sanitized: "@5"},
		{name: ":", sanitized: "@6"},
		{name: "normal_file.txt", sanitized: "normal_file.txt"},
		{name: "file/with\\special:chars@here", sanitized: "file@4with@5special@6chars@3here"},
		{name: "my file (1).txt", sanitized: "my file (1).txt"},
		{name: "complex@file/name\\with:many@special@chars", sanitized: "complex@3file@4name@5with@6many@3special@3chars"},
		{name: "@start", sanitized: "@3start"},
		{name: "file@end", sanitized: "file@3end"},
		{name: "mid@dle", sanitized: "mid@3dle"},
		{name: "a\x00b\x1f", sanitized: "a@x00b@x1F"},
		{name: `What?<>"|*`, sanitized: "What@x3F@x3C@x3E@x22@x7C@x2A"},
		{name: "name.", sanitized: "name@x2E"},
		{name: "name ", sanitized: "name@x20"},
		{name: "CON", sanitized: "@x43ON"},
		{name: "Lpt1 .log", sanitized: "@x4Cpt1 .log"},
		{name: "COM¹", sanitized: "@x43OM¹"},
		{name: "CONIN$", sanitized: "@x43ONIN$"},
		{name: "COM10", sanitized: "COM10"},
		{name: "console", sanitized: "console"},
		{name: "a\xffb\x80", sanitized: "a@xFFb@x80"},
		{name: "a\uFFFDb", sanitized: "a\uFFFDb"},
	} {
		c.Equal(tc.sanitized, xfilepath.SanitizeName(tc.name), "SanitizeName(%q)", tc.name)
		c.Equal(tc.name, xfilepath.UnsanitizeName(tc.sanitized), "UnsanitizeName(%q)", tc.sanitized)
	}
}

func TestUnsanitizeName(t *testing.T) {
	c := check.New(t)

	c.Equal("", xfilepath.UnsanitizeName("@0"))
	c.Equal(".", xfilepath.UnsanitizeName("@1"))
	c.Equal("..", xfilepath.UnsanitizeName("@2"))

	c.Equal("@", xfilepath.UnsanitizeName("@3"))
	c.Equal("/", xfilepath.UnsanitizeName("@4"))
	c.Equal("\\", xfilepath.UnsanitizeName("@5"))
	c.Equal(":", xfilepath.UnsanitizeName("@6"))

	c.Equal("normal_file.txt", xfilepath.UnsanitizeName("normal_file.txt"))

	c.Equal("file/with\\special:chars@here", xfilepath.UnsanitizeName("file@4with@5special@6chars@3here"))

	c.Equal("filename@", xfilepath.UnsanitizeName("filename@"))

	c.Equal("@x", xfilepath.UnsanitizeName("@x"))
	c.Equal("@9", xfilepath.UnsanitizeName("@9"))
	c.Equal("@x4", xfilepath.UnsanitizeName("@x4"))
	c.Equal("a\xff@\xfeb", xfilepath.UnsanitizeName("a\xff@\xfeb"))
}

func TestBaseName(t *testing.T) {
	c := check.New(t)

	c.Equal("file", xfilepath.BaseName("file"))
	c.Equal("file", xfilepath.BaseName("file.txt"))
	c.Equal("file", xfilepath.BaseName("/path/to/file.txt"))
	if runtime.GOOS == xos.WindowsOS {
		c.Equal("file", xfilepath.BaseName("C:\\path\\to\\file.txt"))
	}

	c.Equal("file.backup", xfilepath.BaseName("file.backup.txt"))
	c.Equal("archive.tar", xfilepath.BaseName("/home/user/archive.tar.gz"))

	c.Equal("README", xfilepath.BaseName("README"))
	c.Equal("Makefile", xfilepath.BaseName("/project/Makefile"))

	// A leading dot marks a hidden file, not an extension.
	c.Equal(".txt", xfilepath.BaseName(".txt"))
	c.Equal(".hidden", xfilepath.BaseName(".hidden"))
	c.Equal(".profile", xfilepath.BaseName("/etc/.profile"))
	c.Equal(".hidden", xfilepath.BaseName("dir/.hidden.txt"))
	c.Equal(".config", xfilepath.BaseName(".config.yaml"))

	c.Equal(".", xfilepath.BaseName("."))
	c.Equal("..", xfilepath.BaseName(".."))

	// filepath.Base("") is ".", which has no extension, so BaseName("") is ".".
	c.Equal(".", xfilepath.BaseName(""))
	c.Equal(string(filepath.Separator), xfilepath.BaseName("/"))
	if runtime.GOOS == xos.WindowsOS {
		c.Equal(string(filepath.Separator), xfilepath.BaseName("\\"))
	}
}

func TestTrimExtension(t *testing.T) {
	c := check.New(t)

	c.Equal("file", xfilepath.TrimExtension("file.txt"))
	c.Equal("/path/to/file", xfilepath.TrimExtension("/path/to/file.txt"))
	if runtime.GOOS == xos.WindowsOS {
		c.Equal("C:\\path\\to\\file", xfilepath.TrimExtension("C:\\path\\to\\file.txt"))
		c.Equal(`\\host\share.x`, xfilepath.TrimExtension(`\\host\share.x`))
	}

	c.Equal("file.backup", xfilepath.TrimExtension("file.backup.txt"))
	c.Equal("archive.tar", xfilepath.TrimExtension("archive.tar.gz"))

	c.Equal("README", xfilepath.TrimExtension("README"))
	c.Equal("/project/Makefile", xfilepath.TrimExtension("/project/Makefile"))

	// A leading dot marks a hidden file, not an extension.
	c.Equal(".txt", xfilepath.TrimExtension(".txt"))
	c.Equal(".hidden", xfilepath.TrimExtension(".hidden"))
	c.Equal(".bashrc", xfilepath.TrimExtension(".bashrc"))
	c.Equal("/etc/.profile", xfilepath.TrimExtension("/etc/.profile"))
	c.Equal("dir/.hidden", xfilepath.TrimExtension("dir/.hidden.txt"))
	c.Equal(".config", xfilepath.TrimExtension(".config.yaml"))

	c.Equal(".", xfilepath.TrimExtension("."))
	c.Equal("..", xfilepath.TrimExtension(".."))
	c.Equal("a/..", xfilepath.TrimExtension("a/.."))
	c.Equal("..foo", xfilepath.TrimExtension("..foo"))

	c.Equal("", xfilepath.TrimExtension(""))

	c.Equal("file", xfilepath.TrimExtension("file."))
	c.Equal("path/file", xfilepath.TrimExtension("path/file."))
}
