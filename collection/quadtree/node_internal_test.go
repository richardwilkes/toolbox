// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package quadtree

import (
	"math"
	"testing"

	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/geom"
)

type boundsNode struct {
	geom.Rect
}

func (n boundsNode) Bounds() geom.Rect { return n.Rect }

// TestSplitQuadrants verifies that splitting a node produces four correctly-sized quadrants, and that a node whose
// halves would not be smaller does not split.
func TestSplitQuadrants(t *testing.T) {
	c := check.New(t)

	inf := float32(math.Inf(1))
	for _, tc := range []struct {
		rect geom.Rect
		want [4]geom.Rect // top-left, top-right, bottom-left, bottom-right
	}{
		// Non-square, as a square would mask a width/height mix-up in the top-left child.
		{
			rect: geom.NewRect(0, 0, 1000, 10),
			want: [4]geom.Rect{
				geom.NewRect(0, 0, 500, 5),
				geom.NewRect(500, 0, 500, 5),
				geom.NewRect(0, 5, 500, 5),
				geom.NewRect(500, 5, 500, 5),
			},
		},
		// The right and bottom children must reach the parent's edges, which 0.45+0.35 and 12.03+16 fall short of.
		{
			rect: geom.NewRect(0.1, -3.97, 0.7, 32),
			want: [4]geom.Rect{
				geom.NewRect(0.1, -3.97, 0.35, 16),
				geom.NewRect(0.45, -3.97, 0.35000002, 16),
				geom.NewRect(0.1, 12.03, 0.35, 16.000002),
				geom.NewRect(0.45, 12.03, 0.35000002, 16.000002),
			},
		},
		// A root spanning more than MaxFloat32 has an infinite extent, which is halved as though it ended there.
		{
			rect: geom.NewRect(-math.MaxFloat32, 0, inf, inf),
			want: [4]geom.Rect{
				geom.NewRect(-math.MaxFloat32, 0, math.MaxFloat32, math.MaxFloat32/2),
				geom.NewRect(0, 0, inf, math.MaxFloat32/2),
				geom.NewRect(-math.MaxFloat32, math.MaxFloat32/2, math.MaxFloat32, inf),
				geom.NewRect(0, math.MaxFloat32/2, inf, inf),
			},
		},
	} {
		n := &node[boundsNode]{rect: tc.rect, contents: []boundsNode{{Rect: geom.NewRect(0, 0, 1, 1)}}}
		n.splitIfNeeded(1)
		var got [4]geom.Rect
		for i, child := range n.children {
			if child != nil {
				got[i] = child.rect
			}
		}
		c.Equal(tc.want, got, "split of %v", tc.rect)
	}

	// A child equal to its parent would take the same contents and split again without end.
	top := math.Nextafter32(math.MaxFloat32, 0)
	for _, rect := range []geom.Rect{
		geom.NewRect(top, top, inf, inf),
		geom.NewRect(0, 0, math.SmallestNonzeroFloat32, math.SmallestNonzeroFloat32),
	} {
		n := &node[boundsNode]{
			rect:     rect,
			contents: []boundsNode{{Rect: geom.NewRect(0, 0, min(rect.Width, 1), min(rect.Height, 1))}},
		}
		n.splitIfNeeded(1)
		c.True(n.isLeaf(), "cell %v split", rect)
	}
}

// TestStrandedNodesDoNotCountTowardRebuild verifies that a node a rebuild leaves outside the root, here one on the
// root's edge whose width is too small to register at its X, counts toward the next rebuild neither while present nor
// once removed.
func TestStrandedNodesDoNotCountTowardRebuild(t *testing.T) {
	c := check.New(t)
	q := &QuadTree[*boundsNode]{Threshold: MinQuadTreeThreshold}
	edge := &boundsNode{Rect: geom.NewRect(7.44, 2, 1e-7, 1)}
	for _, n := range []*boundsNode{
		{Rect: geom.NewRect(7.4, 2.08, 0.04, 1.68)},
		{Rect: geom.NewRect(4.05, 1.1, 1.2, 0.78)},
		{Rect: geom.NewRect(4.25, 8.91, 1.9, 0.43)},
		{Rect: geom.NewRect(2.25, 4.35, 0.22, 0.31)},
		edge,
	} {
		q.Insert(n)
	}
	c.Equal(1, len(q.outside))
	root := q.root
	for i := range MinQuadTreeThreshold {
		q.Insert(&boundsNode{Rect: geom.NewRect(float32(100+i), 100, 1, 1)})
	}
	c.True(q.root == root, "rebuilt")
	q.Remove(edge)
	q.Insert(&boundsNode{Rect: geom.NewRect(99, 100, 1, 1)})
	c.True(q.root != root, "not rebuilt")
}

// TestThresholdAppliesToExistingCells verifies that a cell built before a change to QuadTree.Threshold splits by the
// new value.
func TestThresholdAppliesToExistingCells(t *testing.T) {
	c := check.New(t)
	q := &QuadTree[boundsNode]{}
	for i := range DefaultQuadTreeThreshold + 6 {
		q.Insert(boundsNode{Rect: geom.NewRect(float32(i%10)*10, float32(i/10)*10, 1, 1)})
	}
	q.Threshold = MinQuadTreeThreshold
	for i := range 30 {
		q.Insert(boundsNode{Rect: geom.NewRect(1+float32(i%6)/10, 1+float32(i/6)/10, 0.05, 0.05)})
	}
	pt := geom.NewPoint(1.01, 1.01)
	var leaf *node[boundsNode]
	for n := q.root; n != nil; {
		leaf, n = n, nil
		for _, child := range leaf.children {
			if child != nil && pt.In(child.rect) {
				n = child
				break
			}
		}
	}
	c.True(len(leaf.contents) <= MinQuadTreeThreshold, "leaf holds %d nodes", len(leaf.contents))
}

// TestGrowingContentRebuildsRarely verifies that nodes inserted ever further past the root's bounds trigger a number of
// rebuilds logarithmic in the number of nodes, rather than one every Threshold+1 nodes.
func TestGrowingContentRebuildsRarely(t *testing.T) {
	c := check.New(t)
	q := &QuadTree[boundsNode]{}
	var rebuilds int
	root := q.root
	for i := range 64 * DefaultQuadTreeThreshold {
		q.Insert(boundsNode{Rect: geom.NewRect(0, float32(i*20), 100, 18)})
		if q.root != root {
			rebuilds++
			root = q.root
		}
	}
	// Doubling the root's height each time takes about log2(64) = 6 rebuilds; one every Threshold+1 nodes takes 63.
	c.True(rebuilds <= 8, "%d rebuilds", rebuilds)
}

// TestStraddlingContentsAccumulate verifies the degenerate-input behavior described on splitIfNeeded and QuadTree:
// objects straddling a cell's center line fit none of the children, so they pile into a single cell that cannot
// subdivide further, and queries over that cell still return correct results.
func TestStraddlingContentsAccumulate(t *testing.T) {
	c := check.New(t)

	const threshold = 4
	n := &node[boundsNode]{rect: geom.NewRect(0, 0, 100, 100)}
	// Every object is centered on the cell's center (50, 50), so none can descend into a child regardless of count.
	const count = 3 * threshold
	for i := range count {
		half := float32(i + 1)
		n.insert(boundsNode{Rect: geom.NewRect(50-half, 50-half, 2*half, 2*half)}, threshold)
	}

	// The cell subdivided once (it is no longer a leaf), but every object stayed behind, so the children are empty
	// leaves and contents holds them all.
	c.False(n.isLeaf())
	c.Equal(count, len(n.contents))
	for _, child := range n.children {
		c.True(child.isLeaf())
		c.Equal(0, len(child.contents))
	}

	// Despite the degeneracy, a query over the cell still returns every matching object.
	c.Equal(count, len(n.findContainsPoint(geom.NewPoint(50, 50), nil)))
}
