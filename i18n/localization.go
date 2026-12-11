// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

// Package i18n provides internationalization support for applications.
package i18n

import (
	"bufio"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/richardwilkes/toolbox/v2/errs"
	"github.com/richardwilkes/toolbox/v2/xfilepath"
	"github.com/richardwilkes/toolbox/v2/xio"
)

const (
	// Extension is the file name extension required on localization files.
	Extension = ".i18n"
)

var (
	// Dir is the directory to scan for localization files. The scan happens once, on the first call to Text() that
	// uses the default localization mechanism. If Dir is empty at that point, the executable's path (symlinks
	// resolved, extension removed) with "_i18n" appended is used.
	Dir string
	// Language is the language used by Text(). It is initialized to Locale() and may be set to force a particular
	// language for subsequent calls, but not while another goroutine may be calling Text().
	Language = Locale()
	// Languages lists fallback languages, tried in order, for text that has no translation in Language. It is
	// initialized from the non-empty entries of the LANGUAGE environment variable, split on ':'. Like Language, it
	// must not be set while another goroutine may be calling Text().
	Languages    = strings.FieldsFunc(os.Getenv("LANGUAGE"), func(r rune) bool { return r == ':' })
	altLocalizer atomic.Pointer[localizer]
	once         sync.Once
	langMap      = make(map[string]map[string]string)
	hierLock     sync.Mutex
	hierMap      = make(map[string][]string)
)

type localizer struct {
	Text func(string) string
}

// SetLocalizer sets the function Text() uses to localize text. If unset or nil, the default localization mechanism is
// used.
func SetLocalizer(f func(string) string) {
	var trampoline *localizer
	if f != nil {
		trampoline = &localizer{Text: f}
	}
	altLocalizer.Store(trampoline)
}

// Text returns a localized version of the text if one exists, or the original text if not. If args are provided, the
// localized text is used as the format string in a call to fmt.Sprintf() with those args and the result is returned.
func Text(text string, args ...any) string {
	localized := localize(text)
	if len(args) != 0 {
		return fmt.Sprintf(localized, args...)
	}
	return localized
}

func localize(text string) string {
	if f := altLocalizer.Load(); f != nil {
		return f.Text(text)
	}
	once.Do(func() {
		if Dir == "" {
			path, err := os.Executable()
			if err != nil {
				return
			}
			path, err = filepath.EvalSymlinks(path)
			if err != nil {
				return
			}
			path, err = filepath.Abs(xfilepath.TrimExtension(path) + "_i18n")
			if err != nil {
				return
			}
			Dir = path
		}
		dirEntry, err := os.ReadDir(Dir)
		if err != nil {
			return
		}
		for _, one := range dirEntry {
			if one.IsDir() {
				continue
			}
			if name := one.Name(); filepath.Ext(name) == Extension {
				load(name)
			}
		}
	})

	if result, ok := lookup(text, Language); ok {
		return result
	}
	for _, language := range Languages {
		if result, ok := lookup(text, language); ok {
			return result
		}
	}
	return text
}

func lookup(text, language string) (string, bool) {
	for _, lang := range hierarchy(language) {
		if translations := langMap[lang]; translations != nil {
			if str, ok := translations[text]; ok {
				return str, true
			}
		}
	}
	return "", false
}

func hierarchy(language string) []string {
	lang := strings.ToLower(language)
	hierLock.Lock()
	defer hierLock.Unlock()
	if s, ok := hierMap[lang]; ok {
		return s
	}
	one := strings.ReplaceAll(strings.ReplaceAll(lang, "-", "_"), ".", "_")
	var s []string
	if base, modifier, ok := strings.Cut(one, "@"); ok {
		// POSIX language[_territory][.codeset]@modifier: try every level with the modifier before any without it.
		for _, level := range truncations(base) {
			s = append(s, level+"@"+modifier)
		}
		one = base
	} else if parts := strings.SplitN(one, "_", 3); len(parts) == 3 && isScriptSubtag(parts[1]) {
		// BCP 47 language-script-region: try the levels with the script before those without it.
		for _, level := range truncations(parts[1] + "_" + parts[2]) {
			s = append(s, parts[0]+"_"+level)
		}
		one = parts[0] + "_" + parts[2]
	}
	s = append(s, truncations(one)...)
	hierMap[lang] = s
	return s
}

// truncations returns language followed by each form of it with trailing "_" segments removed, omitting empty forms.
func truncations(language string) []string {
	var s []string
	for language != "" {
		s = append(s, language)
		i := strings.LastIndexByte(language, '_')
		if i == -1 {
			break
		}
		language = language[:i]
	}
	return s
}

func isScriptSubtag(subtag string) bool {
	if len(subtag) != 4 {
		return false
	}
	for i := range len(subtag) {
		if subtag[i] < 'a' || subtag[i] > 'z' {
			return false
		}
	}
	return true
}

func load(name string) {
	path := filepath.Join(Dir, name)
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		errs.Log(errs.NewWithCause("i18n: unable to load", err), "path", path)
		return
	}
	defer xio.CloseIgnoringErrors(f)
	// Files whose names normalize to the same language share its translations.
	lang := strings.ToLower(name[:len(name)-len(Extension)])
	lang = strings.ReplaceAll(strings.ReplaceAll(lang, "-", "_"), ".", "_")
	translations := langMap[lang]
	if translations == nil {
		translations = make(map[string]string)
		langMap[lang] = translations
	}
	lineNum := 1
	lastKeyLineStart := 1
	var key, value string
	// invalid marks a pending key with a rejected line; it is ignored, as its other lines would form the wrong text.
	var hasKey, hasValue, invalid, prevKeyLine, prevValueLine bool
	s := bufio.NewScanner(f)
	s.Buffer(nil, math.MaxInt)
	const lineLogKey = "line"
	const fileLogKey = "file"
	for s.Scan() {
		line := s.Text()
		if lineNum == 1 {
			line = strings.TrimPrefix(line, "\ufeff")
		}
		keyLine := strings.HasPrefix(line, "k:")
		valueLine := strings.HasPrefix(line, "v:")
		// Only lines in a row form one key or value, so any other line between them ends the pending key.
		if hasKey && ((keyLine && !prevKeyLine) || (valueLine && hasValue && !prevValueLine)) {
			if hasValue {
				if invalid {
					slog.Warn("i18n: ignoring key with invalid line", lineLogKey, lastKeyLineStart, fileLogKey, path)
				} else if _, exists := translations[key]; !exists {
					translations[key] = value
				} else {
					slog.Warn("i18n: ignoring duplicate key", lineLogKey, lastKeyLineStart, fileLogKey, path)
				}
			} else {
				slog.Warn("i18n: ignoring key with missing value", lineLogKey, lastKeyLineStart, fileLogKey, path)
			}
			hasKey = false
			hasValue = false
			invalid = false
		}
		if keyLine {
			buffer, uerr := strconv.Unquote(line[len("k:"):])
			if uerr != nil {
				slog.Warn("i18n: ignoring invalid key", lineLogKey, lineNum, fileLogKey, path)
				invalid = true
			}
			if hasKey {
				key += "\n" + buffer
			} else {
				key = buffer
				hasKey = true
				lastKeyLineStart = lineNum
			}
		} else if valueLine {
			if hasKey {
				buffer, uerr := strconv.Unquote(line[len("v:"):])
				if uerr != nil {
					slog.Warn("i18n: ignoring invalid value", lineLogKey, lineNum, fileLogKey, path)
					invalid = true
				} else {
					if hasValue {
						value += "\n" + buffer
					} else {
						value = buffer
						hasValue = true
					}
				}
			} else {
				slog.Warn("i18n: ignoring value with no previous key", lineLogKey, lineNum, fileLogKey, path)
			}
		}
		prevKeyLine = keyLine
		prevValueLine = valueLine
		lineNum++
	}
	if err = s.Err(); err != nil {
		errs.Log(errs.NewWithCause("i18n: unable to read", err), "path", path)
	} else if hasKey {
		if hasValue {
			if invalid {
				slog.Warn("i18n: ignoring key with invalid line", lineLogKey, lastKeyLineStart, fileLogKey, path)
			} else if _, exists := translations[key]; !exists {
				translations[key] = value
			} else {
				slog.Warn("i18n: ignoring duplicate key", lineLogKey, lastKeyLineStart, fileLogKey, path)
			}
		} else {
			slog.Warn("i18n: ignoring key with missing value", lineLogKey, lastKeyLineStart, fileLogKey, path)
		}
	}
}
