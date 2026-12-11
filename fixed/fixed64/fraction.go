// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package fixed64

import (
	"encoding/json"
	"strings"

	"github.com/richardwilkes/toolbox/v3/fixed"
	"github.com/richardwilkes/toolbox/v3/xmath"
)

// Fraction holds a fractional value.
type Fraction[T fixed.Dx] struct {
	// Numerator is the value divided by Denominator.
	Numerator Int[T]
	// Denominator is the value Numerator is divided by. The methods treat a fraction whose Denominator is 0 as 0.
	Denominator Int[T]
}

// NewFraction creates a new fractional value from a string. Each part is parsed as by FromStringForced(), so a
// malformed part becomes 0 and an out-of-range one saturates; use NewFractionChecked() to detect either.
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

// NewFractionChecked is the same as NewFraction(), except that it also returns an error if either part cannot be
// parsed. The fraction returned alongside the error is the one NewFraction() returns.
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

// Normalize the fraction, eliminating any division by zero and ensuring a positive denominator.
func (f *Fraction[T]) Normalize() {
	if f.Denominator == 0 {
		f.Numerator = 0
		f.Denominator = FromInteger[T](1)
	} else if f.Denominator < 0 {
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

// Add returns f + other.
func (f Fraction[T]) Add(other Fraction[T]) Fraction[T] {
	n := f
	n.Normalize()
	o := other
	o.Normalize()
	return Fraction[T]{
		Numerator:   addSaturated(n.Numerator.Mul(o.Denominator), o.Numerator.Mul(n.Denominator)),
		Denominator: n.Denominator.Mul(o.Denominator),
	}
}

// Sub returns f - other.
func (f Fraction[T]) Sub(other Fraction[T]) Fraction[T] {
	n := f
	n.Normalize()
	o := other
	o.Normalize()
	return Fraction[T]{
		Numerator:   subSaturated(n.Numerator.Mul(o.Denominator), o.Numerator.Mul(n.Denominator)),
		Denominator: n.Denominator.Mul(o.Denominator),
	}
}

// addSaturated returns a + b, saturating to Maximum() or Minimum() rather than wrapping.
func addSaturated[T fixed.Dx](a, b Int[T]) Int[T] {
	sum := a + b
	// The sum wraps only when both operands have the same sign and the sum does not.
	if neg := a < 0; neg == (b < 0) && neg != (sum < 0) {
		return saturated[T](neg)
	}
	return sum
}

// subSaturated returns a - b, saturating to Maximum() or Minimum() rather than wrapping.
func subSaturated[T fixed.Dx](a, b Int[T]) Int[T] {
	diff := a - b
	// The difference wraps only when the operands have different signs and the difference's sign is not a's.
	if neg := a < 0; neg != (b < 0) && neg != (diff < 0) {
		return saturated[T](neg)
	}
	return diff
}

// Mul returns f * other.
func (f Fraction[T]) Mul(other Fraction[T]) Fraction[T] {
	n := f
	n.Normalize()
	o := other
	o.Normalize()
	return Fraction[T]{
		Numerator:   n.Numerator.Mul(o.Numerator),
		Denominator: n.Denominator.Mul(o.Denominator),
	}
}

// Div returns f / other.
func (f Fraction[T]) Div(other Fraction[T]) Fraction[T] {
	n := f
	n.Normalize()
	o := other
	o.Normalize()
	return Fraction[T]{
		Numerator:   n.Numerator.Mul(o.Denominator),
		Denominator: n.Denominator.Mul(o.Numerator),
	}
}

// Simplify returns the fraction normalized and reduced by the GCD of its numerator and denominator. If either is not a
// whole number, the fraction is returned normalized but not reduced.
func (f Fraction[T]) Simplify() Fraction[T] {
	n := f
	n.Normalize()
	numerator := n.Numerator.AsInteger[int]()
	if FromInteger[T](numerator) != n.Numerator {
		return n
	}
	denominator := n.Denominator.AsInteger[int]()
	if FromInteger[T](denominator) != n.Denominator {
		return n
	}
	gcd := xmath.GCD(numerator, denominator)
	if gcd > 1 {
		g := FromInteger[T](gcd)
		n.Numerator = n.Numerator.Div(g)
		n.Denominator = n.Denominator.Div(g)
	}
	return n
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

// UnmarshalJSON implements json.Unmarshaler. A JSON null, or a string that NewFractionChecked() rejects, leaves the
// fraction unchanged.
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
