// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package quadtree_test

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/collection/quadtree"
	"github.com/richardwilkes/toolbox/v2/geom"
)

type node struct {
	geom.Rect
}

func newNode(x, y, width, height float32) *node {
	return &node{Rect: geom.NewRect(x, y, width, height)}
}

func (n node) Bounds() geom.Rect {
	return n.Rect
}

func TestContainsPoint(t *testing.T) {
	c := check.New(t)
	q := &quadtree.QuadTree[*node]{}
	c.False(q.ContainsPoint(geom.Point{}))
	q.Insert(newNode(5, 5, 5, 5))
	c.False(q.ContainsPoint(geom.NewPoint(6, 4)))
	c.True(q.ContainsPoint(geom.NewPoint(5, 5)))
	c.True(q.ContainsPoint(geom.NewPoint(9.9, 9.9)))
	c.False(q.ContainsPoint(geom.NewPoint(10, 10)))
	q.Insert(newNode(4, 4, 3, 3))
	c.True(q.ContainsPoint(geom.NewPoint(6, 4)))
	for i := range 2 * quadtree.DefaultQuadTreeThreshold {
		q.Insert(newNode(float32(i), -5, 10, 10))
	}
	c.True(q.ContainsPoint(geom.Point{}))
	c.True(q.ContainsPoint(geom.NewPoint(0, -5)))
	c.False(q.ContainsPoint(geom.NewPoint(-1, 0)))
}

func TestContainsRect(t *testing.T) {
	c := check.New(t)
	q := &quadtree.QuadTree[*node]{}
	c.False(q.ContainsRect(geom.NewRect(0, 0, 1, 1)))
	q.Insert(newNode(5, 5, 5, 5))
	c.False(q.ContainsRect(geom.NewRect(4, 4, 10, 10)))
	c.True(q.ContainsRect(geom.NewRect(5, 5, 2, 2)))
	c.True(q.ContainsRect(geom.NewRect(9.9, 9.9, .05, .05)))
	c.False(q.ContainsRect(geom.NewRect(10, 10, 5, 5)))
	q.Insert(newNode(4, 4, 3, 3))
	c.True(q.ContainsRect(geom.NewRect(6, 4, 1, 2)))
	for i := range 2 * quadtree.DefaultQuadTreeThreshold {
		q.Insert(newNode(float32(i), -5, 10, 10))
	}
	c.True(q.ContainsRect(geom.NewRect(0, 0, 1, 1)))
	c.True(q.ContainsRect(geom.NewRect(0, -5, 4, 4)))
	c.False(q.ContainsRect(geom.NewRect(-1, 0, 2, 2)))
}

func TestEmptyQuadTree(t *testing.T) {
	c := check.New(t)
	q := &quadtree.QuadTree[*node]{}

	c.Equal(0, q.Size())
	c.Equal(0, len(q.All()))
	c.False(q.ContainsPoint(geom.Point{}))
	c.False(q.ContainsRect(geom.NewRect(0, 0, 1, 1)))
	c.False(q.Intersects(geom.NewRect(0, 0, 1, 1)))
	c.False(q.ContainedByRect(geom.NewRect(0, 0, 100, 100)))

	c.Equal(0, len(q.FindContainsPoint(geom.Point{})))
	c.Equal(0, len(q.FindContainsRect(geom.NewRect(0, 0, 1, 1))))
	c.Equal(0, len(q.FindIntersects(geom.NewRect(0, 0, 1, 1))))
	c.Equal(0, len(q.FindContainedByRect(geom.NewRect(0, 0, 100, 100))))

	matcher := &testMatcher{target: newNode(0, 0, 1, 1)}
	c.False(q.MatchedContainsPoint(matcher, geom.Point{}))
	c.False(q.MatchedContainsRect(matcher, geom.NewRect(0, 0, 1, 1)))
	c.False(q.MatchedIntersects(matcher, geom.NewRect(0, 0, 10, 10)))
	c.False(q.MatchedContainedByRect(matcher, geom.NewRect(0, 0, 100, 100)))

	c.Equal(0, len(q.FindMatchedContainsPoint(matcher, geom.Point{})))
	c.Equal(0, len(q.FindMatchedContainsRect(matcher, geom.NewRect(0, 0, 1, 1))))
	c.Equal(0, len(q.FindMatchedIntersects(matcher, geom.NewRect(0, 0, 10, 10))))
	c.Equal(0, len(q.FindMatchedContainedByRect(matcher, geom.NewRect(0, 0, 100, 100))))
}

func TestRemove(t *testing.T) {
	c := check.New(t)
	q := &quadtree.QuadTree[*node]{}

	n1 := newNode(0, 0, 10, 10)
	n2 := newNode(20, 20, 10, 10)
	n3 := newNode(40, 40, 10, 10)

	q.Insert(n1)
	q.Insert(n2)
	q.Insert(n3)
	c.Equal(3, q.Size())

	q.Remove(n2)
	c.Equal(2, q.Size())
	c.False(slices.Contains(q.All(), n2))
	c.True(slices.Contains(q.All(), n1))
	c.True(slices.Contains(q.All(), n3))

	nonExisting := newNode(100, 100, 10, 10)
	q.Remove(nonExisting)
	c.Equal(2, q.Size())

	q.Remove(n1)
	q.Remove(n3)
	c.Equal(0, q.Size())
	c.Equal(0, len(q.All()))
}

func TestClear(t *testing.T) {
	c := check.New(t)
	q := &quadtree.QuadTree[*node]{}

	for i := range 10 {
		q.Insert(newNode(float32(i*10), float32(i*10), 5, 5))
	}
	c.Equal(10, q.Size())

	q.Clear()
	c.Equal(0, q.Size())
	c.Equal(0, len(q.All()))
	c.False(q.ContainsPoint(geom.NewPoint(25, 25)))
}

func TestIntersects(t *testing.T) {
	c := check.New(t)
	q := &quadtree.QuadTree[*node]{}

	n1 := newNode(0, 0, 10, 10)
	n2 := newNode(15, 15, 10, 10)
	q.Insert(n1)
	q.Insert(n2)

	c.True(q.Intersects(geom.NewRect(5, 5, 10, 10)))      // Overlaps with n1
	c.True(q.Intersects(geom.NewRect(20, 20, 10, 10)))    // Overlaps with n2
	c.True(q.Intersects(geom.NewRect(0, 0, 30, 30)))      // Overlaps both
	c.False(q.Intersects(geom.NewRect(100, 100, 10, 10))) // No overlap

	intersects1 := q.FindIntersects(geom.NewRect(5, 5, 10, 10))
	c.True(slices.Contains(intersects1, n1))

	intersects2 := q.FindIntersects(geom.NewRect(0, 0, 30, 30))
	c.True(slices.Contains(intersects2, n1))
	c.True(slices.Contains(intersects2, n2))

	intersects3 := q.FindIntersects(geom.NewRect(100, 100, 10, 10))
	c.Equal(0, len(intersects3))
}

func TestContainedByRect(t *testing.T) {
	c := check.New(t)
	q := &quadtree.QuadTree[*node]{}

	n1 := newNode(5, 5, 10, 10)   // Inside container
	n2 := newNode(50, 50, 10, 10) // Outside container
	q.Insert(n1)
	q.Insert(n2)

	container := geom.NewRect(0, 0, 20, 20)

	c.True(q.ContainedByRect(container))

	contained := q.FindContainedByRect(container)
	c.True(slices.Contains(contained, n1))
	c.False(slices.Contains(contained, n2))

	smallContainer := geom.NewRect(100, 100, 5, 5)
	c.False(q.ContainedByRect(smallContainer))
	c.Equal(0, len(q.FindContainedByRect(smallContainer)))
}

func TestReorganize(t *testing.T) {
	c := check.New(t)
	q := &quadtree.QuadTree[*node]{}

	nodes := make([]*node, 0, 10)
	for i := range 10 {
		n := newNode(float32(i*100), float32(i*100), 10, 10)
		nodes = append(nodes, n)
		q.Insert(n)
	}

	initialSize := q.Size()
	c.Equal(10, initialSize)

	q.Reorganize()
	c.Equal(initialSize, q.Size())

	all := q.All()
	for _, n := range nodes {
		c.True(slices.Contains(all, n))
	}

	q.Clear()
	q.Reorganize()
	c.Equal(0, q.Size())

	// The last insert of each set triggers a Reorganize.
	for _, nodes = range [][]*node{
		// The union of the bounds rounds its bottom edge just short of the second node's, so fails to contain it, but a
		// subdivided cell, rounding up, would accept it.
		{
			newNode(7.01, 3.41, 2.5, 0.15),
			newNode(8.74, 7.45, 1.59, 0.52),
			newNode(7.66, 2.28, 1.06, 1.29),
			newNode(5.83, 5.01, 0.48, 2.22),
			newNode(8.54, 5.48, 2.1, 0.5),
		},
		// The last node's width is too small to register at its X, so the union fails to contain it, but a subdivided
		// cell, rounding up, would accept it.
		{
			newNode(7.4, 2.08, 0.04, 1.68),
			newNode(4.05, 1.1, 1.2, 0.78),
			newNode(4.25, 8.91, 1.9, 0.43),
			newNode(2.25, 4.35, 0.22, 0.31),
			newNode(7.44, 2, 1e-7, 1),
		},
		// Finite nodes whose union is too large for a float32 width or height.
		{
			newNode(-3e38, -3e38, 1e38, 1e38),
			newNode(2e38, 2e38, 1e38, 1e38),
			newNode(0, 0, 1, 1),
			newNode(2, 2, 1, 1),
			newNode(4, 4, 1, 1),
		},
	} {
		q = &quadtree.QuadTree[*node]{Threshold: quadtree.MinQuadTreeThreshold}
		for _, n := range nodes {
			q.Insert(n)
		}
		for _, n := range nodes {
			corner := geom.NewPoint(math.Nextafter32(n.Right(), 0), math.Nextafter32(n.Bottom(), 0))
			if corner.In(n.Rect) {
				c.True(slices.Contains(q.FindContainsPoint(corner), n), "node %v not found at %v", n.Rect, corner)
			}
		}
		for _, n := range nodes {
			q.Remove(n)
		}
		c.Equal(0, q.Size())
		c.Equal(0, len(q.All()))
	}
}

type testMatcher struct {
	target *node
}

func (m *testMatcher) Matches(n *node) bool {
	return n == m.target
}

func TestMatchedMethods(t *testing.T) {
	c := check.New(t)
	q := &quadtree.QuadTree[*node]{}

	n1 := newNode(0, 0, 10, 10)
	n2 := newNode(20, 20, 10, 10)
	q.Insert(n1)
	q.Insert(n2)

	matcher := &testMatcher{target: n1}

	c.True(q.MatchedContainsPoint(matcher, geom.NewPoint(5, 5)))    // n1 contains point
	c.False(q.MatchedContainsPoint(matcher, geom.NewPoint(25, 25))) // n2 contains point but doesn't match

	matched := q.FindMatchedContainsPoint(matcher, geom.NewPoint(5, 5))
	c.Equal(1, len(matched))
	c.Equal(n1, matched[0])

	c.True(q.MatchedIntersects(matcher, geom.NewRect(5, 5, 10, 10)))
	c.False(q.MatchedIntersects(matcher, geom.NewRect(25, 25, 10, 10)))

	matchedIntersects := q.FindMatchedIntersects(matcher, geom.NewRect(0, 0, 30, 30))
	c.Equal(1, len(matchedIntersects))
	c.Equal(n1, matchedIntersects[0])

	c.True(q.MatchedContainsRect(matcher, geom.NewRect(2, 2, 5, 5)))
	c.False(q.MatchedContainsRect(matcher, geom.NewRect(22, 22, 5, 5)))

	matchedContains := q.FindMatchedContainsRect(matcher, geom.NewRect(2, 2, 5, 5))
	c.Equal(1, len(matchedContains))
	c.Equal(n1, matchedContains[0])

	c.True(q.MatchedContainedByRect(matcher, geom.NewRect(0, 0, 50, 50)))
	c.False(q.MatchedContainedByRect(matcher, geom.NewRect(5, 5, 3, 3)))

	matchedContainedBy := q.FindMatchedContainedByRect(matcher, geom.NewRect(0, 0, 50, 50))
	c.Equal(1, len(matchedContainedBy))
	c.Equal(n1, matchedContainedBy[0])
}

func TestLargeDataset(t *testing.T) {
	c := check.New(t)
	q := &quadtree.QuadTree[*node]{}

	nodeCount := quadtree.DefaultQuadTreeThreshold * 10
	nodes := make([]*node, 0, nodeCount)

	r := rand.New(rand.NewPCG(42, 2023)) //nolint:gosec // Yes, it is ok to use a weak prng here
	for range nodeCount {
		x := float32(r.IntN(1000))
		y := float32(r.IntN(1000))
		w := float32(r.IntN(50) + 1)
		h := float32(r.IntN(50) + 1)
		n := newNode(x, y, w, h)
		nodes = append(nodes, n)
		q.Insert(n)
	}

	c.Equal(nodeCount, q.Size())

	all := q.All()
	c.Equal(nodeCount, len(all))
	for _, n := range nodes {
		c.True(slices.Contains(all, n))
	}

	queryRect := geom.NewRect(100, 100, 200, 200)
	intersecting := q.FindIntersects(queryRect)

	// Verify no false positives
	for _, n := range intersecting {
		c.True(n.Bounds().Intersects(queryRect))
	}

	// Verify no false negatives
	for _, n := range nodes {
		if n.Bounds().Intersects(queryRect) {
			c.True(slices.Contains(intersecting, n))
		}
	}
}

func TestTreeSubdivision(t *testing.T) {
	c := check.New(t)
	q := &quadtree.QuadTree[*node]{}

	initialNode := newNode(50, 50, 10, 10)
	q.Insert(initialNode)

	// Add enough nodes in a small area to force subdivision
	for i := range quadtree.DefaultQuadTreeThreshold + 10 {
		x := 50 + float32(i%8)*1.5 // Spread nodes in a small area
		y := 50 + float32(i/8)*1.5
		n := newNode(x, y, 1, 1)
		q.Insert(n)
	}

	searchRect := geom.NewRect(50, 50, 20, 20)

	found := q.FindContainsPoint(geom.NewPoint(55, 55))
	c.True(len(found) > 0)

	smallRect := geom.NewRect(51, 51, 0.5, 0.5)
	containing := q.FindContainsRect(smallRect)
	c.True(len(containing) > 0)

	intersecting := q.FindIntersects(searchRect)
	c.True(len(intersecting) > 0)

	largeRect := geom.NewRect(45, 45, 30, 30)
	contained := q.FindContainedByRect(largeRect)
	c.True(len(contained) > 0)
}

func TestMatchedMethodsWithTreeTraversal(t *testing.T) {
	c := check.New(t)
	q := &quadtree.QuadTree[*node]{}

	target1 := newNode(25, 25, 10, 10)
	target2 := newNode(75, 75, 10, 10)
	q.Insert(target1)
	q.Insert(target2)

	// Add enough other nodes to force subdivision
	for i := range quadtree.DefaultQuadTreeThreshold + 5 {
		x := float32(i%10) * 10
		y := float32(i/10) * 10
		q.Insert(newNode(x, y, 5, 5))
	}

	matcher := &multiTargetMatcher{targets: []*node{target1, target2}}

	c.True(q.MatchedContainsPoint(matcher, geom.NewPoint(30, 30))) // In target1
	c.False(q.MatchedContainsPoint(matcher, geom.NewPoint(5, 5)))  // Not in targets

	matchedPoints := q.FindMatchedContainsPoint(matcher, geom.NewPoint(80, 80))
	c.Equal(1, len(matchedPoints))
	c.Equal(target2, matchedPoints[0])

	testRect := geom.NewRect(20, 20, 20, 20)
	c.True(q.MatchedIntersects(matcher, testRect))

	matchedIntersects := q.FindMatchedIntersects(matcher, testRect)
	c.True(len(matchedIntersects) > 0)
	c.True(slices.Contains(matchedIntersects, target1))

	smallRect := geom.NewRect(26, 26, 5, 5)
	c.True(q.MatchedContainsRect(matcher, smallRect))

	matchedContains := q.FindMatchedContainsRect(matcher, smallRect)
	c.Equal(1, len(matchedContains))
	c.Equal(target1, matchedContains[0])

	largeRect := geom.NewRect(20, 20, 20, 20)
	c.True(q.MatchedContainedByRect(matcher, largeRect))

	matchedContainedBy := q.FindMatchedContainedByRect(matcher, largeRect)
	c.Equal(1, len(matchedContainedBy))
	c.Equal(target1, matchedContainedBy[0])
}

type multiTargetMatcher struct {
	targets []*node
}

func (m *multiTargetMatcher) Matches(n *node) bool {
	return slices.Contains(m.targets, n)
}

func TestComplexTreeOperations(t *testing.T) {
	c := check.New(t)
	q := &quadtree.QuadTree[*node]{}

	nodes := make([]*node, 0, 200)
	r := rand.New(rand.NewPCG(123, 456)) //nolint:gosec // Yes, it is ok to use a weak prng here

	for i := range 200 {
		// Create clusters of nodes to force subdivision
		cluster := i / 20
		x := float32(cluster*50) + float32(r.IntN(20))
		y := float32(cluster*50) + float32(r.IntN(20))
		w := float32(r.IntN(5) + 1)
		h := float32(r.IntN(5) + 1)
		n := newNode(x, y, w, h)
		nodes = append(nodes, n)
		q.Insert(n)
	}

	c.Equal(200, q.Size())

	// Each query must return exactly the nodes, at least one, that a linear scan finds.
	checkFound := func(found []*node, want func(n *node) bool) {
		var count int
		for _, n := range nodes {
			if want(n) {
				count++
				c.True(slices.Contains(found, n), "missing node %v", n.Rect)
			}
		}
		c.NotEqual(0, count)
		c.Equal(count, len(found))
	}

	testPoint := geom.NewPoint(50.5, 53.5)
	checkFound(q.FindContainsPoint(testPoint), func(n *node) bool { return testPoint.In(n.Rect) })

	testRect := geom.NewRect(25, 25, 50, 50)
	checkFound(q.FindIntersects(testRect), func(n *node) bool { return n.Intersects(testRect) })

	smallRect := geom.NewRect(50.25, 53.25, 0.5, 0.5)
	checkFound(q.FindContainsRect(smallRect), func(n *node) bool { return n.Contains(smallRect) })

	containedBy := q.FindContainedByRect(geom.NewRect(0, 0, 500, 500))
	c.Equal(200, len(containedBy)) // All nodes should be contained

	removeCount := 0
	for i, n := range nodes {
		if i%3 == 0 { // Remove every third node
			q.Remove(n)
			removeCount++
		}
	}
	c.Equal(200-removeCount, q.Size())

	q.Reorganize()
	c.Equal(200-removeCount, q.Size())
}

func TestInsertRejectsEmptyOrNonFiniteBounds(t *testing.T) {
	c := check.New(t)
	q := &quadtree.QuadTree[*node]{}

	inf := float32(math.Inf(1))
	nan := float32(math.NaN())
	for _, n := range []*node{
		newNode(10, 10, 0, 5),
		newNode(10, 10, 5, 0),
		newNode(10, 10, 0, 0),
		newNode(nan, 10, 5, 5),
		newNode(10, nan, 5, 5),
		newNode(10, 10, nan, 5),
		newNode(10, 10, 5, nan),
		newNode(-inf, 10, 5, 5),
		newNode(10, inf, 5, 5),
		newNode(10, 10, inf, 5),
		newNode(10, 10, 5, inf),
		newNode(math.MaxFloat32, 10, math.MaxFloat32, 5), // Finite, but the right edge overflows
	} {
		c.False(q.Insert(n), "bounds %v", n.Rect)
	}
	c.Equal(0, q.Size())
	c.Equal(0, len(q.All()))

	c.True(q.Insert(newNode(10, 10, 5, 5)))
	c.Equal(1, q.Size())
}

func TestTreeOperationsWithSingleNode(t *testing.T) {
	c := check.New(t)
	q := &quadtree.QuadTree[*node]{}

	n := newNode(5, 5, 10, 10)
	q.Insert(n)

	c.True(q.ContainsPoint(geom.NewPoint(10, 10)))
	c.False(q.ContainsPoint(geom.NewPoint(20, 20)))

	c.True(q.ContainsRect(geom.NewRect(6, 6, 5, 5)))
	c.False(q.ContainsRect(geom.NewRect(0, 0, 20, 20)))

	c.True(q.Intersects(geom.NewRect(0, 0, 10, 10)))
	c.False(q.Intersects(geom.NewRect(20, 20, 5, 5)))

	c.True(q.ContainedByRect(geom.NewRect(0, 0, 20, 20)))
	c.False(q.ContainedByRect(geom.NewRect(6, 6, 5, 5)))

	found := q.FindContainsPoint(geom.NewPoint(10, 10))
	c.Equal(1, len(found))
	c.Equal(n, found[0])

	found = q.FindContainsRect(geom.NewRect(6, 6, 5, 5))
	c.Equal(1, len(found))
	c.Equal(n, found[0])

	intersecting := q.FindIntersects(geom.NewRect(0, 0, 10, 10))
	c.Equal(1, len(intersecting))
	c.Equal(n, intersecting[0])

	contained := q.FindContainedByRect(geom.NewRect(0, 0, 20, 20))
	c.Equal(1, len(contained))
	c.Equal(n, contained[0])
}

func TestInternalNodeMethods(t *testing.T) {
	c := check.New(t)
	q := &quadtree.QuadTree[*node]{}

	baseNodes := []*node{
		newNode(10, 10, 5, 5),
		newNode(20, 10, 5, 5),
		newNode(10, 20, 5, 5),
		newNode(20, 20, 5, 5),
	}

	for _, n := range baseNodes {
		q.Insert(n)
	}

	// Add enough nodes to force subdivision
	for i := range quadtree.DefaultQuadTreeThreshold {
		x := 10 + float32(i%4)*2.5
		y := 10 + float32(i/4)*2.5
		q.Insert(newNode(x, y, 1, 1))
	}

	noIntersectRect := geom.NewRect(100, 100, 5, 5)
	c.False(q.Intersects(noIntersectRect))

	noContainRect := geom.NewRect(5, 5, 2, 2)
	c.False(q.ContainedByRect(noContainRect))

	edgeRect := geom.NewRect(9, 9, 1, 1) // Touches the corner of the nodes at (10, 10) without overlapping them
	c.False(q.Intersects(edgeRect))

	edgeContainRect := geom.NewRect(10, 10, 1, 1) // Exactly the bounds of the first small node
	c.True(q.ContainedByRect(edgeContainRect))
}

func TestCoverageGaps(t *testing.T) {
	c := check.New(t)
	q := &quadtree.QuadTree[*node]{}

	q.Threshold = quadtree.MinQuadTreeThreshold
	for i := range quadtree.MinQuadTreeThreshold + 1 {
		q.Insert(newNode(float32(i), 0, 1, 1))
	}
	c.True(q.Size() > 0)

	q.Clear()

	q.Insert(newNode(50, 50, 10, 10))

	c.False(q.Intersects(geom.NewRect(0, 0, 10, 10)))

	c.False(q.ContainedByRect(geom.NewRect(55, 55, 2, 2)))

	// Add enough nodes to force subdivision
	for i := range quadtree.DefaultQuadTreeThreshold + 5 {
		x := 50 + float32(i%5)*2
		y := 50 + float32(i/5)*2
		q.Insert(newNode(x, y, 1, 1))
	}

	alwaysFalseMatcher := &alwaysFalseMatcher{}

	c.False(q.MatchedIntersects(alwaysFalseMatcher, geom.NewRect(50, 50, 20, 20)))
	c.False(q.MatchedContainsRect(alwaysFalseMatcher, geom.NewRect(51, 51, 1, 1)))
	c.False(q.MatchedContainedByRect(alwaysFalseMatcher, geom.NewRect(45, 45, 30, 30)))
}

type alwaysFalseMatcher struct{}

func (m *alwaysFalseMatcher) Matches(_ *node) bool {
	return false
}
