// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package fixed128

import (
	"encoding/json"
	"strings"

	"github.com/richardwilkes/toolbox/v3/fixed"
)

// Fraction holds a fractional value.
type Fraction[T fixed.Dx] struct {
	// Numerator is the value divided by Denominator.
	Numerator Int[T]
	// Denominator is the value Numerator is divided by. The methods treat a fraction whose Denominator is 0 as 0.
	Denominator Int[T]
}

// NewFraction creates a new fractional value from a string. Each part is parsed as by FromStringForced, so a malformed
// part becomes 0 and an out-of-range one saturates; use NewFractionChecked to detect either.
func NewFraction[T fixed.Dx](s string) Fraction[T] {
	parts := strings.SplitN(s, "/", 2)
	f := Fraction[T]{
		Numerator:   FromStringForced[T](strings.TrimSpace(parts[0])),
		Denominator: FromInteger[T](1),
	}
	if len(parts) > 1 {
		f.Denominator = FromStringForced[T](strings.TrimSpace(parts[1]))
	}
	return f
}

// NewFractionChecked is the same as NewFraction(), except that it also returns an error if either part is malformed or
// out of range, reporting the numerator's first. The fraction returned alongside the error is the one NewFraction()
// returns.
func NewFractionChecked[T fixed.Dx](s string) (Fraction[T], error) {
	parts := strings.SplitN(s, "/", 2)
	f := Fraction[T]{Denominator: FromInteger[T](1)}
	var err error
	f.Numerator, err = FromString[T](strings.TrimSpace(parts[0]))
	if len(parts) > 1 {
		var derr error
		f.Denominator, derr = FromString[T](strings.TrimSpace(parts[1]))
		if err == nil {
			err = derr
		}
	}
	return f, err
}

// Normalize the fraction, turning one with a zero denominator into 0/1 and ensuring a positive denominator.
func (f *Fraction[T]) Normalize() {
	var zero Int[T]
	if f.Denominator == zero {
		f.Numerator = Int[T]{}
		f.Denominator = FromInteger[T](1)
	} else if f.Denominator.LessThan(zero) {
		negOne := FromInteger[T](-1)
		f.Numerator = f.Numerator.Mul(negOne)
		f.Denominator = f.Denominator.Mul(negOne)
	}
}

// Value returns the computed value.
func (f Fraction[T]) Value() Int[T] {
	n := f
	n.Normalize()
	return n.Numerator.Div(n.Denominator)
}

// StringWithSign returns the same as String(), but prefixes the value with a '+' if it is not negative.
func (f Fraction[T]) StringWithSign() string {
	n := f
	n.Normalize()
	s := n.Numerator.StringWithSign()
	if n.Denominator == FromInteger[T](1) {
		return s
	}
	return s + "/" + n.Denominator.String()
}

// String implements fmt.Stringer.
func (f Fraction[T]) String() string {
	n := f
	n.Normalize()
	s := n.Numerator.String()
	if n.Denominator == FromInteger[T](1) {
		return s
	}
	return s + "/" + n.Denominator.String()
}

// MarshalJSON implements json.Marshaler.
func (f Fraction[T]) MarshalJSON() ([]byte, error) {
	return json.Marshal(f.String())
}

// UnmarshalJSON implements json.Unmarshaler. A JSON null leaves the value unchanged, as does an error.
func (f *Fraction[T]) UnmarshalJSON(in []byte) error {
	if string(in) == "null" {
		return nil
	}
	var s string
	if err := json.Unmarshal(in, &s); err != nil {
		return err
	}
	v, err := NewFractionChecked[T](s)
	if err != nil {
		return err
	}
	v.Normalize()
	*f = v
	return nil
}
