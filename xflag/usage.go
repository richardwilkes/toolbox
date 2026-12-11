// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xflag

import (
	"flag"
	"fmt"
	"reflect"
	"strings"

	"github.com/richardwilkes/toolbox/v3/i18n"
	"github.com/richardwilkes/toolbox/v3/xos"
	"github.com/richardwilkes/toolbox/v3/xterm"
	"github.com/richardwilkes/toolbox/v3/xunicode"
)

// SetUsage replaces the Usage function of flagSet with one that provides more information. A nil flagSet means
// flag.CommandLine. Any flag names passed in hiddenFlags are omitted from the emitted options, but remain usable. If
// every defined flag is hidden, the options section and the "[options]" placeholder are omitted entirely.
func SetUsage(flagSet *flag.FlagSet, description, argsUsage string, hiddenFlags ...string) {
	if flagSet == nil {
		flagSet = flag.CommandLine
	}
	hidden := make(map[string]bool, len(hiddenFlags))
	for _, name := range hiddenFlags {
		hidden[name] = true
	}
	flagSet.Usage = func() {
		var w *xterm.AnsiWriter
		switch out := flagSet.Output().(type) {
		case *xterm.AnsiWriter:
			w = out
		default:
			w = xterm.NewAnsiWriter(out)
		}
		kind := w.Kind()
		w.WriteString(kind.Reset() + "\n")
		w.WrapText("", kind.Green()+xos.AppName+kind.Dim())
		buildInfo := i18n.Text("Version %s", xos.ShortAppVersion())
		if xos.BuildNumber != "" {
			buildInfo = i18n.Text("%s, Build %s", buildInfo, xos.BuildNumber)
		}
		w.WrapText("", buildInfo)
		if xos.VCSName != "" && xos.VCSVersion != "" {
			str := xos.VCSName + ": " + xos.VCSVersion
			if xos.VCSModified {
				str += "-modified"
			}
			w.WrapText("", str)
		}
		copyright := xos.Copyright()
		if copyright != "" {
			w.WrapText("", copyright)
		}
		if xos.License != "" {
			w.WrapText("", i18n.Text("License: %s", xos.License))
		}
		w.WriteString(kind.Reset() + "\n")
		if description != "" {
			w.WrapText("", description)
			w.WriteByte('\n')
		}
		usage := kind.Yellow() + xos.AppCmdName
		type state struct {
			flag  *flag.Flag
			name  string
			usage string
			size  int
			zero  bool
		}
		var flags []state
		var zeroErrs []error
		largest := 0
		flagSet.VisitAll(func(f *flag.Flag) {
			if hidden[f.Name] {
				return
			}
			argName, revisedUsage := flag.UnquoteUsage(f)
			size := 3 + displayWidth(f.Name)
			if argName != "" {
				size += 3 + displayWidth(argName)
			}
			if largest < size {
				largest = size
			}
			zero, err := isZeroValue(f)
			if err != nil {
				// As flag.PrintDefaults does, omit the default and report the panic after the options.
				zeroErrs = append(zeroErrs, err)
				zero = true
			}
			flags = append(flags, state{
				flag:  f,
				name:  argName,
				usage: revisedUsage,
				size:  size,
				zero:  zero,
			})
		})
		if len(flags) != 0 {
			usage += i18n.Text(" [options]")
		}
		if argsUsage != "" {
			usage += " " + argsUsage
		}
		usage += kind.Reset()
		w.WrapText(i18n.Text("Usage: "), usage)
		w.WriteByte('\n')
		if len(flags) != 0 {
			fmt.Fprintln(w, i18n.Text("Options:"))
			w.WriteByte('\n')
			for _, f := range flags {
				prefix := kind.Yellow() + "  -" + f.flag.Name
				if f.name != "" {
					prefix += kind.Dim() + " <" + f.name + ">"
				}
				prefix += kind.Reset()
				full := f.usage
				if !f.zero {
					full += i18n.Text(" (default: %s%s%s)", kind.Blue(), f.flag.DefValue, kind.Reset())
				}
				w.WrapText(prefix+strings.Repeat(" ", 1+largest-f.size), full)
			}
		}
		if len(zeroErrs) != 0 {
			w.WriteByte('\n')
			for _, err := range zeroErrs {
				w.WrapText("", err.Error())
			}
		}
		w.WriteByte('\n')
	}
}

func displayWidth(s string) int {
	var n int
	for _, r := range s {
		n += xunicode.RuneWidth(r)
	}
	return n
}

// isZeroValue reports whether f.DefValue matches String called on a zero value of f.Value's type, or on a pointer to a
// zero value when that type is a pointer. A panic in String is returned as an error, as flag.PrintDefaults does.
func isZeroValue(f *flag.Flag) (zero bool, err error) {
	t := reflect.TypeOf(f.Value)
	var z reflect.Value
	if t.Kind() == reflect.Pointer {
		z = reflect.New(t.Elem())
	} else {
		z = reflect.Zero(t)
	}
	defer func() {
		if r := recover(); r != nil {
			if t.Kind() == reflect.Pointer {
				t = t.Elem()
			}
			err = fmt.Errorf("panic calling String method on zero %v for flag -%s: %v", t, f.Name, r)
		}
	}()
	//nolint:errcheck // z has f.Value's dynamic type, so it always implements flag.Value
	return f.DefValue == z.Interface().(flag.Value).String(), nil
}
