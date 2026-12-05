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

	"github.com/richardwilkes/toolbox/v2/geom"
	"github.com/richardwilkes/toolbox/v2/xmath"
)

const (
	// DefaultQuadTreeThreshold is the threshold used when QuadTree.Threshold is below MinQuadTreeThreshold.
	DefaultQuadTreeThreshold = 64
	// MinQuadTreeThreshold is the minimum allowed threshold.
	MinQuadTreeThreshold = 4
)

// Node defines the methods an object stored in a QuadTree must implement.
type Node interface {
	// Bounds returns the node's bounding rectangle.
	Bounds() geom.Rect
	comparable
}

// Matcher is used to match nodes.
type Matcher[N Node] interface {
	// Matches returns true if the node matches.
	Matches(n N) bool
}

// QuadTree stores two-dimensional nodes for fast lookup.
//
// Each node is stored in the deepest cell that fully contains its Bounds(). A node whose bounds straddle a cell's
// center line cannot descend into any of its four children, so it stays in that cell. Input that concentrates many
// overlapping or center-crossing nodes in one region, or nodes that are large relative to the tree's bounds, therefore
// piles up in a single cell that cannot subdivide further, degrading queries over that region toward O(n). This is
// inherent to storing whole rectangles rather than points: keep node bounds small relative to the tree and spread out
// to preserve the expected logarithmic behavior.
type QuadTree[N Node] struct {
	root    *node[N]
	outside []N
	// Threshold is the number of nodes a cell may hold before it subdivides. Values below MinQuadTreeThreshold are
	// treated as DefaultQuadTreeThreshold.
	Threshold int
	count     int
	// outside[:stranded] holds the nodes the last rebuild left outside; Insert does not count them toward the next
	// rebuild.
	stranded int
}

// Size returns the number of nodes contained within the QuadTree.
func (q *QuadTree[N]) Size() int {
	return q.count
}

func (q *QuadTree[N]) threshold() int {
	if q.Threshold < MinQuadTreeThreshold {
		return DefaultQuadTreeThreshold
	}
	return q.Threshold
}

// Insert a node, returning true if it was accepted. A node whose bounds are empty, or have a NaN or infinite edge, is
// rejected. An accepted node's Bounds() must not change until it is removed.
func (q *QuadTree[N]) Insert(n N) bool {
	rect := n.Bounds()
	if rect.Empty() || !finite(rect) {
		return false
	}
	q.count++
	if q.root != nil && q.root.rect.Contains(rect) {
		q.root.insert(n, q.threshold())
	} else {
		q.outside = append(q.outside, n)
		if len(q.outside)-q.stranded > q.threshold() {
			q.reorganize(true)
		}
	}
	return true
}

// Remove a node.
func (q *QuadTree[N]) Remove(n N) {
	for i, one := range q.outside {
		if one != n {
			continue
		}
		if i < q.stranded {
			// Keep the stranded nodes in front by moving the last of them into the hole.
			q.stranded--
			q.outside[i] = q.outside[q.stranded]
			i = q.stranded
		}
		q.outside[i] = q.outside[len(q.outside)-1]
		var zero N
		q.outside[len(q.outside)-1] = zero
		q.outside = q.outside[:len(q.outside)-1]
		q.count--
		return
	}
	if q.root != nil {
		if q.root.remove(n) {
			q.count--
		}
	}
}

// All returns all nodes.
func (q *QuadTree[N]) All() []N {
	all := make([]N, 0, q.count)
	all = append(all, q.outside...)
	if q.root != nil {
		all = q.root.all(all)
	}
	return all
}

// Reorganize rebuilds the QuadTree so that its root bounds fit its current contents.
func (q *QuadTree[N]) Reorganize() {
	q.reorganize(false)
}

// reorganize rebuilds the QuadTree. If grow is true, each side of the contents' bounds that lies past the current
// root's is pushed out by the bounds' extent along that axis, so contents that keep growing in one direction cause
// only a logarithmic number of rebuilds.
func (q *QuadTree[N]) reorganize(grow bool) {
	all := q.All()
	inf := float32(math.Inf(1))
	left, top, right, bottom := inf, inf, -inf, -inf
	for _, one := range all {
		bounds := one.Bounds()
		left = min(left, bounds.X)
		top = min(top, bounds.Y)
		right = max(right, bounds.Right())
		bottom = max(bottom, bounds.Bottom())
	}
	if grow && q.root != nil {
		left, right = extend(left, right, q.root.rect.X, q.root.rect.Right())
		top, bottom = extend(top, bottom, q.root.rect.Y, q.root.rect.Bottom())
	}
	q.root = nil
	q.outside = nil
	if len(all) > 0 {
		rect := geom.NewRect(left, top, right-left, bottom-top)
		// Rounding the width or height can leave the right or bottom edge short of the extent. The rounding error is
		// at most half a step, so one step up restores it.
		if rect.Right() < right {
			rect.Width = math.Nextafter32(rect.Width, inf)
		}
		if rect.Bottom() < bottom {
			rect.Height = math.Nextafter32(rect.Height, inf)
		}
		q.root = &node[N]{rect: rect}
		threshold := q.threshold()
		for _, one := range all {
			// Remove and queries prune by cell bounds, so nodes the root does not contain stay outside, as in Insert.
			// Those include a node on the root's edge whose width or height is too small to register at its coordinate.
			if rect.Contains(one.Bounds()) {
				q.root.insert(one, threshold)
			} else {
				q.outside = append(q.outside, one)
			}
		}
	}
	q.stranded = len(q.outside)
}

// extend pushes each end of the span from lo to hi that lies past the span from prevLo to prevHi out by the span's
// length, unless the result would overflow.
func extend(lo, hi, prevLo, prevHi float32) (newLo, newHi float32) {
	span := hi - lo
	newLo, newHi = lo, hi
	if lo < prevLo {
		newLo -= span
	}
	if hi > prevHi {
		newHi += span
	}
	if xmath.IsInf(newHi-newLo, 0) {
		return lo, hi
	}
	return newLo, newHi
}

// finite returns true if the rect's edges are all finite.
func finite(r geom.Rect) bool {
	for _, v := range [...]float32{r.X, r.Y, r.Right(), r.Bottom()} {
		if xmath.IsNaN(v) || xmath.IsInf(v, 0) {
			return false
		}
	}
	return true
}

// Clear removes all nodes.
func (q *QuadTree[N]) Clear() {
	q.count = 0
	q.root = nil
	q.outside = nil
	q.stranded = 0
}

// ContainsPoint returns true if at least one node contains the point.
func (q *QuadTree[N]) ContainsPoint(pt geom.Point) bool {
	if q.root != nil {
		if q.root.containsPoint(pt) {
			return true
		}
	}
	for _, one := range q.outside {
		if pt.In(one.Bounds()) {
			return true
		}
	}
	return false
}

// FindContainsPoint returns the nodes that contain the point.
func (q *QuadTree[N]) FindContainsPoint(pt geom.Point) []N {
	var result []N
	if q.root != nil {
		result = q.root.findContainsPoint(pt, result)
	}
	for _, one := range q.outside {
		if pt.In(one.Bounds()) {
			result = append(result, one)
		}
	}
	return result
}

// MatchedContainsPoint returns true if at least one node accepted by the matcher contains the point.
func (q *QuadTree[N]) MatchedContainsPoint(matcher Matcher[N], pt geom.Point) bool {
	if q.root != nil {
		if q.root.matchedContainsPoint(matcher, pt) {
			return true
		}
	}
	for _, one := range q.outside {
		if pt.In(one.Bounds()) && matcher.Matches(one) {
			return true
		}
	}
	return false
}

// FindMatchedContainsPoint returns the nodes accepted by the matcher that contain the point.
func (q *QuadTree[N]) FindMatchedContainsPoint(matcher Matcher[N], pt geom.Point) []N {
	var result []N
	if q.root != nil {
		result = q.root.findMatchedContainsPoint(matcher, pt, result)
	}
	for _, one := range q.outside {
		if pt.In(one.Bounds()) && matcher.Matches(one) {
			result = append(result, one)
		}
	}
	return result
}

// Intersects returns true if at least one node intersects the rect.
func (q *QuadTree[N]) Intersects(rect geom.Rect) bool {
	if q.root != nil {
		if q.root.intersects(rect) {
			return true
		}
	}
	for _, one := range q.outside {
		if one.Bounds().Intersects(rect) {
			return true
		}
	}
	return false
}

// FindIntersects returns the nodes that intersect the rect.
func (q *QuadTree[N]) FindIntersects(rect geom.Rect) []N {
	var result []N
	if q.root != nil {
		result = q.root.findIntersects(rect, result)
	}
	for _, one := range q.outside {
		if one.Bounds().Intersects(rect) {
			result = append(result, one)
		}
	}
	return result
}

// MatchedIntersects returns true if at least one node accepted by the matcher intersects the rect.
func (q *QuadTree[N]) MatchedIntersects(matcher Matcher[N], rect geom.Rect) bool {
	if q.root != nil {
		if q.root.matchedIntersects(matcher, rect) {
			return true
		}
	}
	for _, one := range q.outside {
		if one.Bounds().Intersects(rect) && matcher.Matches(one) {
			return true
		}
	}
	return false
}

// FindMatchedIntersects returns the nodes accepted by the matcher that intersect the rect.
func (q *QuadTree[N]) FindMatchedIntersects(matcher Matcher[N], rect geom.Rect) []N {
	var result []N
	if q.root != nil {
		result = q.root.findMatchedIntersects(matcher, rect, result)
	}
	for _, one := range q.outside {
		if one.Bounds().Intersects(rect) && matcher.Matches(one) {
			result = append(result, one)
		}
	}
	return result
}

// ContainsRect returns true if at least one node contains the rect.
func (q *QuadTree[N]) ContainsRect(rect geom.Rect) bool {
	if q.root != nil {
		if q.root.containsRect(rect) {
			return true
		}
	}
	for _, one := range q.outside {
		if one.Bounds().Contains(rect) {
			return true
		}
	}
	return false
}

// FindContainsRect returns the nodes that contain the rect.
func (q *QuadTree[N]) FindContainsRect(rect geom.Rect) []N {
	var result []N
	if q.root != nil {
		result = q.root.findContainsRect(rect, result)
	}
	for _, one := range q.outside {
		if one.Bounds().Contains(rect) {
			result = append(result, one)
		}
	}
	return result
}

// MatchedContainsRect returns true if at least one node accepted by the matcher contains the rect.
func (q *QuadTree[N]) MatchedContainsRect(matcher Matcher[N], rect geom.Rect) bool {
	if q.root != nil {
		if q.root.matchedContainsRect(matcher, rect) {
			return true
		}
	}
	for _, one := range q.outside {
		if one.Bounds().Contains(rect) && matcher.Matches(one) {
			return true
		}
	}
	return false
}

// FindMatchedContainsRect returns the nodes accepted by the matcher that contain the rect.
func (q *QuadTree[N]) FindMatchedContainsRect(matcher Matcher[N], rect geom.Rect) []N {
	var result []N
	if q.root != nil {
		result = q.root.findMatchedContainsRect(matcher, rect, result)
	}
	for _, one := range q.outside {
		if one.Bounds().Contains(rect) && matcher.Matches(one) {
			result = append(result, one)
		}
	}
	return result
}

// ContainedByRect returns true if at least one node is contained by the rect.
func (q *QuadTree[N]) ContainedByRect(rect geom.Rect) bool {
	if q.root != nil {
		if q.root.containedByRect(rect) {
			return true
		}
	}
	for _, one := range q.outside {
		if rect.Contains(one.Bounds()) {
			return true
		}
	}
	return false
}

// FindContainedByRect returns the nodes that are contained by the rect.
func (q *QuadTree[N]) FindContainedByRect(rect geom.Rect) []N {
	var result []N
	if q.root != nil {
		result = q.root.findContainedByRect(rect, result)
	}
	for _, one := range q.outside {
		if rect.Contains(one.Bounds()) {
			result = append(result, one)
		}
	}
	return result
}

// MatchedContainedByRect returns true if at least one node accepted by the matcher is contained by the rect.
func (q *QuadTree[N]) MatchedContainedByRect(matcher Matcher[N], rect geom.Rect) bool {
	if q.root != nil {
		if q.root.matchedContainedByRect(matcher, rect) {
			return true
		}
	}
	for _, one := range q.outside {
		if rect.Contains(one.Bounds()) && matcher.Matches(one) {
			return true
		}
	}
	return false
}

// FindMatchedContainedByRect returns the nodes accepted by the matcher that are contained by the rect.
func (q *QuadTree[N]) FindMatchedContainedByRect(matcher Matcher[N], rect geom.Rect) []N {
	var result []N
	if q.root != nil {
		result = q.root.findMatchedContainedByRect(matcher, rect, result)
	}
	for _, one := range q.outside {
		if rect.Contains(one.Bounds()) && matcher.Matches(one) {
			result = append(result, one)
		}
	}
	return result
}
