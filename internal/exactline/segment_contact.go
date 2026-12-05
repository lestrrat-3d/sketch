package exactline

// ContactKind classifies the exact intersection of two captured segments.
type ContactKind uint8

const (
	ContactNone ContactKind = iota
	ContactPoint
	ContactCrossing
	ContactOverlap
)

// SegmentContact classifies one pair of captured segments. It does not yet
// construct split positions or certify a subdivision graph.
func (s *Snapshot) SegmentContact(first, second uint64) (ContactKind, error) {
	if s == nil || s.owner == nil {
		return ContactNone, ErrInvalid
	}
	o := s.owner
	if err := o.enter(true); err != nil {
		return ContactNone, err
	}
	defer o.leave()
	if s.closed {
		return ContactNone, ErrClosed
	}
	return s.segmentContactLocked(first, second)
}

func (s *Snapshot) segmentContactLocked(first, second uint64) (ContactKind, error) {
	o := s.owner
	a, b := Vertex{Line: first}, Vertex{Line: first, End: true}
	c, d := Vertex{Line: second}, Vertex{Line: second, End: true}
	var side [4]int
	for i, tri := range [4][3]Vertex{{a, b, c}, {a, b, d}, {c, d, a}, {c, d, b}} {
		v, err := s.orientationLocked(tri[0], tri[1], tri[2])
		if err != nil {
			return ContactNone, err
		}
		side[i] = v
	}
	if side[0]*side[1] < 0 && side[2]*side[3] < 0 {
		return ContactCrossing, o.check()
	}
	if side == [4]int{} {
		return s.collinearContact(a, b, c, d)
	}
	for i, t := range [4][3]Vertex{{a, b, c}, {a, b, d}, {c, d, a}, {c, d, b}} {
		if side[i] != 0 {
			continue
		}
		inside, err := s.pointWithin(t[0], t[1], t[2])
		if err != nil {
			return ContactNone, err
		}
		if inside {
			return ContactPoint, o.check()
		}
	}
	return ContactNone, o.check()
}

func (s *Snapshot) vertexCompare(a, b Vertex, y bool) (int, error) {
	return s.compareCoordinatesLocked(Coordinate{Line: a.Line, End: a.End, Y: y}, Coordinate{Line: b.Line, End: b.End, Y: y})
}

func (s *Snapshot) pointWithin(a, b, p Vertex) (bool, error) {
	for _, y := range []bool{false, true} {
		ap, err := s.vertexCompare(a, p, y)
		if err != nil {
			return false, err
		}
		pb, err := s.vertexCompare(p, b, y)
		if err != nil {
			return false, err
		}
		if ap*pb < 0 {
			return false, nil
		}
	}
	return true, nil
}

func (s *Snapshot) collinearContact(a, b, c, d Vertex) (ContactKind, error) {
	x, err := s.vertexCompare(a, b, false)
	if err != nil {
		return ContactNone, err
	}
	y := x == 0
	if x == 0 {
		x, err = s.vertexCompare(a, b, true)
		if err != nil {
			return ContactNone, err
		}
		if x == 0 {
			return ContactNone, ErrInvalid
		}
	}
	if x > 0 {
		a, b = b, a
	}
	x, err = s.vertexCompare(c, d, y)
	if err != nil {
		return ContactNone, err
	}
	if x == 0 {
		return ContactNone, ErrInvalid
	}
	if x > 0 {
		c, d = d, c
	}
	x, err = s.vertexCompare(a, c, y)
	if err != nil {
		return ContactNone, err
	}
	if x < 0 {
		a = c
	}
	x, err = s.vertexCompare(b, d, y)
	if err != nil {
		return ContactNone, err
	}
	if x > 0 {
		b = d
	}
	x, err = s.vertexCompare(a, b, y)
	if err != nil {
		return ContactNone, err
	}
	if err := s.owner.check(); err != nil {
		return ContactNone, err
	}
	if x < 0 {
		return ContactOverlap, nil
	}
	if x == 0 {
		return ContactPoint, nil
	}
	return ContactNone, nil
}
