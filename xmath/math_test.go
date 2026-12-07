// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package xmath_test

import (
	"math"
	"testing"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/xmath"
)

func TestAbsInt(t *testing.T) {
	c := check.New(t)

	c.Equal(5, xmath.AbsInt(5))
	c.Equal(5, xmath.AbsInt(-5))
	c.Equal(0, xmath.AbsInt(0))
	c.Equal(int8(7), xmath.AbsInt(int8(-7)))
	c.Equal(int16(7), xmath.AbsInt(int16(-7)))
	c.Equal(int32(7), xmath.AbsInt(int32(-7)))
	c.Equal(int64(7), xmath.AbsInt(int64(-7)))

	// The most-negative value saturates to the maximum rather than overflowing.
	c.Equal(int8(math.MaxInt8), xmath.AbsInt(int8(math.MinInt8)))
	c.Equal(int16(math.MaxInt16), xmath.AbsInt(int16(math.MinInt16)))
	c.Equal(int32(math.MaxInt32), xmath.AbsInt(int32(math.MinInt32)))
	c.Equal(int64(math.MaxInt64), xmath.AbsInt(int64(math.MinInt64)))
	c.Equal(math.MaxInt, xmath.AbsInt(math.MinInt))

	c.Equal(int8(math.MaxInt8), xmath.AbsInt(int8(math.MinInt8+1)))
}

func TestErfcinv(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		x    float32
		want float64
	}{
		// For small x, 1-x must not be computed in float32, where it loses most or all of x.
		{x: 2e-8, want: 3.968284137},
		{x: 3e-8, want: 3.918387482},
	} {
		got := xmath.Erfcinv(tc.x)
		c.True(math.Abs(float64(got)-tc.want) <= 1e-6, "Erfcinv(%v) = %v, want %v", tc.x, got, tc.want)
	}
}

func TestEqualWithin(t *testing.T) {
	c := check.New(t)
	inf := float32(math.Inf(1))
	nan := float32(math.NaN())
	for _, tc := range []struct {
		a, b, tolerance float32
		want            bool
	}{
		{a: 1, b: 1.05, tolerance: 0.1, want: true},
		{a: 1, b: 1.5, tolerance: 0.1, want: false},
		{a: inf, b: inf, tolerance: 0, want: true},
		{a: -inf, b: -inf, tolerance: 0, want: true},
		{a: inf, b: -inf, tolerance: 1, want: false},
		{a: nan, b: nan, tolerance: 1, want: false},
	} {
		c.Equal(tc.want, xmath.EqualWithin(tc.a, tc.b, tc.tolerance), "EqualWithin(%v, %v, %v)", tc.a, tc.b,
			tc.tolerance)
	}
}

func TestGCD(t *testing.T) {
	c := check.New(t)
	c.Equal(6, xmath.GCD(54, 24))
	c.Equal(1, xmath.GCD(17, 13))
	c.Equal(5, xmath.GCD(-5, 0))
	c.Equal(5, xmath.GCD(0, -5))
	c.Equal(4, xmath.GCD(-8, -12))
	c.Equal(0, xmath.GCD(0, 0))

	// Negating MinInt must not overflow: its magnitude 2^63 shares the factor 2 with 6, so the GCD is 2, not -2.
	c.Equal(2, xmath.GCD(math.MinInt, 6))
	c.Equal(2, xmath.GCD(6, math.MinInt))
	c.Equal(1, xmath.GCD(math.MinInt, 3))
	c.Equal(1, xmath.GCD(math.MinInt, math.MaxInt)) // GCD(2^63, 2^63-1): consecutive integers are coprime.

	// When every non-zero operand is MinInt, the true GCD (2^63) is not representable, so it saturates to MaxInt.
	c.Equal(math.MaxInt, xmath.GCD(math.MinInt, 0))
	c.Equal(math.MaxInt, xmath.GCD(0, math.MinInt))
	c.Equal(math.MaxInt, xmath.GCD(math.MinInt, math.MinInt))
}
