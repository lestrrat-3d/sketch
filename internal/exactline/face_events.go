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
		face := f.cycles[h.cycle].face
		found := false
		for _, id := range out {
			if err := o.charge(1, 0); err != nil {
				return nil, err
			}
			if id == face {
				found = true
				break
			}
		}
		if !found {
			var err error
			out, err = appendAccounted(o, &held, out, face)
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
	insideCycle := -1
	exterior := -1
	for i, face := range f.faces {
		if face.exterior {
			exterior = i
			break
		}
	}
	for i, c := range f.cycles {
		if c.exterior {
			continue
		}
		odd, on, err := f.cycleContains(i, p)
		if err != nil {
			return nil, err
		}
		if on {
			return nil, ErrInvalid
		}
		if !odd {
			continue
		}
		if insideCycle >= 0 {
			cmp, err := o.compareAnyRational(c.area, f.cycles[insideCycle].area)
			if err != nil {
				return nil, err
			}
			if cmp >= 0 {
				continue
			}
		}
		insideCycle, inside = i, c.face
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
