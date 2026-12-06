// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package visibility_test

import (
	"cmp"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/geom"
	"github.com/richardwilkes/toolbox/v2/geom/visibility"
)

// polygonArea returns the absolute area enclosed by the polygon, via the shoelace formula.
func polygonArea(pts []geom.Point) float64 {
	var area float64
	for i := range pts {
		j := (i + 1) % len(pts)
		area += float64(pts[i].X)*float64(pts[j].Y) - float64(pts[j].X)*float64(pts[i].Y)
	}
	return math.Abs(area) / 2
}

// checkPolygon asserts the vertex count and enclosed area of a polygon, and that no two consecutive vertices,
// including the wrap-around pair, sit within the comparison tolerance of each other. The area tolerance scales with
// the expected area and the vertex separation tolerance with the polygon's extent, so both checks stay meaningful at
// every scene scale instead of being fixed in world units.
func checkPolygon(c check.Checker, polygon []geom.Point, wantVertices int, wantArea float64, name string) {
	c.Equal(wantVertices, len(polygon), "%s: %v", name, polygon)
	if len(polygon) == 0 {
		return
	}
	if area := polygonArea(polygon); math.Abs(area-wantArea) > math.Max(wantArea*1e-5, 1e-9) {
		c.Equal(wantArea, area, "%s: %v", name, polygon)
	}
	minPt := polygon[0]
	maxPt := polygon[0]
	for _, pt := range polygon {
		minPt.X = min(minPt.X, pt.X)
		minPt.Y = min(minPt.Y, pt.Y)
		maxPt.X = max(maxPt.X, pt.X)
		maxPt.Y = max(maxPt.Y, pt.Y)
	}
	// PolygonFrom promises consecutive vertices distinct to within its comparison tolerance, which it derives from the
	// scene's dimensions as max(minDim*1e-4, maxDim*1e-6, 1e-6). The polygon's span never exceeds the scene's, so the
	// same formula applied to the span is a conservative lower bound on that tolerance, and asserting separation
	// beyond it verifies the promised property rather than only its noise-floor term.
	spanX := maxPt.X - minPt.X
	spanY := maxPt.Y - minPt.Y
	eps := max(min(spanX, spanY)*1e-4, max(spanX, spanY)*1e-6, 1e-6)
	for i := range polygon {
		c.False(polygon[i].EqualWithin(polygon[(i+1)%len(polygon)], eps), "%s: zero-length edge at %d in %v", name, i,
			polygon)
	}
}

// normalizedLines returns the lines with each one's endpoints in a canonical order and the lines themselves sorted, so
// that a set of lines can be compared without depending on the order the algorithm happens to produce.
func normalizedLines(lines []geom.Line) []geom.Line {
	result := make([]geom.Line, len(lines))
	for i, one := range lines {
		if one.End.X < one.Start.X || (one.End.X == one.Start.X && one.End.Y < one.Start.Y) {
			one.Start, one.End = one.End, one.Start
		}
		result[i] = one
	}
	slices.SortFunc(result, func(a, b geom.Line) int {
		return cmp.Or(
			cmp.Compare(a.Start.X, b.Start.X),
			cmp.Compare(a.Start.Y, b.Start.Y),
			cmp.Compare(a.End.X, b.End.X),
			cmp.Compare(a.End.Y, b.End.Y),
		)
	})
	return result
}

func TestNew(t *testing.T) {
	c := check.New(t)

	bounds := geom.NewRect(0, 0, 100, 100)
	obstructions := []geom.Line{
		geom.NewLine(geom.NewPoint(40, 40), geom.NewPoint(60, 40)),
		geom.NewLine(geom.NewPoint(60, 40), geom.NewPoint(60, 60)),
		geom.NewLine(geom.NewPoint(60, 60), geom.NewPoint(40, 60)),
		geom.NewLine(geom.NewPoint(40, 60), geom.NewPoint(40, 40)),
	}

	v := visibility.New(bounds, obstructions)
	c.NotNil(v)
	before := v.PolygonFrom(geom.NewPoint(20, 20))
	checkPolygon(c, before, 8, 7200, "square obstruction seen from outside")

	// New copies the obstructions, so later edits to the caller's slice must not reach the Visibility.
	obstructions[0] = geom.NewLine(geom.NewPoint(0, 90), geom.NewPoint(100, 90))
	obstructions[1] = geom.NewLine(geom.NewPoint(0, 95), geom.NewPoint(100, 95))
	c.Equal(before, v.PolygonFrom(geom.NewPoint(20, 20)))
}

func TestBreakIntersections(t *testing.T) {
	c := check.New(t)

	for _, tc := range []struct {
		name  string
		lines []geom.Line
		want  []geom.Line // Compared after normalizing; nil means the lines come back unchanged and in input order.
	}{
		{"nil", nil, []geom.Line{}},
		{"empty", []geom.Line{}, []geom.Line{}},
		{
			"lines that never meet",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(10, 0)),
				geom.NewLine(geom.NewPoint(0, 10), geom.NewPoint(10, 10)),
			},
			nil,
		},
		{
			"collinear with a gap",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(5, 0)),
				geom.NewLine(geom.NewPoint(6, 0), geom.NewPoint(10, 0)),
			},
			nil,
		},
		{
			"meeting end to end",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(5, 5)),
				geom.NewLine(geom.NewPoint(5, 5), geom.NewPoint(10, 0)),
			},
			nil,
		},
		{
			"crossing diagonals",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(10, 10)),
				geom.NewLine(geom.NewPoint(0, 10), geom.NewPoint(10, 0)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(5, 5)),
				geom.NewLine(geom.NewPoint(0, 10), geom.NewPoint(5, 5)),
				geom.NewLine(geom.NewPoint(5, 5), geom.NewPoint(10, 0)),
				geom.NewLine(geom.NewPoint(5, 5), geom.NewPoint(10, 10)),
			},
		},
		// Identical duplicates reduce to a single copy, which is still cut by everything it crosses.
		{
			"crossing diagonals with a duplicate",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(10, 10)),
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(10, 10)),
				geom.NewLine(geom.NewPoint(0, 10), geom.NewPoint(10, 0)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(5, 5)),
				geom.NewLine(geom.NewPoint(0, 10), geom.NewPoint(5, 5)),
				geom.NewLine(geom.NewPoint(5, 5), geom.NewPoint(10, 0)),
				geom.NewLine(geom.NewPoint(5, 5), geom.NewPoint(10, 10)),
			},
		},
		{
			"diagonal crossed by a vertical",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(10, 10)),
				geom.NewLine(geom.NewPoint(5, 0), geom.NewPoint(5, 10)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(5, 5)),
				geom.NewLine(geom.NewPoint(5, 0), geom.NewPoint(5, 5)),
				geom.NewLine(geom.NewPoint(5, 5), geom.NewPoint(5, 10)),
				geom.NewLine(geom.NewPoint(5, 5), geom.NewPoint(10, 10)),
			},
		},
		// Each line meets the shared point more than once, which must not turn into zero-length segments.
		{
			"three lines through one point",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(10, 10)),
				geom.NewLine(geom.NewPoint(0, 10), geom.NewPoint(10, 0)),
				geom.NewLine(geom.NewPoint(5, 0), geom.NewPoint(5, 10)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(5, 5)),
				geom.NewLine(geom.NewPoint(0, 10), geom.NewPoint(5, 5)),
				geom.NewLine(geom.NewPoint(5, 0), geom.NewPoint(5, 5)),
				geom.NewLine(geom.NewPoint(5, 5), geom.NewPoint(5, 10)),
				geom.NewLine(geom.NewPoint(5, 5), geom.NewPoint(10, 0)),
				geom.NewLine(geom.NewPoint(5, 5), geom.NewPoint(10, 10)),
			},
		},
		// A tolerance derived from the raw coordinate magnitude (~1) treats this crossing, half a unit from the
		// horizontal line's start, as coincident with it and leaves both lines uncut.
		{
			"crossing far from the origin",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(10000, 10000), geom.NewPoint(10010, 10000)),
				geom.NewLine(geom.NewPoint(10000.5, 9999), geom.NewPoint(10000.5, 10001)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(10000, 10000), geom.NewPoint(10000.5, 10000)),
				geom.NewLine(geom.NewPoint(10000.5, 9999), geom.NewPoint(10000.5, 10000)),
				geom.NewLine(geom.NewPoint(10000.5, 10000), geom.NewPoint(10000.5, 10001)),
				geom.NewLine(geom.NewPoint(10000.5, 10000), geom.NewPoint(10010, 10000)),
			},
		},
		// A tolerance derived from the overall extent alone dwarfs the short wall, deleting it and leaving the
		// crossing uncut.
		{
			"short wall crossing a long one",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0.025), geom.NewPoint(1000, 0.025)),
				geom.NewLine(geom.NewPoint(500, 0), geom.NewPoint(500, 0.05)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0.025), geom.NewPoint(500, 0.025)),
				geom.NewLine(geom.NewPoint(500, 0), geom.NewPoint(500, 0.025)),
				geom.NewLine(geom.NewPoint(500, 0.025), geom.NewPoint(500, 0.05)),
				geom.NewLine(geom.NewPoint(500, 0.025), geom.NewPoint(1000, 0.025)),
			},
		},
		// A pillar much shorter than the corridor is long, but well above the tolerance the sweep works to, must come
		// back untouched rather than vanish.
		{
			"short pillar in a long corridor",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(1000, 0)),
				geom.NewLine(geom.NewPoint(0, 1), geom.NewPoint(1000, 1)),
				geom.NewLine(geom.NewPoint(500, 0.4), geom.NewPoint(500, 0.49)),
			},
			nil,
		},
		// The first line's padded bounds are too wide for a float32, yet it must still cut the line it crosses.
		{
			"line with overflowing bounds",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(-1.7014115e38, 0), geom.NewPoint(1.7014115e38, 0)),
				geom.NewLine(geom.NewPoint(0, -1e37), geom.NewPoint(0, 1e37)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(-1.7014115e38, 0), geom.NewPoint(0, 0)),
				geom.NewLine(geom.NewPoint(0, -1e37), geom.NewPoint(0, 0)),
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(0, 1e37)),
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(1.7014115e38, 0)),
			},
		},
		// Padding the first line's bounds takes their left edge past the float32 range, to -Inf, which used to make
		// their right edge NaN, so that the first line found no line to cut it and came back whole.
		{
			"line with bounds padded past the float32 range",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(-3.4028235e38, 0), geom.NewPoint(0, 0)),
				geom.NewLine(geom.NewPoint(-1e38, -1e37), geom.NewPoint(-1e38, 1e37)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(-3.4028235e38, 0), geom.NewPoint(-1e38, 0)),
				geom.NewLine(geom.NewPoint(-1e38, -1e37), geom.NewPoint(-1e38, 0)),
				geom.NewLine(geom.NewPoint(-1e38, 0), geom.NewPoint(-1e38, 1e37)),
				geom.NewLine(geom.NewPoint(-1e38, 0), geom.NewPoint(0, 0)),
			},
		},
		// The fourth line ends within the tolerance of the first line's crossing with the third, and the two points are
		// merged. Moving them onto the fourth line's end would carry the third line across the second, so they move
		// onto the crossing instead. The lines they could carry another across are searched for around them with room
		// to spare, which reached past -MaxFloat32 to -Inf and so found nothing: the third line used to be carried
		// across the second, and then routed through the second line's end.
		{
			"lines searched for around merged points at the edge of the float32 range",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(-3.4018256e38, 4.99907e35), geom.NewPoint(-3.4018252e38, 0)),
				geom.NewLine(geom.NewPoint(-3.4028235e38, 0), geom.NewPoint(-3.4018223e38, 1.9996285e35)),
				geom.NewLine(geom.NewPoint(-3.4028235e38, 3.0024382e35), geom.NewPoint(-3.399825e38, 0)),
				geom.NewLine(geom.NewPoint(-3.399825e38, 2.9997123e35), geom.NewPoint(-3.4018256e38, 2.0028012e35)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(-3.4028235e38, 0), geom.NewPoint(-3.4018254e38, 1.9936339e35)),
				geom.NewLine(geom.NewPoint(-3.4028235e38, 3.0024382e35), geom.NewPoint(-3.4018254e38, 2.0030068e35)),
				geom.NewLine(geom.NewPoint(-3.4018256e38, 4.99907e35), geom.NewPoint(-3.4018254e38, 2.0030068e35)),
				geom.NewLine(geom.NewPoint(-3.4018254e38, 1.9936339e35), geom.NewPoint(-3.4018254e38, 2.0030068e35)),
				geom.NewLine(geom.NewPoint(-3.4018254e38, 1.9936339e35), geom.NewPoint(-3.4018252e38, 0)),
				geom.NewLine(geom.NewPoint(-3.4018254e38, 1.9936339e35), geom.NewPoint(-3.4018223e38, 1.9996285e35)),
				geom.NewLine(geom.NewPoint(-3.4018254e38, 2.0030068e35), geom.NewPoint(-3.399825e38, 0)),
				geom.NewLine(geom.NewPoint(-3.4018254e38, 2.0030068e35), geom.NewPoint(-3.399825e38, 2.9997123e35)),
			},
		},
		// The input spans more than the float32 range, which used to make the tolerance infinite and drop every line.
		{
			"input wider than the float32 range",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(-2e38, 0), geom.NewPoint(2e38, 0)),
				geom.NewLine(geom.NewPoint(0, -1e37), geom.NewPoint(0, 1e37)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(-2e38, 0), geom.NewPoint(0, 0)),
				geom.NewLine(geom.NewPoint(0, -1e37), geom.NewPoint(0, 0)),
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(0, 1e37)),
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(2e38, 0)),
			},
		},
		// The squared distances from the horizontal line's start to its cut points overflow a float32, which used to
		// leave the cuts in arbitrary order and the line split into overlapping pieces.
		{
			"cuts too far apart to square in a float32",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(-1e20, 0), geom.NewPoint(1e20, 0)),
				geom.NewLine(geom.NewPoint(5e19, -1e19), geom.NewPoint(5e19, 1e19)),
				geom.NewLine(geom.NewPoint(-5e19, -1e19), geom.NewPoint(-5e19, 1e19)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(-1e20, 0), geom.NewPoint(-5e19, 0)),
				geom.NewLine(geom.NewPoint(-5e19, -1e19), geom.NewPoint(-5e19, 0)),
				geom.NewLine(geom.NewPoint(-5e19, 0), geom.NewPoint(-5e19, 1e19)),
				geom.NewLine(geom.NewPoint(-5e19, 0), geom.NewPoint(5e19, 0)),
				geom.NewLine(geom.NewPoint(5e19, -1e19), geom.NewPoint(5e19, 0)),
				geom.NewLine(geom.NewPoint(5e19, 0), geom.NewPoint(5e19, 1e19)),
				geom.NewLine(geom.NewPoint(5e19, 0), geom.NewPoint(1e20, 0)),
			},
		},
		// Each of the first two lines overshoots the other by less than the tolerance of 0.01, so their crossing is
		// within the tolerance of an endpoint of both. Neither used to be cut, leaving them crossing.
		{
			"lines overshooting each other by less than the tolerance",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(50.002, 50), geom.NewPoint(10, 50)),
				geom.NewLine(geom.NewPoint(50, 49.998), geom.NewPoint(50, 90)),
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(0, 100)),
				geom.NewLine(geom.NewPoint(100, 0), geom.NewPoint(100, 100)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(0, 100)),
				geom.NewLine(geom.NewPoint(10, 50), geom.NewPoint(50, 50)),
				geom.NewLine(geom.NewPoint(50, 50), geom.NewPoint(50, 90)),
				geom.NewLine(geom.NewPoint(100, 0), geom.NewPoint(100, 100)),
			},
		},
		// As above, but each crossing line shares the endpoint near the crossings with another wall of its room, so
		// those endpoints are merged instead, which has to move them for every wall that has them. The shared
		// endpoints used to stay put, leaving both pairs of walls crossing.
		{
			"rooms overlapping at a corner by less than the tolerance",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(10, 50), geom.NewPoint(50.002, 50)),
				geom.NewLine(geom.NewPoint(50.002, 50), geom.NewPoint(50.002, 90)),
				geom.NewLine(geom.NewPoint(50.002, 90), geom.NewPoint(10, 90)),
				geom.NewLine(geom.NewPoint(10, 90), geom.NewPoint(10, 50)),
				geom.NewLine(geom.NewPoint(50, 10), geom.NewPoint(50, 50.002)),
				geom.NewLine(geom.NewPoint(50, 50.002), geom.NewPoint(90, 50.002)),
				geom.NewLine(geom.NewPoint(90, 50.002), geom.NewPoint(90, 10)),
				geom.NewLine(geom.NewPoint(90, 10), geom.NewPoint(50, 10)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(10, 50), geom.NewPoint(10, 90)),
				geom.NewLine(geom.NewPoint(10, 50), geom.NewPoint(50.002, 50)),
				geom.NewLine(geom.NewPoint(10, 90), geom.NewPoint(50.002, 90)),
				geom.NewLine(geom.NewPoint(50, 10), geom.NewPoint(50.002, 50)),
				geom.NewLine(geom.NewPoint(50, 10), geom.NewPoint(90, 10)),
				geom.NewLine(geom.NewPoint(50.002, 50), geom.NewPoint(50.002, 90)),
				geom.NewLine(geom.NewPoint(50.002, 50), geom.NewPoint(90, 50.002)),
				geom.NewLine(geom.NewPoint(90, 10), geom.NewPoint(90, 50.002)),
			},
		},
		// The first line crosses the second within the tolerance of 0.01 of both its own start and the corner the
		// second and third lines share, so the start and the corner are merged. The start moves onto the corner, which
		// turns one line rather than two. The merge used to go by the order the lines came in, which here moved the
		// corner.
		{
			"endpoint merging with a corner that two lines share",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(60.004, 50.004), geom.NewPoint(70, 10)),
				geom.NewLine(geom.NewPoint(90, 50), geom.NewPoint(60, 50)),
				geom.NewLine(geom.NewPoint(60, 50), geom.NewPoint(60, 20)),
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(0, 100)),
				geom.NewLine(geom.NewPoint(100, 0), geom.NewPoint(100, 100)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(0, 100)),
				geom.NewLine(geom.NewPoint(60, 20), geom.NewPoint(60, 50)),
				geom.NewLine(geom.NewPoint(60, 50), geom.NewPoint(70, 10)),
				geom.NewLine(geom.NewPoint(60, 50), geom.NewPoint(90, 50)),
				geom.NewLine(geom.NewPoint(100, 0), geom.NewPoint(100, 100)),
			},
		},
		// As above, with the second line's end merging with the corner the first and third lines share, but moving
		// that end onto the corner would swing the second line across the fourth, which starts just above it. Both
		// move onto the second line's crossing with the third instead, which shortens those two lines without turning
		// them, and turns only the first. The end used to move, leaving the second line crossing the fourth.
		{
			"endpoint merging with a corner it cannot move onto without crossing another line",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(80, 50), geom.NewPoint(70, 50)),
				geom.NewLine(geom.NewPoint(40, 70), geom.NewPoint(80.002, 49.996)),
				geom.NewLine(geom.NewPoint(80, 30), geom.NewPoint(80, 50)),
				geom.NewLine(geom.NewPoint(79.997, 50.001), geom.NewPoint(95, 65)),
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(0, 100)),
				geom.NewLine(geom.NewPoint(100, 0), geom.NewPoint(100, 100)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(0, 100)),
				geom.NewLine(geom.NewPoint(40, 70), geom.NewPoint(80, 49.996998)),
				geom.NewLine(geom.NewPoint(70, 50), geom.NewPoint(80, 49.996998)),
				geom.NewLine(geom.NewPoint(79.997, 50.001), geom.NewPoint(95, 65)),
				geom.NewLine(geom.NewPoint(80, 30), geom.NewPoint(80, 49.996998)),
				geom.NewLine(geom.NewPoint(100, 0), geom.NewPoint(100, 100)),
			},
		},
		// The diagonal crosses both walls within the tolerance of 0.006 of their shared corner, and is cut at the
		// corner itself so that it passes through it. Neither wall used to be cut, leaving the diagonal crossing one of
		// them.
		{
			"line passing within the tolerance of a corner",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(50, 50), geom.NewPoint(50, 90)),
				geom.NewLine(geom.NewPoint(50, 50), geom.NewPoint(90, 50)),
				geom.NewLine(geom.NewPoint(30, 70.004), geom.NewPoint(70, 30.004)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(30, 70.004), geom.NewPoint(50, 50)),
				geom.NewLine(geom.NewPoint(50, 50), geom.NewPoint(50, 90)),
				geom.NewLine(geom.NewPoint(50, 50), geom.NewPoint(70, 30.004)),
				geom.NewLine(geom.NewPoint(50, 50), geom.NewPoint(90, 50)),
			},
		},
		// The middle line of the polyline lies within the tolerance of 0.004 of the wall along its whole length, and
		// the lines either side of it cross the wall within the tolerance of the endpoints they share with it. The wall
		// is cut at both, which carves a copy of the middle line out of it, and that piece is returned only once. The
		// shared endpoints used to stay put, leaving the wall's cut points in the interiors of the lines crossing it.
		{
			"polyline hugging a wall within the tolerance",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(50, 10), geom.NewPoint(50, 90)),
				geom.NewLine(geom.NewPoint(10, 40), geom.NewPoint(50.003, 30)),
				geom.NewLine(geom.NewPoint(50.003, 30), geom.NewPoint(50.003, 70)),
				geom.NewLine(geom.NewPoint(50.003, 70), geom.NewPoint(10, 60)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(10, 40), geom.NewPoint(50.003, 30)),
				geom.NewLine(geom.NewPoint(10, 60), geom.NewPoint(50.003, 70)),
				geom.NewLine(geom.NewPoint(50, 10), geom.NewPoint(50.003, 30)),
				geom.NewLine(geom.NewPoint(50, 90), geom.NewPoint(50.003, 70)),
				geom.NewLine(geom.NewPoint(50.003, 30), geom.NewPoint(50.003, 70)),
			},
		},
		// The diagonal crosses the two walls within the tolerance of 0.01 of each other, so both crossings merge into
		// one cut point, at which both walls are cut too. The diagonal used to be cut at its first crossing only, while
		// the second wall was still cut at its own crossing, which left the diagonal crossing the second wall's upper
		// piece.
		{
			"line crossing two walls within the tolerance of each other",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 90), geom.NewPoint(100, 10)),
				geom.NewLine(geom.NewPoint(50, 0), geom.NewPoint(50, 100)),
				geom.NewLine(geom.NewPoint(50.005, 0), geom.NewPoint(50.005, 100)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 90), geom.NewPoint(50, 50)),
				geom.NewLine(geom.NewPoint(50, 0), geom.NewPoint(50, 50)),
				geom.NewLine(geom.NewPoint(50, 50), geom.NewPoint(50, 100)),
				geom.NewLine(geom.NewPoint(50, 50), geom.NewPoint(50.005, 0)),
				geom.NewLine(geom.NewPoint(50, 50), geom.NewPoint(50.005, 100)),
				geom.NewLine(geom.NewPoint(50, 50), geom.NewPoint(100, 10)),
			},
		},
		// As above, with two lines crossing two walls 0.004 apart, so both walls are cut at the same two merged points
		// and the piece between them is carved out of each. It used to be returned twice.
		{
			"lines crossing two walls within the tolerance of each other",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 50), geom.NewPoint(100, 50)),
				geom.NewLine(geom.NewPoint(0, 50.004), geom.NewPoint(100, 50.004)),
				geom.NewLine(geom.NewPoint(30, 0), geom.NewPoint(30, 100)),
				geom.NewLine(geom.NewPoint(70, 0), geom.NewPoint(70, 100)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 50), geom.NewPoint(30, 50)),
				geom.NewLine(geom.NewPoint(0, 50.004), geom.NewPoint(30, 50)),
				geom.NewLine(geom.NewPoint(30, 0), geom.NewPoint(30, 50)),
				geom.NewLine(geom.NewPoint(30, 50), geom.NewPoint(30, 100)),
				geom.NewLine(geom.NewPoint(30, 50), geom.NewPoint(70, 50)),
				geom.NewLine(geom.NewPoint(70, 0), geom.NewPoint(70, 50)),
				geom.NewLine(geom.NewPoint(70, 50), geom.NewPoint(70, 100)),
				geom.NewLine(geom.NewPoint(70, 50), geom.NewPoint(100, 50)),
				geom.NewLine(geom.NewPoint(70, 50), geom.NewPoint(100, 50.004)),
			},
		},
		// The diagonal crosses the third line within the tolerance of 0.01 of the corner it shares with the second.
		// Cutting the diagonal at the corner would swing it across the fourth line, which ends just short of it near
		// (30,70), so the corner moves onto the crossing instead. The diagonal used to be cut at the corner.
		{
			"corner moving onto a crossing near it rather than turning the line across another",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(-0.0023513467, 100.00077), geom.NewPoint(80.00207, 20.003956)),
				geom.NewLine(geom.NewPoint(30.002094, 39.996006), geom.NewPoint(59.99797, 40.002804)),
				geom.NewLine(geom.NewPoint(59.99797, 40.002804), geom.NewPoint(60.002884, 69.99603)),
				geom.NewLine(geom.NewPoint(29.999401, 70.00108), geom.NewPoint(30.002094, 39.996006)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(-0.0023513467, 100.00077), geom.NewPoint(59.99797, 40.00615)),
				geom.NewLine(geom.NewPoint(29.999401, 70.00108), geom.NewPoint(30.002094, 39.996006)),
				geom.NewLine(geom.NewPoint(30.002094, 39.996006), geom.NewPoint(59.99797, 40.00615)),
				geom.NewLine(geom.NewPoint(59.99797, 40.00615), geom.NewPoint(60.002884, 69.99603)),
				geom.NewLine(geom.NewPoint(59.99797, 40.00615), geom.NewPoint(80.00207, 20.003956)),
			},
		},
		// The third line starts beside the crossing of the first two and crosses the second within the tolerance of
		// 0.007 of its start, so its start moves onto that crossing. That leaves it within the tolerance of the
		// crossing of the first two, at which all three lines are cut, so the two points are merged. The third line
		// used to keep its moved start and drop its cut there, which left it crossing the first.
		{
			"endpoint moved within the tolerance of a crossing on its own line",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(60.00191, 19.995394), geom.NewPoint(59.995186, 89.99496)),
				geom.NewLine(geom.NewPoint(10.001042, 70.00182), geom.NewPoint(79.994896, 70.00266)),
				geom.NewLine(geom.NewPoint(60.00498, 70.003845), geom.NewPoint(29.995605, 49.998764)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(10.001042, 70.00182), geom.NewPoint(59.99711, 70.002426)),
				geom.NewLine(geom.NewPoint(29.995605, 49.998764), geom.NewPoint(59.99711, 70.002426)),
				geom.NewLine(geom.NewPoint(59.995186, 89.99496), geom.NewPoint(59.99711, 70.002426)),
				geom.NewLine(geom.NewPoint(59.99711, 70.002426), geom.NewPoint(60.00191, 19.995394)),
				geom.NewLine(geom.NewPoint(59.99711, 70.002426), geom.NewPoint(79.994896, 70.00266)),
			},
		},
		// The second line starts beside the first's end, and the third crosses both near there. The first's end moves
		// onto its crossing with the third, and the second's start onto its own, within the tolerance of 0.008 of the
		// first, so the third line is cut at both, and the two cut points are merged. The fourth line is there to
		// widen the input, and with it the tolerance. The third line used to be cut at the first's end alone, which
		// left the second line crossing it and the first.
		{
			"endpoint moved within the tolerance of another line's cut point",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(29.997665, 49.995647), geom.NewPoint(30.005539, 70.00043)),
				geom.NewLine(geom.NewPoint(29.996109, 69.99884), geom.NewPoint(49.996857, 69.99547)),
				geom.NewLine(geom.NewPoint(20.001848, 80.00097), geom.NewPoint(79.99769, 20.005634)),
				geom.NewLine(geom.NewPoint(19.994928, -0.0019665414), geom.NewPoint(99.99715, 39.99527)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(19.994928, -0.0019665414), geom.NewPoint(73.33685, 26.666414)),
				geom.NewLine(geom.NewPoint(20.001848, 80.00097), geom.NewPoint(30.005537, 69.99736)),
				geom.NewLine(geom.NewPoint(29.997665, 49.995647), geom.NewPoint(30.005537, 69.99736)),
				geom.NewLine(geom.NewPoint(30.005537, 69.99736), geom.NewPoint(49.996857, 69.99547)),
				geom.NewLine(geom.NewPoint(30.005537, 69.99736), geom.NewPoint(73.33685, 26.666414)),
				geom.NewLine(geom.NewPoint(73.33685, 26.666414), geom.NewPoint(79.99769, 20.005634)),
				geom.NewLine(geom.NewPoint(73.33685, 26.666414), geom.NewPoint(99.99715, 39.99527)),
			},
		},
		// The first three lines end within the tolerance of 0.005 of each other, and the first and third cross farther
		// than that from their ends, so both are cut there. The three ends merge onto the second line's end, which
		// leaves the first and third lines' ends within the tolerance of that cut point, which they used to end at
		// instead, leaving the first line crossing the second. The fourth line is there to widen the input, and with it
		// the tolerance.
		{
			"endpoint moved within the tolerance of a cut point before it on its own line",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(49.994457, 19.99558), geom.NewPoint(49.998993, 40.002197)),
				geom.NewLine(geom.NewPoint(-0.0029660566, 0.00047137195), geom.NewPoint(50.003098, 39.99813)),
				geom.NewLine(geom.NewPoint(29.997154, 39.9953), geom.NewPoint(50.004837, 39.995766)),
				geom.NewLine(geom.NewPoint(0, 50), geom.NewPoint(10, 50)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(-0.0029660566, 0.00047137195), geom.NewPoint(50.003098, 39.99813)),
				geom.NewLine(geom.NewPoint(0, 50), geom.NewPoint(10, 50)),
				geom.NewLine(geom.NewPoint(29.997154, 39.9953), geom.NewPoint(50.003098, 39.99813)),
				geom.NewLine(geom.NewPoint(49.994457, 19.99558), geom.NewPoint(50.003098, 39.99813)),
			},
		},
		// The second line starts between the first and third, which run within the tolerance of 0.004 of each other,
		// and crosses the third and fourth within the tolerance of its start. Its start moves onto its crossing with
		// the third, which shortens it without turning the third. It used to stay put, with the third and fourth lines
		// cut there, which swung the third across the first's start.
		{
			"endpoint with crossings near it at several points moving onto one of them",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(30.00474, 9.996032), geom.NewPoint(20.003963, 9.99671)),
				geom.NewLine(geom.NewPoint(20.00514, 9.997538), geom.NewPoint(30.001053, 49.99864)),
				geom.NewLine(geom.NewPoint(39.994743, 9.994217), geom.NewPoint(10.001535, 9.99983)),
				geom.NewLine(geom.NewPoint(10.005518, 9.99995), geom.NewPoint(50.000088, 9.997327)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(10.001535, 9.99983), geom.NewPoint(20.005245, 9.997958)),
				geom.NewLine(geom.NewPoint(10.005518, 9.99995), geom.NewPoint(20.005245, 9.997958)),
				geom.NewLine(geom.NewPoint(20.003963, 9.99671), geom.NewPoint(30.00474, 9.996032)),
				geom.NewLine(geom.NewPoint(20.005245, 9.997958), geom.NewPoint(30.001053, 49.99864)),
				geom.NewLine(geom.NewPoint(20.005245, 9.997958), geom.NewPoint(39.994743, 9.994217)),
				geom.NewLine(geom.NewPoint(20.005245, 9.997958), geom.NewPoint(50.000088, 9.997327)),
			},
		},
		// The first three lines run within the tolerance of 0.008 of each other, and the fourth crosses the first and
		// third within the tolerance of their ends and its own start, so those three endpoints are merged, onto the
		// first's end. That moves the third line's end across the start of the second, which meets no other line, and
		// so does not move, so the merged endpoints move on onto it. The third line used to be left crossing the
		// second.
		{
			"endpoints merged across the start of a line that meets no other",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(99.99544, 19.99586), geom.NewPoint(0.003975514, 20.001326)),
				geom.NewLine(geom.NewPoint(0.004968732, 20.004921), geom.NewPoint(69.99882, 19.999184)),
				geom.NewLine(geom.NewPoint(69.998795, 20.004347), geom.NewPoint(0.0030991107, 20.005594)),
				geom.NewLine(geom.NewPoint(0.004435732, 19.998577), geom.NewPoint(0.004813022, 100.00056)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0.004813022, 100.00056), geom.NewPoint(0.004968732, 20.004921)),
				geom.NewLine(geom.NewPoint(0.004968732, 20.004921), geom.NewPoint(69.998795, 20.004347)),
				geom.NewLine(geom.NewPoint(0.004968732, 20.004921), geom.NewPoint(69.99882, 19.999184)),
				geom.NewLine(geom.NewPoint(0.004968732, 20.004921), geom.NewPoint(99.99544, 19.99586)),
			},
		},
		// The first line ends 5e-7 short of the third, so no crossing reveals that they meet. The third is cut where
		// the second crosses it, at a point rounded to float32, which turned its piece across the first line's end,
		// leaving them crossing. The third line is cut at that end too, so its pieces pass through it.
		{
			"line ending on another to within rounding",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(49.997635, 70.00457), geom.NewPoint(89.998024, 79.99987)),
				geom.NewLine(geom.NewPoint(80.00252, 10.000787), geom.NewPoint(79.99759, 100.00136)),
				geom.NewLine(geom.NewPoint(100.00452, 80.000435), geom.NewPoint(10.000841, 79.99536)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(10.000841, 79.99536), geom.NewPoint(79.99869, 79.999306)),
				geom.NewLine(geom.NewPoint(49.997635, 70.00457), geom.NewPoint(79.99882, 77.50127)),
				geom.NewLine(geom.NewPoint(79.99759, 100.00136), geom.NewPoint(79.99869, 79.999306)),
				geom.NewLine(geom.NewPoint(79.99869, 79.999306), geom.NewPoint(79.99882, 77.50127)),
				geom.NewLine(geom.NewPoint(79.99869, 79.999306), geom.NewPoint(89.998024, 79.99987)),
				geom.NewLine(geom.NewPoint(79.99882, 77.50127), geom.NewPoint(80.00252, 10.000787)),
				geom.NewLine(geom.NewPoint(79.99882, 77.50127), geom.NewPoint(89.998024, 79.99987)),
				geom.NewLine(geom.NewPoint(89.998024, 79.99987), geom.NewPoint(100.00452, 80.000435)),
			},
		},
		// The second and third lines share an endpoint and run within float32 rounding of each other where the first
		// crosses them, at points 0.16 apart, so each crossing lies beside the line it is not on, which is cut there
		// too. Neither used to be, which left three pairs of pieces crossing.
		{
			"lines crossing beside a third to within rounding",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(69.999176, 70.00012), geom.NewPoint(70.00302, 40.000053)),
				geom.NewLine(geom.NewPoint(69.999565, 69.99501), geom.NewPoint(70.001656, 50.002666)),
				geom.NewLine(geom.NewPoint(70.001656, 50.002666), geom.NewPoint(69.996376, 100.0019)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(69.996376, 100.0019), geom.NewPoint(70.00127, 53.704494)),
				geom.NewLine(geom.NewPoint(69.999176, 70.00012), geom.NewPoint(70.00127, 53.704494)),
				geom.NewLine(geom.NewPoint(69.999565, 69.99501), geom.NewPoint(70.00127, 53.704494)),
				geom.NewLine(geom.NewPoint(70.00127, 53.704494), geom.NewPoint(70.00128, 53.543053)),
				geom.NewLine(geom.NewPoint(70.00128, 53.543053), geom.NewPoint(70.001656, 50.002666)),
				geom.NewLine(geom.NewPoint(70.00128, 53.543053), geom.NewPoint(70.00302, 40.000053)),
			},
		},
		// The first two lines cross each other at a shallow angle, and the third crosses both at points that round to
		// the same one, 0.04 from where the first two cross, so both are cut at the same two points. The piece between
		// them used to be returned twice.
		{
			"lines cut at the same two points",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(40.004032, 90.00424), geom.NewPoint(39.998737, 19.99655)),
				geom.NewLine(geom.NewPoint(39.99879, 20.001165), geom.NewPoint(40.003147, 80.00063)),
				geom.NewLine(geom.NewPoint(19.997032, 29.999447), geom.NewPoint(100.00346, 60.003174)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(19.997032, 29.999447), geom.NewPoint(40.00006, 37.50091)),
				geom.NewLine(geom.NewPoint(39.998737, 19.99655), geom.NewPoint(40.00006, 37.50091)),
				geom.NewLine(geom.NewPoint(39.99879, 20.001165), geom.NewPoint(40.00006, 37.50091)),
				geom.NewLine(geom.NewPoint(40.00006, 37.50091), geom.NewPoint(40.000065, 37.54266)),
				geom.NewLine(geom.NewPoint(40.00006, 37.50091), geom.NewPoint(100.00346, 60.003174)),
				geom.NewLine(geom.NewPoint(40.000065, 37.54266), geom.NewPoint(40.003147, 80.00063)),
				geom.NewLine(geom.NewPoint(40.000065, 37.54266), geom.NewPoint(40.004032, 90.00424)),
			},
		},
		// The first and fourth lines meet no other, and their starts lie within the tolerance of 0.007 of each other.
		// Merging the endpoints near the crossings of the others carries the third line's end onto the fourth line's
		// start, which swings the third line across the first, and the only way to resolve that within the tolerance is
		// to merge the starts of the first and fourth. That used to be ruled out, since it changes lines that meet no
		// other, which left the crossing. The first line's start moves onto the fourth's, which makes the first line a
		// copy of a piece of the fifth, returned once.
		{
			"line that meets no other changed to resolve a crossing nothing else can",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(70.00512, 70.00198), geom.NewPoint(99.99506, 70.0049)),
				geom.NewLine(geom.NewPoint(100.00396, 70.000435), geom.NewPoint(0.0017814573, 69.99666)),
				geom.NewLine(geom.NewPoint(70.00016, 90.00171), geom.NewPoint(69.99904, 69.997)),
				geom.NewLine(geom.NewPoint(70.005936, 70.001854), geom.NewPoint(100.00017, 70.002304)),
				geom.NewLine(geom.NewPoint(99.9946, 70.005394), geom.NewPoint(30.005857, 69.99823)),
				geom.NewLine(geom.NewPoint(30.004852, 70.00446), geom.NewPoint(30.002102, 19.999792)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0.0017814573, 69.99666), geom.NewPoint(30.004852, 69.997795)),
				geom.NewLine(geom.NewPoint(30.002102, 19.999792), geom.NewPoint(30.004852, 69.997795)),
				geom.NewLine(geom.NewPoint(30.004852, 69.997795), geom.NewPoint(70.005936, 70.001854)),
				geom.NewLine(geom.NewPoint(30.005857, 69.99823), geom.NewPoint(70.005936, 70.001854)),
				geom.NewLine(geom.NewPoint(70.00016, 90.00171), geom.NewPoint(70.005936, 70.001854)),
				geom.NewLine(geom.NewPoint(70.005936, 70.001854), geom.NewPoint(99.99506, 70.0049)),
				geom.NewLine(geom.NewPoint(70.005936, 70.001854), geom.NewPoint(100.00017, 70.002304)),
				geom.NewLine(geom.NewPoint(70.005936, 70.001854), geom.NewPoint(100.00396, 70.000435)),
			},
		},
		// The second line ends 0.0012 short of the first, near where the first crosses the third. Its end is merged
		// with the fifth line's start, within the tolerance of 0.009 of it on each axis but beyond the first line, and
		// every point they could move onto leaves a crossing. The first line's piece is cut at the fifth line's start,
		// which lies 0.0076 from it on each axis, though 0.0107 from it as the crow flies, and the crossing used to be
		// left. The fourth and sixth lines are there to widen the input, and with it the tolerance.
		{
			"endpoint merged across a line farther from it than the tolerance as the crow flies",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(79.9942, 39.996624), geom.NewPoint(49.99487, 69.99752)),
				geom.NewLine(geom.NewPoint(79.99659, 19.994425), geom.NewPoint(59.995304, 59.99491)),
				geom.NewLine(geom.NewPoint(89.99454, 59.999138), geom.NewPoint(19.999264, 60.000412)),
				geom.NewLine(geom.NewPoint(10.003895, 20.001097), geom.NewPoint(0.0039710053, 90.005615)),
				geom.NewLine(geom.NewPoint(60.003075, 60.003895), geom.NewPoint(39.999516, 10.003191)),
				geom.NewLine(geom.NewPoint(30.001888, -0.0009704397), geom.NewPoint(80.005196, 0.004505627)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0.0039710053, 90.005615), geom.NewPoint(10.003895, 20.001097)),
				geom.NewLine(geom.NewPoint(19.999264, 60.000412), geom.NewPoint(59.992184, 59.999683)),
				geom.NewLine(geom.NewPoint(30.001888, -0.0009704397), geom.NewPoint(80.005196, 0.004505627)),
				geom.NewLine(geom.NewPoint(39.999516, 10.003191), geom.NewPoint(59.992184, 59.999683)),
				geom.NewLine(geom.NewPoint(49.99487, 69.99752), geom.NewPoint(59.992184, 59.999683)),
				geom.NewLine(geom.NewPoint(59.992184, 59.999683), geom.NewPoint(60.003075, 60.003895)),
				geom.NewLine(geom.NewPoint(60.003075, 60.003895), geom.NewPoint(79.9942, 39.996624)),
				geom.NewLine(geom.NewPoint(60.003075, 60.003895), geom.NewPoint(79.99659, 19.994425)),
				geom.NewLine(geom.NewPoint(60.003075, 60.003895), geom.NewPoint(89.99454, 59.999138)),
			},
		},
		// The first line crosses the third 0.0043 from its end on each axis, within the tolerance of 0.005, so the
		// third is cut at that end instead. The second line crosses the third between the two, which used to leave the
		// crossing in the third's piece beyond, crossing the first line. The first line is cut where the second crosses
		// the third. The fourth line is there to widen the input, and with it the tolerance.
		{
			"crossing beyond a cut between it and the endpoint cut in its place",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(30.000746, 30.002375), geom.NewPoint(19.99737, 19.997362)),
				geom.NewLine(geom.NewPoint(20.00074, 9.997307), geom.NewPoint(19.998716, 50.00045)),
				geom.NewLine(geom.NewPoint(0.0019408456, 30.001328), geom.NewPoint(40.001358, 10.002163)),
				geom.NewLine(geom.NewPoint(50.002056, -0.0012), geom.NewPoint(49.998734, 9.999108)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0.0019408456, 30.001328), geom.NewPoint(19.99737, 19.997362)),
				geom.NewLine(geom.NewPoint(19.99737, 19.997362), geom.NewPoint(20.000235, 20.002453)),
				geom.NewLine(geom.NewPoint(19.99737, 19.997362), geom.NewPoint(20.00074, 9.997307)),
				geom.NewLine(geom.NewPoint(19.998716, 50.00045), geom.NewPoint(20.000235, 20.002453)),
				geom.NewLine(geom.NewPoint(20.000235, 20.002453), geom.NewPoint(30.000746, 30.002375)),
				geom.NewLine(geom.NewPoint(20.000235, 20.002453), geom.NewPoint(40.001358, 10.002163)),
				geom.NewLine(geom.NewPoint(49.998734, 9.999108), geom.NewPoint(50.002056, -0.0012)),
			},
		},
		// The second line crosses the first and fourth within the tolerance of 0.0036 of each other, and those
		// crossings are merged, along with the others near them, onto the crossing of the third and fourth lines, which
		// lies off the second. The second line's crossing with the third lies between where it crossed the fourth and
		// the merged point, so that crossing was left in a piece of the second that does not end at the merged point,
		// crossing the fourth line. The fifth line widens the input, and with it the tolerance.
		{
			"crossing beyond a cut between it and the point it is merged onto",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(35.912518, 21.663633), geom.NewPoint(11.655714, 34.371075)),
				geom.NewLine(geom.NewPoint(16.524902, 28.855042), geom.NewPoint(29.01131, 32.97791)),
				geom.NewLine(geom.NewPoint(20.004002, 29.990444), geom.NewPoint(14.708059, 41.92559)),
				geom.NewLine(geom.NewPoint(20.006563, 29.99543), geom.NewPoint(13.075918, 32.63968)),
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(0.5, 0)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(0.5, 0)),
				geom.NewLine(geom.NewPoint(11.655714, 34.371075), geom.NewPoint(19.998833, 30.002092)),
				geom.NewLine(geom.NewPoint(13.075918, 32.63968), geom.NewPoint(19.998833, 30.002092)),
				geom.NewLine(geom.NewPoint(14.708059, 41.92559), geom.NewPoint(19.998833, 30.002092)),
				geom.NewLine(geom.NewPoint(16.524902, 28.855042), geom.NewPoint(19.998833, 30.002092)),
				geom.NewLine(geom.NewPoint(19.998833, 30.002092), geom.NewPoint(20.000816, 29.997623)),
				geom.NewLine(geom.NewPoint(20.000816, 29.997623), geom.NewPoint(20.004002, 29.990444)),
				geom.NewLine(geom.NewPoint(20.000816, 29.997623), geom.NewPoint(20.006563, 29.99543)),
				geom.NewLine(geom.NewPoint(20.000816, 29.997623), geom.NewPoint(29.01131, 32.97791)),
				geom.NewLine(geom.NewPoint(20.000816, 29.997623), geom.NewPoint(35.912518, 21.663633)),
			},
		},
		// The first line's end and the fifth line's start move onto one point, from which the fifth runs along the
		// first, to within rounding, to where they cross 0.021 away. The fourth line's start moves onto the first line
		// between the two, cutting it there. The fifth line's piece along the first used to be returned alongside the
		// first line's two pieces there.
		{
			"piece carried along two pieces of another line",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(49.9971, 9.998825), geom.NewPoint(29.994549, 50.00348)),
				geom.NewLine(geom.NewPoint(30.0054, 50.005974), geom.NewPoint(50.001823, 0.003443394)),
				geom.NewLine(geom.NewPoint(0.0022194998, 29.99897), geom.NewPoint(30.005947, 50.005302)),
				geom.NewLine(geom.NewPoint(30.001192, 49.99584), geom.NewPoint(20.001724, 29.996479)),
				geom.NewLine(geom.NewPoint(30.000767, 50.002117), geom.NewPoint(39.999187, 10.004262)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0.0022194998, 29.99897), geom.NewPoint(29.996716, 49.999146)),
				geom.NewLine(geom.NewPoint(20.001724, 29.996479), geom.NewPoint(29.99978, 49.993015)),
				geom.NewLine(geom.NewPoint(29.996716, 49.999146), geom.NewPoint(29.99978, 49.993015)),
				geom.NewLine(geom.NewPoint(29.996716, 49.999146), geom.NewPoint(30.005728, 50.005157)),
				geom.NewLine(geom.NewPoint(29.99978, 49.993015), geom.NewPoint(30.006302, 49.979973)),
				geom.NewLine(geom.NewPoint(30.005728, 50.005157), geom.NewPoint(30.053736, 49.88511)),
				geom.NewLine(geom.NewPoint(30.006302, 49.979973), geom.NewPoint(30.053736, 49.88511)),
				geom.NewLine(geom.NewPoint(30.006302, 49.979973), geom.NewPoint(39.999187, 10.004262)),
				geom.NewLine(geom.NewPoint(30.053736, 49.88511), geom.NewPoint(49.9971, 9.998825)),
				geom.NewLine(geom.NewPoint(30.053736, 49.88511), geom.NewPoint(50.001823, 0.003443394)),
			},
		},
		// The first line's end moves onto the start the second and third lines share, which turns it onto x=40, one
		// float32 step from the fourth line. In a scene too small for a quadtree, pieces whose unpadded bounds do not
		// overlap were never compared, so the two used to be returned alongside each other.
		{
			"piece carried along a line one float32 step beside it",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(40, 10), geom.NewPoint(40.002, 30)),
				geom.NewLine(geom.NewPoint(40, 30), geom.NewPoint(50, 30)),
				geom.NewLine(geom.NewPoint(40, 30), geom.NewPoint(10, 45)),
				geom.NewLine(geom.NewPoint(39.999996, 15), geom.NewPoint(39.999996, 25)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(10, 45), geom.NewPoint(40, 30)),
				geom.NewLine(geom.NewPoint(39.999996, 15), geom.NewPoint(39.999996, 25)),
				geom.NewLine(geom.NewPoint(39.999996, 15), geom.NewPoint(40, 10)),
				geom.NewLine(geom.NewPoint(39.999996, 25), geom.NewPoint(40, 30)),
				geom.NewLine(geom.NewPoint(40, 30), geom.NewPoint(50, 30)),
			},
		},
		// The third line ends within the tolerance of 0.003 of the second line's start, which lies on the first line,
		// and is merged onto it. That moves the third line's end by 8e-6, less than the rounding noise of 5e-5, but
		// enough to lay it along the first line, alongside which it used to be returned.
		{
			"endpoint moved onto a line by less than the rounding noise",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(40.000004, 50.000004), geom.NewPoint(-0.005066211, 50.000004)),
				geom.NewLine(geom.NewPoint(30, 50.000004), geom.NewPoint(40.0047, 20.000002)),
				geom.NewLine(geom.NewPoint(50.000465, 50.000004), geom.NewPoint(30.000002, 49.999996)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(-0.005066211, 50.000004), geom.NewPoint(30, 50.000004)),
				geom.NewLine(geom.NewPoint(30, 50.000004), geom.NewPoint(40.000004, 50.000004)),
				geom.NewLine(geom.NewPoint(30, 50.000004), geom.NewPoint(40.0047, 20.000002)),
				geom.NewLine(geom.NewPoint(40.000004, 50.000004), geom.NewPoint(50.000465, 50.000004)),
			},
		},
		// The third line starts beside the second, within its float32 resolution, so the second is cut there. That
		// turns the second line by 2.5e-6, less than the rounding noise of 3e-5, but enough to lay its piece above
		// along x=40, one float32 step from the first line, alongside which it used to be returned.
		{
			"line cut at an endpoint beside it laid along another line",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(39.999996, 30), geom.NewPoint(39.999996, 20.001719)),
				geom.NewLine(geom.NewPoint(40.000004, 10), geom.NewPoint(40, 40.00013)),
				geom.NewLine(geom.NewPoint(40, 19.998747), geom.NewPoint(30.001436, 19.996126)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(30.001436, 19.996126), geom.NewPoint(40, 19.998747)),
				geom.NewLine(geom.NewPoint(39.999996, 20.001719), geom.NewPoint(39.999996, 30)),
				geom.NewLine(geom.NewPoint(39.999996, 20.001719), geom.NewPoint(40, 19.998747)),
				geom.NewLine(geom.NewPoint(39.999996, 30), geom.NewPoint(40, 40.00013)),
				geom.NewLine(geom.NewPoint(40, 19.998747), geom.NewPoint(40.000004, 10)),
			},
		},
		// The first line starts on the third and within the tolerance of 0.003 of the second, which are both cut there.
		// That lays the second line's piece below along the third's, from which it differs at the far end only by the
		// denormal step from (-1e-45,1e-45) to (-1e-45,-1e-45). Measured from where the pieces start, float64 cannot
		// tell either far end from the other, so neither seemed to lie inside the other piece, and both used to be
		// returned.
		{
			"pieces sharing an endpoint whose far ends differ by a denormal step",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(1e-45, 20), geom.NewPoint(29.99984, 10)),
				geom.NewLine(geom.NewPoint(0.003343453, 29.999998), geom.NewPoint(-1e-45, -1e-45)),
				geom.NewLine(geom.NewPoint(-1e-45, 1e-45), geom.NewPoint(0, 50.00059)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(-1e-45, 1e-45), geom.NewPoint(1e-45, 20)),
				geom.NewLine(geom.NewPoint(0, 50.00059), geom.NewPoint(1e-45, 20)),
				geom.NewLine(geom.NewPoint(1e-45, 20), geom.NewPoint(0.003343453, 29.999998)),
				geom.NewLine(geom.NewPoint(1e-45, 20), geom.NewPoint(29.99984, 10)),
			},
		},
		// Lines that meet nothing come back untouched, however far they lie from the center of the input.
		{
			"lines far from the center of the input",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0.1, 0.1), geom.NewPoint(0.3, 0.7)),
				geom.NewLine(geom.NewPoint(2000.3, 1000.7), geom.NewPoint(2000.9, 1000.2)),
			},
			nil,
		},
	} {
		result := visibility.BreakIntersections(tc.lines)
		if tc.want == nil {
			c.Equal(tc.lines, result, tc.name)
		} else {
			c.Equal(tc.want, normalizedLines(result), tc.name)
		}
	}
}

func TestBreakIntersectionsSplitsCollinearOverlaps(t *testing.T) {
	c := check.New(t)

	// Each line is split wherever another line in its overlap starts or ends, and each shared portion appears once.
	for _, tc := range []struct {
		name  string
		lines []geom.Line
		want  []geom.Line
	}{
		{
			"partial overlap",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(10, 0)),
				geom.NewLine(geom.NewPoint(5, 0), geom.NewPoint(15, 0)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(5, 0)),
				geom.NewLine(geom.NewPoint(5, 0), geom.NewPoint(10, 0)),
				geom.NewLine(geom.NewPoint(10, 0), geom.NewPoint(15, 0)),
			},
		},
		{
			"full containment",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(10, 0)),
				geom.NewLine(geom.NewPoint(2, 0), geom.NewPoint(8, 0)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(2, 0)),
				geom.NewLine(geom.NewPoint(2, 0), geom.NewPoint(8, 0)),
				geom.NewLine(geom.NewPoint(8, 0), geom.NewPoint(10, 0)),
			},
		},
		{
			"diagonal overlap",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(10, 10)),
				geom.NewLine(geom.NewPoint(5, 5), geom.NewPoint(20, 20)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(5, 5)),
				geom.NewLine(geom.NewPoint(5, 5), geom.NewPoint(10, 10)),
				geom.NewLine(geom.NewPoint(10, 10), geom.NewPoint(20, 20)),
			},
		},
		// An overlap boundary within the tolerance of one line's endpoint must merge with that endpoint for both lines,
		// not be dropped for one and kept for the other, which used to leave two pieces overlapping by half the scene.
		// This all-collinear input has a bounding box with no finer dimension, so its tolerance is the noise floor
		// derived from the 100-unit span, 1e-4, and the offset sits just inside it.
		{
			"overlap boundary within the tolerance of an endpoint",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(100, 0)),
				geom.NewLine(geom.NewPoint(0.00005, 0), geom.NewPoint(50, 0)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(50, 0)),
				geom.NewLine(geom.NewPoint(50, 0), geom.NewPoint(100, 0)),
			},
		},
		// Cut points come verbatim from the endpoints of the lines in an overlap, not from interpolation along
		// whichever line happened to be examined first, so reversed input cannot produce a one-ULP-different duplicate
		// of the shared portion.
		{
			"reversed enclosing line",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(3, 0), geom.NewPoint(4, 0)),
				geom.NewLine(geom.NewPoint(9, 0), geom.NewPoint(0, 0)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(3, 0)),
				geom.NewLine(geom.NewPoint(3, 0), geom.NewPoint(4, 0)),
				geom.NewLine(geom.NewPoint(4, 0), geom.NewPoint(9, 0)),
			},
		},
		{
			"chain of three",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(10, 0)),
				geom.NewLine(geom.NewPoint(5, 0), geom.NewPoint(15, 0)),
				geom.NewLine(geom.NewPoint(12, 0), geom.NewPoint(20, 0)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(5, 0)),
				geom.NewLine(geom.NewPoint(5, 0), geom.NewPoint(10, 0)),
				geom.NewLine(geom.NewPoint(10, 0), geom.NewPoint(12, 0)),
				geom.NewLine(geom.NewPoint(12, 0), geom.NewPoint(15, 0)),
				geom.NewLine(geom.NewPoint(15, 0), geom.NewPoint(20, 0)),
			},
		},
		// Points (t,t) lie exactly on y=x, but the cross products of the collinearity tests are inexact, and fused
		// multiply-subtract on arm64 used to turn their zero results into rounding noise that left these overlaps
		// uncut.
		{
			"non-integer diagonal overlap",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(20, 20)),
				geom.NewLine(geom.NewPoint(5.848, 5.848), geom.NewPoint(20, 20)),
				geom.NewLine(geom.NewPoint(5, 5), geom.NewPoint(9, 9)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(5, 5)),
				geom.NewLine(geom.NewPoint(5, 5), geom.NewPoint(5.848, 5.848)),
				geom.NewLine(geom.NewPoint(5.848, 5.848), geom.NewPoint(9, 9)),
				geom.NewLine(geom.NewPoint(9, 9), geom.NewPoint(20, 20)),
			},
		},
		// The overlap lies at x=12000, where padding Line.Bounds() by a fixed epsilon below the float32 ULP gave the
		// vertical lines a zero-thickness bounds the quadtree never matched.
		{
			"vertical overlap far from the batch center",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(12000, 3000), geom.NewPoint(12000, 0)),
				geom.NewLine(geom.NewPoint(12000, 3000), geom.NewPoint(12000, 2000)),
				geom.NewLine(geom.NewPoint(-12000, 0), geom.NewPoint(-12000, 10)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(-12000, 0), geom.NewPoint(-12000, 10)),
				geom.NewLine(geom.NewPoint(12000, 0), geom.NewPoint(12000, 2000)),
				geom.NewLine(geom.NewPoint(12000, 2000), geom.NewPoint(12000, 3000)),
			},
		},
		// The squared length of the longer line overflows a float32, which used to collapse every cut point onto one
		// and drop both lines.
		{
			"overlap too long to square in a float32",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(-1e20, 0), geom.NewPoint(1e20, 0)),
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(5e19, 0)),
			},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(-1e20, 0), geom.NewPoint(0, 0)),
				geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(5e19, 0)),
				geom.NewLine(geom.NewPoint(5e19, 0), geom.NewPoint(1e20, 0)),
			},
		},
	} {
		c.Equal(tc.want, normalizedLines(visibility.BreakIntersections(tc.lines)), tc.name)
	}
}

func TestBreakIntersectionsResultsNeverIntersect(t *testing.T) {
	c := check.New(t)

	// Random scenes checked against the documented postcondition itself: no two result lines intersect anywhere but at
	// their endpoints, and no two overlap.
	for _, gen := range []struct {
		lines func(rng *rand.Rand) []geom.Line
		name  string
		seed  uint64
	}{
		// A small integer grid, dense enough in collinear overlaps and shared endpoints to exercise the overlap
		// grouping hard.
		{
			name: "integer grid",
			seed: 1,
			lines: func(rng *rand.Rand) []geom.Line {
				lines := make([]geom.Line, 2+rng.IntN(4))
				for i := range lines {
					lines[i] = geom.NewLine(
						geom.NewPoint(float32(rng.IntN(21)), float32(rng.IntN(5))),
						geom.NewPoint(float32(rng.IntN(21)), float32(rng.IntN(5))),
					)
				}
				return lines
			},
		},
		// Points (t,t) lie exactly on y=x for any float32 t, but the products in the collinearity tests are inexact,
		// which is precisely where fused multiply-subtract used to defeat the exact-zero comparisons. An integer grid
		// never leaves the exactly-representable region, so it cannot catch that. A few unconstrained lines are mixed
		// in to exercise the single-crossing paths at the same time.
		{
			name: "non-integer points on y=x",
			seed: 2,
			lines: func(rng *rand.Rand) []geom.Line {
				lines := make([]geom.Line, 0, 6)
				for range 2 + rng.IntN(3) {
					t1 := rng.Float32() * 20
					t2 := rng.Float32() * 20
					lines = append(lines, geom.NewLine(geom.NewPoint(t1, t1), geom.NewPoint(t2, t2)))
				}
				for range 1 + rng.IntN(2) {
					lines = append(lines, geom.NewLine(
						geom.NewPoint(rng.Float32()*20, rng.Float32()*5),
						geom.NewPoint(rng.Float32()*20, rng.Float32()*5),
					))
				}
				return lines
			},
		},
	} {
		rng := rand.New(rand.NewPCG(gen.seed, 5150)) //nolint:gosec // Yes, it is ok to use a weak prng here
		for scene := range 2500 {
			lines := gen.lines(rng)
			result := visibility.BreakIntersections(lines)
			for a := range result {
				for b := a + 1; b < len(result); b++ {
					c.False(segmentsViolateNonIntersection(result[a], result[b], 0.01),
						"%s scene %d: %v and %v intersect: input=%v result=%v", gen.name, scene, result[a], result[b],
						lines, result)
				}
			}
		}
	}
}

// segmentsViolateNonIntersection reports whether the two segments either properly cross -- each having its endpoints
// strictly on opposite sides of the other's line, by more than tol -- or lie on a common line and overlap by more
// than tol. Touching at endpoints is fine. The predicates are evaluated in float64, since a naive segment
// intersection is itself unreliable for the nearly collinear fragments splitting produces.
func segmentsViolateNonIntersection(a, b geom.Line, tol float64) bool {
	d1 := signedLineDistance(b, a.Start)
	d2 := signedLineDistance(b, a.End)
	d3 := signedLineDistance(a, b.Start)
	d4 := signedLineDistance(a, b.End)
	straddles := func(p, q float64) bool { return (p > tol && q < -tol) || (p < -tol && q > tol) }
	if straddles(d1, d2) && straddles(d3, d4) {
		return true
	}
	if math.Abs(d1) > tol || math.Abs(d2) > tol || math.Abs(d3) > tol || math.Abs(d4) > tol {
		return false
	}
	// Only near-parallel segments can genuinely lie along a common line: short fragments fanning out of a cluster of
	// nearly concurrent crossings pass within tol of each other's lines while heading in clearly different
	// directions, and that is legitimate.
	dx := float64(a.End.X) - float64(a.Start.X)
	dy := float64(a.End.Y) - float64(a.Start.Y)
	bdx := float64(b.End.X) - float64(b.Start.X)
	bdy := float64(b.End.Y) - float64(b.Start.Y)
	if math.Abs(dx*bdy-dy*bdx) > 0.1*math.Hypot(dx, dy)*math.Hypot(bdx, bdy) {
		return false
	}
	// Collinear to within tol: the projections of the two segments onto a's direction must not overlap by more than
	// tol.
	length := math.Hypot(dx, dy)
	dx /= length
	dy /= length
	t1 := (float64(b.Start.X)-float64(a.Start.X))*dx + (float64(b.Start.Y)-float64(a.Start.Y))*dy
	t2 := (float64(b.End.X)-float64(a.Start.X))*dx + (float64(b.End.Y)-float64(a.Start.Y))*dy
	return math.Min(length, math.Max(t1, t2))-math.Max(0, math.Min(t1, t2)) > tol
}

// signedLineDistance returns the signed distance from p to the infinite line through l, evaluated in float64.
func signedLineDistance(l geom.Line, p geom.Point) float64 {
	dx := float64(l.End.X) - float64(l.Start.X)
	dy := float64(l.End.Y) - float64(l.Start.Y)
	return (dx*(float64(p.Y)-float64(l.Start.Y)) - dy*(float64(p.X)-float64(l.Start.X))) / math.Hypot(dx, dy)
}

func TestPolygonFromRequiresViewPointInBounds(t *testing.T) {
	c := check.New(t)

	// Point.In treats the bounds as half-open, so the top and left edges are inside and the bottom and right are not.
	v := visibility.New(geom.NewRect(0, 0, 100, 100), []geom.Line{
		geom.NewLine(geom.NewPoint(10, 10), geom.NewPoint(90, 10)),
	})
	nan := float32(math.NaN())
	for _, tc := range []struct {
		viewPt geom.Point
		inside bool
	}{
		{geom.NewPoint(0, 0), true},
		{geom.NewPoint(50, 0), true},
		{geom.NewPoint(100, 100), false},
		{geom.NewPoint(-10, -10), false},
		{geom.NewPoint(110, 110), false},
		{geom.NewPoint(50, 110), false},
		{geom.NewPoint(nan, nan), false},
	} {
		c.Equal(tc.inside, v.PolygonFrom(tc.viewPt) != nil, "view point %v", tc.viewPt)
	}
}

func TestPolygonFromWithNoObstructions(t *testing.T) {
	c := check.New(t)

	// With nothing in the way, the polygon is exactly the four corners of the bounds.
	for _, tc := range []struct {
		name     string
		bounds   geom.Rect
		viewPt   geom.Point
		wantArea float64
	}{
		{"no obstructions", geom.NewRect(0, 0, 100, 100), geom.NewPoint(50, 50), 10000},
		// The corner angles cover all four quadrants, including the pair that straddles the ±180° discontinuity the
		// sweep starts from.
		{"origin-centered bounds", geom.NewRect(-10, -10, 20, 20), geom.NewPoint(0, 0), 400},
		// The comparison tolerance must track the short dimension of an elongated bounds. Derived from the long one, it
		// swallows the short dimension entirely and the sweep returns a bogus three-vertex polygon.
		{"wide bounds", geom.NewRect(0, 0, 1000, 0.05), geom.NewPoint(500, 0.025), 50},
		{"tall bounds", geom.NewRect(0, 0, 0.05, 1000), geom.NewPoint(0.025, 500), 50},
	} {
		checkPolygon(c, visibility.New(tc.bounds, nil).PolygonFrom(tc.viewPt), 4, tc.wantArea, tc.name)
	}
}

func TestPolygonFromIgnoresDegenerateObstructions(t *testing.T) {
	c := check.New(t)

	// A NaN or infinite coordinate has no meaningful angle or distance, so such a line is ignored rather than left to
	// corrupt the ordering of everything it is compared against. A zero-length line has no extent to block anything.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	for _, obstruction := range []geom.Line{
		geom.NewLine(geom.NewPoint(nan, nan), geom.NewPoint(50, 50)),
		geom.NewLine(geom.NewPoint(50, nan), geom.NewPoint(50, 50)),
		geom.NewLine(geom.NewPoint(inf, 20), geom.NewPoint(50, 20)),
		geom.NewLine(geom.NewPoint(-inf, 20), geom.NewPoint(50, 20)),
		geom.NewLine(geom.NewPoint(50, 20), geom.NewPoint(50, 20)),
	} {
		v := visibility.New(geom.NewRect(0, 0, 100, 100), []geom.Line{obstruction})
		checkPolygon(c, v.PolygonFrom(geom.NewPoint(25, 25)), 4, 10000, fmt.Sprint(obstruction))
	}
}

func TestPolygonFromComputesVisiblePolygon(t *testing.T) {
	c := check.New(t)

	bounds := geom.NewRect(0, 0, 100, 100)
	for _, tc := range []struct {
		name         string
		obstructions []geom.Line
		bounds       geom.Rect
		viewPt       geom.Point
		wantVertices int
		wantArea     float64
	}{
		{
			"wall across the middle",
			[]geom.Line{geom.NewLine(geom.NewPoint(0, 50), geom.NewPoint(100, 50))},
			bounds,
			geom.NewPoint(50, 25),
			4,
			5000,
		},
		// A zero-thickness wall through or touching the eye occludes only a measure-zero set of rays, so the whole
		// bounds stays visible.
		{
			"view point on a wall endpoint",
			[]geom.Line{geom.NewLine(geom.NewPoint(0, 50), geom.NewPoint(100, 50))},
			bounds,
			geom.NewPoint(0, 50),
			4,
			10000,
		},
		{
			"view point on a wall",
			[]geom.Line{geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(100, 100))},
			bounds,
			geom.NewPoint(50, 50),
			4,
			10000,
		},
		{
			"wall along a bounds edge",
			[]geom.Line{geom.NewLine(geom.NewPoint(20, 0), geom.NewPoint(80, 0))},
			bounds,
			geom.NewPoint(50, 50),
			6,
			10000,
		},
		// The rays grazing the wall's ends reach the bottom corners of the bounds exactly, so the shadow is the
		// quadrilateral (10,10)-(90,10)-(100,0)-(0,0), whose area is 900.
		{
			"wall at y=10",
			[]geom.Line{geom.NewLine(geom.NewPoint(10, 10), geom.NewPoint(90, 10))},
			bounds,
			geom.NewPoint(50, 50),
			6,
			10000 - 900,
		},
		// Each wall casts a shadow of area 21 onto the edge beyond it.
		{
			"between two walls",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(3, 3), geom.NewPoint(7, 3)),
				geom.NewLine(geom.NewPoint(3, 7), geom.NewPoint(7, 7)),
			},
			geom.NewRect(0, 0, 10, 10),
			geom.NewPoint(5, 5),
			8,
			100 - 21 - 21,
		},
		{
			"obstructions outside the bounds",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(-10, -10), geom.NewPoint(0, 0)),
				geom.NewLine(geom.NewPoint(100, 100), geom.NewPoint(110, 110)),
			},
			geom.NewRect(10, 10, 80, 80),
			geom.NewPoint(50, 50),
			4,
			6400,
		},
		// The walls box the view point into the 50x50 upper-left quadrant. Their parts outside the bounds must be
		// discarded rather than merely clipped at their crossing, or the sweep casts rays out to their far endpoints.
		{
			"obstructions crossing the bounds",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(-10, 50), geom.NewPoint(50, 50)),
				geom.NewLine(geom.NewPoint(50, -10), geom.NewPoint(50, 110)),
			},
			bounds,
			geom.NewPoint(25, 25),
			4,
			2500,
		},
		// A wall one hundredth of the bounds tall still casts its shadow: the rays grazing its ends reach (100,50) and
		// (100,53), so the shadow is (50,50)-(50,51)-(100,53)-(100,50), whose area is 100.
		{
			"small obstruction",
			[]geom.Line{geom.NewLine(geom.NewPoint(50, 50), geom.NewPoint(50, 51))},
			bounds,
			geom.NewPoint(25, 50),
			8,
			10000 - 100,
		},
		// The eye is level, to within the tolerance, with the point where the wall meets the right edge. The sweep
		// starts along the +X ray from the eye, where the two lines tie, and ordering them by their order beyond that
		// point put the edge in front, losing the vertex (100,50) and the wedge beyond it. The shadow is the
		// quadrilateral (80,10)-(78.7378,0)-(100,0)-(100,50).
		{
			"wall meeting the right edge level with the view point",
			[]geom.Line{geom.NewLine(geom.NewPoint(100, 50), geom.NewPoint(80, 10))},
			bounds,
			geom.NewPoint(85.04833, 49.99675),
			6,
			10000 - 606.311,
		},
		// As above, with a hidden second wall meeting the right edge just below the eye's level, so that every ray
		// passing between the two junctions comes within the tolerance of the first. The seeded lines also have to be
		// ordered by their exact distances along such a ray rather than by tolerance-sized buckets.
		{
			"walls meeting the right edge either side of the view point's level",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(100, 50), geom.NewPoint(80, 10)),
				geom.NewLine(geom.NewPoint(100, 49.98), geom.NewPoint(95, 29.98)),
			},
			bounds,
			geom.NewPoint(85.0037, 49.99),
			6,
			10000 - 606.256,
		},
		// The hidden second wall meets the right edge just short of the first, as seen from the view point, so along
		// the ray to that junction the first wall and the edge cross within the tolerance of each other. The first wall
		// is the nearer up to its own junction, but they used to be ordered as they are beyond it, losing the vertex
		// (100,50) and the wedge (80,10)-(100,50)-(100,100) beyond it. The shadow is the quadrilateral
		// (80,10)-(76.7722,0)-(100,0)-(100,50).
		{
			"wall meeting the right edge just beyond another wall's junction with it",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(100, 50), geom.NewPoint(80, 10)),
				geom.NewLine(geom.NewPoint(100, 49.995), geom.NewPoint(95, 29.995)),
			},
			bounds,
			geom.NewPoint(92.975136, 50.19799),
			6,
			10000 - 616.139,
		},
		// The wall from (80.1453,19.485012) is hidden behind the two vertical walls, whose ends lie within the sweep's
		// angular tolerance of each other as seen from the view point. It was ordered against the ray to the other
		// wall's end instead of its own, landing in front of the wall hiding it. The shadow is bounded by the rays
		// through (80.1453,23.875984) and (80.12864,12.871094), which reach the right edge at heights 21.2385 and
		// 6.7141.
		{
			"wall hidden behind a corner within the angular tolerance of another wall's end",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(80.1453, 23.875984), geom.NewPoint(80.1453, 19.485012)),
				geom.NewLine(geom.NewPoint(96.40369, 19.485012), geom.NewPoint(80.1453, 19.485012)),
				geom.NewLine(geom.NewPoint(80.12864, 19.485012), geom.NewPoint(80.12864, 12.871094)),
			},
			bounds,
			geom.NewPoint(17.94386, 32.138687),
			10,
			10000 - 253.6,
		},
		// The second and third walls run from the junction at (99.99659,79.97016), where the first wall ends and the
		// fourth starts, out past the right edge, so as seen from the view point both ends of each lie within the
		// sweep's angular tolerance of the junction, and each enters and leaves in the junction's batch. Removing the
		// third reordered what was left along the ray to the batch's first endpoint, where the third is clipped by the
		// edge. The first wall does not reach that ray, and the edge went in front of it there, so the fourth wall,
		// hidden behind the first, went in front of both, adding its far end (90.002594,29.996248) to the polygon. What
		// is visible is the strip between the first wall and the right edge, closed by the third wall, whose area is
		// 400.0375. The polygon leaves out the point where the ray through the first wall's start meets the bottom
		// edge, which lies within the tolerance of that start, and with it 0.0048 of that area.
		{
			"wall hidden behind a junction whose batch also holds both ends of other walls",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(89.99886, 0.0009613037), geom.NewPoint(99.99659, 79.97016)),
				geom.NewLine(geom.NewPoint(99.99659, 79.97016), geom.NewPoint(100.000786, 80.00371)),
				geom.NewLine(geom.NewPoint(100.00272, 80.000824), geom.NewPoint(99.99659, 79.97016)),
				geom.NewLine(geom.NewPoint(99.99659, 79.97016), geom.NewPoint(90.002594, 29.996248)),
			},
			bounds,
			geom.NewPoint(95.62369, 14.061575),
			4,
			400.0327,
		},
		// The third wall runs from the junction at (99.98027,16.639149), where the first wall starts and the second
		// ends, past the view point, which lies 0.058 from it, so it is seen almost edge-on. Both ends of the second
		// wall share the junction's batch, and the ray to its far end, which the sweep reaches just before the
		// junction, crosses the third wall's line a whole tolerance bucket beyond the first wall. Removing the second
		// wall reordered what was left along that ray, putting the first wall, hidden behind the third, in front. What
		// is visible is bounded by the second and third walls, the ray grazing the third wall's far end, which reaches
		// the left edge at height 0.458, and the bounds.
		{
			"wall hidden behind a wall the view point nearly touches, at a junction with a wall in a single batch",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(99.98027, 16.639149), geom.NewPoint(80.503815, 34.90251)),
				geom.NewLine(geom.NewPoint(100, 16.642365), geom.NewPoint(99.98027, 16.639149)),
				geom.NewLine(geom.NewPoint(99.98027, 16.639149), geom.NewPoint(31.699223, 5.511846)),
			},
			bounds,
			geom.NewPoint(48.46281, 8.184491),
			6,
			851.194,
		},
		// The view point lies 0.00007 off the diagonal through the first wall and the far end of the third, which the
		// second wall hides, so all three of those endpoints share a batch. Inserted along the ray to its own end, the
		// first wall went in front of the second, and along the ray to the third wall's end it counts as missed, being
		// nearly parallel to it, so the third wall was sifted past it to the front without being compared against the
		// second. The second wall's shadow is (70,90)-(80,80)-(100,96.56221)-(100,100)-(78.281075,100), whose area is
		// 342.9725.
		{
			"wall hidden behind another, sharing a batch with a wall seen edge-on",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(60, 70), geom.NewPoint(70, 80)),
				geom.NewLine(geom.NewPoint(70, 90), geom.NewPoint(80, 80)),
				geom.NewLine(geom.NewPoint(70, 90), geom.NewPoint(80, 90)),
			},
			bounds,
			geom.NewPoint(21.823597, 31.823496),
			8,
			10000 - 342.9725,
		},
		// As above, with the walls shifted by up to 0.002, which puts the first wall's ends in batches of their own.
		// The first wall goes in front of the second at its far end, which shares a batch with the third wall's far
		// end, and its vertex used to be taken on the ray to that end instead, which meets only the first wall's
		// extension, at (100,100) once clamped to the bounds. That gave an area of 9581.96.
		{
			"wall seen edge-on going in front at an endpoint other than the first of its batch",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(60.000107, 69.99939), geom.NewPoint(69.99944, 80.00094)),
				geom.NewLine(geom.NewPoint(70.00088, 89.99981), geom.NewPoint(80.000534, 79.99946)),
				geom.NewLine(geom.NewPoint(70.00088, 89.99981), geom.NewPoint(79.99955, 89.99928)),
			},
			bounds,
			geom.NewPoint(21.918625, 31.901314),
			11,
			9656.9738,
		},
		// The view point lies 0.09 from the line through the first wall, so the second wall, which continues it, and
		// the first wall's far end share a batch. The first wall goes in front of the right edge at its far end, the
		// second wall's start, but its vertex used to be taken on the ray to the second wall's end instead, which meets
		// only the first wall's extension, at (100,51.06041), and the second wall, entering and leaving within the
		// batch, had no vertex at all. That gave an area of 6084.53.
		{
			"walls seen edge-on going in front at endpoints other than the first of their batch",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(3.2194214, 70), geom.NewPoint(99.57198, 51.49402)),
				geom.NewLine(geom.NewPoint(99.57198, 51.49402), geom.NewPoint(99.60108, 51.485928)),
			},
			bounds,
			geom.NewPoint(20.204208, 66.646164),
			7,
			6101.5345,
		},
		// The first wall lies along the ray from the view point through the second wall's start, so both of its ends
		// share that start's batch. Seen exactly edge-on, it hides nothing and adds no vertex. The shadow is the second
		// wall's, (30,50)-(100,50)-(100,100)-(43.333332,100)-(30,80), whose area is 3366.667.
		{
			"wall seen exactly edge-on adding no vertex",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(20, 50), geom.NewPoint(30, 50)),
				geom.NewLine(geom.NewPoint(30, 50), geom.NewPoint(30, 80)),
			},
			bounds,
			geom.NewPoint(10, 50),
			7,
			10000 - 3366.667,
		},
		// The second wall points from the first wall's end at the view point, to within the float32 rounding of
		// 46.666668, so it is seen edge-on and adds no vertex either. The shadow is the first wall's,
		// (20,90)-(10,100)-(0,100)-(0,33.333336)-(20,46.666668), whose area is 1150.
		{
			"wall seen edge-on to within rounding adding no vertex",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(20, 46.666668), geom.NewPoint(20, 90)),
				geom.NewLine(geom.NewPoint(20, 46.666668), geom.NewPoint(40, 60)),
			},
			bounds,
			geom.NewPoint(46, 64),
			7,
			10000 - 1150,
		},
		// The second wall is shorter than the tolerance of 0.01, but it closes the gap between the other two, which the
		// view point sits 0.19 above. It used to be dropped, letting the view point see through the gap, for an area of
		// 3115.06.
		{
			"wall shorter than the tolerance closing a gap",
			[]geom.Line{
				geom.NewLine(geom.NewPoint(80.00439, 69.99625), geom.NewPoint(90.003876, 69.9967)),
				geom.NewLine(geom.NewPoint(80.000084, 70.00192), geom.NewPoint(80.00439, 69.99625)),
				geom.NewLine(geom.NewPoint(80.000084, 70.00192), geom.NewPoint(9.999478, 69.99616)),
			},
			bounds,
			geom.NewPoint(80.25333, 70.18555),
			7,
			3001.248,
		},
		// The wall leaves the bounds through the right edge 0.006 from its start, which lies inside them, 0.139 from
		// the view point, itself 0.004 from that edge. Moving the start onto the edge used to leave the whole wall
		// outside the bounds, where it was dropped, for an area of 10000. The shadow is
		// (99.99402,10.005692)-(100,10.005272)-(100,100)-(98.632625,100), whose area is 61.797. The polygon leaves out
		// the wall's start, which lies within the tolerance of where the wall leaves the bounds, and with it 0.27 of
		// that area.
		{
			"wall reaching less than the tolerance into the bounds beside the view point",
			[]geom.Line{geom.NewLine(geom.NewPoint(99.99402, 10.005692), geom.NewPoint(100.004944, 10.004925))},
			bounds,
			geom.NewPoint(99.99612, 9.866999),
			5,
			9938.4726,
		},
		// The wall ends on the edge along x=50 and leaves the bounds through the one along x=-50. Its crossing with the
		// edge it ends on comes back one float32 step from its end, which must not be taken for the wall leaving the
		// bounds there. Its shadow is (-50,18.181818)-(50,0)-(50,50)-(-50,50), whose area is 4090.909.
		{
			"wall from one bounds edge out through another",
			[]geom.Line{geom.NewLine(geom.NewPoint(-60, 20), geom.NewPoint(50, 1e-9))},
			geom.NewRect(-50, -50, 100, 100),
			geom.NewPoint(0, -20),
			4,
			10000 - 4090.909,
		},
	} {
		result := visibility.New(tc.bounds, tc.obstructions).PolygonFrom(tc.viewPt)
		checkPolygon(c, result, tc.wantVertices, tc.wantArea, tc.name)
	}
}

func TestPolygonFromWithViewPointOnObstruction(t *testing.T) {
	c := check.New(t)

	// A zero-thickness wall through the eye occludes only the measure-zero set of rays along its own line, so every
	// rotation of it must leave the entire bounds visible; anything else breaks rotational symmetry.
	bounds := geom.NewRect(0, 0, 100, 100)
	viewPt := geom.NewPoint(50, 50)
	for i := range 24 {
		theta := float64(i) * 15 * math.Pi / 180
		dir := geom.NewPoint(float32(20*math.Cos(theta)), float32(20*math.Sin(theta)))
		wall := geom.NewLine(viewPt.Sub(dir), viewPt.Add(dir))
		polygon := visibility.New(bounds, []geom.Line{wall}).PolygonFrom(viewPt)
		checkPolygon(c, polygon, 4, 10000, fmt.Sprintf("wall rotated %d degrees", i*15))
	}

	// The same holds when the eye sits partway along a chord rather than at the wall's center.
	v := visibility.New(bounds, []geom.Line{geom.NewLine(geom.NewPoint(10, 80), geom.NewPoint(90, 20))})
	checkPolygon(c, v.PolygonFrom(geom.NewPoint(50, 50)), 4, 10000, "view point on a chord")

	// And when the wall merely touches the eye with one endpoint.
	v = visibility.New(bounds, []geom.Line{geom.NewLine(viewPt, geom.NewPoint(90, 90))})
	checkPolygon(c, v.PolygonFrom(viewPt), 4, 10000, "wall endpoint at the view point")
}

func TestPolygonFromWithObstructionNearBoundsCorner(t *testing.T) {
	c := check.New(t)

	// A wall endpoint that subtends a small fraction of a degree from a bounds corner is a distinct event from the
	// corner itself. The old fixed 0.01-degree batching tolerance merged the two, silently deleting the wall's shadow
	// (or, mirrored, leaking area through the gap), so the expected area is computed independently here.
	viewPt := geom.NewPoint(50, 50)
	const offDeg = 0.008 // Degrees off the exact eye-to-corner ray, well inside the old fixed tolerance.
	theta := (225 + offDeg) * math.Pi / 180
	e := geom.NewPoint(float32(50+63.64*math.Cos(theta)), float32(50+63.64*math.Sin(theta)))
	w := geom.NewPoint(90, 5)
	v := visibility.New(geom.NewRect(0, 0, 100, 100), []geom.Line{geom.NewLine(e, w)})
	polygon := v.PolygonFrom(viewPt)
	c.True(len(polygon) >= 5, "%v", polygon)
	// The wall's shadow is the quadrilateral between the wall and the bottom edge, bounded by the extensions of the
	// rays through its endpoints, both of which land on the bottom edge for this geometry.
	extend := func(pt geom.Point) (x, y float64) {
		t := 50 / (50 - float64(pt.Y))
		return 50 + t*(float64(pt.X)-50), 0
	}
	h1x, h1y := extend(e)
	h2x, h2y := extend(w)
	shadow := [][2]float64{{float64(e.X), float64(e.Y)}, {float64(w.X), float64(w.Y)}, {h2x, h2y}, {h1x, h1y}}
	var area float64
	for i := range shadow {
		j := (i + 1) % len(shadow)
		area += shadow[i][0]*shadow[j][1] - shadow[j][0]*shadow[i][1]
	}
	want := 10000 - math.Abs(area)/2
	got := polygonArea(polygon)
	c.True(math.Abs(got-want) < 2, "area %v, want %v (polygon %v)", got, want, polygon)
}

// sightlineVisible reports whether p is visible from viewPt given the obstructions, along with whether the sample is
// far enough from every geometric boundary -- walls and their silhouette-casting endpoints -- for the answer to be
// trustworthy at the tolerance the sweep works to.
func sightlineVisible(viewPt, p geom.Point, obstructions []geom.Line, guard float32) (visible, ok bool) {
	for _, o := range obstructions {
		if geom.PointSegmentDistance(o.Start, o.End, p) <= guard ||
			geom.PointSegmentDistance(viewPt, p, o.Start) <= guard ||
			geom.PointSegmentDistance(viewPt, p, o.End) <= guard {
			return false, false
		}
	}
	for _, o := range obstructions {
		if len(geom.LineIntersection(viewPt, p, o.Start, o.End)) != 0 {
			return false, true
		}
	}
	return true, true
}

// pointInPolygon reports whether p lies inside the polygon, via the even-odd rule evaluated in float64.
func pointInPolygon(polygon []geom.Point, p geom.Point) bool {
	px, py := float64(p.X), float64(p.Y)
	in := false
	j := len(polygon) - 1
	for i := range polygon {
		xi, yi := float64(polygon[i].X), float64(polygon[i].Y)
		xj, yj := float64(polygon[j].X), float64(polygon[j].Y)
		if (yi > py) != (yj > py) && px < (xj-xi)*(py-yi)/(yj-yi)+xi {
			in = !in
		}
		j = i
	}
	return in
}

// nearPolygonBoundary reports whether p lies within guard of any edge of the polygon, including the implicit closing
// edge.
func nearPolygonBoundary(polygon []geom.Point, p geom.Point, guard float32) bool {
	j := len(polygon) - 1
	for i := range polygon {
		if geom.PointSegmentDistance(polygon[j], polygon[i], p) <= guard {
			return true
		}
		j = i
	}
	return false
}

func TestPolygonFromHoldsItsInvariants(t *testing.T) {
	c := check.New(t)

	// Randomized scenes, checked against the properties that must hold for every one of them: the polygon's vertices
	// are finite and inside the bounds, it never encloses more than the bounds do, and sampled interior points agree
	// with an independent line-of-sight computation, which is what catches an under-reported polygon that the area
	// bound and clamped vertices cannot. Obstructions are allowed to run past the edges, which is what makes the
	// viewport clipping part of what is under test, and they are piped through BreakIntersections because New
	// documents that its obstructions must not intersect each other.
	rng := rand.New(rand.NewPCG(1967, 5150)) //nolint:gosec // Yes, it is ok to use a weak prng here
	for i := range 20000 {
		x := float32(rng.IntN(200) - 100)
		y := float32(rng.IntN(200) - 100)
		width := float32(1 + rng.IntN(200))
		height := float32(1 + rng.IntN(200))
		bounds := geom.NewRect(x, y, width, height)
		raw := make([]geom.Line, rng.IntN(5))
		point := func() geom.Point {
			return geom.NewPoint(x+rng.Float32()*width*1.4-width*0.2, y+rng.Float32()*height*1.4-height*0.2)
		}
		for j := range raw {
			raw[j] = geom.NewLine(point(), point())
		}
		obstructions := visibility.BreakIntersections(raw)
		viewPt := geom.NewPoint(x+rng.Float32()*width, y+rng.Float32()*height)
		polygon := visibility.New(bounds, obstructions).PolygonFrom(viewPt)
		// The failure text is only built when something is actually wrong, so that describing 20000 healthy scenes
		// does not cost more than generating them.
		problem := ""
		switch {
		case len(polygon) == 0:
			problem = "no polygon at all"
		case polygonArea(polygon) > float64(width)*float64(height)+0.01:
			problem = fmt.Sprintf("area %v exceeds the bounds", polygonArea(polygon))
		default:
			for _, pt := range polygon {
				switch {
				case math.IsNaN(float64(pt.X)) || math.IsNaN(float64(pt.Y)) ||
					math.IsInf(float64(pt.X), 0) || math.IsInf(float64(pt.Y), 0):
					problem = fmt.Sprintf("non-finite vertex %v", pt)
				case pt.X < bounds.X || pt.X > bounds.Right() || pt.Y < bounds.Y || pt.Y > bounds.Bottom():
					problem = fmt.Sprintf("vertex %v lies outside the bounds", pt)
				}
				if problem != "" {
					break
				}
			}
		}
		c.Equal("", problem, "scene %d: bounds=%v viewPt=%v obstructions=%v polygon=%v", i, bounds, viewPt,
			obstructions, polygon)
		if len(polygon) < 3 {
			continue
		}
		// Cross-check sampled points against the independent line-of-sight computation, skipping samples that sit too
		// close to a wall, a silhouette edge, the polygon boundary, or a corner-grazing ray for a tolerance-based
		// sweep to classify them dependably. The guard scales with the smaller dimension so that elongated scenes are
		// still cross-checked rather than skipped wholesale.
		guard := max(min(width, height)*0.01, max(width, height)*0.001)
		if width <= 2*guard || height <= 2*guard {
			continue
		}
		// The view point only has to be clear of the sweep's own drop tolerance -- a wall within epsilon of the eye
		// is deliberately treated as not blocking anything -- rather than of the much larger sampling guard. Keeping
		// the eye guard near the actual drop threshold (the formula mirrors the sweep's epsilon derivation) is what
		// lets these scenes exercise eyes sitting close to walls and to the lines through them, where shared-point
		// event ordering is at its most delicate.
		eyeGuard := 4 * max(min(width, height)*1e-4, max(width, height)*1e-6, 1e-6)
		eyeClear := true
		for _, o := range obstructions {
			if geom.PointSegmentDistance(o.Start, o.End, viewPt) <= eyeGuard {
				eyeClear = false
				break
			}
		}
		if !eyeClear {
			continue
		}
		corners := [4]geom.Point{bounds.Point, bounds.TopRight(), bounds.BottomRight(), bounds.BottomLeft()}
		for range 12 {
			p := geom.NewPoint(x+guard+rng.Float32()*(width-2*guard), y+guard+rng.Float32()*(height-2*guard))
			visible, ok := sightlineVisible(viewPt, p, obstructions, guard)
			if !ok || nearPolygonBoundary(polygon, p, guard) {
				continue
			}
			grazesCorner := false
			for _, corner := range corners {
				if geom.PointSegmentDistance(viewPt, p, corner) <= guard {
					grazesCorner = true
					break
				}
			}
			if grazesCorner {
				continue
			}
			c.Equal(visible, pointInPolygon(polygon, p),
				"scene %d: sight line to %v disagrees with the polygon: bounds=%v viewPt=%v obstructions=%v polygon=%v",
				i, p, bounds, viewPt, obstructions, polygon)
		}
	}
}

func TestPolygonFromIsConcurrencySafe(t *testing.T) {
	c := check.New(t)

	// A Visibility is documented as immutable once built, so this asserts the property the documentation promises.
	// The suite runs under -race, which is what makes the test meaningful.
	v := visibility.New(geom.NewRect(0, 0, 100, 100), []geom.Line{
		geom.NewLine(geom.NewPoint(40, 40), geom.NewPoint(60, 40)),
		geom.NewLine(geom.NewPoint(60, 40), geom.NewPoint(60, 60)),
		geom.NewLine(geom.NewPoint(60, 60), geom.NewPoint(40, 60)),
		geom.NewLine(geom.NewPoint(40, 60), geom.NewPoint(40, 40)),
	})
	viewPt := geom.NewPoint(20, 20)
	want := v.PolygonFrom(viewPt)
	results := make([][]geom.Point, 8)
	var wg sync.WaitGroup
	for i := range results {
		wg.Go(func() {
			results[i] = v.PolygonFrom(viewPt)
		})
	}
	wg.Wait()
	for i := range results {
		c.Equal(want, results[i], "goroutine %d disagreed", i)
	}
}

func TestPolygonFromIsScaleInvariant(t *testing.T) {
	c := check.New(t)

	// The same scene, expressed at wildly different scales, has to produce the same polygon shape. Each scene is given
	// in the coordinates of a unit bounds and scaled up by every size.
	for _, tc := range []struct {
		name         string
		sizes        []float32
		obstructions []geom.Line
		viewPt       geom.Point
		wantVertices int
		wantRatio    float64
	}{
		// A tolerance fixed in world units makes small scenes silently collapse: at a bounds size of 0.01 the square's
		// shadow used to disappear entirely, dropping the polygon from 8 vertices to 5.
		{
			"square",
			[]float32{1000, 100, 10, 1, 0.1, 0.01, 0.001},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0.4, 0.4), geom.NewPoint(0.6, 0.4)),
				geom.NewLine(geom.NewPoint(0.6, 0.4), geom.NewPoint(0.6, 0.6)),
				geom.NewLine(geom.NewPoint(0.6, 0.6), geom.NewPoint(0.4, 0.6)),
				geom.NewLine(geom.NewPoint(0.4, 0.6), geom.NewPoint(0.4, 0.4)),
			},
			geom.NewPoint(0.2, 0.2),
			8,
			0.72,
		},
		// The sweep's starting ray direction is derived from the scene's extent. A fixed +1 offset vanishes below the
		// float32 resolution of scene-local coordinates at 2^24 and beyond, degrading the seeded heap to insertion
		// order and letting far walls show through near ones.
		{
			"far wall behind a near one",
			[]float32{64, 64 << 20},
			[]geom.Line{
				geom.NewLine(geom.NewPoint(0.75, 0.375), geom.NewPoint(0.75, 0.625)),
				geom.NewLine(geom.NewPoint(0.625, 0.25), geom.NewPoint(0.625, 0.75)),
			},
			geom.NewPoint(0.875, 0.5),
			6,
			0.390625,
		},
	} {
		for _, size := range tc.sizes {
			obstructions := make([]geom.Line, len(tc.obstructions))
			for i, line := range tc.obstructions {
				obstructions[i] = geom.NewLine(line.Start.Mul(size), line.End.Mul(size))
			}
			result := visibility.New(geom.NewRect(0, 0, size, size), obstructions).PolygonFrom(tc.viewPt.Mul(size))
			c.Equal(tc.wantVertices, len(result), "%s: bounds size %v", tc.name, size)
			ratio := polygonArea(result) / (float64(size) * float64(size))
			c.True(math.Abs(ratio-tc.wantRatio) < 0.001, "%s: bounds size %v: area ratio %v, want %v", tc.name, size,
				ratio, tc.wantRatio)
		}
	}
}

func TestNewWithEmptyOrNonFiniteBounds(t *testing.T) {
	c := check.New(t)

	// No point lies inside an empty rectangle, so there is nothing to see from anywhere. A bounds with a NaN or
	// infinite coordinate cannot yield finite vertices, so it is treated as empty and every polygon request returns nil
	// rather than garbage such as [+Inf,+Inf NaN,NaN ...].
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	obstructions := []geom.Line{geom.NewLine(geom.NewPoint(10, 10), geom.NewPoint(20, 20))}
	for _, tc := range []struct {
		bounds geom.Rect
		viewPt geom.Point
	}{
		{geom.NewRect(0, 0, inf, inf), geom.NewPoint(50, 50)},
		{geom.NewRect(nan, 0, 100, 100), geom.NewPoint(50, 50)},
		{geom.NewRect(0, nan, 100, 100), geom.NewPoint(50, 50)},
		{geom.NewRect(0, 0, 100, nan), geom.NewPoint(50, 50)},
		{geom.NewRect(float32(math.Inf(-1)), 0, 100, 100), geom.NewPoint(50, 50)},
		{geom.NewRect(0, 0, 0, 0), geom.NewPoint(0, 0)},
		{geom.NewRect(10, 10, -5, -5), geom.NewPoint(10, 10)},
	} {
		c.Nil(visibility.New(tc.bounds, obstructions).PolygonFrom(tc.viewPt), "bounds %v", tc.bounds)
	}
}

func TestPolygonFromWithBoundsFarFromOrigin(t *testing.T) {
	c := check.New(t)

	// The comparison tolerance is derived from the scene's extent, not the raw coordinate magnitude. A magnitude-based
	// tolerance exceeds the extent of a small scene far from the origin, collapsing the sweep to a single degenerate
	// vertex.
	for _, tc := range []struct {
		name   string
		bounds geom.Rect
	}{
		{"offset 10000, extent 1", geom.NewRect(10000, 10000, 1, 1)},
		{"offset 100000, extent 3", geom.NewRect(100000, 100000, 3, 3)},
		{"offset 1e6, extent 50", geom.NewRect(1e6, 1e6, 50, 50)},
		{"offset 1e7, extent 100", geom.NewRect(1e7, 1e7, 100, 100)},
	} {
		polygon := visibility.New(tc.bounds, nil).PolygonFrom(tc.bounds.Center())
		c.Equal(4, len(polygon), "%s: %v", tc.name, polygon)
		wantArea := float64(tc.bounds.Width) * float64(tc.bounds.Height)
		area := polygonArea(polygon)
		c.True(math.Abs(area-wantArea) <= wantArea*0.01, "%s: area %v, want %v", tc.name, area, wantArea)
	}

	// An obstruction in an offset scene still casts its shadow: this is the "wall at y=10" scene from
	// TestPolygonFromComputesVisiblePolygon translated by (10000,10000), so the visible area is the same 9100.
	v := visibility.New(geom.NewRect(10000, 10000, 100, 100), []geom.Line{
		geom.NewLine(geom.NewPoint(10010, 10010), geom.NewPoint(10090, 10010)),
	})
	polygon := v.PolygonFrom(geom.NewPoint(10050, 10050))
	c.Equal(6, len(polygon), "%v", polygon)
	area := polygonArea(polygon)
	c.True(math.Abs(area-9100) <= 9100*0.01, "area %v, want 9100", area)

	// The same obstructed scene at an offset of 1e7, where a tolerance floor derived from the raw coordinate
	// magnitude reaches 10 world units and silently swallows the wall's shadow.
	v = visibility.New(geom.NewRect(1e7, 1e7, 100, 100), []geom.Line{
		geom.NewLine(geom.NewPoint(1e7+10, 1e7+10), geom.NewPoint(1e7+90, 1e7+10)),
	})
	polygon = v.PolygonFrom(geom.NewPoint(1e7+50, 1e7+50))
	c.Equal(6, len(polygon), "%v", polygon)
	area = polygonArea(polygon)
	c.True(math.Abs(area-9100) <= 9100*0.01, "area %v, want 9100", area)

	// A small scene very far from the origin keeps the polygon-or-nil contract too. World float32 coordinates at 5e7
	// are spaced 4 units apart, so the corners round and the area is only representation-accurate, but the polygon
	// must exist and be sane rather than collapse to nil.
	polygon = visibility.New(geom.NewRect(5e7, 5e7, 50, 50), nil).PolygonFrom(geom.NewPoint(5e7+25, 5e7+25))
	c.Equal(4, len(polygon), "%v", polygon)
	area = polygonArea(polygon)
	c.True(math.Abs(area-2500) <= 500, "area %v, want about 2500", area)
}

func TestPolygonFromWithSliverBounds(t *testing.T) {
	c := check.New(t)

	// A bounds far thinner than it is long has an epsilon, derived from the long dimension, that swallows the short
	// one, so the sweep's output collapses to fewer than three distinct vertices. The contract is a real polygon or
	// nil, never a degenerate one- or two-vertex slice.
	v := visibility.New(geom.NewRect(0, 0, 100, 0.0001), nil)
	c.Nil(v.PolygonFrom(geom.NewPoint(50, 0.00005)))
}

func TestPolygonFromWithEyeNearLongWall(t *testing.T) {
	c := check.New(t)

	// The eye-proximity filter used to compute its distance with a formulation that cancels catastrophically for a
	// point near a long segment, silently discarding any wall whose true distance from the eye fell below roughly the
	// wall's length times 2.4e-4. A full-width wall in a long room, with the eye 100 tolerances away, then let the
	// eye see straight through: the whole 100000 came back instead of the 50000 above the wall.
	v := visibility.New(geom.NewRect(0, 0, 10000, 10), []geom.Line{
		geom.NewLine(geom.NewPoint(0, 5), geom.NewPoint(10000, 5)),
	})
	polygon := v.PolygonFrom(geom.NewPoint(5000, 6))
	c.True(len(polygon) >= 4, "%v", polygon)
	area := polygonArea(polygon)
	c.True(math.Abs(area-50000) <= 500, "area %v, want about 50000", area)
	for _, pt := range polygon {
		c.True(pt.Y >= 5-0.1, "vertex %v leaked below the wall", pt)
	}

	// Obstructions are explicitly allowed to run past the bounds, so the error must not scale with the caller's
	// segment length either: this wall is supplied as a two-million-unit segment, of which only the 100-unit span
	// inside the bounds matters, and the eye sits 45 units away from it.
	v = visibility.New(geom.NewRect(0, 0, 100, 100), []geom.Line{
		geom.NewLine(geom.NewPoint(-1e6, 50), geom.NewPoint(1e6+100, 50)),
	})
	polygon = v.PolygonFrom(geom.NewPoint(50, 95))
	c.True(len(polygon) >= 4, "%v", polygon)
	area = polygonArea(polygon)
	c.True(math.Abs(area-5000) <= 50, "area %v, want about 5000", area)
}

func TestPolygonFromWithEyeNearWallLine(t *testing.T) {
	c := check.New(t)

	// An eye sitting close to the infinite line through a wall or bounds edge used to flip the sweep's shared-point
	// tie-break: the tie between a wall and the bounds edge its clipped endpoint lies on was ordered through a
	// two-class angle key with a discontinuity exactly at the near-collinear angle, so whole scene-scale regions
	// leaked past the wall or were cut away. Both scenes are failures recorded while strengthening the randomized
	// invariants test.

	// Over-report: the wall's entire shadow triangle used to leak into the polygon. The eye is 0.55 from the wall's
	// line, and the wall is clipped against the bottom and left edges, so the visible area is the bounds minus the
	// triangle the wall cuts off: 118*36 - (93.4055*34.5872)/2.
	v := visibility.New(geom.NewRect(-30, 45, 118, 36), []geom.Line{
		geom.NewLine(geom.NewPoint(69.05682, 42.907578), geom.NewPoint(-48.18782, 86.32094)),
	})
	polygon := v.PolygonFrom(geom.NewPoint(35.22194, 56.027016))
	area := polygonArea(polygon)
	c.True(math.Abs(area-2632.7) <= 5, "area %v, want about 2632.7 (polygon %v)", area, polygon)
	for _, hidden := range []geom.Point{
		geom.NewPoint(13.169753, 59.869907),
		geom.NewPoint(2.5690413, 61.272205),
		geom.NewPoint(-12.879423, 70.65482),
		geom.NewPoint(-21.947197, 52.064766),
	} {
		c.False(pointInPolygon(polygon, hidden), "%v should be hidden (polygon %v)", hidden, polygon)
	}

	// Under-report: the eye is 0.23 from the top edge of a sliver bounds, and the visible region below the third wall
	// used to be cut away.
	v = visibility.New(geom.NewRect(-76, -54, 78, 5), []geom.Line{
		geom.NewLine(geom.NewPoint(-52.016544, -51.661396), geom.NewPoint(-71.98019, -51.785614)),
		geom.NewLine(geom.NewPoint(16.898869, -52.708485), geom.NewPoint(15.464588, -50.48328)),
		geom.NewLine(geom.NewPoint(-27.676712, -48.8627), geom.NewPoint(2.0002384, -51.862816)),
		geom.NewLine(geom.NewPoint(12.214455, -53.421143), geom.NewPoint(16.646137, -54.27759)),
	})
	polygon = v.PolygonFrom(geom.NewPoint(-67.283905, -49.233295))
	c.True(pointInPolygon(polygon, geom.NewPoint(-2.9682868, -52.259693)),
		"visible point missing from the polygon %v", polygon)
}

func TestBreakIntersectionsDropsDegenerateLines(t *testing.T) {
	c := check.New(t)

	// A single non-finite line must not poison the batch: an infinite coordinate used to drive the tolerance to +Inf,
	// making every point compare equal and dropping every segment, while a NaN collapsed the tolerance to its floor. A
	// zero-length line has nothing to split and nothing to contribute as an obstruction. The bad line is dropped
	// without cutting any line it lies on, and the rest of the batch is still split normally.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	crossing := []geom.Line{
		geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(10, 10)),
		geom.NewLine(geom.NewPoint(0, 10), geom.NewPoint(10, 0)),
	}
	want := []geom.Line{
		geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(5, 5)),
		geom.NewLine(geom.NewPoint(0, 10), geom.NewPoint(5, 5)),
		geom.NewLine(geom.NewPoint(5, 5), geom.NewPoint(10, 0)),
		geom.NewLine(geom.NewPoint(5, 5), geom.NewPoint(10, 10)),
	}
	for _, bad := range []geom.Line{
		geom.NewLine(geom.NewPoint(inf, 20), geom.NewPoint(30, 20)),
		geom.NewLine(geom.NewPoint(-inf, 20), geom.NewPoint(30, 20)),
		geom.NewLine(geom.NewPoint(nan, 20), geom.NewPoint(30, 20)),
		geom.NewLine(geom.NewPoint(20, 20), geom.NewPoint(20, nan)),
		geom.NewLine(geom.NewPoint(2, 2), geom.NewPoint(2, 2)),
	} {
		c.Equal(want, normalizedLines(visibility.BreakIntersections(append(slices.Clone(crossing), bad))),
			"bad line %v", bad)
	}
}

var (
	brokenSink  []geom.Line
	polygonSink []geom.Point
)

func BenchmarkBreakIntersections(b *testing.B) {
	lines := make([]geom.Line, 50)
	for i := range lines {
		angle := float64(i) * 2 * math.Pi / float64(len(lines))
		lines[i] = geom.NewLine(
			geom.NewPoint(0, 0),
			geom.NewPoint(float32(math.Cos(angle)*100), float32(math.Sin(angle)*100)),
		)
	}

	for b.Loop() {
		brokenSink = visibility.BreakIntersections(lines)
	}
}

// The first 100 lines lie within the tolerance of each other, so the points the other 100 are cut at merge into large
// groups, each of which weighs many points to move onto for many lines.
func BenchmarkBreakIntersectionsWithNearlyCollinearLines(b *testing.B) {
	rng := rand.New(rand.NewPCG(1, 7)) //nolint:gosec // Yes, it is ok to use a weak prng here
	lines := make([]geom.Line, 0, 200)
	for range 100 {
		lines = append(lines, geom.NewLine(geom.NewPoint(rng.Float32()*100, 50+rng.Float32()*0.01),
			geom.NewPoint(rng.Float32()*100, 50+rng.Float32()*0.01)))
	}
	for range 100 {
		x := rng.Float32() * 100
		lines = append(lines, geom.NewLine(geom.NewPoint(x, 0), geom.NewPoint(x+rng.Float32()*0.5-0.25, 100)))
	}

	for b.Loop() {
		brokenSink = visibility.BreakIntersections(lines)
	}
}

func BenchmarkPolygonFrom(b *testing.B) {
	v := visibility.New(geom.NewRect(0, 0, 1000, 1000), diagonalObstructions(20))
	viewPoint := geom.NewPoint(500, 500)

	for b.Loop() {
		polygonSink = v.PolygonFrom(viewPoint)
	}
}

func BenchmarkPolygonFromWithManyObstructions(b *testing.B) {
	v := visibility.New(geom.NewRect(0, 0, 1000, 1000), diagonalObstructions(100))
	viewPoint := geom.NewPoint(500, 500)

	for b.Loop() {
		polygonSink = v.PolygonFrom(viewPoint)
	}
}

func diagonalObstructions(count int) []geom.Line {
	obstructions := make([]geom.Line, count)
	for i := range obstructions {
		obstructions[i] = geom.NewLine(
			geom.NewPoint(float32(i*40+50), float32(i*30+50)),
			geom.NewPoint(float32(i*40+100), float32(i*30+100)),
		)
	}
	return obstructions
}

func ExampleNew() {
	bounds := geom.NewRect(0, 0, 100, 100)
	obstructions := []geom.Line{
		geom.NewLine(geom.NewPoint(20, 20), geom.NewPoint(80, 20)),
		geom.NewLine(geom.NewPoint(80, 20), geom.NewPoint(80, 80)),
	}

	v := visibility.New(bounds, obstructions)
	polygon := v.PolygonFrom(geom.NewPoint(10, 10))

	// Use the visibility polygon for rendering, collision detection, etc.
	fmt.Println(len(polygon), "vertices")

	// Output: 7 vertices
}

func ExampleBreakIntersections() {
	// Lines that cross each other
	lines := []geom.Line{
		geom.NewLine(geom.NewPoint(0, 0), geom.NewPoint(10, 10)),
		geom.NewLine(geom.NewPoint(0, 10), geom.NewPoint(10, 0)),
	}

	// Each one comes back split at the crossing, ready to pass to New
	for _, line := range visibility.BreakIntersections(lines) {
		fmt.Println(line)
	}

	// Output:
	// {0,0 5,5}
	// {5,5 10,10}
	// {0,10 5,5}
	// {5,5 10,0}
}

func ExampleVisibility_PolygonFrom() {
	bounds := geom.NewRect(0, 0, 100, 100)
	obstructions := []geom.Line{
		geom.NewLine(geom.NewPoint(30, 30), geom.NewPoint(70, 30)),
		geom.NewLine(geom.NewPoint(70, 30), geom.NewPoint(70, 70)),
	}

	v := visibility.New(bounds, obstructions)
	polygon := v.PolygonFrom(geom.NewPoint(15, 15))

	// polygon holds the vertices of the visible area, in sweep order
	fmt.Println(len(polygon), "vertices,", int(polygonArea(polygon)), "square units visible")

	// Output: 7 vertices, 7672 square units visible
}
