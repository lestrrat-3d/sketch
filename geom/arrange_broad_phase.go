package geom

import (
	"cmp"
	"slices"
)

// broadPhaseRel is the relative reach added to every tiny segment's bounding box on
// top of the vertex-merge tolerance. It is sized by the LARGEST of three bounds, all
// relative to a chord's own length:
//
//   - segParams' segEps=1e-9 on the chord parameter (a hit lies within segEps·length
//     of each chord);
//   - collinearOverlap's 1e-7 perpendicular-gap band and 1e-9 overlap-length band;
//   - the rounding slop of segParams' own intersection solve. That solve accepts a
//     pair down to |d1×d2| = 1e-12·|d1||d2|, and at that near-parallel limit the
//     computed chord parameters carry an absolute error of order
//     eps/1e-12 ≈ 4e-4 relative to the chord lengths — three orders of magnitude
//     ABOVE segEps, and the term that actually sets this constant.
//
// 1e-3 dominates all three, so the reach only ever ADMITS more pairs than the exact
// tests would accept — see candidatePairs' doc comment and TestBroadPhaseIsSuperset.
//
// The third bound holds for geometry whose coordinates are within a few chord
// lengths of the origin. Far from it, the cancellation in that solve grows with the
// coordinate magnitude and no relative reach bounds it — but neither is segParams'
// own answer meaningful there, so the arrangement is already unreliable in that
// regime and the broad phase adds no failure mode of its own.
const broadPhaseRel = 1e-3

// segBox is an axis-aligned bounding box, already expanded by a segment's reach.
type segBox struct{ minX, minY, maxX, maxY float64 }

// union returns the box around both boxes. A NaN bound stays NaN, and
// boxesOverlap then rules nothing out on it.
func (b segBox) union(c segBox) segBox {
	return segBox{min(b.minX, c.minX), min(b.minY, c.minY), max(b.maxX, c.maxX), max(b.maxY, c.maxY)}
}

// segReach is tiny segment i's expansion beyond its raw chord bounding box: the
// vertex-merge distance (which is what forEachMergedEnd welds two DIFFERENT
// sources' endpoints within) plus broadPhaseRel times the segment's own chord
// length (which dominates segParams' and collinearOverlap's relative bands — see
// the proof in .claude/docs/profiles-geom.md, "The broad-phase reach").
func (a *arranger) segReach(i int) float64 {
	return a.merge + broadPhaseRel*a.segLen(i)
}

// segBoxOf returns tiny segment i's chord bounding box expanded by its reach.
func (a *arranger) segBoxOf(i int) segBox {
	s := &a.segs[i]
	minX, maxX := s.ax, s.bx
	if minX > maxX {
		minX, maxX = maxX, minX
	}
	minY, maxY := s.ay, s.by
	if minY > maxY {
		minY, maxY = maxY, minY
	}
	r := a.segReach(i)
	return segBox{minX - r, minY - r, maxX + r, maxY + r}
}

// segBoxCache returns every tiny segment's reach-expanded bounding box, computing
// it once and caching it on the arranger. a.segs is fixed by the time this is first
// called (densify is the only appender, and it runs before intersect), so the boxes
// stay valid for the arranger's remaining passes. Shared by candidatePairs' sweep and
// sampledCrossingsExplained's box reject so neither recomputes a box the other
// already has.
func (a *arranger) segBoxCache() []segBox {
	if a.segBoxes == nil && len(a.segs) > 0 {
		a.segBoxes = make([]segBox, a.budget.preflight(len(a.segs)))
		for i := range a.segs {
			a.budget.step(1)
			a.segBoxes[i] = a.segBoxOf(i)
		}
	}
	return a.segBoxes
}

// sourceBoxCache returns, for every source, the union of its tiny segments'
// reach-expanded boxes. Two disjoint source boxes prove that no segment-box pair
// from those sources overlaps, so sampledCrossingsExplained can skip its nested
// segment scan. sourceSegs is fixed before analyticPrepass examines any source pair.
func (a *arranger) sourceBoxCache() []segBox {
	if a.sourceBoxes != nil || len(a.sources) == 0 {
		return a.sourceBoxes
	}
	boxes := a.segBoxCache()
	a.sourceBoxes = make([]segBox, a.budget.preflight(len(a.sources)))
	for src, segs := range a.sourceSegs {
		a.budget.step(1)
		if len(segs) == 0 {
			continue
		}
		box := boxes[segs[0]]
		for _, si := range segs[1:] {
			a.budget.step(1)
			box = box.union(boxes[si])
		}
		a.sourceBoxes[src] = box
	}
	return a.sourceBoxes
}

// disjointCircleSources reports whether every source is a circle and no two
// sources' reach-expanded boxes overlap. Simple circles cannot self-intersect,
// so this proves the sampled pair walk has no work to do.
func (a *arranger) disjointCircleSources() bool {
	if len(a.sources) < 2 {
		return false
	}
	for i := range a.sources {
		a.budget.step(1)
		if a.sources[i].kind != srcCircle {
			return false
		}
	}
	boxes := a.sourceBoxCache()
	for i := range boxes {
		for j := i + 1; j < len(boxes); j++ {
			a.budget.step(1)
			if boxesOverlap(boxes[i], boxes[j]) {
				return false
			}
		}
	}
	return true
}

// boxesOverlap reports whether two boxes overlap, treating a touch (shared edge or
// corner) as an overlap: the pair tests intersect's loop body guards on are
// tolerance-bounded equalities, so a box touch is exactly the boundary case those
// tests can still fire on.
func boxesOverlap(a, b segBox) bool {
	if a.maxX < b.minX || b.maxX < a.minX {
		return false
	}
	if a.maxY < b.minY || b.maxY < a.minY {
		return false
	}
	return true
}

// candidatePairs returns, for every tiny segment i, the ascending list of j > i
// whose reach-expanded boxes overlap i's. It is a conservative broad phase: the
// three predicates intersect's loop body gates every side effect on —
// forEachMergedEnd, segParams, collinearOverlap — never fire on a pair whose
// expanded boxes fail to overlap (see .claude/docs/profiles-geom.md, "The
// broad-phase reach", and TestBroadPhaseIsSuperset), so candidatePairs may only
// ever ADD pairs beyond what those predicates would accept, never drop one they
// would have fired on.
//
// Implementation is a standard sort-and-sweep on minX: segments are visited in
// ascending minX order (ties broken by original index, so the sweep itself is
// deterministic), and an "active" set holds every segment whose box could still
// overlap a later one's. Before a segment is inserted, any active segment whose
// maxX already sits below the new segment's minX is evicted — it can never
// overlap anything with an even larger minX, since minX values only increase
// through the sweep. Every remaining active segment is then checked for a y-axis
// overlap (the x-overlap is guaranteed by the sweep order) and, on a hit,
// recorded under the smaller of the two original indices. The result is finally
// sorted per-index so the caller's (i, cand[i]) walk visits pairs in the same
// relative order the old lexicographic (i, j) scan did — load-bearing because
// splitFragments dedups near-equal cut parameters keeping the first, and
// sort.Slice is unstable.
//
// A call with a budget stops when the scene has more than maxArrangementRecords
// pairs, and charges their bytes and work before it allocates the list. Under
// limits stated by WithBoundedLimits it instead charges a record and the bytes
// for each batch of pairs as the sweep counts them, so it stops at the stated
// record or byte limit. A call without a budget has no limit, and no way to
// report one: the memory for the pairs then grows with their number, at worst
// with the square of the number of segments.
func (a *arranger) candidatePairs() [][]int {
	n := len(a.segs)
	cand := make([][]int, a.budget.preflight(n))
	if n == 0 {
		return cand
	}
	boxes := a.segBoxCache()
	order := make([]int, a.budget.preflight(n))
	for i := 0; i < n; i++ {
		a.budget.step(1)
		order[i] = i
	}
	a.budget.reserveSort(len(order))
	slices.SortFunc(order, func(x, y int) int {
		a.budget.step(1)
		bx, by := boxes[x], boxes[y]
		if bx.minX != by.minX {
			return cmp.Compare(bx.minX, by.minX)
		}
		return cmp.Compare(x, y)
	})
	// A caller without a budget has no pair limit, so counts and total are 64 bits
	// wide. They cannot wrap: each visit of the sweep adds one, and no sweep can run
	// for 2^64 visits.
	counts := make([]uint64, a.budget.preflight(n))
	active := make([]int, 0, a.budget.preflight(n))
	stated := a.budget.statedLimits()
	pending := uint64(0)
	active = a.forEachCandidatePair(boxes, order, active, func(lo, _ int) {
		counts[lo]++
		if !stated {
			return
		}
		pending++
		if pending == 256 {
			a.budget.reservePairs(pending)
			pending = 0
		}
	})
	if stated {
		a.budget.reservePairs(pending)
	}
	total := uint64(0)
	for i := range counts {
		a.budget.step(1)
		count := counts[i]
		if a.budget != nil && !stated && count > maxArrangementRecords-total {
			panic(arrangeAbort{a.budget.limitError()})
		}
		total += count
		counts[i] = total
	}
	if stated {
		a.budget.reserve(total) // its records and bytes are already charged
	} else if a.budget != nil {
		a.budget.preflight(int(total)) // at most maxArrangementRecords
	}
	// total is not narrowed to int here: where int has 32 bits, a length that does
	// not fit must fail in make and not wrap.
	pairs := make([]int, total)
	a.forEachCandidatePair(boxes, order, active, func(lo, hi int) {
		counts[lo]--
		pairs[counts[lo]] = hi
	})
	for i := range cand {
		a.budget.step(1)
		start, end := counts[i], total
		if i+1 < n {
			end = counts[i+1]
		}
		if start == end {
			continue
		}
		cand[i] = pairs[start:end]
		a.budget.reserveSort(len(cand[i]))
		slices.SortFunc(cand[i], func(x, y int) int {
			a.budget.step(1)
			return cmp.Compare(x, y)
		})
	}
	return cand
}

func (a *arranger) forEachCandidatePair(
	boxes []segBox,
	order []int,
	active []int,
	visit func(int, int),
) []int {
	active = active[:0]
	for _, idx := range order {
		a.budget.step(1)
		b := boxes[idx]
		active = a.dropPassed(boxes, active, b.minX)
		for batch := range slices.Chunk(active, chargedBatch) {
			a.budget.step(uint64(len(batch)))
			for _, t := range batch {
				if boxesOverlap(b, boxes[t]) {
					visit(min(idx, t), max(idx, t))
				}
			}
		}
		active = chargedAppend(a.budget, active, idx)
	}
	return active
}

// dropPassed removes from active, in place and in order, every segment whose box
// ends before minX. Each batch follows one kept entry that was charged on its own,
// so a budget with no records left stops at that entry, before the batch is read.
// A batch that the limits might refuse is charged entry by entry, which stops at
// the entry that exceeds them.
func (a *arranger) dropPassed(boxes []segBox, active []int, minX float64) []int {
	kept := active[:0]
	single := true
	for len(active) > 0 {
		batch := active[:min(chargedBatch, len(active))]
		if single || !a.budget.admitsKept(len(batch)) {
			t := active[0]
			active = active[1:]
			a.budget.step(1)
			if boxes[t].maxX < minX {
				continue
			}
			kept = chargedAppend(a.budget, kept, t)
			single = false
			continue
		}
		active = active[len(batch):]
		single = true
		a.budget.step(uint64(len(batch)))
		passed := 0
		for _, t := range batch {
			if boxes[t].maxX < minX {
				passed++
			}
		}
		a.budget.stepKept(len(batch) - passed)
		if passed == 0 {
			// Shifts the batch down over dropped entries; a no-op when none were.
			kept = append(kept, batch...)
			continue
		}
		for _, t := range batch {
			if boxes[t].maxX < minX {
				continue
			}
			kept = append(kept, t)
		}
	}
	return kept
}
