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
	"math"
	"math/big"

	"github.com/richardwilkes/toolbox/v2/xmath"
)

// LineBoundsEpsilon is the amount by which to expand the bounds of a line to account for floating-point imprecision.
var LineBoundsEpsilon float32 = 0.0001

// Line holds the start and end points of a line.
type Line struct {
	Start Point
	End   Point
}

// NewLine creates a new line from the specified start and end points.
func NewLine(start, end Point) Line {
	return Line{
		Start: start,
		End:   end,
	}
}

// Intersects returns true if this line intersects the other line.
func (l Line) Intersects(other Line) bool {
	return len(l.Intersection(other)) > 0
}

// Intersection determines the intersection of this line with the other line. A return of no points indicates no
// intersection. One point indicates intersection at a single point. Two points indicates an overlapping line segment.
func (l Line) Intersection(other Line) []Point {
	return LineIntersection(l.Start, l.End, other.Start, other.End)
}

// DistanceToPoint returns the distance from the point to the nearest point on this line segment, which is 0 if the
// point lies on the segment.
func (l Line) DistanceToPoint(pt Point) float32 {
	return PointSegmentDistance(l.Start, l.End, pt)
}

// DistanceToPointSquared returns the square of the distance from the point to the nearest point on this line segment,
// which is 0 if the point lies on the segment.
func (l Line) DistanceToPointSquared(pt Point) float32 {
	return PointSegmentDistanceSquared(l.Start, l.End, pt)
}

// lineBoundsEpsilonRatio scales the bounds expansion with the magnitude of the line's coordinates. A fixed expansion
// is rounded away entirely once it drops below half a float32 ULP of the coordinate it is added to (LineBoundsEpsilon
// vanishes at magnitudes of 2048 and up), which would leave an axis-aligned line with a degenerate zero-thickness
// bounds that intersects nothing, not even itself. The ratio is 8.4 to 16.8 float32 ULPs of that magnitude.
const lineBoundsEpsilonRatio = 1e-6

// Bounds returns the bounding rectangle of this Line, expanded on each side to compensate for floating-point
// imprecision. The expansion is LineBoundsEpsilon or lineBoundsEpsilonRatio times the largest coordinate magnitude,
// whichever is greater, so that it survives float32 rounding at every scale. An edge the expansion would take below
// -MaxFloat32 is held there instead, since at -Inf it would leave the opposite edge NaN.
func (l Line) Bounds() Rect {
	minX := min(l.Start.X, l.End.X)
	minY := min(l.Start.Y, l.End.Y)
	maxX := max(l.Start.X, l.End.X)
	maxY := max(l.Start.Y, l.End.Y)
	eps := max(LineBoundsEpsilon, max(-minX, maxX, -minY, maxY)*lineBoundsEpsilonRatio)
	r := NewRect(minX-eps, minY-eps, maxX-minX+eps*2, maxY-minY+eps*2)
	if r.X < -math.MaxFloat32 {
		r.X = -math.MaxFloat32
		r.Width = maxX + eps - r.X
	}
	if r.Y < -math.MaxFloat32 {
		r.Y = -math.MaxFloat32
		r.Height = maxY + eps - r.Y
	}
	return r
}

// LineIntersection determines the intersection of two lines, if any. A return of no points indicates no intersection.
// One point indicates intersection at a single point. Two points indicates an overlapping line segment.
func LineIntersection(a1, a2, b1, b2 Point) []Point {
	aIsPt := a1.X == a2.X && a1.Y == a2.Y
	bIsPt := b1.X == b2.X && b1.Y == b2.Y
	switch {
	case aIsPt && bIsPt:
		if a1.X == b1.X && a1.Y == b1.Y {
			return []Point{a1}
		}
	case aIsPt:
		if PointSegmentDistance(b1, b2, a1) == 0 {
			return []Point{a1}
		}
	case bIsPt:
		if PointSegmentDistance(a1, a2, b1) == 0 {
			return []Point{b1}
		}
	default:
		// crossProduct keeps the exact-zero tests below reliable for exactly parallel and collinear segments. The
		// interpolation is done in float64 too, which keeps a crossing within a float32 rounding of the true crossing
		// when one segment is far longer than the other.
		uat := crossProduct(b1, b2, b1, a1)
		adx := float64(a2.X) - float64(a1.X)
		ady := float64(a2.Y) - float64(a1.Y)
		ubt := crossProduct(a1, a2, b1, a1)
		ub := crossProduct(a1, a2, b1, b2)
		if ub != 0 {
			// Not parallel, so find intersection point
			a := uat / ub
			if a >= 0 && a <= 1 {
				b := ubt / ub
				if b >= 0 && b <= 1 {
					return []Point{
						{
							X: float32(float64(a1.X) + a*adx),
							Y: float32(float64(a1.Y) + a*ady),
						},
					}
				}
			}
		} else if uat == 0 && ubt == 0 {
			// Parallel, so check for overlap. Collinearity requires both cross-product numerators to be zero; in exact
			// arithmetic either being zero implies the other, but requiring both guards against a phantom overlap when
			// rounding zeroes only one of them for parallel-but-offset segments.
			//
			// The overlap is bounded by input points, so it is found by exactly comparing their coordinates along the
			// axis in which A changes most, negated where needed so that they increase from a1 to a2.
			pa1, pa2, pb1, pb2 := a1.Y, a2.Y, b1.Y, b2.Y
			if math.Abs(adx) > math.Abs(ady) {
				pa1, pa2, pb1, pb2 = a1.X, a2.X, b1.X, b2.X
			}
			if pa1 > pa2 {
				pa1, pa2, pb1, pb2 = -pa1, -pa2, -pb1, -pb2
			}
			if pb1 > pb2 {
				b1, b2 = b2, b1
				pb1, pb2 = pb2, pb1
			}
			start, pStart := a1, pa1
			if pb1 > pa1 {
				start, pStart = b1, pb1
			}
			end, pEnd := a2, pa2
			if pb2 < pa2 {
				end, pEnd = b2, pb2
			}
			switch {
			case pStart > pEnd:
				return nil
			case pStart == pEnd:
				return []Point{start}
			default:
				return []Point{start, end}
			}
		}
	}
	return nil
}

// crossProduct returns the cross product (p2-p1)×(q2-q1), which is 0 when the two vectors are exactly parallel. It is
// computed in float64, where the explicit conversion around each product rounds it on its own rather than letting the
// compiler fuse it into the subtraction, so equal exact products of exact differences round to equal values and
// cancel; in float32, the fused multiply-subtract the compiler emits on arm64 returns the rounding error of the second
// product instead. A float64 difference of float32 values can be inexact only when their magnitudes differ by more than
// a factor of 2^29, and then the products may no longer cancel, so the result is instead computed exactly and rounded
// once.
func crossProduct(p1, p2, q1, q2 Point) float64 {
	px := float64(p2.X) - float64(p1.X)
	py := float64(p2.Y) - float64(p1.Y)
	qx := float64(q2.X) - float64(q1.X)
	qy := float64(q2.Y) - float64(q1.Y)
	r := float64(px*qy) - float64(py*qx)
	// Any non-finite coordinate makes r non-finite, and big.Rat cannot represent one.
	if math.IsNaN(r) || math.IsInf(r, 0) || (isExactDiff(px, p2.X, p1.X) && isExactDiff(py, p2.Y, p1.Y) &&
		isExactDiff(qx, q2.X, q1.X) && isExactDiff(qy, q2.Y, q1.Y)) {
		return r
	}
	diff := func(a, b float32) *big.Rat {
		d := new(big.Rat).SetFloat64(float64(a))
		return d.Sub(d, new(big.Rat).SetFloat64(float64(b)))
	}
	left := diff(p2.X, p1.X)
	left.Mul(left, diff(q2.Y, q1.Y))
	right := diff(p2.Y, p1.Y)
	right.Mul(right, diff(q2.X, q1.X))
	r, _ = left.Sub(left, right).Float64()
	return r
}

// isExactDiff reports whether d, the float64 difference a-b, is exact. By Dekker's Fast2Sum, removing the operand of
// larger magnitude from d is itself exact, and leaves the other operand if and only if d is exact.
func isExactDiff(d float64, a, b float32) bool {
	return d-float64(a) == -float64(b) && d+float64(b) == float64(a)
}

// PointSegmentDistance returns the distance from p to the nearest point on the segment from s1 to s2, which is 0 if p
// lies on the segment.
func PointSegmentDistance(s1, s2, p Point) float32 {
	return xmath.Sqrt(PointSegmentDistanceSquared(s1, s2, p))
}

// PointSegmentDistanceSquared returns the square of the distance from p to the nearest point on the segment from s1 to
// s2, which is 0 if p lies on the segment. The math is done in float64: formulations that subtract two nearly equal
// float32 squared magnitudes cancel catastrophically for a point near a long segment, silently reporting zero for true
// distances up to roughly the segment length times 2.4e-4. A point that projects onto the interior is measured with the
// cross product rather than against its rounded projection, so that a point on the segment yields exactly 0.
func PointSegmentDistanceSquared(s1, s2, p Point) float32 {
	vx := float64(s2.X) - float64(s1.X)
	vy := float64(s2.Y) - float64(s1.Y)
	px := float64(p.X) - float64(s1.X)
	py := float64(p.Y) - float64(s1.Y)
	dot := px*vx + py*vy
	if dot <= 0 {
		return float32(px*px + py*py)
	}
	// Tested from s2 rather than as dot >= lenSqrd, which rounds to true for a point on the segment near s2 when the
	// segment is far longer than s2's coordinates.
	dx := float64(p.X) - float64(s2.X)
	dy := float64(p.Y) - float64(s2.Y)
	if dx*vx+dy*vy >= 0 {
		return float32(dx*dx + dy*dy)
	}
	lenSqrd := vx*vx + vy*vy
	var cross float64
	if isExactDiff(vx, s2.X, s1.X) && isExactDiff(vy, s2.Y, s1.Y) && isExactDiff(px, p.X, s1.X) &&
		isExactDiff(py, p.Y, s1.Y) {
		// Kahan's algorithm for px*vy - py*vx: e is the exact rounding error of w, so the result stays accurate when
		// the products nearly cancel and is exactly 0 when they are equal.
		w := float64(py * vx)
		e := math.FMA(-py, vx, w)
		cross = math.FMA(px, vy, -w) + e
	} else {
		cross = crossProduct(s1, s2, s1, p)
	}
	return float32(cross * cross / lenSqrd)
}
