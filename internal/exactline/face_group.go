package exactline

import "unsafe"

// groupFaces joins negative component walks to the smallest containing
// positive walk. Subdivision makes distinct components disjoint.
func (f *FaceWalks) groupFaces() error {
	o := f.owner
	var held uint64
	defer func() { o.usage.Bytes -= held }()
	var component, queue []int
	for range f.graph.points {
		var err error
		component, err = appendAccounted(o, &held, component, -1)
		if err != nil {
			return err
		}
		queue, err = appendAccounted(o, &held, queue, 0)
		if err != nil {
			return err
		}
	}
	next := 0
	for vertex := range component {
		if err := o.charge(1, 0); err != nil {
			return err
		}
		if component[vertex] >= 0 {
			continue
		}
		component[vertex] = next
		queue[0] = vertex
		count := 1
		for at := 0; at < count; at++ {
			for _, edge := range f.graph.edges {
				if err := o.charge(1, 0); err != nil {
					return err
				}
				other := -1
				if edge.a == queue[at] {
					other = edge.b
				} else if edge.b == queue[at] {
					other = edge.a
				}
				if other >= 0 && component[other] < 0 {
					component[other] = next
					queue[count] = other
					count++
				}
			}
		}
		next++
	}
	outer := -1
	for i := range f.cycles {
		c := &f.cycles[i]
		c.component = component[f.halves[c.first].from]
		c.face = -1
		if c.exterior {
			if outer >= 0 {
				continue
			}
			outer = len(f.faces)
			var err error
			f.faces, err = appendAccounted(o, &f.bytes, f.faces, faceRecord{exterior: true})
			if err != nil {
				return err
			}
			continue
		}
		c.face = len(f.faces)
		var err error
		f.faces, err = appendAccounted(o, &f.bytes, f.faces, faceRecord{area: c.area})
		if err != nil {
			return err
		}
		face := &f.faces[c.face]
		face.cycles, err = appendAccounted(o, &f.bytes, face.cycles, i)
		if err != nil {
			return err
		}
	}
	if outer < 0 {
		return ErrUnsupportedTopology
	}
	for i := range f.cycles {
		c := &f.cycles[i]
		if !c.exterior {
			continue
		}
		p := f.graph.points[f.halves[c.first].from]
		parent := -1
		for j, candidate := range f.cycles {
			if err := o.charge(1, 0); err != nil {
				return err
			}
			if candidate.exterior || candidate.component == c.component {
				continue
			}
			inside, on, err := f.cycleContains(j, p)
			if err != nil {
				return err
			}
			if on {
				return ErrUnsupportedTopology
			}
			if !inside {
				continue
			}
			if parent >= 0 {
				cmp, err := o.compareAnyRational(candidate.area, f.cycles[parent].area)
				if err != nil {
					return err
				}
				if cmp >= 0 {
					continue
				}
			}
			parent = j
		}
		c.face = outer
		if parent >= 0 {
			c.face = f.cycles[parent].face
		}
		face := &f.faces[c.face]
		var err error
		face.cycles, err = appendAccounted(o, &f.bytes, face.cycles, i)
		if err != nil {
			return err
		}
	}
	for i := range f.faces {
		face := &f.faces[i]
		if face.exterior {
			face.area = f.cycles[face.cycles[0]].area
			continue
		}
		if len(face.cycles) == 1 {
			continue
		}
		area, bytes, err := f.faceArea(face.cycles)
		if err != nil {
			return err
		}
		face.area = area
		f.bytes += bytes
		if area.Negative || len(area.Numerator) == 0 {
			return ErrUnsupportedTopology
		}
	}
	return o.check()
}

// cycleContains tests a point against a simple cycle using exact half-open
// crossings. A point on an edge is reported separately.
func (f *FaceWalks) cycleContains(index int, p Point) (bool, bool, error) {
	o := f.owner
	c := f.cycles[index]
	inside := false
	cur := c.first
	for range c.length {
		if err := o.charge(1, 0); err != nil {
			return false, false, err
		}
		h := f.halves[cur]
		a, b := f.graph.points[h.from], f.graph.points[h.to]
		on, err := o.pointOnLine(a, b, p)
		if err != nil {
			return false, false, err
		}
		if on {
			return false, true, nil
		}
		ay, err := o.compareAnyRational(a.Y, p.Y)
		if err != nil {
			return false, false, err
		}
		by, err := o.compareAnyRational(b.Y, p.Y)
		if err != nil {
			return false, false, err
		}
		if (ay > 0) != (by > 0) {
			sign, err := o.orientationPoints(a, b, p)
			if err != nil {
				return false, false, err
			}
			if by > ay && sign > 0 || by < ay && sign < 0 {
				inside = !inside
			}
		}
		cur = h.next
	}
	if cur != c.first {
		return false, false, ErrInvalid
	}
	return inside, false, nil
}

func (f *FaceWalks) faceArea(cycles []int) (Rational, uint64, error) {
	o := f.owner
	n := uint64(unsafe.Sizeof(areaScratch{}))
	if err := o.reserve(n); err != nil {
		return Rational{}, 0, err
	}
	defer func() { o.usage.Bytes -= n }()
	w := new(areaScratch)
	w.r[7].d.n, w.r[7].d.w[0] = 1, 1
	acc, next := 7, 8
	for _, id := range cycles {
		if err := o.charge(1, 0); err != nil {
			return Rational{}, 0, err
		}
		if err := o.wideRatLoad(&w.r[0], f.cycles[id].area); err != nil {
			return Rational{}, 0, err
		}
		if err := o.wideRatCombine(&w.r[next], &w.r[acc], &w.r[0], false, &w.tmp); err != nil {
			return Rational{}, 0, err
		}
		if err := o.wideReduce(&w.r[next], &w.reduce); err != nil {
			return Rational{}, 0, err
		}
		acc, next = next, acc
	}
	size := uint64(wideBytesLen(&w.r[acc].n) + wideBytesLen(&w.r[acc].d) + 1)
	if err := o.reserve(size); err != nil {
		return Rational{}, 0, err
	}
	num, err := o.copyWide(&w.r[acc].n)
	if err != nil {
		o.usage.Bytes -= size
		return Rational{}, 0, err
	}
	den, err := o.copyWide(&w.r[acc].d)
	if err != nil {
		o.usage.Bytes -= size
		return Rational{}, 0, err
	}
	return Rational{Negative: w.r[acc].neg, Numerator: num, Denominator: den}, size, nil
}
