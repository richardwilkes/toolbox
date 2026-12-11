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
	"cmp"
	"maps"
	"math"
	"math/bits"
	"slices"
	"sort"

	"github.com/richardwilkes/toolbox/v3/collection/quadtree"
	"github.com/richardwilkes/toolbox/v3/geom"
	"github.com/richardwilkes/toolbox/v3/xmath"
)

const (
	// pointEpsilonRatio is the fraction of a scene's finest meaningful dimension used as the point comparison
	// tolerance, so that results stay consistent as a scene is scaled.
	pointEpsilonRatio = 0.0001
	// extentNoiseRatio is the fraction of a scene's overall extent used as a floor for the point comparison tolerance,
	// keeping it above the float32 rounding noise of a Visibility's scene-local coordinates, which is proportional to
	// that extent. The ratio is 8.4 to 16.8 float32 ULPs of the extent.
	extentNoiseRatio = 1e-6
	// minPointEpsilon is the floor for the point comparison tolerance, used when a scene has no measurable extent.
	minPointEpsilon = 1e-6
	// minAngleEpsilon is the floor, in degrees, for the tolerance angleEpsilon returns. It covers the quantization of
	// float32 angles.
	minAngleEpsilon = 0.0001
	// parallelEpsilonSqrd is the square of the largest sine of the angle between two lines that still counts as
	// parallel.
	parallelEpsilonSqrd = 1e-12
)

// Visibility holds state for computing a visibility polygon. It is immutable once created, so it is safe for concurrent
// use.
type Visibility struct {
	lines    []geom.Line // In scene-local coordinates.
	bounds   geom.Rect   // In scene-local coordinates.
	world    geom.Rect   // The bounds as the caller supplied them.
	offset   geom.Point  // World coordinates are scene-local coordinates plus this offset.
	epsilon  float32
	angleEps float32 // In degrees.
}

// New creates a Visibility object.
//
// If bounds is empty, or has a NaN or infinite coordinate, PolygonFrom returns nil for every view point.
//
// The obstructions must not intersect each other, which is not verified. If they do, pass the result of
// BreakIntersections instead.
func New(bounds geom.Rect, obstructions []geom.Line) *Visibility {
	if !finite(bounds.Point) || !finite(geom.NewPoint(bounds.Right(), bounds.Bottom())) {
		bounds = geom.Rect{}
	}
	// Working relative to the center of the bounds keeps the float32 rounding noise proportional to the scene's extent
	// rather than to its distance from the origin.
	offset := bounds.Center()
	if !finite(offset) {
		offset = geom.Point{}
	}
	local := bounds
	local.Point = local.Point.Sub(offset)
	// The tolerance tracks the smaller dimension, so that an elongated bounds does not have its short dimension
	// swallowed, while the noise floor tracks the larger, which bounds the rounding error of scene-local coordinates.
	epsilon := pointEpsilon(float64(min(bounds.Width, bounds.Height)), float64(max(bounds.Width, bounds.Height)))
	v := &Visibility{
		lines:    make([]geom.Line, len(obstructions)),
		bounds:   local,
		world:    bounds,
		offset:   offset,
		epsilon:  epsilon,
		angleEps: angleEpsilon(epsilon, xmath.Hypot(bounds.Width, bounds.Height)),
	}
	for i, line := range obstructions {
		v.lines[i] = geom.NewLine(line.Start.Sub(offset), line.End.Sub(offset))
	}
	return v
}

// BreakIntersections breaks the lines at their intersections, returning a new slice of lines that do not intersect.
// Collinear lines that overlap are split at the ends of the shared portions, each of which is returned only once.
//
// Points are compared within a tolerance derived from the dimensions of the input's bounding box, as New derives its
// own from the bounds, applied to each axis independently. A line is not cut at a crossing within the tolerance of one
// of its endpoints; the other line is cut at that endpoint instead, or, when the crossing or that endpoint is also
// within the tolerance of one of the other line's endpoints, the two endpoints are merged. Cut points of a line within
// the tolerance of each other are merged too. Merged points, and endpoints another line is cut at, move to one point
// for every line that has them: one of them, or a crossing near one. When each is an endpoint of a single line with the
// same lone crossing near it, they move onto that crossing, which shortens their lines without turning any. Otherwise
// they move wherever leaves the fewest crossings and, of those, moves the lines least. A line overshooting another by
// less than the tolerance therefore ends exactly on it, and lines that share an endpoint go on sharing it.
//
// An endpoint or cut point lying beside a line to within the float32 resolution of the line's coordinates meets it,
// since cutting a line at a crossing rounded to float32 could otherwise carry a piece of one across the other. Moving
// points, and cutting a line at a point off it, turns lines, which can carry one across or onto another within the
// tolerance of it. Each such crossing or overlap is resolved by cutting one piece at an endpoint of the other, or
// merging two of their endpoints, until none is left that can be resolved that way.
//
// Lines with a NaN or infinite coordinate are dropped, as are lines and fragments whose endpoints are within the
// tolerance of each other. Every endpoint returned is an endpoint of the input or a crossing computed in float64 from
// the input's coordinates. A line that meets no other is returned unchanged unless nothing else resolves a crossing or
// overlap the moves leave it with.
func BreakIntersections(lines []geom.Line) []geom.Line {
	finiteLines := make([]geom.Line, 0, len(lines))
	minX, minY := float32(math.Inf(1)), float32(math.Inf(1))
	maxX, maxY := float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, line := range lines {
		// A NaN or infinite coordinate would poison the tolerance derived for every other line.
		if !finite(line.Start) || !finite(line.End) {
			continue
		}
		finiteLines = append(finiteLines, line)
		minX = min(minX, line.Start.X, line.End.X)
		minY = min(minY, line.Start.Y, line.End.Y)
		maxX = max(maxX, line.Start.X, line.End.X)
		maxY = max(maxY, line.Start.Y, line.End.Y)
	}
	if len(finiteLines) == 0 {
		return finiteLines
	}
	// As in New, the tolerance tracks the finer dimension of the input's bounding box, so that short geometry
	// PolygonFrom could resolve is not dropped.
	spanX := float64(maxX) - float64(minX)
	spanY := float64(maxY) - float64(minY)
	eps := pointEpsilon(min(spanX, spanY), max(spanX, spanY))
	work := make([]geom.Line, 0, len(finiteLines))
	// bounds holds each line's padded bounds, lengths its length, and reach the float32 resolution of its largest
	// coordinate.
	bounds := make([]geom.Rect, 0, len(finiteLines))
	lengths := make([]float64, 0, len(finiteLines))
	reach := make([]float64, 0, len(finiteLines))
	seen := newLineIndex(len(finiteLines))
	for _, line := range finiteLines {
		// A line shorter than the tolerance obstructs nothing, but would still cut the lines it meets.
		if line.Start.EqualWithin(line.End, eps) {
			continue
		}
		// Dropping duplicates returns their shared portion once.
		if seen.add(work, line, false) != len(work) {
			continue
		}
		work = append(work, line)
		bounds = append(bounds, line.Bounds())
		dx := float64(line.End.X) - float64(line.Start.X)
		dy := float64(line.End.Y) - float64(line.Start.Y)
		lengths = append(lengths, math.Sqrt(dx*dx+dy*dy))
		reach = append(reach, resolution(line))
	}
	// A line whose padded bounds overflow is not indexed, and is a candidate for every line instead.
	finder, unindexed := newLineFinder(bounds)
	// First pass: visit every intersecting pair from both sides, recording single-point crossings as cut points and
	// joining collinear overlapping lines into groups with a union-find, since the pieces of an overlap have to be
	// carved identically for every line that contains them.
	parent := make([]int, len(work))
	for i := range parent {
		parent[i] = i
	}
	find := func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	cuts := make([]geom.Point, 0, len(work)*2)
	cutRanges := make([][2]int, len(work))
	// A line is not cut at a crossing within the tolerance of one of its endpoints, but ignoring the crossing would
	// leave the line overshooting the other, or the two still crossing when it is that close to an endpoint of both, so
	// the other line is cut at that endpoint instead, or the two endpoints are merged. Vertices are tracked by
	// position, so merging one moves it for every line that has it. verts numbers them, and vertices holds what is
	// known of each, such as the crossings near it, which decide where it ends up once every crossing has been seen.
	type vertexInfo struct {
		at       []geom.Point // The crossings near the vertex.
		incident []int        // The lines that end or are cut at the vertex.
		to       geom.Point   // Where the vertex has moved, if moved is set.
		parent   int32        // The vertex it was merged into, or itself.
		root     int32        // The vertex leading its group, once the groups are made.
		degree   int32        // How many lines end at the vertex.
		pinned   bool         // Whether the vertex must not move onto one of the crossings near it.
		moved    bool
	}
	var verts pointIndex
	var vertices []vertexInfo
	// vertex returns the number of the vertex at pt, adding it if it is new.
	vertex := func(pt geom.Point) int {
		v := verts.add(pt)
		if v == len(vertices) {
			vertices = append(vertices, vertexInfo{parent: int32(v)})
		}
		return v
	}
	// leader returns the vertex leading the group v was merged into.
	leader := func(v int) int {
		for int(vertices[v].parent) != v {
			vertices[v].parent = vertices[vertices[v].parent].parent
			v = int(vertices[v].parent)
		}
		return v
	}
	merge := func(a, b int) {
		if v, w := leader(a), leader(b); v != w {
			vertices[w].parent = int32(v)
		}
	}
	// note records the crossing pt as near the vertex at at, whose number it returns. A vertex keeps the signs its zero
	// coordinates had when it last gained a crossing or was pinned.
	note := func(at, pt geom.Point) int {
		v := vertex(at)
		if c := &vertices[v]; !slices.Contains(c.at, pt) {
			c.at = append(c.at, pt)
			verts.pts[v] = at
		}
		return v
	}
	grouped := false
	var touches []geom.Point
	// standIn pairs a crossing with end, the point a line is cut at in its place: another line's endpoint (once the
	// moves are settled, where that ends up), or the point off the line that the crossing was merged onto.
	type standIn struct {
		crossing, end geom.Point
	}
	// pairs lists, by index, each line with each other line it is intersected with, and cutBy the line whose crossing
	// gave each cut. stoodIn lists, for each line, the crossings it is cut at another line's endpoint in place of.
	var pairs []int32
	pairEnds := make([]int, len(work))
	var cutBy []int32
	var stoodIn [][]standIn
	// candidates holds the lines whose padded bounds meet those of the line at hand, by index, in order, with the
	// unindexed ones last. The order decides which of several points that are as good as each other wins.
	var candidates []int32
	for i, line := range work {
		from := len(cuts)
		candidates = append(finder.appendMeeting(candidates[:0], bounds[i]), unindexed...)
		for _, at := range candidates {
			j := int(at)
			if j == i {
				continue
			}
			candidate := work[j]
			// Intersecting each pair in the same order from both sides gives both lines the identical crossing.
			a, b := line, candidate
			if j < i {
				a, b = b, a
			}
			// Nothing below finds anything for two lines when either stays farther from the line through the other
			// than any point of one can lie from the other and still count as meeting it or lying beside it: a cut
			// point lies within the tolerance of its line, and beside another within that line's resolution. Most
			// lines whose bounds meet are that far apart.
			margin := 2*float64(eps) + 4*(reach[i]+reach[j])
			pts, count, apart := intersectUnlessApart(a.Start, a.End, b.Start, b.End, margin*lengths[min(i, j)],
				margin*lengths[max(i, j)])
			if apart {
				continue
			}
			pairs = append(pairs, at)
			if count == 2 {
				ri, rj := find(i), find(j)
				if ri != rj {
					if ri < rj {
						parent[rj] = ri
					} else {
						parent[ri] = rj
					}
					grouped = true
				}
				continue
			}
			// Cutting a line at a crossing rounded to float32 can shift its pieces across the endpoint of a line ending
			// within that rounding error of it, so such an endpoint is treated as a crossing near that endpoint. One
			// within the tolerance of the actual crossing is handled along with it.
			touches = appendBeside(appendBeside(append(touches[:0], pts[:count]...), a, reach[min(i, j)], b.Start, b.End), b,
				reach[max(i, j)], a.Start, a.End)
			for k, pt := range touches {
				if k >= count && count != 0 && pt.EqualWithin(pts[0], eps) {
					continue
				}
				mine, nearMine := nearestEnd(line, pt, eps)
				theirs, nearTheirs := nearestEnd(candidate, pt, eps)
				switch {
				case !nearTheirs:
					// When the crossing is near this line's endpoint alone, the other line is cut there, from its side.
					if !nearMine {
						cuts = append(cuts, pt)
						cutBy = append(cutBy, int32(j))
					}
				case nearMine:
					if mine != theirs {
						v := note(mine, pt)
						merge(v, note(theirs, pt))
					}
				default:
					v := note(theirs, pt)
					// collectLines would drop a cut within the tolerance of this line's own endpoint. This line's
					// endpoint can lie farther than the tolerance from the crossing, so it must not move onto it.
					if end, ok := nearestEnd(line, theirs, eps); ok {
						w := vertex(end)
						verts.pts[w] = end
						vertices[w].pinned = true
						merge(w, v)
					} else {
						cuts = append(cuts, theirs)
						cutBy = append(cutBy, int32(j))
						if stoodIn == nil {
							stoodIn = make([][]standIn, len(work))
						}
						stoodIn[i] = append(stoodIn[i], standIn{crossing: pt, end: theirs})
					}
				}
			}
		}
		cutRanges[i] = [2]int{from, len(cuts)}
		pairEnds[i] = len(pairs)
	}
	// A cut point can, like an endpoint, lie beside another line to within the float32 resolution of that line's
	// coordinates, as where two lines cross beside a third running nearly parallel to one of them. The pieces ending
	// there could pass either side of the other line, so it is cut there too, unless that is within the tolerance of
	// one of its endpoints, where collectLines would drop the cut. Each line's cuts are sorted along it, so that only
	// those lying where it passes that close to another line are checked against that line, bar the ones that line gave
	// it, each of which is a cut of that line too or one of its endpoints.
	if len(cuts) != 0 {
		// along holds each line's cuts sorted along it, which cutBy is reordered to match, keys the squared distance of
		// each from the start of its line, and off how far each line's cuts lie from it at most. cuts itself keeps its
		// order, which breaks ties when a line given more cuts is sorted below.
		along := make([]geom.Point, len(cuts))
		keys := make([]float64, len(cuts))
		off := make([]float64, len(work))
		var extra [][]geom.Point
		type cutAlong struct {
			key float64
			pt  geom.Point
			by  int32
		}
		var sorted []cutAlong
		for i, line := range work {
			dx := float64(line.End.X) - float64(line.Start.X)
			dy := float64(line.End.Y) - float64(line.Start.Y)
			length := lengths[i]
			r := cutRanges[i]
			sorted = sorted[:0]
			for k := r[0]; k < r[1]; k++ {
				pt := cuts[k]
				sorted = append(sorted, cutAlong{key: distSqrd64(line.Start, pt), pt: pt, by: cutBy[k]})
				px := float64(pt.X) - float64(line.Start.X)
				py := float64(pt.Y) - float64(line.Start.Y)
				off[i] = max(off[i], math.Abs(px*dy-py*dx)/length)
			}
			slices.SortFunc(sorted, func(a, b cutAlong) int { return cmp.Compare(a.key, b.key) })
			for k, c := range sorted {
				keys[r[0]+k], along[r[0]+k], cutBy[r[0]+k] = c.key, c.pt, c.by
			}
		}
		var inReach []geom.Point
		// beside cuts line i at each cut of line j that lies beside it.
		beside := func(i, j int) {
			r := cutRanges[j]
			if r[0] == r[1] {
				return
			}
			line := work[i]
			lo, hi := keysBeside(line, lengths[i], reach[i], work[j], lengths[j], off[j])
			if lo > keys[r[1]-1] || hi < keys[r[0]] {
				return
			}
			// The first key no less than lo is found by bisection.
			k, end := r[0], r[1]
			for k < end {
				if mid := int(uint(k+end) >> 1); keys[mid] < lo {
					k = mid + 1
				} else {
					end = mid
				}
			}
			inReach = inReach[:0]
			for ; k < r[1] && keys[k] <= hi; k++ {
				if cutBy[k] != int32(i) {
					inReach = append(inReach, along[k])
				}
			}
			if len(inReach) == 0 {
				return
			}
			own, ownKeys := along[cutRanges[i][0]:cutRanges[i][1]], keys[cutRanges[i][0]:cutRanges[i][1]]
			touches = appendBeside(touches[:0], line, reach[i], inReach...)
			for _, pt := range touches {
				if _, ok := nearestEnd(line, pt, eps); ok {
					continue
				}
				key := distSqrd64(line.Start, pt)
				at, _ := slices.BinarySearch(ownKeys, key)
				for at < len(own) && ownKeys[at] == key && own[at] != pt {
					at++
				}
				if at < len(own) && own[at] == pt {
					continue
				}
				if extra == nil {
					extra = make([][]geom.Point, len(work))
				}
				if !slices.Contains(extra[i], pt) {
					extra[i] = append(extra[i], pt)
				}
			}
		}
		begin := 0
		for i, end := range pairEnds {
			for _, j := range pairs[begin:end] {
				beside(i, int(j))
			}
			begin = end
		}
		// From here on, each line's cuts are held sorted along it.
		if extra == nil {
			cuts = along
		} else {
			all := make([]geom.Point, 0, len(cuts)*2)
			for i, line := range work {
				from := len(all)
				r := cutRanges[i]
				if len(extra[i]) == 0 {
					all = append(all, along[r[0]:r[1]]...)
				} else {
					all = append(append(all, cuts[r[0]:r[1]]...), extra[i]...)
					sortAlong(line, all[from:])
				}
				cutRanges[i] = [2]int{from, len(all)}
			}
			cuts = all
		}
	}
	// collectLines drops a cut point within the tolerance of the one it last kept, but the other line is still cut at
	// the dropped one and would cross this line's pieces, so such cut points are merged, as endpoints are. None lies
	// within the tolerance of the line's own endpoints, so walking them as collectLines does finds the same ones.
	for i := range work {
		lineCuts := cuts[cutRanges[i][0]:cutRanges[i][1]]
		first := 0
		for k := 1; k < len(lineCuts); k++ {
			if !lineCuts[k].EqualWithin(lineCuts[first], eps) {
				first = k
				continue
			}
			if lineCuts[k] != lineCuts[first] {
				var pair [2]int
				for x, pt := range [2]geom.Point{lineCuts[first], lineCuts[k]} {
					// A plain crossing has no crossing of its own to move onto.
					known := len(vertices)
					if pair[x] = vertex(pt); pair[x] == known {
						vertices[known].pinned = true
					}
				}
				merge(pair[0], pair[1])
			}
		}
	}
	ends := work
	// turnCut marks the cut points that can be off their line's own crossings, and atEnd those found at another line's
	// endpoint. Once any point has moved, found holds each cut point where it was found, before the moves, and shifted
	// marks the lines with a point that has moved.
	var turnCut, atEnd, shifted []bool
	var found []geom.Point
	if len(vertices) != 0 {
		// A group of merged vertices, even a lone one, moves onto the crossing near it when each vertex is an unpinned
		// endpoint of a single line and that crossing is the only one near any of them. Each line ending there is
		// shortened along itself, and each line cut there is cut at its own crossing, so no line turns. Any other group
		// moves onto one of its vertices or a crossing near one, which turns the lines ending at a vertex that moves
		// and those cut at a vertex that ends up off their own crossings. A turned line can swing across a line it used
		// to end just short of, so the group moves where that leaves the fewest crossings and, of those, moves the
		// turned lines least in total, so that a vertex several lines share stays put rather than turning them all to
		// meet a single line.
		// cutVertex holds the number of the vertex each cut point is at, or -1 for one at none. Only those at a vertex
		// move before any are merged below.
		cutVertex := make([]int32, len(cuts))
		for i, line := range work {
			for _, pt := range [2]geom.Point{line.Start, line.End} {
				if v := verts.find(pt); v >= 0 {
					vertices[v].degree++
					vertices[v].incident = append(vertices[v].incident, i)
				}
			}
			for k := cutRanges[i][0]; k < cutRanges[i][1]; k++ {
				v := verts.find(cuts[k])
				cutVertex[k] = int32(v)
				if v >= 0 && !slices.Contains(vertices[v].incident, i) {
					vertices[v].incident = append(vertices[v].incident, i)
				}
			}
		}
		// shift marks lines as having a point that has moved.
		shift := func(lines []int) {
			if shifted == nil {
				shifted = make([]bool, len(work))
			}
			for _, i := range lines {
				shifted[i] = true
			}
		}
		// byGroup lists the vertices by the group each was merged into, the one led by vertex r being
		// byGroup[first[r]:first[r+1]].
		first := make([]int32, len(vertices)+1)
		for v := range vertices {
			r := leader(v)
			vertices[v].root = int32(r)
			first[r]++
		}
		for r := 1; r < len(first); r++ {
			first[r] += first[r-1]
		}
		byGroup := make([]int32, len(vertices))
		for v := len(vertices) - 1; v >= 0; v-- {
			r := vertices[v].root
			first[r]--
			byGroup[first[r]] = int32(v)
		}
		var pending []int32
		for r := range vertices {
			members := byGroup[first[r]:first[r+1]]
			if len(members) == 0 {
				continue
			}
			at := vertices[r].at
			trim := len(at) == 1
			for _, v := range members {
				if c := &vertices[v]; c.degree != 1 || c.pinned || !slices.Equal(c.at, at) {
					trim = false
					break
				}
			}
			switch {
			case trim:
				// A vertex already at the crossing, as where a line ends exactly on another, stays where it is.
				for _, v := range members {
					if c := &vertices[v]; !identical(verts.pts[v], at[0]) {
						c.moved, c.to = true, at[0]
						shift(c.incident)
					}
				}
			case len(members) > 1 || !vertices[r].pinned:
				pending = append(pending, int32(r))
			}
		}
		// The other groups are settled one at a time, each judged with those settled before it in place. The order is
		// fixed, as is how ties go, with the root winning any it is part of, so that every run gives the same result.
		byPosition := func(a, b geom.Point) int { return cmp.Or(cmp.Compare(a.X, b.X), cmp.Compare(a.Y, b.Y)) }
		vertexByPosition := func(a, b int32) int { return byPosition(verts.pts[a], verts.pts[b]) }
		slices.SortFunc(pending, vertexByPosition)
		resolve := func(pt geom.Point) geom.Point {
			if v := verts.find(pt); v >= 0 && vertices[v].moved {
				return vertices[v].to
			}
			return pt
		}
		// among reports whether pt is one of pts, which are sorted by position.
		among := func(pts []geom.Point, pt geom.Point) bool {
			_, found := slices.BinarySearchFunc(pts, pt, byPosition)
			return found
		}
		var cutPoints []geom.Point
		var mine, against, vary, fresh []geom.Line
		var spans, ranges, lead, trail, hit, hits, order []int
		var windows [][4]int
		var outer [][2]int
		var costs []float64
		var entries []cutEntry
		var fixedExtents, varyExtents []extent
		var fixedCounts, varyCounts, others []int32
		var repeats lineIndex
		var open [3][]extent
		// placedPoint is a point of the input as settle places it: where it ends up whatever the group does, unless it
		// is a member, which moves with the group.
		type placedPoint struct {
			pt     geom.Point
			member bool
		}
		var placed []placedPoint
		// alias maps each point merged once the groups are settled to the one it moved onto.
		var alias map[geom.Point]geom.Point
		// cutLines caches each line as the groups settled so far leave it, so that a line with many cut points is not
		// cut anew for every group near it.
		cutLines := make([]*cutLine, len(work))
		// current returns line i as the groups settled so far leave it, with place giving where its points end up.
		current := func(i int, place func(pt geom.Point) (geom.Point, bool)) *cutLine {
			if c := cutLines[i]; c != nil {
				return c
			}
			c := &cutLine{}
			c.start, _ = place(work[i].Start)
			c.end, _ = place(work[i].End)
			r := cutRanges[i]
			c.entries = make([]cutEntry, 0, r[1]-r[0])
			c.pieces = make([]geom.Line, 0, r[1]-r[0]+1)
			for k := r[0]; k < r[1]; k++ {
				pt := cuts[k]
				at := pt
				// A cut point at no vertex stays where it is until points are merged below.
				if cutVertex[k] >= 0 || len(alias) != 0 {
					at, _ = place(pt)
				}
				c.entries = append(c.entries, cutEntry{pt: at, from: pt, key: distSqrd64(c.start, at)})
			}
			// Sorting them from the order of the cuts, as collectLines does, breaks ties the same way.
			slices.SortFunc(c.entries, func(a, b cutEntry) int { return cmp.Compare(a.key, b.key) })
			c.walk(eps)
			cutLines[i] = c
			return c
		}
		// settle returns which of candidates, root among them, the group of points members moves onto. turned lists the
		// lines that end or are cut at any member, weights holds how many lines end or are cut at each member, and
		// place gives where a point of the input that is not a member ends up, and whether it is a member. The caller
		// moves the members onto the result, and settle brings what cutLines holds of the turned lines in line with
		// that.
		settle := func(root geom.Point, members, candidates []geom.Point, turned, weights []int,
			place func(pt geom.Point) (geom.Point, bool),
		) geom.Point {
			// pieces appends to dst the pieces a line is emitted as when the group moves onto to, pts holding its
			// start, end and cut points, in that order, as place places them.
			pieces := func(dst []geom.Line, pts []placedPoint, to geom.Point) []geom.Line {
				at := func(p placedPoint) geom.Point {
					if p.member {
						return to
					}
					return p.pt
				}
				cutPoints = cutPoints[:0]
				for _, p := range pts[2:] {
					cutPoints = append(cutPoints, at(p))
				}
				return collectLines(geom.NewLine(at(pts[0]), at(pts[1])), cutPoints, dst, nil, eps)
			}
			// mine[spans[t*m+k]:spans[t*m+k+1]] holds the pieces of turned[t] that can vary when the group moves onto
			// candidates[k]. Every candidate has the pieces cutLines holds of it before outer[t][0] and from
			// outer[t][1] on. A line cut at members, but ending at none, varies only from where the walk along it first
			// reaches a member, or where the group moves onto, to where it goes on as before: members lie in the
			// entries hits[ranges[t]:ranges[t+1]] of what cutLines holds of it. A line ending at a member, which is
			// rare, varies along its whole length.
			n, m := len(turned), len(candidates)
			mine, spans, outer = mine[:0], append(spans[:0], 0), outer[:0]
			hits, ranges = hits[:0], append(ranges[:0], 0)
			// adopt moves the members onto to, which it returns, bringing the turned lines in line with that: where one
			// is cut at members it is cut there instead, and one ending at a member is made anew when next needed.
			adopt := func(to geom.Point) geom.Point {
				for t, i := range turned {
					rest := hits[ranges[t]:ranges[t+1]]
					if len(rest) == 0 {
						cutLines[i] = nil
						continue
					}
					c := cutLines[i]
					entries = entries[:0]
					kept := c.entries[:0]
					for x, e := range c.entries {
						if len(rest) != 0 && rest[0] == x {
							rest = rest[1:]
							e.pt, e.key = to, distSqrd64(c.start, to)
							entries = append(entries, e)
						} else {
							kept = append(kept, e)
						}
					}
					at := firstFrom(kept, distSqrd64(c.start, to))
					c.entries = slices.Insert(kept, at, entries...)
					c.walk(eps)
				}
				return to
			}
			for _, i := range turned {
				c := current(i, place)
				hit = hit[:0]
				start, startMember := place(work[i].Start)
				end, endMember := place(work[i].End)
				if !startMember && !endMember {
					for _, v := range members {
						key := distSqrd64(c.start, v)
						for x := firstFrom(c.entries, key); x < len(c.entries) && c.entries[x].key == key; x++ {
							if _, member := place(c.entries[x].from); member && c.entries[x].pt == v {
								hit = append(hit, x)
							}
						}
					}
				}
				slices.Sort(hit)
				hits = append(hits, hit...)
				ranges = append(ranges, len(hits))
				// A lone candidate is where the group moves, whatever crossings that leaves.
				if m == 1 {
					continue
				}
				if len(hit) == 0 {
					placed = append(placed[:0], placedPoint{pt: start, member: startMember},
						placedPoint{pt: end, member: endMember})
					for _, pt := range cuts[cutRanges[i][0]:cutRanges[i][1]] {
						at, member := place(pt)
						placed = append(placed, placedPoint{pt: at, member: member})
					}
					for _, to := range candidates {
						mine = pieces(mine, placed, to)
						spans = append(spans, len(mine))
					}
					outer = append(outer, [2]int{0, len(c.pieces)})
					continue
				}
				// windows[k] holds how many pieces lie before where the line varies when the group moves onto
				// candidates[k], how many lie before where it goes on as before, and where in fresh the pieces between
				// lie.
				fresh, windows = fresh[:0], windows[:0]
				first, last := len(c.pieces), 0
				for _, to := range candidates {
					at := firstFrom(c.entries, distSqrd64(c.start, to))
					from, until := min(hit[0], at), max(hit[len(hit)-1], at)
					before := 0
					if from != 0 {
						before = c.entries[from-1].emitted
					}
					s := c.at(before)
					head, after := len(fresh), -1
					for x, h := from, 0; after < 0; x++ {
						if x == at && !to.EqualWithin(s, eps) {
							fresh = append(fresh, geom.NewLine(s, to))
							s = to
						}
						if x == len(c.entries) {
							if !c.end.EqualWithin(s, eps) {
								fresh = append(fresh, geom.NewLine(s, c.end))
							}
							after = len(c.pieces)
							break
						}
						if h < len(hit) && hit[h] == x {
							h++
						} else if pt := c.entries[x].pt; !pt.EqualWithin(s, eps) {
							fresh = append(fresh, geom.NewLine(s, pt))
							s = pt
						}
						// Past every change, the walk goes on as before once it stands where it stood before.
						if emitted := c.entries[x].emitted; x >= until && s == c.at(emitted) {
							after = emitted
						}
					}
					windows = append(windows, [4]int{before, after, head, len(fresh)})
					first, last = min(first, before), max(last, after)
				}
				for _, w := range windows {
					mine = append(append(append(mine, c.pieces[first:w[0]]...), fresh[w[2]:w[3]]...),
						c.pieces[w[1]:last]...)
					spans = append(spans, len(mine))
				}
				outer = append(outer, [2]int{first, last})
			}
			if m == 1 {
				return adopt(candidates[0])
			}
			piecesOf := func(k, t int) []geom.Line { return mine[spans[t*m+k]:spans[t*m+k+1]] }
			// Most pieces are the same for every candidate, as are the crossings among them, which cannot tell the
			// candidates apart, so only the crossings of the pieces that vary are counted. A line's pieces run along it
			// in order, so those that vary lie between a run at its start and one at its end that every candidate has,
			// whose lengths lead[t] and trail[t] hold for turned[t]. A piece between them that every candidate has
			// after all is counted for each, adding the same crossings to each.
			lead, trail = lead[:0], trail[:0]
			for t := range n {
				ref := piecesOf(0, t)
				first, last := len(ref), len(ref)
				for k := 1; k < m; k++ {
					s := piecesOf(k, t)
					if slices.Equal(s, ref) {
						continue
					}
					shorter := min(len(s), len(ref))
					p := 0
					for p < shorter && s[p] == ref[p] {
						p++
					}
					q := 0
					for q < shorter-p && s[len(s)-1-q] == ref[len(ref)-1-q] {
						q++
					}
					first, last = min(first, p), min(last, q)
				}
				lead = append(lead, first)
				trail = append(trail, min(last, len(ref)-first))
			}
			varying := func(k, t int) []geom.Line {
				s := piecesOf(k, t)
				return s[lead[t] : len(s)-trail[t]]
			}
			// area holds the padded bounds of the pieces that vary, and lo and hi the least and greatest of their
			// coordinates.
			var area geom.Rect
			lo := geom.NewPoint(float32(math.Inf(1)), float32(math.Inf(1)))
			hi := geom.NewPoint(float32(math.Inf(-1)), float32(math.Inf(-1)))
			for k := range m {
				for t := range n {
					for _, piece := range varying(k, t) {
						if bounds := piece.Bounds(); area.Empty() {
							area = bounds
						} else {
							area = area.Union(bounds)
						}
						lo = geom.NewPoint(min(lo.X, piece.Start.X, piece.End.X), min(lo.Y, piece.Start.Y, piece.End.Y))
						hi = geom.NewPoint(max(hi.X, piece.Start.X, piece.End.X), max(hi.Y, piece.Start.Y, piece.End.Y))
					}
				}
			}
			// against holds the pieces near those that vary which every candidate has: those of the turned lines, and
			// those of the other lines, which keep their pieces whatever the group does. A line moved by a group
			// settled earlier can reach about the tolerance beyond where it lay, so the other lines are searched for
			// with room to spare. Of a line's pieces, only those within lo to hi can cross the pieces that vary.
			against = against[:0]
			near := func(pieces []geom.Line) {
				for _, piece := range pieces {
					if piece.Bounds().Intersects(area) {
						against = append(against, piece)
					}
				}
			}
			if !area.Empty() {
				for t, i := range turned {
					c := cutLines[i]
					from, to := c.within(lo, hi)
					ref := piecesOf(0, t)
					near(c.pieces[min(from, outer[t][0]):min(to, outer[t][0])])
					near(ref[:lead[t]])
					near(ref[len(ref)-trail[t]:])
					near(c.pieces[max(from, outer[t][1]):max(to, outer[t][1])])
				}
				// The room to spare stops at -MaxFloat32, as Line.Bounds' padding does, since an edge at -Inf would
				// leave the opposite one NaN.
				room := area.Inset(geom.NewUniformInsets(-2 * eps))
				if room.X < -math.MaxFloat32 {
					room.X = -math.MaxFloat32
					room.Width = area.Right() + 2*eps - room.X
				}
				if room.Y < -math.MaxFloat32 {
					room.Y = -math.MaxFloat32
					room.Height = area.Bottom() + 2*eps - room.Y
				}
				others = append(finder.appendMeeting(others[:0], room), unindexed...)
				for _, at := range others {
					other := work[at]
					if segmentMeetsRect(other.Start, other.End, room) && !slices.Contains(turned, int(at)) {
						c := current(int(at), place)
						from, to := c.within(lo, hi)
						near(c.pieces[from:to])
					}
				}
			}
			// Lines merged through the same points have pieces alike, each of which is checked once and counted as
			// often as it occurs.
			against, fixedCounts = distinct(against, fixedCounts, &repeats)
			fixedExtents = fixedExtents[:0]
			for x, piece := range against {
				fixedExtents = append(fixedExtents, extentOf(piece, x, fixedCounts[x]))
			}
			slices.SortFunc(fixedExtents, byLeft)
			// crossings returns how many crossings the pieces that vary are left with when the group moves onto
			// candidates[k], counting no further than limit. The pieces of one line never cross each other, so those of
			// all the turned lines are checked against each other together.
			crossings := func(k, limit int) int {
				vary, varyExtents = vary[:0], varyExtents[:0]
				for t := range n {
					vary = append(vary, varying(k, t)...)
				}
				vary, varyCounts = distinct(vary, varyCounts, &repeats)
				for x, piece := range vary {
					varyExtents = append(varyExtents, extentOf(piece, x, varyCounts[x]))
				}
				slices.SortFunc(varyExtents, byLeft)
				return countCrossings(vary, against, varyExtents, fixedExtents, candidates[k], limit, &open)
			}
			// The group moves onto the candidate leaving the fewest crossings, and of those the one that moves the
			// turned lines least in total, with the root first among equals, so the candidates are weighed in that
			// order. One need only be counted up to the fewest crossings left by any weighed before it.
			costs, order = costs[:0], order[:0]
			for k, to := range candidates {
				var cost float64
				for x, v := range members {
					dist := math.Hypot(float64(v.X)-float64(to.X), float64(v.Y)-float64(to.Y))
					cost += float64(weights[x]) * dist
				}
				costs, order = append(costs, cost), append(order, k)
			}
			unlessRoot := func(k int) int {
				if candidates[k] == root {
					return 0
				}
				return 1
			}
			slices.SortStableFunc(order, func(a, b int) int {
				return cmp.Or(cmp.Compare(costs[a], costs[b]), cmp.Compare(unlessRoot(a), unlessRoot(b)))
			})
			best := order[0]
			fewest := crossings(best, math.MaxInt)
			for _, k := range order[1:] {
				if fewest == 0 {
					break
				}
				if count := crossings(k, fewest); count < fewest {
					best, fewest = k, count
				}
			}
			return adopt(candidates[best])
		}
		var members, candidates []geom.Point
		var turned, weights []int
		for _, r := range pending {
			group := byGroup[first[r]:first[r+1]]
			slices.SortFunc(group, vertexByPosition)
			members, turned, weights = members[:0], turned[:0], weights[:0]
			for _, v := range group {
				members = append(members, verts.pts[v])
				weights = append(weights, len(vertices[v].incident))
				for _, i := range vertices[v].incident {
					if !slices.Contains(turned, i) {
						turned = append(turned, i)
					}
				}
			}
			candidates = append(candidates[:0], members...)
			for _, v := range group {
				if c := &vertices[v]; !c.pinned {
					for _, pt := range c.at {
						if !slices.Contains(candidates, pt) {
							candidates = append(candidates, pt)
						}
					}
				}
			}
			to := settle(verts.pts[r], members, candidates, turned, weights, func(pt geom.Point) (geom.Point, bool) {
				v := verts.find(pt)
				if v < 0 {
					return pt, false
				}
				c := &vertices[v]
				if c.moved {
					pt = c.to
				}
				return pt, c.root == r
			})
			for x, v := range group {
				if c := &vertices[v]; members[x] != to {
					c.moved, c.to = true, to
					shift(c.incident)
				}
			}
		}
		// The moves can leave a line's cut point, or its end, within the tolerance of the point before it along the
		// line. collectLines then drops it for that line, while the other lines that have it keep it, leaving them
		// crossing its pieces. Such points are merged too, each cluster settled as the groups above are, but onto one
		// of its own points, with the one the most lines have as the root. Merging can leave other points within the
		// tolerance along some line, so this repeats until none are.
		alias = make(map[geom.Point]geom.Point)
		final := func(pt geom.Point) geom.Point {
			pt = resolve(pt)
			for {
				to, ok := alias[pt]
				if !ok {
					return pt
				}
				pt = to
			}
		}
		// A line has points to merge only if one of them has moved since it was last walked, so only such lines are
		// walked, which dirty marks.
		if shifted != nil {
			dirty := slices.Clone(shifted)
			for {
				// link joins the points to be merged into clusters, each led by its root.
				link := make(map[geom.Point]geom.Point)
				find := func(pt geom.Point) geom.Point {
					for {
						to, ok := link[pt]
						if !ok {
							return pt
						}
						pt = to
					}
				}
				for i := range work {
					if !dirty[i] {
						continue
					}
					dirty[i] = false
					line := geom.NewLine(final(work[i].Start), final(work[i].End))
					cutPoints = cutPoints[:0]
					for k := cutRanges[i][0]; k < cutRanges[i][1]; k++ {
						pt := cuts[k]
						if cutVertex[k] >= 0 || len(alias) != 0 {
							pt = final(pt)
						}
						cutPoints = append(cutPoints, pt)
					}
					sortAlong(line, cutPoints)
					start := line.Start
					for _, pt := range append(cutPoints, line.End) {
						if !pt.EqualWithin(start, eps) {
							start = pt
						} else if a, b := find(start), find(pt); a != b {
							link[b] = a
						}
					}
				}
				if len(link) == 0 {
					break
				}
				clusters := make(map[geom.Point][]geom.Point)
				for pt := range link {
					root := find(pt)
					if clusters[root] == nil {
						clusters[root] = []geom.Point{root}
					}
					clusters[root] = append(clusters[root], pt)
				}
				// holders lists the lines that end or are cut at each point being merged.
				holders := make(map[geom.Point][]int)
				hold := func(pt geom.Point, i int) {
					if pt = final(pt); !slices.Contains(holders[pt], i) {
						if _, ok := clusters[find(pt)]; ok {
							holders[pt] = append(holders[pt], i)
						}
					}
				}
				for i, line := range work {
					hold(line.Start, i)
					hold(line.End, i)
					for _, pt := range cuts[cutRanges[i][0]:cutRanges[i][1]] {
						hold(pt, i)
					}
				}
				for _, root := range slices.SortedFunc(maps.Keys(clusters), byPosition) {
					members = clusters[root]
					sorted := slices.SortedFunc(slices.Values(members), byPosition)
					slices.SortFunc(members, func(a, b geom.Point) int {
						return cmp.Or(cmp.Compare(len(holders[b]), len(holders[a])), byPosition(a, b))
					})
					turned, weights = turned[:0], weights[:0]
					for _, v := range members {
						weights = append(weights, len(holders[v]))
						for _, i := range holders[v] {
							if !slices.Contains(turned, i) {
								turned = append(turned, i)
							}
						}
					}
					to := settle(members[0], members, members, turned, weights, func(pt geom.Point) (geom.Point, bool) {
						pt = final(pt)
						return pt, among(sorted, pt)
					})
					for _, v := range members {
						if v != to {
							alias[v] = to
							shift(holders[v])
							for _, i := range holders[v] {
								dirty[i] = true
							}
						}
					}
				}
			}
		}
		// A cut point can be off its line's own crossings only if near holds it or it moves.
		turnCut = make([]bool, len(cuts))
		atEnd = make([]bool, len(cuts))
		if shifted != nil {
			ends = slices.Clone(work)
			found = slices.Clone(cuts)
		}
		for i, line := range work {
			moves := len(shifted) != 0 && shifted[i]
			if moves {
				ends[i] = geom.NewLine(final(line.Start), final(line.End))
			}
			for k := cutRanges[i][0]; k < cutRanges[i][1]; k++ {
				pt := cuts[k]
				v := cutVertex[k]
				if moves && (v >= 0 || len(alias) != 0) {
					cuts[k] = final(pt)
				}
				turnCut[k] = v >= 0 || cuts[k] != pt
				atEnd[k] = v >= 0 && vertices[v].degree != 0
			}
		}
		// A line cut in place of a crossing is cut where the endpoint ends up, which leaves nothing to check when that
		// is the crossing itself.
		for i, list := range stoodIn {
			kept := list[:0]
			for _, s := range list {
				if shifted != nil {
					s.end = final(s.end)
				}
				if s.end != s.crossing {
					kept = append(kept, s)
				}
			}
			stoodIn[i] = kept
		}
	}
	// Second pass: emit the split lines. A line that overlaps nothing is split at its cut points, and each group of
	// collinear overlapping lines is emitted as the spans between its merged cut points, each once.
	revised := make([]geom.Line, 0, len(work)+len(cuts))
	// checked marks the pieces the moves can carry across or onto another: those ending where their line turns. An
	// endpoint that moves, or a cut point found at another line's endpoint, turns its line unless it lies exactly on
	// it, since even a slight turn can lay a piece along a line a float32 step away. Any other cut point is a crossing
	// rounded to float32, which turns its line only when off it by more than rounding alone moves one: the float32
	// resolution of the line's coordinates, or the rounding noise of the input's extent where that is less. Where a
	// line is cut at a point off it in place of a crossing, a cut point between the two leaves the crossing in a piece
	// that does not end at that point, which is marked as well. turns gathers the points the lines being emitted turn
	// at, before collectLines reorders their cut points, and skipped the crossings they are cut in place of there.
	var checked []bool
	var turns []geom.Point
	var skipped []standIn
	noise := max(spanX, spanY) * extentNoiseRatio
	turnsOf := func(i int) {
		if turnCut == nil {
			return
		}
		line := work[i]
		dx := float64(line.End.X) - float64(line.Start.X)
		dy := float64(line.End.Y) - float64(line.Start.Y)
		// beyond reports whether pt lies off the line by more than dist.
		beyond := func(pt geom.Point, dist float64) bool {
			cross := (float64(pt.X)-float64(line.Start.X))*dy - (float64(pt.Y)-float64(line.Start.Y))*dx
			return cross*cross > dist*dist*(dx*dx+dy*dy)
		}
		off := func(pt geom.Point) bool { return beyond(pt, noise) }
		turn := func(pt geom.Point, dist float64) {
			if beyond(pt, dist) {
				turns = append(turns, pt)
			}
		}
		if ends[i].Start != line.Start {
			turn(ends[i].Start, 0)
		}
		if ends[i].End != line.End {
			turn(ends[i].End, 0)
		}
		rounding := min(noise, reach[i])
		for k := cutRanges[i][0]; k < cutRanges[i][1]; k++ {
			if turnCut[k] {
				if atEnd[k] {
					turn(cuts[k], 0)
				} else {
					turn(cuts[k], rounding)
				}
				if found != nil {
					if pt := found[k]; pt != cuts[k] && !off(pt) && off(cuts[k]) {
						skipped = append(skipped, standIn{crossing: pt, end: cuts[k]})
					}
				}
			}
		}
		if stoodIn != nil {
			for _, s := range stoodIn[i] {
				if off(s.end) {
					skipped = append(skipped, s)
				}
			}
		}
	}
	mark := func(from int) {
		if turnCut != nil {
			pieces := revised[from:]
			for _, line := range pieces {
				checked = append(checked, slices.Contains(turns, line.Start) || slices.Contains(turns, line.End))
			}
			// The pieces run along their line in order, each ending farther from where the first starts than it starts,
			// so the pieces holding a crossing are found by its distance from there.
			if len(pieces) != 0 {
				origin := pieces[0].Start
				for _, s := range skipped {
					key := distSqrd64(origin, s.crossing)
					k, _ := slices.BinarySearchFunc(pieces, key, func(piece geom.Line, key float64) int {
						return cmp.Compare(distSqrd64(origin, piece.End), key)
					})
					for ; k < len(pieces) && distSqrd64(origin, pieces[k].Start) <= key; k++ {
						if pieces[k].Start != s.end && pieces[k].End != s.end {
							checked[from+k] = true
						}
					}
				}
			}
			turns, skipped = turns[:0], skipped[:0]
		}
	}
	// split emits the pieces of line i. Its cuts are still sorted along it unless one of its points has moved.
	split := func(i int) {
		from := len(revised)
		turnsOf(i)
		lineCuts := cuts[cutRanges[i][0]:cutRanges[i][1]]
		if len(shifted) != 0 && shifted[i] {
			sortAlong(ends[i], lineCuts)
		}
		revised = splitLine(ends[i], lineCuts, revised, nil, eps)
		mark(from)
	}
	if !grouped {
		for i := range ends {
			split(i)
		}
	} else {
		groups := make(map[int][]int)
		for i := range ends {
			root := find(i)
			groups[root] = append(groups[root], i)
		}
		for i := range ends {
			members := groups[find(i)]
			switch {
			case len(members) == 1:
				split(i)
			case members[0] == i:
				from := len(revised)
				for _, m := range members {
					turnsOf(m)
				}
				revised = appendGroupSpans(ends, members, cuts, cutRanges, revised, eps)
				mark(from)
			}
		}
	}
	// Routing lines through other lines' endpoints, or merging points, can carve the same piece out of two lines, as
	// can a third line crossing two that cross each other at points that round to the same one. Each piece is returned
	// once.
	revised, checked = unique(revised, checked)
	if len(vertices) != 0 {
		revised = untangle(revised, checked, eps)
	}
	return slices.Clip(revised)
}

// cutEntry is a cut point of a line as the moves settled so far place it, along with the point of the input it came
// from, its squared distance from where the line starts, by which a line's cut points are sorted, and how many pieces
// the walk along the line has emitted once past it.
type cutEntry struct {
	pt, from geom.Point
	key      float64
	emitted  int
}

// firstFrom returns the index of the first of entries, which are sorted by key, whose key is no less than key.
func firstFrom(entries []cutEntry, key float64) int {
	from, to := 0, len(entries)
	for from < to {
		if mid := int(uint(from+to) >> 1); entries[mid].key < key {
			from = mid + 1
		} else {
			to = mid
		}
	}
	return from
}

// cutLine is a line as the moves settled so far leave it: where it starts and ends, its cut points sorted along it, and
// the pieces collectLines cuts it into. Along the axis the line spans the most, Y when alongY is set, rise[p] holds the
// greatest coordinate of pieces[:p+1], and fall[p] the least of pieces[p:].
type cutLine struct {
	entries    []cutEntry
	pieces     []geom.Line
	rise, fall []float32
	start, end geom.Point
	alongY     bool
}

// walk cuts the line into its pieces as collectLines does, noting how many each cut point is past.
func (c *cutLine) walk(eps float32) {
	c.pieces = c.pieces[:0]
	s := c.start
	for x := range c.entries {
		if pt := c.entries[x].pt; !pt.EqualWithin(s, eps) {
			c.pieces = append(c.pieces, geom.NewLine(s, pt))
			s = pt
		}
		c.entries[x].emitted = len(c.pieces)
	}
	if !c.end.EqualWithin(s, eps) {
		c.pieces = append(c.pieces, geom.NewLine(s, c.end))
	}
	c.alongY = math.Abs(float64(c.end.Y)-float64(c.start.Y)) > math.Abs(float64(c.end.X)-float64(c.start.X))
	c.rise = slices.Grow(c.rise[:0], len(c.pieces))[:len(c.pieces)]
	c.fall = slices.Grow(c.fall[:0], len(c.pieces))[:len(c.pieces)]
	high, low := float32(math.Inf(-1)), float32(math.Inf(1))
	for p, piece := range c.pieces {
		high = max(high, c.coord(piece.Start), c.coord(piece.End))
		c.rise[p] = high
	}
	for p := len(c.pieces) - 1; p >= 0; p-- {
		low = min(low, c.coord(c.pieces[p].Start), c.coord(c.pieces[p].End))
		c.fall[p] = low
	}
}

// coord returns pt's coordinate along the axis the line spans the most.
func (c *cutLine) coord(pt geom.Point) float32 {
	if c.alongY {
		return pt.Y
	}
	return pt.X
}

// within returns the range of the pieces that can cross a segment whose coordinates lie between those of lo and hi. The
// pieces before it lie wholly short of lo along the axis the line spans the most, and those after it wholly past hi, so
// segmentsCross rejects them by their bounds.
func (c *cutLine) within(lo, hi geom.Point) (from, to int) {
	from, _ = slices.BinarySearch(c.rise, c.coord(lo))
	top := c.coord(hi)
	to = sort.Search(len(c.fall), func(p int) bool { return c.fall[p] > top })
	return from, max(from, to)
}

// at returns where the walk along the line has reached once it has emitted the given number of pieces.
func (c *cutLine) at(emitted int) geom.Point {
	if emitted == 0 {
		return c.start
	}
	return c.pieces[emitted-1].End
}

// pieceMatcher adapts a function to quadtree.Matcher.
type pieceMatcher func(p piece) bool

// Matches implements quadtree.Matcher.
func (f pieceMatcher) Matches(p piece) bool {
	return f(p)
}

// extent holds the least and greatest coordinates of a piece, along with its index and how many times it occurs.
type extent struct {
	minX, minY, maxX, maxY float32
	at, count              int32
}

// extentOf returns the extent of line, the piece at index at, which occurs count times.
func extentOf(line geom.Line, at int, count int32) extent {
	return extent{
		minX:  min(line.Start.X, line.End.X),
		minY:  min(line.Start.Y, line.End.Y),
		maxX:  max(line.Start.X, line.End.X),
		maxY:  max(line.Start.Y, line.End.Y),
		at:    int32(at),
		count: count,
	}
}

// byLeft compares the extents a and b by their least x.
func byLeft(a, b extent) int {
	return cmp.Compare(a.minX, b.minX)
}

// countCrossings returns how many crossings the moving pieces have with each other and with the fixed pieces, counting
// each as many times as its pieces occur, and no further than limit. movingExtents and fixedExtents hold their extents,
// sorted by least x. Only pieces whose extents overlap can cross, which a sweep along x finds. Pieces sharing an
// endpoint do not cross either, so the moving pieces that end at hub, as most do, are not checked against each other.
// open is scratch space.
func countCrossings(moving, fixed []geom.Line, movingExtents, fixedExtents []extent, hub geom.Point, limit int,
	open *[3][]extent,
) int {
	count := 0
	openFixed, openMoving, openHub := open[0][:0], open[1][:0], open[2][:0]
	f, m := 0, 0
	for count < limit && (m < len(movingExtents) || (f < len(fixedExtents) && len(openMoving)+len(openHub) != 0)) {
		// Each piece is checked against those starting no later than it that are still open.
		var found int
		if f < len(fixedExtents) && (m == len(movingExtents) || fixedExtents[f].minX <= movingExtents[m].minX) {
			e := fixedExtents[f]
			f++
			a := fixed[e.at]
			openMoving, found = meetOpen(a, e, openMoving, moving)
			count += found
			openHub, found = meetOpen(a, e, openHub, moving)
			count += found
			openFixed = append(openFixed, e)
			continue
		}
		e := movingExtents[m]
		m++
		a := moving[e.at]
		openMoving, found = meetOpen(a, e, openMoving, moving)
		count += found
		openFixed, found = meetOpen(a, e, openFixed, fixed)
		count += found
		if a.Start == hub || a.End == hub {
			openHub = append(openHub, e)
		} else {
			openHub, found = meetOpen(a, e, openHub, moving)
			count += found
			openMoving = append(openMoving, e)
		}
	}
	open[0], open[1], open[2] = openFixed, openMoving, openHub
	return min(count, limit)
}

// meetOpen returns how many of the pieces whose extents open holds a crosses, e being its extent, counting each as many
// times as the two pieces occur, along with what is left of open once those ending short of e are dropped, as they end
// short of every piece starting after a too. None of them starts after a.
func meetOpen(a geom.Line, e extent, open []extent, pieces []geom.Line) (kept []extent, crossings int) {
	n := 0
	for i, o := range open {
		if o.maxX < e.minX {
			continue
		}
		if n != i {
			open[n] = o
		}
		n++
		// The bounds of the two meet along x, as the piece is still open, so they meet if they do along y.
		if o.minY <= e.maxY && e.minY <= o.maxY {
			if b := pieces[o.at]; straddle(a.Start, a.End, b.Start, b.End) {
				crossings += int(o.count) * int(e.count)
			}
		}
	}
	return open[:n], crossings
}

// unique removes the repeats of any line, in either direction, from lines, keeping the first, and returns the result,
// along with checked, which is nil or holds a flag for each line, compacted in step. A line kept is flagged if any of
// its repeats is.
func unique(lines []geom.Line, checked []bool) (kept []geom.Line, keptChecked []bool) {
	seen := newLineIndex(len(lines))
	kept = lines[:0]
	for i, line := range lines {
		if at := seen.add(kept, line, true); at != len(kept) {
			if checked != nil {
				checked[at] = checked[at] || checked[i]
			}
			continue
		}
		if checked != nil {
			checked[len(kept)] = checked[i]
		}
		kept = append(kept, line)
	}
	if checked != nil {
		checked = checked[:len(kept)]
	}
	return kept, checked
}

// lineFinder finds the lines whose padded bounds meet a rectangle, among those whose bounds are finite. A grid is laid
// over them, and each cell lists the lines lying across it, bar those lying across too many cells, which are checked
// one by one instead, as all are when there are only a few. Lines too unevenly spread for the grid to tell apart are
// found with a quadtree.
type lineFinder struct {
	tree           *quadtree.QuadTree[piece]
	gather         pieceMatcher // Adds each line the quadtree offers to found, and matches none.
	bounds         []geom.Rect
	indexed        []int32 // The lines to find, in order.
	starts         []int32 // members[starts[c]:starts[c+1]] lists the lines lying across cell c.
	members        []int32
	large          []int32 // The lines lying across too many cells to list, in order.
	seen           []int32 // The last search each line was checked in.
	found          []int32 // Scratch space.
	minX, minY     float64 // Where the grid starts.
	perCol, perRow float64 // How many columns and rows lie in a unit.
	cols, rows     int     // Zero when there is no grid.
	search         int32
}

// newLineFinder returns a lineFinder for the lines with the given padded bounds, along with the lines it does not
// index: those whose bounds are empty, or have a NaN or infinite edge.
func newLineFinder(bounds []geom.Rect) (f *lineFinder, unindexed []int32) {
	f = &lineFinder{bounds: bounds, indexed: make([]int32, 0, len(bounds))}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for i, r := range bounds {
		if r.Empty() || !finite(r.Point) || !finite(r.BottomRight()) {
			unindexed = append(unindexed, int32(i))
			continue
		}
		f.indexed = append(f.indexed, int32(i))
		minX, minY = min(minX, float64(r.X)), min(minY, float64(r.Y))
		maxX, maxY = max(maxX, float64(r.Right())), max(maxY, float64(r.Bottom()))
	}
	n := len(f.indexed)
	// A line is listed in no more than maxCells cells, and no fewer lines than that are worth a grid.
	const maxCells = 16
	if n <= maxCells {
		return f, unindexed
	}
	// The grid has about a cell for each line, and is shaped like the area the lines span.
	width, height := maxX-minX, maxY-minY
	f.cols = 1
	if wide := float64(n) * width / height; wide > 1 {
		f.cols = int(min(math.Ceil(math.Sqrt(wide)), float64(n)))
	}
	f.rows = (n + f.cols - 1) / f.cols
	f.minX, f.minY = minX, minY
	f.perCol, f.perRow = float64(f.cols)/width, float64(f.rows)/height
	f.starts = make([]int32, f.cols*f.rows+1)
	f.seen = make([]int32, len(bounds))
	listed := 0
	for _, i := range f.indexed {
		c0, c1, r0, r1 := f.span(bounds[i])
		if (c1-c0+1)*(r1-r0+1) > maxCells {
			f.large = append(f.large, i)
			// Marked to be passed over when the cells are filled.
			f.seen[i] = -1
			continue
		}
		for y := r0; y <= r1; y++ {
			for x := c0; x <= c1; x++ {
				f.starts[y*f.cols+x]++
			}
		}
		listed += (c1 - c0 + 1) * (r1 - r0 + 1)
	}
	// A search checks a line against every line listed in a cell they share, so the lines sharing cells are counted.
	// When that comes to more than a quadtree would check, the lines are bunched into a few cells, such as when a few
	// lie far from the rest, and a quadtree, which divides itself where the lines are, does better.
	shared, total := 0, int32(0)
	for c, count := range f.starts {
		shared += int(count) * int(count)
		total += count
		f.starts[c] = total
	}
	if shared > 256*n {
		f.tree = &quadtree.QuadTree[piece]{}
		for _, i := range f.indexed {
			f.tree.Insert(piece{bounds: bounds[i], index: i})
		}
		f.gather = func(p piece) bool {
			f.found = append(f.found, p.index)
			return false
		}
		f.cols, f.rows, f.indexed, f.starts, f.seen, f.large = 0, 0, nil, nil, nil, nil
		return f, unindexed
	}
	// Each cell's start now holds where its list ends, and filling the lists from the last line back brings it to where
	// the list starts.
	f.members = make([]int32, listed)
	for at := n - 1; at >= 0; at-- {
		i := f.indexed[at]
		if f.seen[i] != 0 {
			continue
		}
		c0, c1, r0, r1 := f.span(bounds[i])
		for y := r0; y <= r1; y++ {
			for x := c0; x <= c1; x++ {
				c := y*f.cols + x
				f.starts[c]--
				f.members[f.starts[c]] = i
			}
		}
	}
	return f, unindexed
}

// span returns the columns and rows of the cells r lies across, those at the edges standing for all that lies beyond
// them.
func (f *lineFinder) span(r geom.Rect) (c0, c1, r0, r1 int) {
	return gridCell(float64(r.X), f.minX, f.perCol, f.cols), gridCell(float64(r.Right()), f.minX, f.perCol, f.cols),
		gridCell(float64(r.Y), f.minY, f.perRow, f.rows), gridCell(float64(r.Bottom()), f.minY, f.perRow, f.rows)
}

// gridCell returns which of count cells, per of which lie in a unit from start on, v lies in: the first or last when it
// lies outside them, and the first when it is NaN.
func gridCell(v, start, per float64, count int) int {
	at := (v - start) * per
	switch {
	case !(at > 0):
		return 0
	case at >= float64(count):
		return count - 1
	default:
		return int(at)
	}
}

// appendMeeting appends to dst the lines whose bounds meet rect, by index and in order, and returns the result.
func (f *lineFinder) appendMeeting(dst []int32, rect geom.Rect) []int32 {
	if f.tree != nil {
		from := len(dst)
		f.found = dst
		f.tree.FindMatchedIntersects(f.gather, rect)
		dst, f.found = f.found, nil
		slices.Sort(dst[from:])
		return dst
	}
	if f.cols != 0 {
		c0, c1, r0, r1 := f.span(rect)
		// The cells are only worth going through when that checks fewer lines than there are.
		cells := (c1 - c0 + 1) * (r1 - r0 + 1)
		if cells+cells*len(f.members)/len(f.starts)+len(f.large) < len(f.indexed) {
			// Two rectangles that meet share the point at the greater of their left edges and of their top ones, and
			// so the cell it lies in.
			f.search++
			listed := f.found[:0]
			for y := r0; y <= r1; y++ {
				for c := y*f.cols + c0; c <= y*f.cols+c1; c++ {
					for _, i := range f.members[f.starts[c]:f.starts[c+1]] {
						if f.seen[i] != f.search {
							f.seen[i] = f.search
							if f.bounds[i].Intersects(rect) {
								listed = append(listed, i)
							}
						}
					}
				}
			}
			slices.Sort(listed)
			f.found = listed
			for _, i := range f.large {
				if f.bounds[i].Intersects(rect) {
					for len(listed) != 0 && listed[0] < i {
						dst = append(dst, listed[0])
						listed = listed[1:]
					}
					dst = append(dst, i)
				}
			}
			return append(dst, listed...)
		}
	}
	for _, i := range f.indexed {
		if f.bounds[i].Intersects(rect) {
			dst = append(dst, i)
		}
	}
	return dst
}

// lineIndex finds the repeats among lines appended to a slice one at a time, holding each line by its index in that
// slice. Lines differing only in the sign of a zero coordinate are the same line, as they are to ==.
type lineIndex struct {
	slots []int32 // Each holds one more than a line's index, or zero.
}

// newLineIndex returns a lineIndex with room for the given number of lines.
func newLineIndex(lines int) lineIndex {
	var x lineIndex
	x.reset(lines)
	return x
}

// reset empties x and makes room in it for the given number of lines.
func (x *lineIndex) reset(lines int) {
	if size := 1 << bits.Len(uint(2*lines+1)); size > cap(x.slots) {
		x.slots = make([]int32, size)
	} else {
		x.slots = x.slots[:size]
		clear(x.slots)
	}
}

// distinct removes from pieces the repeats of any piece running the same way, keeping the first, and returns the result
// along with how many times each piece kept occurred. counts and seen are scratch space.
func distinct(pieces []geom.Line, counts []int32, seen *lineIndex) (kept []geom.Line, keptCounts []int32) {
	seen.reset(len(pieces))
	kept, counts = pieces[:0], counts[:0]
	for _, piece := range pieces {
		if at := seen.add(kept, piece, false); at != len(kept) {
			counts[at]++
			continue
		}
		kept = append(kept, piece)
		counts = append(counts, 1)
	}
	return kept, counts
}

// add returns the index in lines of the line equal to line, or also to its reverse if either is set. If there is none,
// it returns len(lines), which is where the caller is to append line.
func (x lineIndex) add(lines []geom.Line, line geom.Line, either bool) int {
	// The hash is the same for a line and its reverse.
	hash := (pointHash(line.Start) + pointHash(line.End)) * 0x9e3779b97f4a7c15
	mask := uint64(len(x.slots) - 1)
	for at := (hash >> 32) & mask; ; at = (at + 1) & mask {
		slot := x.slots[at]
		if slot == 0 {
			x.slots[at] = int32(len(lines) + 1)
			return len(lines)
		}
		if other := lines[slot-1]; other == line || (either && other.Start == line.End && other.End == line.Start) {
			return int(slot - 1)
		}
	}
}

// pointIndex numbers the points added to it from zero, in the order they are added. Points differing only in the sign
// of a zero coordinate are one point, as they are to ==.
type pointIndex struct {
	slots []int32      // Each holds one more than a point's number, or zero.
	pts   []geom.Point // The points, by number.
}

// find returns the number of pt, or -1 if it has not been added.
func (x *pointIndex) find(pt geom.Point) int {
	if len(x.pts) == 0 {
		return -1
	}
	mask := uint64(len(x.slots) - 1)
	for at := pointHash(pt) & mask; ; at = (at + 1) & mask {
		slot := x.slots[at]
		if slot == 0 {
			return -1
		}
		if x.pts[slot-1] == pt {
			return int(slot - 1)
		}
	}
}

// add returns the number of pt, adding it if it has not been.
func (x *pointIndex) add(pt geom.Point) int {
	// At least half the slots are kept empty.
	if 2*len(x.pts) >= len(x.slots) {
		slots := make([]int32, max(16, 2*len(x.slots)))
		mask := uint64(len(slots) - 1)
		for n, other := range x.pts {
			at := pointHash(other) & mask
			for slots[at] != 0 {
				at = (at + 1) & mask
			}
			slots[at] = int32(n + 1)
		}
		x.slots = slots
	}
	mask := uint64(len(x.slots) - 1)
	for at := pointHash(pt) & mask; ; at = (at + 1) & mask {
		slot := x.slots[at]
		if slot == 0 {
			x.pts = append(x.pts, pt)
			x.slots[at] = int32(len(x.pts))
			return len(x.pts) - 1
		}
		if x.pts[slot-1] == pt {
			return int(slot - 1)
		}
	}
}

// pointHash returns a hash of pt that is the same whatever the sign of a zero coordinate. Coordinates are often whole
// numbers, whose bits differ only in a few places, so they are mixed thoroughly.
func pointHash(pt geom.Point) uint64 {
	// Adding zero turns a negative zero into a positive one.
	h := uint64(math.Float32bits(pt.X+0))<<32 | uint64(math.Float32bits(pt.Y+0))
	h ^= h >> 33
	h *= 0xff51afd7ed558ccd
	h ^= h >> 33
	h *= 0xc4ceb9fe1a85ec53
	return h ^ h>>33
}

// piece stands for a line BreakIntersections works on or returns in a quadtree: its padded bounds and its index among
// those lines.
type piece struct {
	bounds geom.Rect
	index  int32
}

// Bounds implements quadtree.Node.
func (p piece) Bounds() geom.Rect {
	return p.bounds
}

// untangle removes the crossings and overlaps that BreakIntersections' moves leave among the pieces it emits, and
// returns the result. Moving a point, or cutting a line at a point off it, turns the line, which can swing it across or
// onto another within the tolerance of it; a line cut at a point off it in place of a crossing can also still cross the
// other line when it is cut between the two as well. checked marks the pieces that can do either. Each crossing is
// resolved at whichever endpoint of the two pieces lies nearest the other piece, within the tolerance of it: the other
// piece is cut there, or, when one of its own endpoints is within the tolerance of that endpoint, the two are merged.
// Each overlap, two pieces lying along each other to within the float32 resolution of their coordinates, is resolved
// the same way at every endpoint of either lying along the other. That turns other pieces in turn, so this repeats
// until nothing it can resolve is left. A piece whose endpoints no other piece has, as with every line that meets no
// other, is cut or has an endpoint moved only as a last resort: when nothing else resolves a crossing or overlap and
// neither piece otherwise changes in that round.
func untangle(lines []geom.Line, checked []bool, eps float32) []geom.Line {
	if !slices.Contains(checked, true) {
		return lines
	}
	// lines grows as pieces are replaced, and dead marks the ones replaced once there are any. A quadtree indexes the
	// pieces only when there are enough for it to subdivide; with fewer it would only scan them all anyway. It rejects
	// a piece whose padded bounds overflow, so such a piece is a candidate for every piece instead.
	var dead []bool
	var cur int
	// paired reports whether the piece at j is to be checked against the checked piece at cur. A pair of checked pieces
	// is resolved from the first of them alone.
	paired := func(j int) bool {
		return j != cur && (j > cur || !checked[j]) && (len(dead) == 0 || !dead[j])
	}
	var inA, inB []geom.Point
	var qt *quadtree.QuadTree[piece]
	var unindexed []piece
	// found holds the pieces whose padded bounds meet those of the piece at hand, by index. gather adds each piece the
	// quadtree offers to it, and matches none.
	var found []int32
	gather := pieceMatcher(func(p piece) bool {
		found = append(found, p.index)
		return false
	})
	if len(lines) > quadtree.DefaultQuadTreeThreshold {
		// Indexing every piece costs more than all the rest when few are checked and none of them meets another, which
		// is common, so that is ruled out first.
		if !tangled(lines, checked) {
			return lines
		}
		qt = &quadtree.QuadTree[piece]{}
		for i, line := range lines {
			if p := (piece{bounds: line.Bounds(), index: int32(i)}); !qt.Insert(p) {
				unindexed = append(unindexed, p)
			}
		}
	}
	// index maps each live piece to its index in lines, and is built when pieces first change. degree counts the live
	// pieces ending at each point, and is rebuilt in each round that finds a crossing or overlap. alone holds the
	// pieces whose endpoints no other piece has, and fixed their endpoints; they are built with the first degree,
	// before anything changes.
	var index map[geom.Line]int
	var degree map[geom.Point]int
	var alone map[geom.Line]bool
	var fixed map[geom.Point]bool
	var points []geom.Point
	var replacements []geom.Line
	// resolution resolves the crossing or overlap of the pieces at indexes pieces[0] and pieces[1]: pt, an endpoint of
	// one, is merged with end, an endpoint of the other, or, when the two are the same, the piece at index on, which pt
	// lies beside, is cut there. Only resolve, picking one for a crossing, sets dist, the distance from pt to that
	// piece as segmentChebyshev measures it, and found, which marks a resolution as picked.
	type resolution struct {
		pt, end geom.Point
		pieces  [2]int
		on      int
		dist    float64
		found   bool
	}
	var lastResorts []resolution
	// Each round merges points, or cuts pieces at points already among them. The rounds are capped, so that a pair of
	// resolutions undoing each other cannot go on forever.
	for rounds := len(lines); rounds > 0; rounds-- {
		// splits lists the points each piece is to be cut at, and alias maps each point to be merged to the one it
		// moves onto.
		var splits map[int][]geom.Point
		var alias map[geom.Point]geom.Point
		root := func(pt geom.Point) geom.Point {
			for {
				to, ok := alias[pt]
				if !ok {
					return pt
				}
				pt = to
			}
		}
		// apply takes resolution r, which merges two fixed points only when force is set.
		apply := func(r resolution, force bool) {
			if r.pt == r.end {
				if splits == nil {
					splits = make(map[int][]geom.Point)
				}
				splits[r.on] = append(splits[r.on], r.pt)
				return
			}
			v, w := root(r.pt), root(r.end)
			if v == w || (!force && fixed[v] && fixed[w]) {
				return
			}
			// The point that stays put is a fixed one, or failing that, or when both are, the one more pieces end at,
			// or the first by position.
			if (fixed[v] && !fixed[w]) || (fixed[v] == fixed[w] && (degree[v] > degree[w] ||
				(degree[v] == degree[w] && cmp.Or(cmp.Compare(v.X, w.X), cmp.Compare(v.Y, w.Y)) < 0))) {
				v, w = w, v
			}
			if alias == nil {
				alias = make(map[geom.Point]geom.Point)
			}
			alias[v] = w
		}
		// count fills in degree, and alone and fixed, if they are not yet.
		count := func() {
			if degree == nil {
				degree = make(map[geom.Point]int, len(lines)*2)
				for k, line := range lines {
					if len(dead) == 0 || !dead[k] {
						degree[line.Start]++
						degree[line.End]++
					}
				}
				if alone == nil {
					alone = make(map[geom.Line]bool)
					fixed = make(map[geom.Point]bool)
					for _, line := range lines {
						if degree[line.Start] == 1 && degree[line.End] == 1 {
							alone[line] = true
							fixed[line.Start] = true
							fixed[line.End] = true
						}
					}
				}
			}
		}
		// resolve decides how to resolve the crossing of the pieces at i and j. A resolution that cuts a piece whose
		// endpoints no other piece has, or merges two endpoints of such pieces, is a last resort, put off until the
		// round's other resolutions are known.
		resolve := func(i, j int) {
			count()
			a, b := lines[i], lines[j]
			var best, last resolution
			for _, c := range [4]struct {
				pt    geom.Point
				on    geom.Line
				index int
			}{{a.Start, b, j}, {a.End, b, j}, {b.Start, a, i}, {b.End, a, i}} {
				dist := segmentChebyshev(c.on.Start, c.on.End, c.pt)
				if dist > float64(eps) {
					continue
				}
				w, merge := nearestEnd(c.on, c.pt, eps)
				r := &best
				if (merge && fixed[c.pt] && fixed[w]) || (!merge && alone[c.on]) {
					r = &last
				}
				if !merge {
					w = c.pt
				}
				if !r.found || dist < r.dist {
					*r = resolution{pt: c.pt, end: w, pieces: [2]int{i, j}, on: c.index, dist: dist, found: true}
				}
			}
			switch {
			case best.found:
				apply(best, false)
			case last.found:
				lastResorts = append(lastResorts, last)
			}
		}
		// meet resolves the crossing or overlap of the checked piece at cur with b, the piece at j, if any. Two pieces
		// that overlap are each cut at the endpoints of the other lying along it, or, where one is within the tolerance
		// of one of its own endpoints, the two are merged, so that the portion they share becomes the same piece of
		// each, which is kept once. As for a crossing, cutting a piece whose endpoints no other piece has, or merging
		// two endpoints of such pieces, is a last resort.
		meet := func(j int, b geom.Line) {
			if !paired(j) {
				return
			}
			a := lines[cur]
			if segmentsCross(a.Start, a.End, b.Start, b.End) {
				resolve(cur, j)
				return
			}
			var overlap bool
			if overlap, inA, inB = overlaps(a, b, inA, inB); !overlap {
				return
			}
			count()
			for _, c := range [2]struct {
				pts []geom.Point
				on  int
			}{{inA, cur}, {inB, j}} {
				for _, pt := range c.pts {
					end, merge := nearestEnd(lines[c.on], pt, eps)
					if !merge {
						end = pt
					}
					r := resolution{pt: pt, end: end, pieces: [2]int{cur, j}, on: c.on}
					if (merge && fixed[pt] && fixed[end]) || (!merge && alone[lines[c.on]]) {
						lastResorts = append(lastResorts, r)
					} else {
						apply(r, false)
					}
				}
			}
		}
		for cur = range lines {
			if !checked[cur] {
				continue
			}
			if qt == nil {
				// Pieces are paired as the quadtree pairs them: by their padded bounds, with one whose padded bounds
				// overflow a candidate for every piece.
				bounds := lines[cur].Bounds()
				for j, b := range lines {
					if r := b.Bounds(); r.Intersects(bounds) || !finite(r.Point) || !finite(r.BottomRight()) {
						meet(j, b)
					}
				}
				continue
			}
			found = found[:0]
			qt.FindMatchedIntersects(gather, lines[cur].Bounds())
			for _, j := range found {
				meet(int(j), lines[j])
			}
			for _, other := range unindexed {
				meet(int(other.index), lines[other.index])
			}
		}
		// A last resort is taken only when neither piece changes otherwise in this round, which could resolve the
		// crossing too, or leave a different one to resolve next.
		changes := func(k int) bool {
			return len(splits[k]) != 0 || root(lines[k].Start) != lines[k].Start || root(lines[k].End) != lines[k].End
		}
		for _, r := range lastResorts {
			if !changes(r.pieces[0]) && !changes(r.pieces[1]) {
				apply(r, true)
			}
		}
		lastResorts = lastResorts[:0]
		if len(splits) == 0 && len(alias) == 0 {
			break
		}
		// The pieces that change are replaced, and the replacements are checked next, and only they. A replacement
		// repeating a live piece is dropped, which a piece being replaced cannot be, as they all go first.
		if index == nil {
			dead = make([]bool, len(lines))
			index = make(map[geom.Line]int, len(lines))
			for i, line := range lines {
				index[line] = i
			}
		}
		clear(checked)
		changed := len(lines)
		for i, line := range lines {
			if !dead[i] && (len(splits[i]) != 0 || root(line.Start) != line.Start || root(line.End) != line.End) {
				// checked marks the pieces changing until their replacements are made.
				checked[i] = true
				dead[i] = true
				delete(index, line)
				if qt != nil {
					qt.Remove(piece{bounds: line.Bounds(), index: int32(i)})
				}
			}
		}
		for i := range changed {
			if !checked[i] {
				continue
			}
			checked[i] = false
			points = points[:0]
			for _, pt := range splits[i] {
				points = append(points, root(pt))
			}
			line := lines[i]
			replacements = collectLines(geom.NewLine(root(line.Start), root(line.End)), points, replacements[:0], nil,
				eps)
			for _, replacement := range replacements {
				if _, ok := index[replacement]; ok {
					continue
				}
				if _, ok := index[geom.NewLine(replacement.End, replacement.Start)]; ok {
					continue
				}
				j := len(lines)
				index[replacement] = j
				if p := (piece{bounds: replacement.Bounds(), index: int32(j)}); qt != nil && !qt.Insert(p) {
					unindexed = append(unindexed, p)
				}
				lines = append(lines, replacement)
				dead = append(dead, false)
				checked = append(checked, true)
			}
		}
		if len(lines) == changed {
			break
		}
		degree = nil
	}
	if index == nil {
		return lines
	}
	live := lines[:0]
	for i, line := range lines {
		if !dead[i] {
			live = append(live, line)
		}
	}
	return live
}

// overlaps reports whether the pieces a and b overlap, and returns besideA and besideB, inA and inB emptied and filled
// with the endpoints of b lying beside a and those of a lying beside b. They overlap when two of their four endpoints
// lie on the other piece, one of them inside it rather than at one of its endpoints. One alone only touches it.
func overlaps(a, b geom.Line, inA, inB []geom.Point) (overlap bool, besideA, besideB []geom.Point) {
	inA = appendBeside(inA[:0], a, resolution(a), b.Start, b.End)
	inB = appendBeside(inB[:0], b, resolution(b), a.Start, a.End)
	along := len(inA) + len(inB)
	for _, pt := range [2]geom.Point{b.Start, b.End} {
		if pt == a.Start || pt == a.End {
			along++
		}
	}
	return along >= 2 && len(inA)+len(inB) != 0, inA, inB
}

// tangled reports whether untangle can find anything to resolve among lines: whether a piece checked marks crosses or
// overlaps another whose padded bounds meet its own, or a piece's padded bounds are not finite, which untangle pairs
// with every piece. The pieces to check are found with a grid of the padded bounds of the checked pieces alone, which
// costs far less than untangle's index of every piece when few are checked.
func tangled(lines []geom.Line, checked []bool) bool {
	// boxes holds the padded bounds of the checked pieces, and at where they are in lines.
	var boxes []geom.Rect
	var at []int
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for i, line := range lines {
		if !checked[i] {
			continue
		}
		r := line.Bounds()
		if !finite(r.Point) || !finite(r.BottomRight()) {
			return true
		}
		boxes, at = append(boxes, r), append(at, i)
		minX, minY = min(minX, float64(r.X)), min(minY, float64(r.Y))
		maxX, maxY = max(maxX, float64(r.Right())), max(maxY, float64(r.Bottom()))
	}
	// The grid has about four cells for each checked piece, shaped like the area they span.
	cells := 4 * len(boxes)
	cols := int(min(max(math.Ceil(math.Sqrt(float64(cells)*(maxX-minX)/(maxY-minY))), 1), float64(cells)))
	rows := (cells + cols - 1) / cols
	colWidth, rowHeight := (maxX-minX)/float64(cols), (maxY-minY)/float64(rows)
	// index returns which of n cells, each size wide from lo, v lies in, the first or last when it lies outside them.
	index := func(v, lo, size float64, n int) int {
		f := (v - lo) / size
		switch {
		case f < 0:
			return 0
		case f >= float64(n):
			return n - 1
		default:
			return int(f)
		}
	}
	span := func(r geom.Rect) (c0, c1, r0, r1 int) {
		return index(float64(r.X), minX, colWidth, cols), index(float64(r.Right()), minX, colWidth, cols),
			index(float64(r.Y), minY, rowHeight, rows), index(float64(r.Bottom()), minY, rowHeight, rows)
	}
	// members[starts[c]:starts[c+1]] lists the checked pieces whose padded bounds lie across cell c, by their place in
	// boxes. A checked piece lying across many cells makes the grid no cheaper than untangle's index.
	starts := make([]int, cols*rows+1)
	total := 0
	for _, r := range boxes {
		c0, c1, r0, r1 := span(r)
		if total += (c1 - c0 + 1) * (r1 - r0 + 1); total > 16*len(boxes) {
			return true
		}
		for y := r0; y <= r1; y++ {
			for x := c0; x <= c1; x++ {
				starts[y*cols+x+1]++
			}
		}
	}
	for c := 1; c < len(starts); c++ {
		starts[c] += starts[c-1]
	}
	members := make([]int, total)
	next := slices.Clone(starts)
	for m, r := range boxes {
		c0, c1, r0, r1 := span(r)
		for y := r0; y <= r1; y++ {
			for x := c0; x <= c1; x++ {
				members[next[y*cols+x]] = m
				next[y*cols+x]++
			}
		}
	}
	var inA, inB []geom.Point
	for j, b := range lines {
		r := b.Bounds()
		if !finite(r.Point) || !finite(r.BottomRight()) {
			return true
		}
		if float64(r.Right()) < minX || float64(r.X) > maxX || float64(r.Bottom()) < minY || float64(r.Y) > maxY {
			continue
		}
		c0, c1, r0, r1 := span(r)
		for y := r0; y <= r1; y++ {
			for x := c0; x <= c1; x++ {
				for _, m := range members[starts[y*cols+x]:starts[y*cols+x+1]] {
					if i := at[m]; i != j && boxes[m].Intersects(r) {
						a := lines[i]
						if segmentsCross(a.Start, a.End, b.Start, b.End) {
							return true
						}
						var overlap bool
						if overlap, inA, inB = overlaps(a, b, inA, inB); overlap {
							return true
						}
					}
				}
			}
		}
	}
	return false
}

// nearestEnd returns the endpoint of line that lies within the comparison tolerance of pt, the nearer one when both
// do, and whether either does.
func nearestEnd(line geom.Line, pt geom.Point, eps float32) (geom.Point, bool) {
	nearStart := line.Start.EqualWithin(pt, eps)
	switch {
	case !line.End.EqualWithin(pt, eps):
		return line.Start, nearStart
	case nearStart && chebyshev(line.Start, pt) <= chebyshev(line.End, pt):
		return line.Start, true
	default:
		return line.End, true
	}
}

// identical reports whether a and b are the same point down to the signs of their zero coordinates, which == ignores.
func identical(a, b geom.Point) bool {
	return math.Float32bits(a.X) == math.Float32bits(b.X) && math.Float32bits(a.Y) == math.Float32bits(b.Y)
}

// chebyshev returns the larger of the differences between the two points' coordinates.
func chebyshev(a, b geom.Point) float32 {
	return max(xmath.Abs(a.X-b.X), xmath.Abs(a.Y-b.Y))
}

// segmentChebyshev returns the distance from pt to the nearest point of the segment from s1 to s2, as chebyshev
// measures it. Moving a point by up to the comparison tolerance on each axis carries its line across another only where
// one of them has an endpoint within the tolerance of the other measured this way, which can be farther than the
// tolerance as the crow flies.
func segmentChebyshev(s1, s2, pt geom.Point) float64 {
	dx := float64(s2.X) - float64(s1.X)
	dy := float64(s2.Y) - float64(s1.Y)
	px := float64(pt.X) - float64(s1.X)
	py := float64(pt.Y) - float64(s1.Y)
	// The distance to the point at t along the segment is convex and piecewise linear in t, so it is least at an end,
	// or where either difference is zero, or where the two are equal in size. A t from a zero divisor is not in range.
	dist := math.Inf(1)
	for _, t := range [...]float64{0, 1, px / dx, py / dy, (px - py) / (dx - dy), (px + py) / (dx + dy)} {
		if t >= 0 && t <= 1 {
			dist = min(dist, max(math.Abs(px-t*dx), math.Abs(py-t*dy)))
		}
	}
	return dist
}

// segmentsCross reports whether the segments from a1 to a2 and from b1 to b2 cross at a point inside both, with each
// having one endpoint strictly on either side of the other.
func segmentsCross(a1, a2, b1, b2 geom.Point) bool {
	if max(a1.X, a2.X) < min(b1.X, b2.X) || max(b1.X, b2.X) < min(a1.X, a2.X) || max(a1.Y, a2.Y) < min(b1.Y, b2.Y) ||
		max(b1.Y, b2.Y) < min(a1.Y, a2.Y) {
		return false
	}
	return straddle(a1, a2, b1, b2)
}

// straddle reports whether each of the segments from a1 to a2 and from b1 to b2 has one endpoint strictly on either
// side of the other, which is whether they cross when their bounds meet.
func straddle(a1, a2, b1, b2 geom.Point) bool {
	// side returns the cross product (q-p)×(r-p), whose sign tells which side of the line through p and q the point r
	// lies on. The explicit conversion around each product keeps the compiler from fusing it into the subtraction.
	side := func(p, q, r geom.Point) float64 {
		return float64((float64(q.X)-float64(p.X))*(float64(r.Y)-float64(p.Y))) -
			float64((float64(q.Y)-float64(p.Y))*(float64(r.X)-float64(p.X)))
	}
	opposite := func(s, t float64) bool { return (s < 0 && t > 0) || (s > 0 && t < 0) }
	return opposite(side(a1, a2, b1), side(a1, a2, b2)) && opposite(side(b1, b2, a1), side(b1, b2, a2))
}

// segmentMeetsRect reports whether the segment from a to b meets r: whether their bounds overlap and the line through
// the segment does not leave all four corners of r strictly on one side.
func segmentMeetsRect(a, b geom.Point, r geom.Rect) bool {
	if max(a.X, b.X) < r.X || min(a.X, b.X) > r.Right() || max(a.Y, b.Y) < r.Y || min(a.Y, b.Y) > r.Bottom() {
		return false
	}
	dx := float64(b.X) - float64(a.X)
	dy := float64(b.Y) - float64(a.Y)
	var below, above bool
	for _, c := range [4]geom.Point{r.Point, r.TopRight(), r.BottomRight(), r.BottomLeft()} {
		side := dx*(float64(c.Y)-float64(a.Y)) - dy*(float64(c.X)-float64(a.X))
		below = below || side <= 0
		above = above || side >= 0
	}
	return below && above
}

// appendBeside appends to dst each of pts that lies beside the interior of line, within reach of it, which is the
// float32 resolution of the line's largest coordinate, and returns the result. That resolution bounds how far cutting a
// line at a crossing rounded to float32 shifts its pieces. Line.Bounds pads by more than it, so a point outside a
// line's bounds cannot lie beside it. Whether a point falls short of an end is measured from that end: measured from
// the other, a point nearer to it than float64 resolves beside the line's length, such as one a denormal step from it,
// would seem to lie on it.
func appendBeside(dst []geom.Point, line geom.Line, reach float64, pts ...geom.Point) []geom.Point {
	dx := float64(line.End.X) - float64(line.Start.X)
	dy := float64(line.End.Y) - float64(line.Start.Y)
	lenSqrd := dx*dx + dy*dy
	for _, pt := range pts {
		px := float64(pt.X) - float64(line.Start.X)
		py := float64(pt.Y) - float64(line.Start.Y)
		ex := float64(pt.X) - float64(line.End.X)
		ey := float64(pt.Y) - float64(line.End.Y)
		if px*dx+py*dy > 0 && ex*dx+ey*dy < 0 {
			if cross := px*dy - py*dx; cross*cross <= reach*reach*lenSqrd {
				dst = append(dst, pt)
			}
		}
	}
	return dst
}

// resolution returns the float32 resolution of line's largest coordinate.
func resolution(line geom.Line) float64 {
	_, exp := math.Frexp(max(math.Abs(float64(line.Start.X)), math.Abs(float64(line.Start.Y)),
		math.Abs(float64(line.End.X)), math.Abs(float64(line.End.Y))))
	return math.Ldexp(1, exp-24)
}

// keysBeside returns the least and greatest squared distance from the start of other that a point can lie at, given
// that it lies within off of the line through other and within reach of the line through line, widened against
// rounding. length and oLength are the lengths of line and other. The range is empty, its least greater than its
// greatest, when no point can.
func keysBeside(line geom.Line, length, reach float64, other geom.Line, oLength, off float64) (lo, hi float64) {
	dx := float64(line.End.X) - float64(line.Start.X)
	dy := float64(line.End.Y) - float64(line.Start.Y)
	ox := float64(other.End.X) - float64(other.Start.X)
	oy := float64(other.End.Y) - float64(other.Start.Y)
	ex := float64(other.Start.X) - float64(line.Start.X)
	ey := float64(other.Start.Y) - float64(line.Start.Y)
	// The point at distance s along the line through other lies |a+s*b| from the line through line, b being the sine of
	// the angle between them, so a point no farther than off from it lies no nearer than that less off.
	a := (ex*dy - ey*dx) / length
	b := (ox*dy - oy*dx) / (length * oLength)
	limit := reach + off + 1e-12*(math.Abs(ex)+math.Abs(ey)+oLength)
	if b == 0 {
		if math.Abs(a) > limit {
			return math.Inf(1), 0
		}
		return 0, math.Inf(1)
	}
	s0, s1 := (-limit-a)/b, (limit-a)/b
	if s0 > s1 {
		s0, s1 = s1, s0
	}
	switch {
	case s0 > 0:
		lo = s0 * s0
	case s1 < 0:
		lo = s1 * s1
	}
	return lo * (1 - 1e-9), (max(s0*s0, s1*s1) + off*off) * (1 + 1e-9)
}

// appendGroupSpans emits the pieces of one group of collinear overlapping lines. Every cut point in the group, the
// members' endpoints and any crossings with lines outside it, is projected onto the group's shared line, those within
// the tolerance of each other are merged, and each span between consecutive merged points that a member covers is
// appended once. Merging first makes the boundary of an overlap the same point for every member containing it.
func appendGroupSpans(work []geom.Line, members []int, cuts []geom.Point, cutRanges [][2]int, revised []geom.Line,
	eps float32,
) []geom.Line {
	// Project along the longest member, which parameterizes the shared line most stably, in float64, since squared
	// lengths and coordinate differences can overflow a float32.
	var dirX, dirY, bestSqrd float64
	for _, m := range members {
		dx := float64(work[m].End.X) - float64(work[m].Start.X)
		dy := float64(work[m].End.Y) - float64(work[m].Start.Y)
		if lenSqrd := dx*dx + dy*dy; lenSqrd > bestSqrd {
			bestSqrd = lenSqrd
			dirX, dirY = dx, dy
		}
	}
	length := math.Sqrt(bestSqrd)
	dirX /= length
	dirY /= length
	origin := work[members[0]].Start
	project := func(pt geom.Point) float64 {
		return (float64(pt.X)-float64(origin.X))*dirX + (float64(pt.Y)-float64(origin.Y))*dirY
	}
	type groupPoint struct {
		pt geom.Point
		t  float64
	}
	// The members' endpoints come first, so that the coverage step below finds member k's at indices 2k and 2k+1. The
	// crossings only add split points, so their positions do not matter.
	points := make([]groupPoint, 0, len(members)*3)
	for _, m := range members {
		points = append(points,
			groupPoint{pt: work[m].Start, t: project(work[m].Start)},
			groupPoint{pt: work[m].End, t: project(work[m].End)})
	}
	for _, m := range members {
		r := cutRanges[m]
		for _, pt := range cuts[r[0]:r[1]] {
			points = append(points, groupPoint{pt: pt, t: project(pt)})
		}
	}
	order := make([]int, len(points))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int { return cmp.Compare(points[a].t, points[b].t) })
	// Merge cut points within the tolerance of the first point of their cluster, which represents it. Representatives
	// are thus endpoints or crossings taken verbatim, and consecutive ones are more than the tolerance apart, which
	// keeps fragments shorter than the tolerance out of the result.
	clusterOf := make([]int, len(points))
	var reps []geom.Point
	var repT []float64
	for _, idx := range order {
		if len(reps) == 0 || points[idx].t > repT[len(repT)-1]+float64(eps) {
			reps = append(reps, points[idx].pt)
			repT = append(repT, points[idx].t)
		}
		clusterOf[idx] = len(reps) - 1
	}
	if len(reps) < 2 {
		return revised
	}
	covered := make([]bool, len(reps)-1)
	for k := range members {
		a := clusterOf[2*k]
		b := clusterOf[2*k+1]
		if a > b {
			a, b = b, a
		}
		for span := a; span < b; span++ {
			covered[span] = true
		}
	}
	for span, ok := range covered {
		if ok {
			revised = append(revised, geom.NewLine(reps[span], reps[span+1]))
		}
	}
	return revised
}

// collectLines splits line at each of the given intersection points, which it sorts in place, and appends the resulting
// segments to lines, returning the result. A point within eps of the last one kept is skipped, and a final segment
// whose ends are within eps of each other is dropped, as are segments outside viewPort when one is supplied.
func collectLines(line geom.Line, intersections []geom.Point, lines []geom.Line, viewPort *geom.Rect, eps float32,
) []geom.Line {
	sortAlong(line, intersections)
	return splitLine(line, intersections, lines, viewPort, eps)
}

// splitLine does what collectLines does, given intersection points already sorted along line.
func splitLine(line geom.Line, intersections []geom.Point, lines []geom.Line, viewPort *geom.Rect, eps float32,
) []geom.Line {
	start := line.Start
	for _, end := range intersections {
		// Lines meeting at one point yield it once per line, so skip any repeat of the current start.
		if end.EqualWithin(start, eps) {
			continue
		}
		if viewPort == nil || withinViewPort(*viewPort, start, end) {
			lines = append(lines, geom.NewLine(start, end))
		}
		start = end
	}
	if !line.End.EqualWithin(start, eps) && (viewPort == nil || withinViewPort(*viewPort, start, line.End)) {
		lines = append(lines, geom.NewLine(start, line.End))
	}
	return lines
}

// sortAlong sorts points lying on line by their distance from its start, which walks them from one end to the other.
// The squared distances are taken in float64, since they can overflow a float32.
func sortAlong(line geom.Line, pts []geom.Point) {
	slices.SortFunc(pts, func(a, b geom.Point) int {
		return cmp.Compare(distSqrd64(line.Start, a), distSqrd64(line.Start, b))
	})
}

// distSqrd64 returns the squared distance between the two points, taken in float64. The explicit conversion around each
// product keeps the compiler from fusing it into the sum, which it would do at some call sites and not others, so that
// the keys settle finds cut points by match those they were sorted by.
func distSqrd64(a, b geom.Point) float64 {
	dx := float64(b.X) - float64(a.X)
	dy := float64(b.Y) - float64(a.Y)
	return float64(dx*dx) + float64(dy*dy)
}

// withinViewPort reports whether the segment lies inside the view port, judged by its midpoint, which suffices since
// callers split segments at the port's edges. Rect.IntersectsLine would also accept an outside segment that merely
// touches an edge or corner, putting polygon vertices beyond the bounds.
func withinViewPort(viewPort geom.Rect, start, end geom.Point) bool {
	midX := (start.X + end.X) / 2
	midY := (start.Y + end.Y) / 2
	return midX >= viewPort.X && midX <= viewPort.Right() && midY >= viewPort.Y && midY <= viewPort.Bottom()
}

// SetViewPoint returns the polygon of the unobstructed area visible from viewPt.
//
// Deprecated: Use PolygonFrom instead, which this forwards to. Despite this method's name, a Visibility holds no view
// point state.
func (v *Visibility) SetViewPoint(viewPt geom.Point) []geom.Point {
	return v.PolygonFrom(viewPt)
}

// PolygonFrom returns the polygon of the unobstructed area visible from viewPt, or nil if viewPt is outside the bounds
// or no area is visible. Consecutive vertices are always distinct.
//
// An obstruction that passes within the point comparison tolerance of viewPt is ignored, since a zero-thickness wall
// through the eye blocks nothing measurable.
func (v *Visibility) PolygonFrom(viewPt geom.Point) []geom.Point {
	viewPt = viewPt.Sub(v.offset)
	if !viewPt.In(v.bounds) {
		return nil
	}

	// Clip the lines against the viewport, dropping any outside it.
	lines := make([]geom.Line, 0, len(v.lines)*2+4)
	viewport := [4]geom.Point{
		v.bounds.Point,
		v.bounds.TopRight(),
		v.bounds.BottomRight(),
		v.bounds.BottomLeft(),
	}
	var intersections []geom.Point
	// inside reports whether pt lies strictly inside the edge of the bounds that runs from viewport[j].
	inside := func(j int, pt geom.Point) bool {
		switch j {
		case 0:
			return pt.Y > v.bounds.Y
		case 1:
			return pt.X < v.bounds.Right()
		case 2:
			return pt.Y < v.bounds.Bottom()
		default:
			return pt.X > v.bounds.X
		}
	}
	for _, line := range v.lines {
		if !finite(line.Start) || !finite(line.End) {
			continue
		}
		// A zero-length obstruction blocks nothing.
		if line.Start == line.End {
			continue
		}
		// A wall within the tolerance of the eye occludes only rays along its own line, so it is dropped. An endpoint
		// at the view point also has no meaningful angle, which would corrupt the ordering of every line the wall is
		// compared against.
		if geom.PointSegmentDistanceSquared(line.Start, line.End, viewPt) <= v.epsilon*v.epsilon {
			continue
		}
		if (line.Start.X < v.bounds.X && line.End.X < v.bounds.X) ||
			(line.Start.Y < v.bounds.Y && line.End.Y < v.bounds.Y) ||
			(line.Start.X > v.bounds.Right() && line.End.X > v.bounds.Right()) ||
			(line.Start.Y > v.bounds.Bottom() && line.End.Y > v.bounds.Bottom()) {
			continue
		}
		intersections = intersections[:0]
		for j := range viewport {
			k := (j + 1) % len(viewport)
			pts, count := segmentIntersection(line.Start, line.End, viewport[j], viewport[k])
			for _, pt := range pts[:count] {
				// A crossing within the tolerance of an endpoint is not cut at, but an endpoint left poking beyond the
				// edge would put the edge in front of the wall along the ray to it, leaking what the wall should hide.
				// Snapping the endpoint onto the crossing makes the two tie, leaving the front to the ordering's
				// shared-point tie-break. An endpoint strictly inside the edge stays put, since the part of the wall
				// inside, however short, can hide a great deal from a view point beside it; the other endpoint is
				// snapped instead when it lies on or beyond the edge.
				near, far := &line.Start, &line.End
				if !pt.EqualWithin(*near, v.epsilon) {
					near, far = far, near
				}
				switch {
				case !pt.EqualWithin(*near, v.epsilon):
					intersections = append(intersections, pt)
				case !inside(j, *near):
					*near = pt
				case !inside(j, *far):
					*far = pt
				}
			}
		}
		// collectLines drops a fragment whose endpoints lie within the tolerance of each other, but a whole wall that
		// short can still close the gap between two others, so a wall the edges do not cut is kept as it is.
		if len(intersections) == 0 {
			if line.Start != line.End && withinViewPort(v.bounds, line.Start, line.End) {
				lines = append(lines, line)
			}
			continue
		}
		lines = collectLines(line, intersections, lines, &v.bounds, v.epsilon)
	}

	lines = append(
		lines,
		geom.NewLine(v.bounds.Point, v.bounds.TopRight()),
		geom.NewLine(v.bounds.TopRight(), v.bounds.BottomRight()),
		geom.NewLine(v.bounds.BottomRight(), v.bounds.BottomLeft()),
		geom.NewLine(v.bounds.BottomLeft(), v.bounds.Point),
	)

	return v.toWorld(v.computePolygon(viewPt, lines))
}

// toWorld translates a polygon from scene-local to world coordinates, clamping each vertex to the bounds. For a scene
// far from the origin, world coordinates are coarser than the scene-local tolerance, so consecutive vertices that
// collapse onto each other are reduced to one, and nil is returned if fewer than three are left.
func (v *Visibility) toWorld(polygon []geom.Point) []geom.Point {
	out := polygon[:0]
	for _, pt := range polygon {
		p := pt.Add(v.offset)
		p.X = min(max(p.X, v.world.X), v.world.Right())
		p.Y = min(max(p.Y, v.world.Y), v.world.Bottom())
		if len(out) != 0 && out[len(out)-1] == p {
			continue
		}
		out = append(out, p)
	}
	for len(out) > 1 && out[0] == out[len(out)-1] {
		out = out[:len(out)-1]
	}
	if len(out) < 3 {
		return nil
	}
	return out
}

func (v *Visibility) computePolygon(viewPt geom.Point, lines []geom.Line) []geom.Point {
	if len(lines) == 0 {
		return nil
	}
	sorted := sortLines(viewPt, lines)
	heap := newLineHeap(lines, viewPt, v.epsilon, v.angleEps)
	// The sweep starts along the +X direction from the view point, at the ±180° discontinuity, so the lines straddling
	// it are seeded first, ordered along a ray through the middle of the angular gap between the last endpoint and the
	// first. No endpoint lies inside the gap, so their order holds across all of it. The ray's length is derived from
	// the scene's extent, since a fixed length could vanish below the float32 resolution of a large coordinate,
	// collapsing the ray to a point.
	last := float64(sorted[len(sorted)-1].angle)
	mid := (last + (float64(sorted[0].angle)+360-last)/2) * math.Pi / 180
	reach := float64(max(1, v.bounds.Width, v.bounds.Height))
	// An endpoint at angle a lies in the direction a+180° from the view point.
	heap.seed(geom.NewPoint(float32(float64(viewPt.X)-reach*math.Cos(mid)),
		float32(float64(viewPt.Y)-reach*math.Sin(mid))))
	// In practice the sweep emits a little over one point per endpoint, so size the polygon for that.
	polygon := make([]geom.Point, 0, len(sorted)+len(sorted)/2)
	// transients holds the lines that enter and leave within the current batch, and links the endpoints chain finds.
	var transients []int
	var links []geom.Point
	// hides reports whether the line at index, if any, lies in front of pt along the ray from the view point to it.
	hides := func(index int, pt geom.Point) bool {
		if index == -1 {
			return false
		}
		line := lines[index]
		cur, ok := intersectLines(line.Start, line.End, viewPt, pt)
		if !ok || cur.EqualWithin(pt, v.epsilon) || distSqrd(cur, viewPt) >= distSqrd(pt, viewPt) ||
			(float64(cur.X)-float64(viewPt.X))*(float64(pt.X)-float64(viewPt.X))+
				(float64(cur.Y)-float64(viewPt.Y))*(float64(pt.Y)-float64(viewPt.Y)) <= 0 {
			return false
		}
		// The ray has to meet the line itself, not its extension.
		return cur.X >= min(line.Start.X, line.End.X)-v.epsilon && cur.X <= max(line.Start.X, line.End.X)+v.epsilon &&
			cur.Y >= min(line.Start.Y, line.End.Y)-v.epsilon && cur.Y <= max(line.Start.Y, line.End.Y)+v.epsilon
	}
	noise := float64(max(v.bounds.Width, v.bounds.Height)) * extentNoiseRatio
	// edgeOn reports whether a line from a to b is seen edge-on: whether a lies within noise, the float32 rounding
	// noise of scene-local coordinates as extentNoiseRatio estimates it, of the ray from the view point through b.
	edgeOn := func(a, b geom.Point) bool {
		bx := float64(b.X) - float64(viewPt.X)
		by := float64(b.Y) - float64(viewPt.Y)
		cross := (float64(a.X)-float64(viewPt.X))*by - (float64(a.Y)-float64(viewPt.Y))*bx
		return cross*cross <= noise*noise*(bx*bx+by*by)
	}
	// chain follows the lines in transients from pt, each to its other endpoint, which has to lie after the one it
	// leaves in the sweep's direction when forward is set, and before it otherwise, and must not be hidden by the line
	// at index front. A line seen edge-on hides nothing, and following it would only double the boundary back along it
	// or add a vertex in line with its neighbors, so it is not followed. It returns the endpoints reached, in order.
	chain := func(pt geom.Point, forward bool, front int) []geom.Point {
		links = links[:0]
		for {
			next := -1
			for k, index := range transients {
				other := lines[index].Start
				switch pt {
				case lines[index].Start:
					other = lines[index].End
				case lines[index].End:
				default:
					continue
				}
				if precedes(viewPt, pt, other) == forward && !edgeOn(pt, other) && !hides(front, other) {
					next, pt = k, other
					break
				}
			}
			if next == -1 {
				return links
			}
			transients[next] = transients[len(transients)-1]
			transients = transients[:len(transients)-1]
			links = append(links, pt)
		}
	}
	i := 0
	for i < len(sorted) {
		orig := i
		for i++; i < len(sorted) && sorted[i].angle < sorted[orig].angle+v.angleEps; i++ {
		}
		extend := false
		shorten := false
		vertex := sorted[orig].pt(lines)
		oldLine := heap.nearest()
		// The batch's removals happen before its insertions. A line ending at a point that another line passes through
		// or starts from swaps its order against that line at this batch's angle, and a sift compares a newcomer only
		// against its ancestors, relying on every other pair being ordered consistently. The ending line therefore
		// leaves first, or a newcomer could end up in front of a line that occludes it.
		for j := orig; j < i; j++ {
			if heap.contains(sorted[j].lineIndex) {
				if sorted[j].lineIndex == oldLine {
					extend = true
					vertex = sorted[j].pt(lines)
				}
				heap.remove(sorted[j].lineIndex, vertex)
				sorted[j].handled = true
			}
		}
		// The insertions, and the removals of lines entering and leaving within the batch, are all ordered along the
		// ray to the batch's last endpoint, which every line still in the heap after the batch reaches. The ray to an
		// earlier endpoint meets only the extension of a line entering later in the batch, which for a wall the eye
		// nearly touches lies a whole tolerance bucket from where the wall starts. Ordering along several rays would
		// also leave the heap inconsistent: a wall seen almost edge-on can be hit along one and missed along another,
		// so that a newcomer sifted past it is never compared against the wall that hides it. A batch's endpoints need
		// not be sorted by their true angles, so the last is found by comparing them directly.
		latest := sorted[orig].pt(lines)
		for j := orig + 1; j < i; j++ {
			if pt := sorted[j].pt(lines); precedes(viewPt, latest, pt) {
				latest = pt
			}
		}
		transients = transients[:0]
		for j := orig; j < i; j++ {
			if sorted[j].handled {
				continue
			}
			if heap.contains(sorted[j].lineIndex) {
				// The line entered at its other endpoint within this same batch, and leaves again here.
				heap.remove(sorted[j].lineIndex, latest)
				transients = append(transients, sorted[j].lineIndex)
				continue
			}
			heap.insert(sorted[j].lineIndex, latest)
			if heap.nearest() != oldLine {
				shorten = true
			}
		}
		// The removals above can empty the heap, so nearest may return -1. The line nearest after the batch may have
		// entered it at an endpoint other than vertex, where the ray to vertex meets only the line's extension, so its
		// vertex is that endpoint instead, and the old line hands over to it on the ray to that endpoint. Lines
		// entering and leaving within the batch carry the boundary on from where the old line ends, or back from where
		// the new one starts, as far as they lie in front of the other line.
		newLine := heap.nearest()
		var start geom.Point
		started := false
		for j := orig; j < i && newLine != -1; j++ {
			if sorted[j].lineIndex == newLine && !sorted[j].handled {
				start, started = sorted[j].pt(lines), true
				break
			}
		}
		if extend {
			polygon = v.appendVertex(polygon, vertex)
			last := vertex
			for _, pt := range chain(vertex, true, newLine) {
				polygon = v.appendVertex(polygon, pt)
				last = pt
			}
			if newLine != -1 {
				line := lines[newLine]
				if started && !precedes(viewPt, start, last) {
					polygon = v.appendVertex(polygon, start)
				} else if cur, intersects := intersectLines(line.Start, line.End, viewPt, last); intersects {
					polygon = v.appendVertex(polygon, cur)
				}
			}
		} else if shorten {
			first := vertex
			links = links[:0]
			if started {
				first = start
				if links = chain(start, false, oldLine); len(links) != 0 {
					first = links[len(links)-1]
				}
			}
			if oldLine != -1 {
				line := lines[oldLine]
				if cur, intersects := intersectLines(line.Start, line.End, viewPt, first); intersects {
					polygon = v.appendVertex(polygon, cur)
				}
			}
			for k := len(links) - 1; k >= 0; k-- {
				polygon = v.appendVertex(polygon, links[k])
			}
			switch {
			case started:
				polygon = v.appendVertex(polygon, start)
			case newLine != -1:
				line := lines[newLine]
				if cur, intersects := intersectLines(line.Start, line.End, viewPt, vertex); intersects {
					polygon = v.appendVertex(polygon, cur)
				}
			}
		}
	}
	// The sweep can finish on the vertex it started from. Drop that repeat, since the closing edge is implicit.
	if len(polygon) > 1 && polygon[0].EqualWithin(polygon[len(polygon)-1], v.epsilon) {
		polygon = polygon[:len(polygon)-1]
	}
	// A scene whose extent is at the scale of the tolerance, such as a sliver bounds, can collapse the sweep's output
	// to one or two points, which enclose nothing.
	if len(polygon) < 3 {
		return nil
	}
	return polygon
}

// appendVertex clamps pt to the bounds and appends it to the polygon, unless it lies within the tolerance of the vertex
// already at the end. The clamp is needed because the sweep intersects rays with the infinite line through the nearest
// occluder, and a ray nearly parallel to a bounds edge, as near a corner of a very elongated rectangle, can meet it
// well beyond the edge's end.
func (v *Visibility) appendVertex(polygon []geom.Point, pt geom.Point) []geom.Point {
	pt.X = min(max(pt.X, v.bounds.X), v.bounds.Right())
	pt.Y = min(max(pt.Y, v.bounds.Y), v.bounds.Bottom())
	if len(polygon) != 0 && polygon[len(polygon)-1].EqualWithin(pt, v.epsilon) {
		return polygon
	}
	return append(polygon, pt)
}

// lineHeap is a min-heap of indices into lines, ordered by how close each line is to viewPt along a ray towards a
// destination supplied per operation. order holds line indices by heap position, and slot its inverse, heap positions
// by line index, so that a line can be found in the heap without searching.
type lineHeap struct {
	lines   []geom.Line
	order   []int
	slot    []int
	viewPt  geom.Point
	epsilon float32
	turnCos float64 // The cosine of the sweep's angular tolerance.
	turnSin float64 // The sine of the sweep's angular tolerance.
}

// newLineHeap returns an empty heap over the given lines. angleEps is the sweep's angular tolerance, in degrees.
func newLineHeap(lines []geom.Line, viewPt geom.Point, epsilon, angleEps float32) lineHeap {
	backing := make([]int, len(lines)*2)
	turnSin, turnCos := math.Sincos(float64(angleEps) * math.Pi / 180)
	h := lineHeap{
		lines:   lines,
		order:   backing[:0:len(lines)],
		slot:    backing[len(lines):],
		viewPt:  viewPt,
		epsilon: epsilon,
		turnCos: turnCos,
		turnSin: turnSin,
	}
	for i := range h.slot {
		h.slot[i] = -1
	}
	return h
}

// contains reports whether the given line is currently in the heap.
func (h *lineHeap) contains(lineIndex int) bool {
	return h.slot[lineIndex] != -1
}

// nearest returns the index of the line closest to the view point, or -1 if the heap is empty.
func (h *lineHeap) nearest() int {
	if len(h.order) == 0 {
		return -1
	}
	return h.order[0]
}

// insert adds the given line to the heap, ordering it against the ray from the view point towards destination.
func (h *lineHeap) insert(lineIndex int, destination geom.Point) {
	cur := len(h.order)
	h.order = append(h.order, lineIndex)
	h.slot[lineIndex] = cur
	h.siftUp(cur, destination)
}

// seed fills the empty heap with the lines that straddle the ±180° discontinuity the sweep starts from, ordered by
// where the ray from the view point towards destination, which must lie in the angular gap around that discontinuity,
// crosses their lines, nearest first. Unlike lessThan, it compares the crossings exactly and resorts to lessThan only
// when they coincide: two lines meeting at an endpoint just ahead of the ray compare within the tolerance along it, and
// lessThan orders them as they are beyond that point when it lies within the sweep's angular tolerance, the reverse of
// their order along the ray. A sorted slice is a valid heap.
func (h *lineHeap) seed(destination geom.Point) {
	for i, line := range h.lines {
		a1 := angle(line.Start, h.viewPt)
		a2 := angle(line.End, h.viewPt)
		// Both angles lie within [-180,180], so a straddling line has them on opposite sides of zero and more than 180°
		// apart.
		if (a1 <= 0 && a2 >= 0 && a2-a1 > 180) || (a2 <= 0 && a1 >= 0 && a1-a2 > 180) {
			h.order = append(h.order, i)
		}
	}
	rx := float64(destination.X) - float64(h.viewPt.X)
	ry := float64(destination.Y) - float64(h.viewPt.Y)
	// crossing returns how far along the ray it crosses the given line, in units of the ray's length. A line parallel
	// to the ray sorts last, as in lessThan.
	crossing := func(index int) float64 {
		line := h.lines[index]
		sx := float64(line.End.X) - float64(line.Start.X)
		sy := float64(line.End.Y) - float64(line.Start.Y)
		d := rx*sy - ry*sx
		if d == 0 {
			return math.Inf(1)
		}
		return ((float64(line.Start.X)-float64(h.viewPt.X))*sy - (float64(line.Start.Y)-float64(h.viewPt.Y))*sx) / d
	}
	slices.SortFunc(h.order, func(a, b int) int {
		if result := cmp.Compare(crossing(a), crossing(b)); result != 0 {
			return result
		}
		switch {
		case h.lessThan(a, b, destination):
			return -1
		case h.lessThan(b, a, destination):
			return 1
		default:
			return 0
		}
	})
	for i, index := range h.order {
		h.slot[index] = i
	}
}

// remove takes the given line back out of the heap, reordering what is left against the ray from the view point
// towards destination.
func (h *lineHeap) remove(lineIndex int, destination geom.Point) {
	cur := h.slot[lineIndex]
	h.slot[lineIndex] = -1
	last := len(h.order) - 1
	if cur != last {
		h.order[cur] = h.order[last]
		h.slot[h.order[cur]] = cur
	}
	h.order = h.order[:last]
	if cur != last && !h.siftUp(cur, destination) {
		h.siftDown(cur, destination)
	}
}

// swap exchanges the entries at two heap positions, keeping slot in step with order.
func (h *lineHeap) swap(a, b int) {
	h.slot[h.order[a]], h.slot[h.order[b]] = b, a
	h.order[a], h.order[b] = h.order[b], h.order[a]
}

// siftUp moves the entry at the given heap position towards the front while it is closer than its parent, reporting
// whether it moved at all.
func (h *lineHeap) siftUp(cur int, destination geom.Point) bool {
	moved := false
	for cur > 0 {
		parent := (cur - 1) / 2
		if !h.lessThan(h.order[cur], h.order[parent], destination) {
			break
		}
		h.swap(cur, parent)
		cur = parent
		moved = true
	}
	return moved
}

// siftDown moves the entry at the given heap position towards the back while either child is closer than it is.
func (h *lineHeap) siftDown(cur int, destination geom.Point) {
	for {
		left := 2*cur + 1
		if left >= len(h.order) {
			return
		}
		closest := left
		if right := left + 1; right < len(h.order) && h.lessThan(h.order[right], h.order[left], destination) {
			closest = right
		}
		if !h.lessThan(h.order[closest], h.order[cur], destination) {
			return
		}
		h.swap(cur, closest)
		cur = closest
	}
}

// lessThan reports whether the line at index1 is closer to the view point along the ray towards destination than the
// line at index2. A line intersectLines finds parallel to the ray sorts as infinitely far away, and two such lines are
// equivalent.
//
// The comparison is a strict weak ordering, which the sifts depend on: distances are compared by the tolerance-sized
// bucket they fall in rather than by pairwise epsilon equality, which is not transitive and admits ordering cycles.
// Bucket ties, lines sharing a point on the current ray, are broken by where the lines cross the ray turned forward by
// the sweep's angular tolerance, then by frontKey, then by length. Lines meeting within that tolerance of the current
// ray are thus ordered as they are beyond their meeting point, which is the order the sweep needs once it moves past
// the current batch of endpoints, while lines meeting farther ahead keep their order along the current ray until the
// sweep reaches the batch holding their meeting point.
func (h *lineHeap) lessThan(index1, index2 int, destination geom.Point) bool {
	pt1, intersects1 := intersectLines(h.lines[index1].Start, h.lines[index1].End, h.viewPt, destination)
	pt2, intersects2 := intersectLines(h.lines[index2].Start, h.lines[index2].End, h.viewPt, destination)
	if !intersects1 {
		return false
	}
	if !intersects2 {
		return true
	}
	b1 := xmath.Floor(xmath.Sqrt(distSqrd(pt1, h.viewPt)) / h.epsilon)
	b2 := xmath.Floor(xmath.Sqrt(distSqrd(pt2, h.viewPt)) / h.epsilon)
	if b1 != b2 {
		return b1 < b2
	}
	if t1, t2 := h.turnedCrossing(index1, destination), h.turnedCrossing(index2, destination); t1 != t2 {
		return t1 < t2
	}
	k1 := h.frontKey(index1, pt1)
	k2 := h.frontKey(index2, pt2)
	if k1 != k2 {
		return k1 < k2
	}
	// Collinear lines have equal keys and occlude alike. Putting the shorter one in front keeps its removal visible to
	// the sweep, so that the endpoints of a wall lying along a bounds edge still become vertices.
	return distSqrd(h.lines[index1].Start, h.lines[index1].End) < distSqrd(h.lines[index2].Start, h.lines[index2].End)
}

// turnedCrossing returns how far along the ray from the view point towards destination, turned forward by the sweep's
// angular tolerance, the line at the given index crosses it, in units of the ray's length, or +Inf if the turned ray
// misses it. The result is rounded to float32 so that collinear lines, whose crossings differ only by float64
// rounding, tie.
func (h *lineHeap) turnedCrossing(index int, destination geom.Point) float32 {
	dx := float64(destination.X) - float64(h.viewPt.X)
	dy := float64(destination.Y) - float64(h.viewPt.Y)
	rx := dx*h.turnCos - dy*h.turnSin
	ry := dx*h.turnSin + dy*h.turnCos
	line := h.lines[index]
	sx := float64(line.End.X) - float64(line.Start.X)
	sy := float64(line.End.Y) - float64(line.Start.Y)
	d := rx*sy - ry*sx
	if d*d <= (parallelEpsilonSqrd*(rx*rx+ry*ry))*(sx*sx+sy*sy) {
		return float32(math.Inf(1))
	}
	t := ((float64(line.Start.X)-float64(h.viewPt.X))*sy - (float64(line.Start.Y)-float64(h.viewPt.Y))*sx) / d
	if t <= 0 {
		return float32(math.Inf(1))
	}
	return float32(t)
}

// frontKey returns the rate at which the crossing distance of the line at the given index changes as the sweep's ray
// rotates forward past its crossing point pt, up to a positive factor shared by every line crossing the ray there: the
// cotangent of the angle between the line and the direction from pt back to the view point. Of two lines crossing the
// ray at the same point, the one whose distance shrinks faster or grows more slowly lies in front just beyond it, so
// the smaller key is the nearer line. The key does not depend on which way the line's endpoints are ordered.
func (h *lineHeap) frontKey(index int, pt geom.Point) float64 {
	ux := float64(h.lines[index].End.X) - float64(h.lines[index].Start.X)
	uy := float64(h.lines[index].End.Y) - float64(h.lines[index].Start.Y)
	ex := float64(h.viewPt.X) - float64(pt.X)
	ey := float64(h.viewPt.Y) - float64(pt.Y)
	cross := ex*uy - ey*ux
	if cross == 0 {
		// The line runs along the ray, which intersectLines rejects as parallel before the keys are compared, so this
		// should be unreachable. +Inf puts such a line last.
		return math.Inf(1)
	}
	return (ux*ex + uy*ey) / cross
}

func sortLines(position geom.Point, lines []geom.Line) []endPoint {
	points := make([]endPoint, len(lines)*2)
	pos := 0
	for i, line := range lines {
		points[pos].lineIndex = i
		points[pos].angle = angle(line.Start, position)
		points[pos].start = true
		pos++
		points[pos].lineIndex = i
		points[pos].angle = angle(line.End, position)
		points[pos].start = false
		pos++
	}
	slices.SortFunc(points, func(a, b endPoint) int {
		if result := cmp.Compare(a.angle, b.angle); result != 0 {
			return result
		}
		if result := cmp.Compare(distSqrd(a.pt(lines), position), distSqrd(b.pt(lines), position)); result != 0 {
			return result
		}
		if a.start == b.start {
			return 0
		}
		if a.start {
			return 1
		}
		return -1
	})
	return points
}

func angle(a, b geom.Point) float32 {
	return xmath.Atan2(b.Y-a.Y, b.X-a.X) * 180 / math.Pi
}

// precedes reports whether the sweep around viewPt reaches a before b, for points less than 180° apart as seen from
// it.
func precedes(viewPt, a, b geom.Point) bool {
	ax := float64(a.X) - float64(viewPt.X)
	ay := float64(a.Y) - float64(viewPt.Y)
	bx := float64(b.X) - float64(viewPt.X)
	by := float64(b.Y) - float64(viewPt.Y)
	return ax*by > ay*bx
}

// pointEpsilon returns the tolerance for comparing points in a scene whose finest meaningful dimension is feature and
// whose overall extent is extent. The feature term keeps behavior the same at every scale, the extent term keeps the
// tolerance above the float32 rounding noise of scene-local coordinates, and the fixed floor keeps it above zero. The
// dimensions are float64 because the span of finite float32 coordinates can exceed the float32 range.
func pointEpsilon(feature, extent float64) float32 {
	return float32(max(feature*pointEpsilonRatio, extent*extentNoiseRatio, minPointEpsilon))
}

// angleEpsilon returns the tolerance, in degrees, for treating two endpoints as lying at the same angle from the view
// point: the angle the point comparison tolerance subtends at the length of the scene's diagonal, so that endpoints
// sharing a batch of the sweep lie within about that tolerance of a common ray. A fixed angle could merge a wall
// endpoint with a bounds corner it merely aligns with, deleting or inflating the wall's shadow.
func angleEpsilon(epsilon, diagonal float32) float32 {
	if diagonal <= 0 || xmath.IsInf(diagonal, 0) {
		return minAngleEpsilon
	}
	return max(epsilon/diagonal*(180/math.Pi), minAngleEpsilon)
}

// finite reports whether neither of pt's coordinates is NaN or infinite.
func finite(pt geom.Point) bool {
	return !xmath.IsNaN(pt.X) && !xmath.IsNaN(pt.Y) && !xmath.IsInf(pt.X, 0) && !xmath.IsInf(pt.Y, 0)
}

func distSqrd(a, b geom.Point) float32 {
	dx := a.X - b.X
	dy := a.Y - b.Y
	return dx*dx + dy*dy
}

// intersectLines returns the point where the infinite lines through the two segments cross. It reports false when the
// lines are parallel or nearly so, comparing the squared sine of the angle between them against parallelEpsilonSqrd,
// whatever the scale.
//
// The arithmetic is done in float64 because lessThan buckets the crossing distances by the comparison tolerance, and
// lines sharing a point on the current ray must land in the same bucket for its tie-breaks to engage; float32 rounding
// is a large enough fraction of the bucket width to separate them.
func intersectLines(s1, e1, s2, e2 geom.Point) (geom.Point, bool) {
	dbx := float64(e2.X) - float64(s2.X)
	dby := float64(e2.Y) - float64(s2.Y)
	dax := float64(e1.X) - float64(s1.X)
	day := float64(e1.Y) - float64(s1.Y)
	ub := dby*dax - dbx*day
	if ub*ub <= (parallelEpsilonSqrd*(dax*dax+day*day))*(dbx*dbx+dby*dby) {
		return geom.Point{}, false
	}
	ua := (dbx*(float64(s1.Y)-float64(s2.Y)) - dby*(float64(s1.X)-float64(s2.X))) / ub
	return geom.Point{X: float32(float64(s1.X) + ua*dax), Y: float32(float64(s1.Y) + ua*day)}, true
}

// segmentIntersection returns what geom.LineIntersection does, as a count of the points it fills in rather than as a
// slice: 0 means no intersection, 1 a single shared point, and 2 the ends of a collinear overlapping span. Segments of
// nonzero length whose coordinate differences are exact in float64, which is all but those mixing magnitudes more
// than a factor of 2^29 apart, are handled here with LineIntersection's own arithmetic, avoiding its allocation; the
// rest are handed to it.
func segmentIntersection(a1, a2, b1, b2 geom.Point) (pts [2]geom.Point, count int) {
	pts, count, _ = intersectUnlessApart(a1, a2, b1, b2, math.Inf(1), math.Inf(1))
	return pts, count
}

// intersectUnlessApart returns what segmentIntersection does, unless it finds the segments to be apart: every point of
// B farther from the line through A than farA divided by A's length, or every point of A farther from the line through
// B than farB divided by B's length. That is told from the cross products alone, short of the work of intersecting
// them, and the distances must be ones rounding cannot matter to.
func intersectUnlessApart(a1, a2, b1, b2 geom.Point, farA, farB float64) (pts [2]geom.Point, count int, apart bool) {
	abdx := float64(a1.X) - float64(b1.X)
	abdy := float64(a1.Y) - float64(b1.Y)
	bdx := float64(b2.X) - float64(b1.X)
	bdy := float64(b2.Y) - float64(b1.Y)
	adx := float64(a2.X) - float64(a1.X)
	ady := float64(a2.Y) - float64(a1.Y)
	// With exact differences, these are the values LineIntersection's cross products take. The explicit conversion
	// around each product keeps the compiler from fusing it into the subtraction.
	uat := float64(bdx*abdy) - float64(bdy*abdx)
	ubt := float64(adx*abdy) - float64(ady*abdx)
	ub := float64(bdy*adx) - float64(bdx*ady)
	// The ends of B lie -ubt and ub-ubt from the line through A, times A's length, and those of A uat and uat-ub from
	// the line through B, times B's length. A segment is apart from a line both its ends are that far to one side of.
	if (ubt > farA && ubt-ub > farA) || (ubt < -farA && ubt-ub < -farA) || (uat > farB && uat-ub > farB) ||
		(uat < -farB && uat-ub < -farB) {
		return pts, 0, true
	}
	if (adx == 0 && ady == 0) || (bdx == 0 && bdy == 0) || !exactDiff(abdx, a1.X, b1.X) ||
		!exactDiff(abdy, a1.Y, b1.Y) || !exactDiff(bdx, b2.X, b1.X) || !exactDiff(bdy, b2.Y, b1.Y) ||
		!exactDiff(adx, a2.X, a1.X) || !exactDiff(ady, a2.Y, a1.Y) {
		count = copy(pts[:], geom.LineIntersection(a1, a2, b1, b2))
		return pts, count, false
	}
	if ub != 0 {
		// Not parallel, so there is at most a single crossing.
		a := uat / ub
		if a >= 0 && a <= 1 {
			if b := ubt / ub; b >= 0 && b <= 1 {
				pts[0] = geom.Point{X: float32(float64(a1.X) + a*adx), Y: float32(float64(a1.Y) + a*ady)}
				count = 1
			}
		}
		return pts, count, false
	}
	// Parallel. Either numerator being zero implies the other in exact arithmetic, but requiring both guards against a
	// phantom overlap when rounding zeroes only one for parallel but offset segments.
	if uat != 0 || ubt != 0 {
		return pts, 0, false
	}
	// The overlap is bounded by input points, so it is found by exactly comparing their coordinates along the axis in
	// which A changes most, negated where needed so that they increase from a1 to a2.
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
	pts[0], pts[1] = a1, a2
	pStart, pEnd := pa1, pa2
	if pb1 > pa1 {
		pts[0], pStart = b1, pb1
	}
	if pb2 < pa2 {
		pts[1], pEnd = b2, pb2
	}
	switch {
	case pStart > pEnd:
		return [2]geom.Point{}, 0, false
	case pStart == pEnd:
		pts[1] = geom.Point{}
		return pts, 1, false
	default:
		return pts, 2, false
	}
}

// exactDiff reports whether d, the float64 difference a-b, is exact. By Dekker's Fast2Sum, removing the operand of
// larger magnitude from d is itself exact, and leaves the other operand if and only if d is exact.
func exactDiff(d float64, a, b float32) bool {
	return d-float64(a) == -float64(b) && d+float64(b) == float64(a)
}

type endPoint struct {
	lineIndex int
	angle     float32
	start     bool
	// handled marks an event the sweep's removal pass has already consumed, so the insertion pass skips it.
	handled bool
}

func (ep *endPoint) pt(lines []geom.Line) geom.Point {
	if ep.start {
		return lines[ep.lineIndex].Start
	}
	return lines[ep.lineIndex].End
}
