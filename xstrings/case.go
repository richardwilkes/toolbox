// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xstrings

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/richardwilkes/toolbox/v3/errs"
	"github.com/richardwilkes/toolbox/v3/xos"
)

// StdAllCaps is the list of initialisms golint expects to be all caps, from 'commonInitialisms' in
// https://github.com/golang/lint/blob/master/lint.go#L771-L808
var StdAllCaps = MustNewAllCaps(
	"acl",
	"api",
	"ascii",
	"cpu",
	"css",
	"dns",
	"eof",
	"guid",
	"html",
	"http",
	"https",
	"id",
	"ip",
	"json",
	"lhs",
	"qps",
	"ram",
	"rhs",
	"rpc",
	"sla",
	"smtp",
	"sql",
	"ssh",
	"tcp",
	"tls",
	"ttl",
	"udp",
	"ui",
	"uid",
	"uuid",
	"uri",
	"url",
	"utf8",
	"vm",
	"xml",
	"xmpp",
	"xsrf",
	"xss",
)

// AllCaps holds the words that ToCamelCaseWithExceptions forces to all caps.
type AllCaps struct {
	regex *regexp.Regexp
}

// NewAllCaps creates an AllCaps from words that should be all uppercase when part of a camel-cased string. Empty words
// are ignored.
func NewAllCaps(in ...string) (*AllCaps, error) {
	var buffer strings.Builder
	for _, str := range in {
		if str == "" {
			continue
		}
		if buffer.Len() > 0 {
			buffer.WriteByte('|')
		}
		buffer.WriteString(regexp.QuoteMeta(FirstToUpper(strings.ToLower(str))))
	}
	if buffer.Len() == 0 {
		return &AllCaps{}, nil
	}
	r, err := regexp.Compile(fmt.Sprintf(`(%s)(?:$|\p{Lu})`, buffer.String()))
	if err != nil {
		return nil, errs.Wrap(err)
	}
	return &AllCaps{regex: r}, nil
}

// MustNewAllCaps is like NewAllCaps, but panics if the AllCaps cannot be created.
func MustNewAllCaps(in ...string) *AllCaps {
	return xos.Must(NewAllCaps(in...))
}

// ToCamelCase converts a string to CamelCase.
func ToCamelCase(in string) string {
	runes := []rune(in)
	out := make([]rune, 0, len(runes))
	up := true
	for _, r := range runes {
		if r == '_' {
			up = true
		} else {
			if up {
				r = unicode.ToUpper(r)
				up = false
			}
			out = append(out, r)
		}
	}
	return string(out)
}

// ToCamelCaseWithExceptions converts a string to CamelCase, forcing the words in exceptions to all caps. A new word
// begins after an underscore or at a capital letter.
func ToCamelCaseWithExceptions(in string, exceptions *AllCaps) string {
	if exceptions.regex == nil {
		return ToCamelCase(in)
	}
	var buffer strings.Builder
	rr := RuneReader{}
	for segment := range strings.SplitSeq(in, "_") {
		runes := []rune(FirstToUpper(segment))
		pos := 0
		for {
			rr.Src = runes[pos:]
			rr.Pos = 0
			matches := exceptions.regex.FindReaderIndex(&rr)
			if len(matches) == 0 {
				break
			}
			start := pos + matches[0]
			// Reject matches that begin mid-word
			if start == 0 || unicode.IsUpper(runes[start]) {
				for i := start + 1; i < pos+matches[1]; i++ {
					runes[i] = unicode.ToUpper(runes[i])
				}
			}
			pos = start + 1
		}
		buffer.WriteString(string(runes))
	}
	return buffer.String()
}

// ToSnakeCase converts a string to snake_case.
func ToSnakeCase(in string) string {
	runes := []rune(in)
	out := make([]rune, 0, 1+len(runes))
	for i := range runes {
		if i > 0 && unicode.IsUpper(runes[i]) && unicode.In(runes[i-1], unicode.L, unicode.M, unicode.N) &&
			((i+1 < len(runes) && unicode.IsLower(runes[i+1])) || unicode.IsLower(runes[i-1])) {
			out = append(out, '_')
		}
		out = append(out, unicode.ToLower(runes[i]))
	}
	return string(out)
}

// FirstToUpper converts the first character to upper case.
func FirstToUpper(in string) string {
	if in == "" {
		return in
	}
	r, size := utf8.DecodeRuneInString(in)
	if r == utf8.RuneError {
		return in
	}
	return string(unicode.ToUpper(r)) + in[size:]
}

// FirstToLower converts the first character to lower case.
func FirstToLower(in string) string {
	if in == "" {
		return in
	}
	r, size := utf8.DecodeRuneInString(in)
	if r == utf8.RuneError {
		return in
	}
	return string(unicode.ToLower(r)) + in[size:]
}
