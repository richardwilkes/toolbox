// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package i18n

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/richardwilkes/toolbox/v2/check"
)

func TestLocalization(t *testing.T) {
	c := check.New(t)
	de := make(map[string]string)
	de["a"] = "1"
	langMap["de"] = de
	deDE := make(map[string]string)
	deDE["a"] = "2"
	langMap["de_dn"] = deDE
	Language = "de_dn.UTF-8"
	c.Equal("2", Text("a"))
	Language = "de_dn"
	c.Equal("2", Text("a"))
	Language = "de"
	c.Equal("1", Text("a"))
	Language = "xx"
	c.Equal("a", Text("a"))
	delete(langMap, "de_dn")
	Language = "de"
	c.Equal("1", Text("a"))
	// A POSIX modifier or BCP 47 script is dropped to reach the language_region level.
	langMap["sr_rs"] = map[string]string{"a": "3"}
	defer delete(langMap, "sr_rs")
	Language = "sr_RS@latin"
	c.Equal("3", Text("a"))
	Language = "sr-Latn-RS"
	c.Equal("3", Text("a"))
	// The language with the modifier is tried before the language_region without it.
	langMap["sr@latin"] = map[string]string{"a": "4"}
	defer delete(langMap, "sr@latin")
	Language = "sr_RS@latin"
	c.Equal("4", Text("a"))
	// An empty language name matches nothing, not even a file named ".i18n".
	langMap[""] = map[string]string{"a": "5"}
	defer delete(langMap, "")
	savedLanguages := Languages
	defer func() { Languages = savedLanguages }()
	Language = "xx"
	Languages = []string{""}
	c.Equal("a", Text("a"))
}

func TestEmptyTranslation(t *testing.T) {
	c := check.New(t)
	savedLanguage := Language
	savedLanguages := Languages
	defer func() {
		Language = savedLanguage
		Languages = savedLanguages
	}()
	langMap["fr"] = map[string]string{"Hello": ""}
	defer delete(langMap, "fr")
	// A key deliberately translated to "" must return "", not fall back to the original text.
	Language = "fr"
	Languages = nil
	c.Equal("", Text("Hello"))
	c.Equal("Missing", Text("Missing"))
	// An empty translation in the primary language must not be skipped in favor of a fallback language.
	langMap["fr_fr"] = map[string]string{"Hello": "Bonjour"}
	defer delete(langMap, "fr_fr")
	Language = "fr"
	Languages = []string{"fr_fr"}
	c.Equal("", Text("Hello"))
}

func TestAltLocalization(t *testing.T) {
	c := check.New(t)
	c.Equal("Hello!", Text("Hello!"))
	SetLocalizer(func(_ string) string { return "Bonjour!" })
	c.Equal("Bonjour!", Text("Hello!"))
	SetLocalizer(nil)
	c.Equal("Hello!", Text("Hello!"))
}

func TestTextWithArgs(t *testing.T) {
	c := check.New(t)
	savedLanguage := Language
	savedLanguages := Languages
	defer func() {
		Language = savedLanguage
		Languages = savedLanguages
	}()
	langMap["es"] = map[string]string{"Hello %s, you are %d": "Hola %[1]s, tienes %[2]d"}
	defer delete(langMap, "es")
	Language = "es"
	Languages = nil
	// The args are formatted into the localized text, not the original.
	c.Equal("Hola Rich, tienes 42", Text("Hello %s, you are %d", "Rich", 42))
	// Text with no translation is still formatted.
	c.Equal("Goodbye Rich", Text("Goodbye %s", "Rich"))
	// Without args, no formatting is applied, so formatting verbs are left untouched.
	c.Equal("Hola %[1]s, tienes %[2]d", Text("Hello %s, you are %d"))
	c.Equal("100%", Text("100%"))
	// The args are also applied to the result of an alternate localizer.
	SetLocalizer(func(_ string) string { return "Bonjour %s!" })
	defer SetLocalizer(nil)
	c.Equal("Bonjour Rich!", Text("Hello %s!", "Rich"))
}

func TestLoad(t *testing.T) {
	var logBuf bytes.Buffer
	restore := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	defer slog.SetDefault(restore)
	savedDir := Dir
	defer func() { Dir = savedDir }()

	type file struct {
		name    string
		content string
		isDir   bool
	}
	long := strings.Repeat("x", 70_000)
	for _, tc := range []struct {
		name  string
		lang  string
		want  map[string]string
		log   string
		files []file
	}{
		{
			name:  "line longer than 64 KiB",
			files: []file{{name: "long.i18n", content: "k:\"long\"\nv:\"" + long + "\"\nk:\"after\"\nv:\"later\"\n"}},
			lang:  "long",
			want:  map[string]string{"long": long, "after": "later"},
		},
		{
			name:  "read error",
			files: []file{{name: "unreadable.i18n", isDir: true}},
			lang:  "unreadable",
			want:  map[string]string{},
			log:   "i18n: unable to read",
		},
		{
			name:  "byte order mark",
			files: []file{{name: "bom.i18n", content: "\ufeffk:\"first\"\nv:\"premier\"\n"}},
			lang:  "bom",
			want:  map[string]string{"first": "premier"},
		},
		{
			name:  "key lines separated by other lines",
			files: []file{{name: "separated.i18n", content: "k:\"Key\"\nv:\"bad\" extra\n\nk:\"Good\"\nv:\"Gut\"\n"}},
			lang:  "separated",
			want:  map[string]string{"Good": "Gut"},
			log:   "i18n: ignoring key with missing value",
		},
		{
			name:  "value lines separated by other lines",
			files: []file{{name: "gap.i18n", content: "k:\"a\"\nv:\"1\"\n\nv:\"2\"\n"}},
			lang:  "gap",
			want:  map[string]string{"a": "1"},
			log:   "i18n: ignoring value with no previous key",
		},
		{
			name: "entries with an invalid line",
			files: []file{{name: "invalid.i18n", content: "k:\"a\"\nv:\"1\"\nv:\"bad\" x\nv:\"3\"\n\n" +
				"k:\"b\"\nk:\"bad\" x\nk:\"c\"\nv:\"4\"\n\n" +
				"k:\"bad\" x\nk:\"d\"\nv:\"5\"\n\n" +
				"k:\"ok\"\nv:\"fine\"\n"}},
			lang: "invalid",
			want: map[string]string{"ok": "fine"},
			log:  "i18n: ignoring key with invalid line",
		},
		{
			name: "files for the same language",
			files: []file{
				{name: "pt-BR.i18n", content: "k:\"a\"\nv:\"1\"\nk:\"b\"\nv:\"2\"\n"},
				{name: "pt_BR.i18n", content: "k:\"b\"\nv:\"3\"\nk:\"c\"\nv:\"4\"\n"},
			},
			lang: "pt_br",
			want: map[string]string{"a": "1", "b": "2", "c": "4"},
			log:  "i18n: ignoring duplicate key",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			logBuf.Reset()
			Dir = t.TempDir()
			for _, f := range tc.files {
				if f.isDir {
					c.NoError(os.Mkdir(filepath.Join(Dir, f.name), 0o700))
				} else {
					c.NoError(os.WriteFile(filepath.Join(Dir, f.name), []byte(f.content), 0o600))
				}
				load(f.name)
			}
			defer delete(langMap, tc.lang)
			c.Equal(tc.want, langMap[tc.lang])
			if tc.log == "" {
				c.Equal("", logBuf.String())
			} else {
				c.Contains(logBuf.String(), tc.log)
			}
		})
	}
}

// TestLoadRejectsTrailingContent verifies that key and value lines with content after the closing quote are rejected
// with a warning rather than truncated.
func TestLoadRejectsTrailingContent(t *testing.T) {
	c := check.New(t)

	var logBuf bytes.Buffer
	restore := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	defer slog.SetDefault(restore)

	dir := t.TempDir()
	savedDir := Dir
	Dir = dir
	defer func() { Dir = savedDir }()

	content := "k:\"foo\" bar\n" + // trailing "bar" after the closing quote makes this an invalid key
		"v:\"dropped\"\n" + // value for the rejected key, discarded with it
		"k:\"good\"\n" + // a well-formed pair that must still round-trip
		"v:\"translated\"\n"
	c.NoError(os.WriteFile(filepath.Join(dir, "trailing.i18n"), []byte(content), 0o600))

	load("trailing.i18n")
	defer delete(langMap, "trailing")

	translations := langMap["trailing"]
	c.NotNil(translations)
	// The malformed line must not register a truncated "foo" key.
	_, hasFoo := translations["foo"]
	c.False(hasFoo)
	c.Equal("translated", translations["good"])
	c.Contains(logBuf.String(), "ignoring invalid key")

	// A value line with trailing content is likewise rejected, leaving the key without a value.
	logBuf.Reset()
	c.NoError(os.WriteFile(filepath.Join(dir, "badvalue.i18n"), []byte("k:\"key\"\nv:\"val\" extra\n"), 0o600))
	load("badvalue.i18n")
	defer delete(langMap, "badvalue")
	badValue := langMap["badvalue"]
	c.NotNil(badValue)
	_, hasKey := badValue["key"]
	c.False(hasKey)
	c.Contains(logBuf.String(), "ignoring invalid value")
}
