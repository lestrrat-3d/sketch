package geom

import "slices"

// Clone returns a copy of the arrangement that shares no writable memory with it,
// so changing either one never changes the other. The crossing tokens the edges
// carry ([BoundaryEdge.LineLineCrossingAtStart] and the like) are new as well: two
// edges of the copy hold the same token exactly when the edges they were copied
// from do, and no edge of the copy holds a token of the original.
//
// Clone only reads the arrangement, so concurrent calls are safe.
func (a *Arrangement) Clone() *Arrangement {
	if a == nil {
		return nil
	}
	points := 0
	count := func(edges []BoundaryEdge) {
		for i := range edges {
			points += len(edges[i].Polyline)
		}
	}
	for _, r := range a.Regions {
		count(r.Outer)
		for _, hole := range r.Holes {
			count(hole)
		}
	}
	for _, c := range a.Chains {
		count(c.Edges)
	}
	cl := arrangementCloner{points: make([][2]float64, 0, points)}

	out := *a
	out.SelfIntersections = slices.Clone(a.SelfIntersections)
	out.Degeneracies = slices.Clone(a.Degeneracies)
	out.FaceGraph = a.FaceGraph.clone()
	if a.Regions != nil {
		out.Regions = make([]*Region, len(a.Regions))
		for i, r := range a.Regions {
			c := *r
			c.Outer = cl.edges(r.Outer)
			if r.Holes != nil {
				c.Holes = make([][]BoundaryEdge, len(r.Holes))
				for j, hole := range r.Holes {
					c.Holes[j] = cl.edges(hole)
				}
			}
			out.Regions[i] = &c
		}
	}
	if a.Chains != nil {
		out.Chains = make([]*Chain, len(a.Chains))
		for i, ch := range a.Chains {
			c := *ch
			c.Edges = cl.edges(ch.Edges)
			out.Chains[i] = &c
		}
	}
	return &out
}

// arrangementCloner holds what one Clone call shares between edges: the storage of
// every copied polyline, and the copy made of each crossing token.
type arrangementCloner struct {
	points  [][2]float64
	lines   map[*LineLineCrossing]*LineLineCrossing
	circles map[*LineCircleCrossing]*LineCircleCrossing
}

func (cl *arrangementCloner) edges(src []BoundaryEdge) []BoundaryEdge {
	out := slices.Clone(src)
	for i := range out {
		e := &out[i]
		if e.Polyline != nil {
			// The capacity ends with the polyline, so an append to one never
			// writes into the next.
			at := len(cl.points)
			cl.points = append(cl.points, e.Polyline...)
			e.Polyline = cl.points[at:len(cl.points):len(cl.points)]
		}
		e.crossStart, e.crossEnd = cl.line(e.crossStart), cl.line(e.crossEnd)
		e.circleStart, e.circleEnd = cl.circle(e.circleStart), cl.circle(e.circleEnd)
	}
	return out
}

func (cl *arrangementCloner) line(c *LineLineCrossing) *LineLineCrossing {
	if c == nil {
		return nil
	}
	if out, ok := cl.lines[c]; ok {
		return out
	}
	if cl.lines == nil {
		cl.lines = make(map[*LineLineCrossing]*LineLineCrossing)
	}
	out := *c
	cl.lines[c] = &out
	return &out
}

// circle copies a line/circle token and the line/arc token that wraps it. The
// carrier boxes stay shared: nothing writes them and no accessor exposes the slice.
func (cl *arrangementCloner) circle(c *LineCircleCrossing) *LineCircleCrossing {
	if c == nil {
		return nil
	}
	if out, ok := cl.circles[c]; ok {
		return out
	}
	if cl.circles == nil {
		cl.circles = make(map[*LineCircleCrossing]*LineCircleCrossing)
	}
	out := *c
	if c.arc != nil {
		out.arc = &LineArcCrossing{core: &out}
	}
	cl.circles[c] = &out
	return &out
}

func (g *FaceGraph) clone() *FaceGraph {
	if g == nil {
		return nil
	}
	out := &FaceGraph{
		Faces:  slices.Clone(g.Faces),
		Edges:  slices.Clone(g.Edges),
		Pruned: slices.Clone(g.Pruned),
	}
	for i := range out.Edges {
		out.Edges[i].Covers = slices.Clone(out.Edges[i].Covers)
	}
	return out
}
