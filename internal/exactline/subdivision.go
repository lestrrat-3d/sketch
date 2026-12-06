package exactline

import "unsafe"

// Subdivision owns exact atomic edges. Its point handles are local to it.
// It remains a private prerequisite and does not certify face membership.
type Subdivision struct {
	owner    *Operation
	snapshot *Snapshot
	points   []Point
	edges    []subdivisionEdge
	uses     []subdivisionUse
	events   []int
	bytes    uint64
	closed   bool
}

type subdivisionEdge struct{ a, b int }
type subdivisionUse struct {
	edge               int
	source, loop, line uint64
	forward            bool
	open               bool
	label              uint64
}
type subdivisionLine struct {
	a, b               Point
	source, loop, line uint64
	aID, bID           int
	open               bool
	label              uint64
}
type subdivisionCut struct{ line, point int }

// PointID is an opaque point identity scoped to a single subdivision.
type PointID struct {
	owner *Subdivision
	index int
}

// EdgeInfo names one atomic edge and the number of directed source uses.
type EdgeInfo struct {
	Start, End PointID
	Uses       int
}

// EdgeUse identifies one directed source line that covers the edge.
type EdgeUse struct {
	SourceID, LoopID, LineID uint64
	Forward                  bool
	Open                     bool
	Label                    uint64
}

// appendAccounted reserves a new backing array before growth and accounts for
// both arrays during the copy. The caller releases held on every exit.
func appendAccounted[T any](o *Operation, held *uint64, dst []T, value T) ([]T, error) {
	if err := o.charge(1, 1); err != nil {
		return nil, err
	}
	if len(dst) == cap(dst) {
		var zero T
		size := uint64(unsafe.Sizeof(zero))
		newCap := max(4, 2*cap(dst))
		if newCap < cap(dst) || size != 0 && uint64(newCap) > ^uint64(0)/size {
			return nil, o.limit()
		}
		newBytes := uint64(newCap) * size
		oldBytes := uint64(cap(dst)) * size
		if err := o.reserve(newBytes); err != nil {
			return nil, err
		}
		next := make([]T, len(dst), newCap)
		for start := 0; start < len(dst); start += 256 {
			end := min(len(dst), start+256)
			if err := o.charge(uint64(end-start), 0); err != nil {
				o.usage.Bytes -= newBytes
				return nil, err
			}
			copy(next[start:end], dst[start:end])
		}
		o.usage.Bytes -= oldBytes
		*held += newBytes - oldBytes
		dst = next
	}
	return append(dst, value), nil
}

func pointBytes(p Point) uint64 {
	return uint64(len(p.X.Numerator) + len(p.X.Denominator) + len(p.Y.Numerator) + len(p.Y.Denominator))
}

func (g *Subdivision) addPoint(p Point) (int, error) {
	o := g.owner
	for i, q := range g.points {
		if err := o.charge(1, 0); err != nil {
			return 0, err
		}
		x, err := o.compareAnyRational(p.X, q.X)
		if err != nil {
			return 0, err
		}
		if x != 0 {
			continue
		}
		y, err := o.compareAnyRational(p.Y, q.Y)
		if err != nil {
			return 0, err
		}
		if y == 0 {
			return i, nil
		}
	}
	n := pointBytes(p)
	if err := o.reserve(n); err != nil {
		return 0, err
	}
	clone := func(r Rational) (Rational, error) {
		num, err := o.copyMagnitude(r.Numerator)
		if err != nil {
			return Rational{}, err
		}
		den, err := o.copyMagnitude(r.Denominator)
		if err != nil {
			return Rational{}, err
		}
		return Rational{Negative: r.Negative, Numerator: num, Denominator: den}, nil
	}
	x, err := clone(p.X)
	if err != nil {
		o.usage.Bytes -= n
		return 0, err
	}
	y, err := clone(p.Y)
	if err != nil {
		o.usage.Bytes -= n
		return 0, err
	}
	points, err := appendAccounted(o, &g.bytes, g.points, Point{X: x, Y: y})
	if err != nil {
		o.usage.Bytes -= n
		return 0, err
	}
	g.points = points
	g.bytes += n
	return len(points) - 1, nil
}

func (s *Snapshot) boxOverlap(a, b int) (bool, error) {
	for _, y := range []bool{false, true} {
		a0, a1 := Vertex{Line: uint64(a)}, Vertex{Line: uint64(a), End: true}
		b0, b1 := Vertex{Line: uint64(b)}, Vertex{Line: uint64(b), End: true}
		v, err := s.vertexCompare(a0, a1, y)
		if err != nil {
			return false, err
		}
		if v > 0 {
			a0, a1 = a1, a0
		}
		v, err = s.vertexCompare(b0, b1, y)
		if err != nil {
			return false, err
		}
		if v > 0 {
			b0, b1 = b1, b0
		}
		v, err = s.vertexCompare(a1, b0, y)
		if err != nil {
			return false, err
		}
		if v < 0 {
			return false, nil
		}
		v, err = s.vertexCompare(b1, a0, y)
		if err != nil {
			return false, err
		}
		if v < 0 {
			return false, nil
		}
	}
	return true, nil
}

// Subdivide enumerates exact crossings and overlap endpoints before emitting
// atomic edges. Face walks and exact parameter intervals are not yet exposed.
func (s *Snapshot) Subdivide() (*Subdivision, error) {
	if s == nil || s.owner == nil {
		return nil, ErrInvalid
	}
	o := s.owner
	if err := o.enter(true); err != nil {
		return nil, err
	}
	defer o.leave()
	if s.closed {
		return nil, ErrClosed
	}
	amount := uint64(unsafe.Sizeof(Subdivision{}))
	if err := o.charge(1, 1); err != nil {
		return nil, err
	}
	if err := o.reserve(amount); err != nil {
		return nil, err
	}
	g := &Subdivision{owner: o, snapshot: s, bytes: amount}
	ok := false
	defer func() {
		if !ok {
			o.usage.Bytes -= g.bytes
		}
	}()
	var tempBytes uint64
	defer func() { o.usage.Bytes -= tempBytes }()
	var lines []subdivisionLine
	var cuts []subdivisionCut
	addCut := func(line, point int) error {
		var err error
		cuts, err = appendAccounted(o, &tempBytes, cuts, subdivisionCut{line, point})
		return err
	}
	for _, source := range s.scene.Sources {
		for _, loop := range source.Loops {
			for _, line := range loop.Lines {
				a, err := g.addPoint(line.Start)
				if err != nil {
					return nil, err
				}
				b, err := g.addPoint(line.End)
				if err != nil {
					return nil, err
				}
				idx := len(lines)
				lines, err = appendAccounted(o, &tempBytes, lines, subdivisionLine{a: line.Start, b: line.End, source: source.ID, loop: loop.ID, line: line.ID, aID: a, bID: b})
				if err != nil {
					return nil, err
				}
				if err = addCut(idx, a); err != nil {
					return nil, err
				}
				if err = addCut(idx, b); err != nil {
					return nil, err
				}
			}
		}
	}
	for _, segment := range s.segments {
		a, err := g.addPoint(segment.Start)
		if err != nil {
			return nil, err
		}
		b, err := g.addPoint(segment.End)
		if err != nil {
			return nil, err
		}
		idx := len(lines)
		lines, err = appendAccounted(o, &tempBytes, lines, subdivisionLine{a: segment.Start, b: segment.End, line: segment.ID, aID: a, bID: b, open: true, label: segment.Label})
		if err != nil {
			return nil, err
		}
		if err = addCut(idx, a); err != nil {
			return nil, err
		}
		if err = addCut(idx, b); err != nil {
			return nil, err
		}
	}
	for i := range lines {
		for j := i + 1; j < len(lines); j++ {
			if err := o.charge(1, 0); err != nil {
				return nil, err
			}
			overlap, err := s.boxOverlap(i, j)
			if err != nil {
				return nil, err
			}
			if !overlap {
				continue
			}
			kind, err := s.segmentContactLocked(uint64(i), uint64(j))
			if err != nil {
				return nil, err
			}
			if kind == ContactNone {
				continue
			}
			if kind == ContactCrossing {
				var pointHeld uint64
				p, err := s.crossingPointLocked(uint64(i), uint64(j), &pointHeld)
				if err != nil {
					return nil, err
				}
				id, err := g.addPoint(p)
				o.usage.Bytes -= pointHeld
				if err != nil {
					return nil, err
				}
				if err = addCut(i, id); err != nil {
					return nil, err
				}
				if err = addCut(j, id); err != nil {
					return nil, err
				}
				continue
			}
			for _, v := range []struct {
				line, other, id int
				end             bool
			}{{i, j, lines[i].aID, false}, {i, j, lines[i].bID, true}, {j, i, lines[j].aID, false}, {j, i, lines[j].bID, true}} {
				p := Vertex{Line: uint64(v.line), End: v.end}
				a := Vertex{Line: uint64(v.other)}
				b := Vertex{Line: uint64(v.other), End: true}
				side, err := s.orientationLocked(a, b, p)
				if err != nil {
					return nil, err
				}
				if side != 0 {
					continue
				}
				inside, err := s.pointWithin(a, b, p)
				if err != nil {
					return nil, err
				}
				if inside {
					if err = addCut(v.other, v.id); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	for _, event := range s.events {
		id, err := g.addPoint(event.Point)
		if err != nil {
			return nil, err
		}
		g.events, err = appendAccounted(o, &g.bytes, g.events, id)
		if err != nil {
			return nil, err
		}
		for i, line := range lines {
			inside, err := o.pointOnLine(line.a, line.b, event.Point)
			if err != nil {
				return nil, err
			}
			if inside {
				if err := addCut(i, id); err != nil {
					return nil, err
				}
			}
		}
	}
	for li, line := range lines {
		var ids []int
		var idsBytes uint64
		for _, cut := range cuts {
			if err := o.charge(1, 0); err != nil {
				o.usage.Bytes -= idsBytes
				return nil, err
			}
			if cut.line != li {
				continue
			}
			var err error
			ids, err = appendAccounted(o, &idsBytes, ids, cut.point)
			if err != nil {
				o.usage.Bytes -= idsBytes
				return nil, err
			}
		}
		axisY := false
		dir, err := o.compareAnyRational(line.a.X, line.b.X)
		if err != nil {
			o.usage.Bytes -= idsBytes
			return nil, err
		}
		if dir == 0 {
			axisY = true
			dir, err = o.compareAnyRational(line.a.Y, line.b.Y)
			if err != nil {
				o.usage.Bytes -= idsBytes
				return nil, err
			}
		}
		if dir == 0 {
			o.usage.Bytes -= idsBytes
			return nil, ErrInvalid
		}
		compare := func(a, b int) (int, error) {
			p, q := g.points[a], g.points[b]
			if axisY {
				return o.compareAnyRational(p.Y, q.Y)
			}
			return o.compareAnyRational(p.X, q.X)
		}
		for i := 1; i < len(ids); i++ {
			v := ids[i]
			j := i
			for j > 0 {
				c, e := compare(ids[j-1], v)
				if e != nil {
					o.usage.Bytes -= idsBytes
					return nil, e
				}
				if dir < 0 && c <= 0 || dir > 0 && c >= 0 {
					break
				}
				ids[j] = ids[j-1]
				j--
			}
			ids[j] = v
		}
		for i := 1; i < len(ids); i++ {
			a, b := ids[i-1], ids[i]
			if a == b {
				continue
			}
			lo, hi := min(a, b), max(a, b)
			edge := -1
			for k, e := range g.edges {
				if err := o.charge(1, 0); err != nil {
					o.usage.Bytes -= idsBytes
					return nil, err
				}
				if e.a == lo && e.b == hi {
					edge = k
					break
				}
			}
			if edge < 0 {
				edge = len(g.edges)
				g.edges, err = appendAccounted(o, &g.bytes, g.edges, subdivisionEdge{lo, hi})
				if err != nil {
					o.usage.Bytes -= idsBytes
					return nil, err
				}
			}
			g.uses, err = appendAccounted(o, &g.bytes, g.uses, subdivisionUse{edge: edge, source: line.source, loop: line.loop, line: line.line, forward: a == lo, open: line.open, label: line.label})
			if err != nil {
				o.usage.Bytes -= idsBytes
				return nil, err
			}
		}
		o.usage.Bytes -= idsBytes
	}
	if s.extended {
		if err := g.refuseBridges(); err != nil {
			return nil, err
		}
	}
	if err := o.check(); err != nil {
		return nil, err
	}
	o.outstanding++
	ok = true
	return g, nil
}
