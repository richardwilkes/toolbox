// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package visibility

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/geom"
)

func TestLessThanSortsMissedLinesLast(t *testing.T) {
	c := check.New(t)

	position := geom.NewPoint(0, 0)
	destination := geom.NewPoint(1, 0) // The ray runs along +X
	const (
		near = iota
		far
		missed
		alsoMissed
	)
	lines := []geom.Line{
		near:       geom.NewLine(geom.NewPoint(10, -5), geom.NewPoint(10, 5)),
		far:        geom.NewLine(geom.NewPoint(20, -5), geom.NewPoint(20, 5)),
		missed:     geom.NewLine(geom.NewPoint(5, 3), geom.NewPoint(15, 3)),   // Parallel to the ray
		alsoMissed: geom.NewLine(geom.NewPoint(5, -3), geom.NewPoint(15, -3)), // Parallel to the ray
	}

	v := New(geom.NewRect(0, 0, 100, 100), nil)
	h := newLineHeap(lines, position, v.epsilon, v.angleEps)

	c.True(h.lessThan(near, far, destination))
	c.False(h.lessThan(far, near, destination))

	// A line the ray misses has to sort as infinitely far away, so a line the ray actually hits always displaces it.
	// Reporting false in both directions would break the strict weak ordering the heap relies on and would leave the
	// missed line parked at the front of the heap as the reported nearest occluder.
	c.True(h.lessThan(near, missed, destination))
	c.False(h.lessThan(missed, near, destination))
	c.True(h.lessThan(far, missed, destination))
	c.False(h.lessThan(missed, far, destination))

	// Two missed lines are equivalent, which requires false in both directions.
	c.False(h.lessThan(missed, alsoMissed, destination))
	c.False(h.lessThan(alsoMissed, missed, destination))
}

func TestLessThanIsStrictWeakOrderingAtEpsilonScale(t *testing.T) {
	c := check.New(t)

	// Walls whose ray crossings sit within a few tolerances of each other used to be ordered through a non-transitive
	// pairwise epsilon-equality gate, which admitted genuine cycles (a < b < c < a) that every insertion order turned
	// into a heap whose front was beaten by another element. The bucketed comparison has to be asymmetric and
	// transitive, with transitive equivalence, for every pair and triple.
	v := New(geom.NewRect(0, 0, 100, 100), nil)
	eps := v.epsilon
	viewPt := geom.NewPoint(0, 0)
	destination := geom.NewPoint(120, 0)
	rng := rand.New(rand.NewPCG(5150, 1967)) //nolint:gosec // Yes, it is ok to use a weak prng here
	lines := make([]geom.Line, 16)
	for i := range lines {
		// Nearly vertical walls crossing the ray at 10 plus a handful of epsilons, with epsilon-scale slopes.
		x := 10 + (rng.Float32()-0.5)*8*eps
		lines[i] = geom.NewLine(
			geom.NewPoint(x+(rng.Float32()-0.5)*4*eps, -5),
			geom.NewPoint(x+(rng.Float32()-0.5)*4*eps, 5),
		)
	}
	h := newLineHeap(lines, viewPt, eps, v.angleEps)
	less := func(a, b int) bool { return h.lessThan(a, b, destination) }
	for a := range lines {
		for b := range lines {
			if less(a, b) {
				c.False(less(b, a), "asymmetry violated for %d,%d", a, b)
			}
			for d := range lines {
				if less(a, b) && less(b, d) {
					c.True(less(a, d), "transitivity violated for %d,%d,%d", a, b, d)
				}
				if !less(a, b) && !less(b, a) && !less(b, d) && !less(d, b) {
					c.False(less(a, d) || less(d, a), "equivalence not transitive for %d,%d,%d", a, b, d)
				}
			}
		}
	}
}

func TestComputePolygonToleratesEmptyHeap(t *testing.T) {
	c := check.New(t)

	// PolygonFrom always appends the four bounds edges, so it is not known to be able to drain the heap. Calling
	// computePolygon directly with lines that do not enclose the view point does drain it, which is enough to pin the
	// guards on the nearest-occluder lookups. computePolygon works in scene-local coordinates, so the bounds is
	// centered on the origin to make the world and scene-local frames coincide, keeping these lines and the view point
	// in the same frame as v.bounds rather than exercising the guards only by geometric luck.
	v := New(geom.NewRect(-50, -50, 100, 100), nil)
	viewPt := geom.NewPoint(0, 0)
	for _, lines := range [][]geom.Line{
		{geom.NewLine(geom.NewPoint(-40, -40), geom.NewPoint(-30, -30))},
		{geom.NewLine(geom.NewPoint(-40, -40), geom.NewPoint(40, -40))},
		{geom.NewLine(geom.NewPoint(-10, -10), geom.NewPoint(10, 10))},
		{
			geom.NewLine(geom.NewPoint(-40, 0), geom.NewPoint(40, 0)),
			geom.NewLine(geom.NewPoint(-30, -30), geom.NewPoint(-20, -20)),
		},
	} {
		c.NotPanics(func() { v.computePolygon(viewPt, lines) }, "lines: %v", lines)
	}
}

func TestPointEpsilonTracksFeatureAndExtent(t *testing.T) {
	c := check.New(t)

	c.Equal(float32(0.01), pointEpsilon(100, 100))
	c.Equal(float32(0.0001), pointEpsilon(1, 1))
	// An elongated scene takes its tolerance from the finer dimension so that dimension is not swallowed, with the
	// noise floor still proportional to the overall extent, which is what bounds the rounding noise of scene-local
	// coordinates.
	c.Equal(float32(1000)*extentNoiseRatio, pointEpsilon(0.05, 1000))
	c.Equal(float32(minPointEpsilon), pointEpsilon(0, 0))
	c.Equal(float32(minPointEpsilon), pointEpsilon(-1, -1))
}

func TestIntersectLinesRejectsNearlyParallel(t *testing.T) {
	c := check.New(t)

	// Exactly parallel.
	_, ok := intersectLines(geom.NewPoint(0, 0), geom.NewPoint(10, 0), geom.NewPoint(0, 5), geom.NewPoint(10, 5))
	c.False(ok)

	// Nearly parallel. Testing ub against zero exactly used to accept this and hand back a point tens of millions of
	// units away, a distance that dominates every comparison it then takes part in.
	_, ok = intersectLines(geom.NewPoint(0, 0), geom.NewPoint(10, 0), geom.NewPoint(0, 5), geom.NewPoint(10, 5.000001))
	c.False(ok)

	// A shallow but real crossing still has to be reported.
	pt, ok := intersectLines(geom.NewPoint(0, 0), geom.NewPoint(10, 0), geom.NewPoint(0, 5), geom.NewPoint(10, 4.99))
	c.True(ok)
	c.True(pt.X > 10, "expected the crossing beyond the segment, got %v", pt)

	// So does a square one.
	pt, ok = intersectLines(geom.NewPoint(0, 0), geom.NewPoint(10, 0), geom.NewPoint(5, -5), geom.NewPoint(5, 5))
	c.True(ok)
	c.Equal(geom.NewPoint(5, 0), pt)
}

func TestSegmentIntersectionMatchesLineIntersection(t *testing.T) {
	c := check.New(t)

	// Collinear segments whose coordinates differ in magnitude by far more than a factor of 2^29, so that the float64
	// differences of their coordinates are inexact.
	for _, tc := range []struct {
		name string
		a, b geom.Line
	}{
		// Plain float64 cross products no longer cancel, which reported this overlap as no intersection at all.
		{
			"diagonal overlap at widely differing magnitudes",
			geom.NewLine(geom.NewPoint(0.0007933704, 0.0023801113), geom.NewPoint(6.2913126e+08, 1.8873938e+09)),
			geom.NewLine(geom.NewPoint(0.0007483233, 0.0022449698), geom.NewPoint(1.5376128e+08, 4.6128384e+08)),
		},
		// Interpolating the overlap ends along the first segment moved an end off the input point bounding it.
		{
			"diagonal overlap ends are input points",
			geom.NewLine(geom.NewPoint(5.634875e+08, 1.6904625e+09), geom.NewPoint(0.0008845276, 0.0026535827)),
			geom.NewLine(geom.NewPoint(0.0010061474, 0.003018442), geom.NewPoint(8.718559e+08, 2.6155676e+09)),
		},
		// Interpolation also collapsed an overlap far shorter than the first segment to a single point outside it.
		{
			"diagonal overlap far shorter than the first segment",
			geom.NewLine(geom.NewPoint(0x1p30, 3*0x1p30), geom.NewPoint(0x1p-10, 3*0x1p-10)),
			geom.NewLine(geom.NewPoint(0x1p-10+0x1p-30, 3*(0x1p-10+0x1p-30)),
				geom.NewPoint(0x1p-10+0x1p-29, 3*(0x1p-10+0x1p-29))),
		},
	} {
		pts, count := segmentIntersection(tc.a.Start, tc.a.End, tc.b.Start, tc.b.End)
		c.Equal(geom.LineIntersection(tc.a.Start, tc.a.End, tc.b.Start, tc.b.End), pts[:count], tc.name)
	}
}

func TestTangledFindsCheckedPiecesCrossingOrOverlappingOthers(t *testing.T) {
	c := check.New(t)

	// Checked pieces spread over a grid, each meeting an unchecked piece only at its end.
	lines := make([]geom.Line, 0, 32)
	checked := make([]bool, 0, 32)
	for i := range 4 {
		for j := range 4 {
			x, y := float32(i*10), float32(j*10)
			lines = append(lines, geom.NewLine(geom.NewPoint(x, y), geom.NewPoint(x+5, y)),
				geom.NewLine(geom.NewPoint(x+5, y), geom.NewPoint(x+5, y+5)))
			checked = append(checked, true, false)
		}
	}
	for _, tc := range []struct {
		name  string
		other geom.Line
		want  bool
	}{
		{"piece a checked piece ends on", geom.NewLine(geom.NewPoint(34, 31), geom.NewPoint(36, 29)), false},
		{"piece crossing a checked piece", geom.NewLine(geom.NewPoint(13, 9), geom.NewPoint(13, 11)), true},
		{"piece overlapping a checked piece", geom.NewLine(geom.NewPoint(23, 20), geom.NewPoint(25, 20)), true},
	} {
		c.Equal(tc.want, tangled(append(slices.Clone(lines), tc.other), append(slices.Clone(checked), false)), tc.name)
	}
}

// checkLineHeapInvariants drives a heap over the given lines through a random insert/remove sequence, verifying the
// structural invariants after every operation.
func checkLineHeapInvariants(t *testing.T, lines []geom.Line, epsilon, angleEps float32) {
	t.Helper()
	c := check.New(t)
	rng := rand.New(rand.NewPCG(1, 1967)) //nolint:gosec // Yes, it is ok to use a weak prng here
	viewPt := geom.NewPoint(50, 50)
	// One destination throughout gives a single consistent ordering, which is what these invariants are stated
	// against. The sweep varies the destination per operation, so it only ever relies on the ordering being correct
	// for the destination in hand.
	destination := geom.NewPoint(120, 63)
	h := newLineHeap(lines, viewPt, epsilon, angleEps)
	present := make(map[int]bool, len(lines))
	for range 4000 {
		lineIndex := rng.IntN(len(lines))
		if present[lineIndex] {
			h.remove(lineIndex, destination)
			delete(present, lineIndex)
		} else {
			h.insert(lineIndex, destination)
			present[lineIndex] = true
		}
		c.Equal(len(present), len(h.order))
		for i := range h.order {
			c.True(present[h.order[i]], "heap holds line %d that was removed", h.order[i])
			c.Equal(i, h.slot[h.order[i]])
			if i > 0 {
				c.False(h.lessThan(h.order[i], h.order[(i-1)/2], destination), "heap order broken at position %d", i)
			}
			// Ties are legitimate, so the front only has to be a minimum, not the minimum.
			c.False(h.lessThan(h.order[i], h.nearest(), destination), "position %d beats the front", i)
		}
		for lineIndex := range lines {
			c.Equal(present[lineIndex], h.contains(lineIndex))
		}
	}
	c.True(len(present) > 0, "the run left the heap empty, so it proved little")
}

func TestLineHeapMaintainsInvariants(t *testing.T) {
	v := New(geom.NewRect(0, 0, 100, 100), nil)
	eps := v.epsilon
	rng := rand.New(rand.NewPCG(1, 1967)) //nolint:gosec // Yes, it is ok to use a weak prng here
	spread := make([]geom.Line, 24)
	for i := range spread {
		spread[i] = geom.NewLine(geom.NewPoint(rng.Float32()*100, rng.Float32()*100),
			geom.NewPoint(rng.Float32()*100, rng.Float32()*100))
	}
	checkLineHeapInvariants(t, spread, eps, v.angleEps)

	// Lines whose ray crossings cluster within a few tolerances of each other exercise the tie-handling paths of the
	// ordering, which lines spread far apart relative to the tolerance never reach.
	rng = rand.New(rand.NewPCG(2, 1967)) //nolint:gosec // Yes, it is ok to use a weak prng here
	clustered := make([]geom.Line, 24)
	for i := range clustered {
		x := 60 + (rng.Float32()-0.5)*8*eps
		clustered[i] = geom.NewLine(
			geom.NewPoint(x+(rng.Float32()-0.5)*4*eps, 40+rng.Float32()*10),
			geom.NewPoint(x+(rng.Float32()-0.5)*4*eps, 55+rng.Float32()*10),
		)
	}
	checkLineHeapInvariants(t, clustered, eps, v.angleEps)
}
