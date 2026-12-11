// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xterm_test

import (
	"reflect"
	"testing"

	"github.com/richardwilkes/toolbox/v3/check"
	"github.com/richardwilkes/toolbox/v3/xterm"
)

func TestKindOutsideValidRangeBehavesAsDumb(t *testing.T) {
	c := check.New(t)
	dumb := reflect.ValueOf(xterm.Dumb)
	for _, k := range []xterm.Kind{xterm.InvalidKind, xterm.Color24 + 1} {
		kv := reflect.ValueOf(k)
		for i := range kv.NumMethod() {
			method := kv.Method(i)
			args := make([]reflect.Value, method.Type().NumIn())
			for j := range args {
				args[j] = reflect.ValueOf(1).Convert(method.Type().In(j))
			}
			c.Equal(dumb.Method(i).Call(args)[0].String(), method.Call(args)[0].String(), "Kind(%d).%s",
				k, kv.Type().Method(i).Name)
		}
	}
}

// TestRGBMapsToNearestPaletteColor covers each of the 6x6x6 cube's channel levels (0, 95, 135, 175, 215 and 255) and
// greys, which may be nearest to either a cube entry or a greyscale ramp level (8, 18, ..., 238).
func TestRGBMapsToNearestPaletteColor(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		want    string
		kind    xterm.Kind
		r, g, b uint8
	}{
		{kind: xterm.Color8, r: 255, g: 135, b: 0, want: "\033[38;5;208m"},
		{kind: xterm.Color8, r: 95, g: 175, b: 215, want: "\033[38;5;74m"},
		{kind: xterm.Color8, r: 238, g: 238, b: 238, want: "\033[38;5;255m"},
		{kind: xterm.Color8, r: 95, g: 95, b: 95, want: "\033[38;5;59m"},
		{kind: xterm.Color4, r: 95, g: 95, b: 95, want: "\033[90m"},
	} {
		c.Equal(tc.want, tc.kind.RGB(tc.r, tc.g, tc.b), "Kind(%d).RGB(%d, %d, %d)", tc.kind, tc.r, tc.g, tc.b)
	}
}

func TestCursorMovementIgnoresCountBelowOne(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		name  string
		move  func(xterm.Kind, int) string
		final string
	}{
		{name: "Up", move: xterm.Kind.Up, final: "A"},
		{name: "Down", move: xterm.Kind.Down, final: "B"},
		{name: "Right", move: xterm.Kind.Right, final: "C"},
		{name: "Left", move: xterm.Kind.Left, final: "D"},
	} {
		c.Equal("\033[1"+tc.final, tc.move(xterm.Color24, 1), "%s(1)", tc.name)
		c.Equal("", tc.move(xterm.Color24, 0), "%s(0)", tc.name)
		c.Equal("", tc.move(xterm.Color24, -2), "%s(-2)", tc.name)
	}
}

func TestPositionTreatsValuesBelowOneAsOne(t *testing.T) {
	c := check.New(t)
	c.Equal("\033[1;5H", xterm.Color24.Position(-1, 5))
	c.Equal("\033[3;1H", xterm.Color24.Position(3, -7))
}
