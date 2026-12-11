// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package geom

import (
	"fmt"

	"github.com/richardwilkes/toolbox/v3/xmath"
)

// Matrix holds a 2D affine transformation matrix.
type Matrix struct {
	// ScaleX is the coefficient of x in the transformed x.
	ScaleX float32 `json:"scale_x"`
	// SkewX is the coefficient of y in the transformed x.
	SkewX float32 `json:"skew_x"`
	// TransX is the translation added to the transformed x.
	TransX float32 `json:"trans_x"`
	// SkewY is the coefficient of x in the transformed y.
	SkewY float32 `json:"skew_y"`
	// ScaleY is the coefficient of y in the transformed y.
	ScaleY float32 `json:"scale_y"`
	// TransY is the translation added to the transformed y.
	TransY float32 `json:"trans_y"`
}

// NewIdentityMatrix creates a new identity transformation Matrix.
func NewIdentityMatrix() Matrix {
	return Matrix{
		ScaleX: 1,
		ScaleY: 1,
	}
}

// NewTranslationMatrix creates a new Matrix that translates by 'tx' and 'ty'.
func NewTranslationMatrix(tx, ty float32) Matrix {
	return Matrix{
		ScaleX: 1,
		ScaleY: 1,
		TransX: tx,
		TransY: ty,
	}
}

// NewScaleMatrix creates a new Matrix that scales by 'sx' and 'sy'.
func NewScaleMatrix(sx, sy float32) Matrix {
	return Matrix{
		ScaleX: sx,
		ScaleY: sy,
	}
}

// NewRotationMatrix creates a new Matrix that rotates by 'degrees'. Positive values are clockwise.
func NewRotationMatrix(degrees float32) Matrix {
	radians := degrees * xmath.DegreesToRadians
	s := xmath.Sin(radians)
	c := xmath.Cos(radians)
	m := Matrix{
		ScaleX: c,
		ScaleY: c,
	}
	// A zero sine leaves the skews at +0, since negating +0, or using Sin(-0), would give -0.
	if s != 0 {
		m.SkewX = -s
		m.SkewY = s
	}
	return m
}

// NewSkewMatrix creates a new Matrix that skews by 'sx' and 'sy' degrees.
func NewSkewMatrix(sx, sy float32) Matrix {
	return Matrix{
		ScaleX: 1,
		SkewX:  xmath.Tan(sx * xmath.DegreesToRadians),
		SkewY:  xmath.Tan(sy * xmath.DegreesToRadians),
		ScaleY: 1,
	}
}

// IsIdentity returns true if this is an identity matrix.
func (m Matrix) IsIdentity() bool {
	return m.ScaleX == 1 && m.SkewX == 0 && m.TransX == 0 && m.SkewY == 0 && m.ScaleY == 1 && m.TransY == 0
}

// Translate returns a new Matrix which is a copy of this Matrix translated by 'tx' and 'ty'.
func (m Matrix) Translate(tx, ty float32) Matrix {
	return NewTranslationMatrix(tx, ty).Multiply(m)
}

// Scale returns a new Matrix which is a copy of this Matrix scaled by 'sx' and 'sy'.
func (m Matrix) Scale(sx, sy float32) Matrix {
	return NewScaleMatrix(sx, sy).Multiply(m)
}

// Skew returns a new Matrix which is a copy of this Matrix skewed by 'sx' and 'sy' degrees.
func (m Matrix) Skew(sx, sy float32) Matrix {
	return NewSkewMatrix(sx, sy).Multiply(m)
}

// Rotate returns a new Matrix which is a copy of this Matrix rotated by 'degrees'. Positive values are clockwise.
func (m Matrix) Rotate(degrees float32) Matrix {
	return NewRotationMatrix(degrees).Multiply(m)
}

// RotateAround returns a new Matrix which is a copy of this Matrix rotated by 'degrees' around the point (cx, cy).
func (m Matrix) RotateAround(degrees, cx, cy float32) Matrix {
	return m.Translate(-cx, -cy).Rotate(degrees).Translate(cx, cy)
}

// Multiply returns this Matrix multiplied by the other Matrix.
func (m Matrix) Multiply(other Matrix) Matrix {
	return Matrix{
		ScaleX: m.ScaleX*other.ScaleX + m.SkewX*other.SkewY,
		SkewX:  m.ScaleX*other.SkewX + m.SkewX*other.ScaleY,
		TransX: m.ScaleX*other.TransX + m.SkewX*other.TransY + m.TransX,
		SkewY:  m.SkewY*other.ScaleX + m.ScaleY*other.SkewY,
		ScaleY: m.SkewY*other.SkewX + m.ScaleY*other.ScaleY,
		TransY: m.SkewY*other.TransX + m.ScaleY*other.TransY + m.TransY,
	}
}

// TransformPoint returns the result of transforming the given Point by this Matrix.
func (m Matrix) TransformPoint(p Point) Point {
	return Point{
		X: m.ScaleX*p.X + m.SkewX*p.Y + m.TransX,
		Y: m.SkewY*p.X + m.ScaleY*p.Y + m.TransY,
	}
}

// Invert returns the inverse of this Matrix. If the Matrix is non-invertible, an identity Matrix is returned.
func (m Matrix) Invert() Matrix {
	// Done in float64, where products of float32 values are exact and no intermediate result can overflow or underflow,
	// so the determinant is zero only for a singular matrix and an inverse that fits in float32 is not lost.
	scaleX, skewX, transX := float64(m.ScaleX), float64(m.SkewX), float64(m.TransX)
	skewY, scaleY, transY := float64(m.SkewY), float64(m.ScaleY), float64(m.TransY)
	det := scaleX*scaleY - skewX*skewY
	if det == 0 {
		return NewIdentityMatrix()
	}
	return Matrix{
		ScaleX: invertEntry(scaleY, det),
		SkewX:  invertEntry(-skewX, det),
		TransX: invertEntry(skewX*transY-scaleY*transX, det),
		SkewY:  invertEntry(-skewY, det),
		ScaleY: invertEntry(scaleX, det),
		TransY: invertEntry(skewY*transX-scaleX*transY, det),
	}
}

// invertEntry returns num/det as a float32, giving +0 rather than -0 for a zero result.
func invertEntry(num, det float64) float32 {
	if v := float32(num / det); v != 0 {
		return v
	}
	return 0
}

// String implements fmt.Stringer.
func (m Matrix) String() string {
	return fmt.Sprintf("%#v,%#v,%#v,%#v,%#v,%#v", m.ScaleX, m.SkewX, m.TransX, m.SkewY, m.ScaleY, m.TransY)
}
