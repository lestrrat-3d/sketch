package exactline

// CycleInfo describes one oriented cycle; Area is signed and exact.
type CycleInfo struct {
	Exterior bool
	Edges    int
	Area     Rational
}

// Count returns the number of boundary cycles, including the exterior.
func (f *FaceWalks) Count() (int, error) {
	if f == nil || f.owner == nil {
		return 0, ErrInvalid
	}
	o := f.owner
	if err := o.enter(true); err != nil {
		return 0, err
	}
	defer o.leave()
	if f.closed || f.graph.closed || f.graph.snapshot.closed {
		return 0, ErrClosed
	}
	return len(f.cycles), o.check()
}

// EdgeFaces returns the cycles on the left and right of a graph edge.
func (f *FaceWalks) EdgeFaces(edge int) (int, int, error) {
	if f == nil || f.owner == nil {
		return 0, 0, ErrInvalid
	}
	o := f.owner
	if err := o.enter(true); err != nil {
		return 0, 0, err
	}
	defer o.leave()
	if f.closed || f.graph.closed || f.graph.snapshot.closed {
		return 0, 0, ErrClosed
	}
	if edge < 0 || edge >= len(f.graph.edges) {
		return 0, 0, ErrInvalid
	}
	a, b := f.halves[2*edge].cycle, f.halves[2*edge+1].cycle
	if err := o.check(); err != nil {
		return 0, 0, err
	}
	return a, b, nil
}

// Cycle returns a cycle description with caller-owned rational bytes.
func (f *FaceWalks) Cycle(index int) (CycleInfo, error) {
	if f == nil || f.owner == nil {
		return CycleInfo{}, ErrInvalid
	}
	o := f.owner
	if err := o.enter(true); err != nil {
		return CycleInfo{}, err
	}
	defer o.leave()
	if f.closed || f.graph.closed || f.graph.snapshot.closed {
		return CycleInfo{}, ErrClosed
	}
	if index < 0 || index >= len(f.cycles) {
		return CycleInfo{}, ErrInvalid
	}
	c := f.cycles[index]
	n := uint64(len(c.area.Numerator) + len(c.area.Denominator))
	if err := o.reserve(n); err != nil {
		return CycleInfo{}, err
	}
	defer func() { o.usage.Bytes -= n }()
	num, err := o.copyMagnitude(c.area.Numerator)
	if err != nil {
		return CycleInfo{}, err
	}
	den, err := o.copyMagnitude(c.area.Denominator)
	if err != nil {
		return CycleInfo{}, err
	}
	if err := o.check(); err != nil {
		return CycleInfo{}, err
	}
	return CycleInfo{Exterior: c.exterior, Edges: c.length, Area: Rational{Negative: c.area.Negative, Numerator: num, Denominator: den}}, nil
}

// CycleEdge returns the point handles at one directed edge of a cycle.
func (f *FaceWalks) CycleEdge(cycle, index int) (PointID, PointID, error) {
	if f == nil || f.owner == nil {
		return PointID{}, PointID{}, ErrInvalid
	}
	o := f.owner
	if err := o.enter(true); err != nil {
		return PointID{}, PointID{}, err
	}
	defer o.leave()
	if f.closed || f.graph.closed || f.graph.snapshot.closed {
		return PointID{}, PointID{}, ErrClosed
	}
	if cycle < 0 || cycle >= len(f.cycles) || index < 0 || index >= f.cycles[cycle].length {
		return PointID{}, PointID{}, ErrInvalid
	}
	id := f.cycles[cycle].first
	for i := 0; i < index; i++ {
		if err := o.charge(1, 0); err != nil {
			return PointID{}, PointID{}, err
		}
		id = f.halves[id].next
	}
	h := f.halves[id]
	if err := o.check(); err != nil {
		return PointID{}, PointID{}, err
	}
	return PointID{f.graph, h.from}, PointID{f.graph, h.to}, nil
}

// Close invalidates the walks and releases their storage reservation.
func (f *FaceWalks) Close() error {
	if f == nil {
		return nil
	}
	o := f.owner
	if o == nil {
		return ErrInvalid
	}
	if err := o.enter(false); err != nil {
		if err == ErrClosed && f.closed {
			return nil
		}
		return err
	}
	defer o.leave()
	if !f.closed {
		f.halves = nil
		f.cycles = nil
		o.usage.Bytes -= f.bytes
		o.outstanding--
		f.closed = true
	}
	return nil
}
