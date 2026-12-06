package exactline

// EventFaces returns every incident cycle for a point on the subdivision.
// An isolated point is associated with its unique containing face.
func (f *FaceWalks) EventFaces(index int) ([]int, error) {
	if f == nil || f.owner == nil {
		return nil, ErrInvalid
	}
	o := f.owner
	if err := o.enter(true); err != nil {
		return nil, err
	}
	defer o.leave()
	if f.closed || f.graph.closed || f.graph.snapshot.closed {
		return nil, ErrClosed
	}
	return f.eventFacesLocked(index)
}

func (f *FaceWalks) eventFacesLocked(index int) ([]int, error) {
	o := f.owner
	if index < 0 || index >= len(f.graph.events) {
		return nil, ErrInvalid
	}
	pointID := f.graph.events[index]
	var out []int
	var held uint64
	defer func() { o.usage.Bytes -= held }()
	for _, h := range f.halves {
		if err := o.charge(1, 0); err != nil {
			return nil, err
		}
		if h.from != pointID {
			continue
		}
		found := false
		for _, id := range out {
			if err := o.charge(1, 0); err != nil {
				return nil, err
			}
			if id == h.cycle {
				found = true
				break
			}
		}
		if !found {
			var err error
			out, err = appendAccounted(o, &held, out, h.cycle)
			if err != nil {
				return nil, err
			}
		}
	}
	if len(out) > 0 {
		if err := o.check(); err != nil {
			return nil, err
		}
		return out, nil
	}
	p := f.graph.points[pointID]
	inside := -1
	exterior := -1
	for i, c := range f.cycles {
		if c.exterior {
			if exterior >= 0 {
				return nil, ErrUnsupportedTopology
			}
			exterior = i
			continue
		}
		odd := false
		cur := c.first
		for j := 0; j < c.length; j++ {
			if err := o.charge(1, 0); err != nil {
				return nil, err
			}
			h := f.halves[cur]
			a, b := f.graph.points[h.from], f.graph.points[h.to]
			on, err := o.pointOnLine(a, b, p)
			if err != nil {
				return nil, err
			}
			if on {
				return nil, ErrInvalid
			}
			ay, err := o.compareAnyRational(a.Y, p.Y)
			if err != nil {
				return nil, err
			}
			by, err := o.compareAnyRational(b.Y, p.Y)
			if err != nil {
				return nil, err
			}
			if (ay > 0) != (by > 0) {
				sign, err := o.orientationPoints(a, b, p)
				if err != nil {
					return nil, err
				}
				if by > ay && sign > 0 || by < ay && sign < 0 {
					odd = !odd
				}
			}
			cur = h.next
		}
		if cur != c.first {
			return nil, ErrInvalid
		}
		if odd {
			if inside >= 0 {
				return nil, ErrUnsupportedTopology
			}
			inside = i
		}
	}
	if inside < 0 {
		inside = exterior
	}
	if inside < 0 {
		return nil, ErrUnsupportedTopology
	}
	var err error
	out, err = appendAccounted(o, &held, out, inside)
	if err != nil {
		return nil, err
	}
	if err = o.check(); err != nil {
		return nil, err
	}
	return out, nil
}
