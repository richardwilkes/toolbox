// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package geom_test

import (
	"testing"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/geom"
	"github.com/richardwilkes/toolbox/v2/xmath"
)

func TestNewIdentityMatrix(t *testing.T) {
	c := check.New(t)

	m := geom.NewIdentityMatrix()
	c.Equal(float32(1), m.ScaleX)
	c.Equal(float32(0), m.SkewX)
	c.Equal(float32(0), m.TransX)
	c.Equal(float32(0), m.SkewY)
	c.Equal(float32(1), m.ScaleY)
	c.Equal(float32(0), m.TransY)
	c.True(m.IsIdentity())
}

func TestMatrixTranslate(t *testing.T) {
	c := check.New(t)

	m := geom.NewIdentityMatrix()
	translated := m.Translate(10, 20)

	c.Equal(float32(1), translated.ScaleX)
	c.Equal(float32(0), translated.SkewX)
	c.Equal(float32(10), translated.TransX)
	c.Equal(float32(0), translated.SkewY)
	c.Equal(float32(1), translated.ScaleY)
	c.Equal(float32(20), translated.TransY)

	// Original matrix should be unchanged
	c.Equal(float32(0), m.TransX)
	c.Equal(float32(0), m.TransY)

	translated2 := translated.Translate(5, 7)
	c.Equal(float32(15), translated2.TransX)
	c.Equal(float32(27), translated2.TransY)
}

func TestMatrixScale(t *testing.T) {
	c := check.New(t)

	m := geom.NewTranslationMatrix(10, 20)
	scaled := m.Scale(2, 3)

	c.Equal(float32(2), scaled.ScaleX)
	c.Equal(float32(0), scaled.SkewX)
	c.Equal(float32(20), scaled.TransX)
	c.Equal(float32(0), scaled.SkewY)
	c.Equal(float32(3), scaled.ScaleY)
	c.Equal(float32(60), scaled.TransY)

	// Original matrix should be unchanged
	c.Equal(float32(1), m.ScaleX)
	c.Equal(float32(1), m.ScaleY)
	c.Equal(float32(10), m.TransX)
	c.Equal(float32(20), m.TransY)
}

func TestMatrixRotate(t *testing.T) {
	c := check.New(t)

	m := geom.NewIdentityMatrix()
	rotated := m.Rotate(90)

	c.True(xmath.Abs(rotated.ScaleX) < 0.0001)  // Should be ~0
	c.True(xmath.Abs(rotated.SkewX+1) < 0.0001) // Should be ~-1
	c.Equal(float32(0), rotated.TransX)
	c.True(xmath.Abs(rotated.SkewY-1) < 0.0001) // Should be ~1
	c.True(xmath.Abs(rotated.ScaleY) < 0.0001)  // Should be ~0
	c.Equal(float32(0), rotated.TransY)

	// Original matrix should be unchanged
	c.Equal(float32(1), m.ScaleX)
	c.Equal(float32(1), m.ScaleY)

	// Compared as strings, since Equal treats -0 and +0 as equal.
	for _, degrees := range []float32{0, xmath.Copysign(0, -1)} {
		c.Equal(geom.NewIdentityMatrix().String(), geom.NewRotationMatrix(degrees).String(), degrees)
	}
}

func TestMatrixMultiply(t *testing.T) {
	c := check.New(t)

	identity := geom.NewIdentityMatrix()
	translation := geom.NewTranslationMatrix(10, 20)

	result1 := identity.Multiply(translation)
	c.Equal(translation.ScaleX, result1.ScaleX)
	c.Equal(translation.SkewX, result1.SkewX)
	c.Equal(translation.TransX, result1.TransX)
	c.Equal(translation.SkewY, result1.SkewY)
	c.Equal(translation.ScaleY, result1.ScaleY)
	c.Equal(translation.TransY, result1.TransY)

	scale := geom.NewScaleMatrix(2, 3)
	combined := scale.Multiply(translation)

	c.Equal(float32(2), combined.ScaleX)
	c.Equal(float32(0), combined.SkewX)
	c.Equal(float32(20), combined.TransX)
	c.Equal(float32(0), combined.SkewY)
	c.Equal(float32(3), combined.ScaleY)
	c.Equal(float32(60), combined.TransY)
}

func TestMatrixTransformPoint(t *testing.T) {
	c := check.New(t)

	identity := geom.NewIdentityMatrix()
	p := geom.NewPoint(5.0, 7.0)
	result := identity.TransformPoint(p)

	c.Equal(float32(5), result.X)
	c.Equal(float32(7), result.Y)

	translation := geom.NewTranslationMatrix(10, 20)
	result2 := translation.TransformPoint(p)

	c.Equal(float32(15), result2.X) // 5 + 10
	c.Equal(float32(27), result2.Y) // 7 + 20

	scale := geom.NewScaleMatrix(2, 3)
	result3 := scale.TransformPoint(p)

	c.Equal(float32(10), result3.X) // 5 * 2
	c.Equal(float32(21), result3.Y) // 7 * 3

	// A 90-degree rotation takes (1,0) to (0,1)
	rotation := geom.NewRotationMatrix(90)
	p2 := geom.NewPoint(1.0, 0.0)
	result4 := rotation.TransformPoint(p2)

	c.True(xmath.Abs(result4.X) < 0.0001)     // Should be ~0
	c.True(xmath.Abs(result4.Y-1.0) < 0.0001) // Should be ~1

	combined := geom.NewTranslationMatrix(5, 5).Scale(2, 2)
	p3 := geom.NewPoint(3.0, 4.0)
	result5 := combined.TransformPoint(p3)

	c.Equal(float32(16), result5.X)
	c.Equal(float32(18), result5.Y)
}

func TestMatrixInvert(t *testing.T) {
	c := check.New(t)

	for _, tc := range []struct {
		name     string
		m        geom.Matrix
		expected geom.Matrix
	}{
		{
			name:     "singular",
			m:        geom.Matrix{ScaleX: 1, SkewX: 2, SkewY: 2, ScaleY: 4, TransX: 5, TransY: 6},
			expected: geom.NewIdentityMatrix(),
		},
		{
			name:     "determinant subnormal in float32",
			m:        geom.NewScaleMatrix(0x1p-70, 0x1p-70),
			expected: geom.NewScaleMatrix(0x1p70, 0x1p70),
		},
		{
			name:     "determinant underflows float32",
			m:        geom.NewScaleMatrix(0x1p-80, 0x1p-80),
			expected: geom.NewScaleMatrix(0x1p80, 0x1p80),
		},
		{
			name:     "determinant overflows float32",
			m:        geom.Matrix{ScaleX: 0x1p70, ScaleY: 0x1p70, TransX: 0x1p70, TransY: -0x1p71},
			expected: geom.Matrix{ScaleX: 0x1p-70, ScaleY: 0x1p-70, TransX: -1, TransY: 2},
		},
		{
			name:     "negative determinant",
			m:        geom.NewScaleMatrix(-1, 1),
			expected: geom.NewScaleMatrix(-1, 1),
		},
	} {
		// Compared as strings, since Equal treats -0 and +0 as equal.
		c.Equal(tc.expected.String(), tc.m.Invert().String(), tc.name)
	}
}

func TestMatrixString(t *testing.T) {
	c := check.New(t)

	m := geom.NewTranslationMatrix(10, 20)
	str := m.String()
	c.Equal("1,0,10,0,1,20", str)

	m2 := geom.NewScaleMatrix(1.5, 2.5)
	str2 := m2.String()
	c.Equal("1.5,0,0,0,2.5,0", str2)
}
