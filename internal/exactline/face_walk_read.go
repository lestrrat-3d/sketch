package exactline

// CycleInfo describes one oriented cycle; Area is signed and exact.
type CycleInfo struct {
	Exterior      bool
	Edges         int
	Cycles        int
	AreaAvailable bool
	Area          Rational
}

// BoundaryInfo describes a directed boundary walk and its signed exact area.
type BoundaryInfo struct {
	Edges int
	Area  Rational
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
	return len(f.faces), o.check()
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
	a := f.cycles[f.halves[2*edge].cycle].face
	b := f.cycles[f.halves[2*edge+1].cycle].face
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
	if index < 0 || index >= len(f.faces) {
		return CycleInfo{}, ErrInvalid
	}
	face := f.faces[index]
	area, err := f.copyArea(face.area)
	if err != nil {
		return CycleInfo{}, err
	}
	return CycleInfo{Exterior: face.exterior, Edges: f.cycles[face.cycles[0]].length,
		Cycles: len(face.cycles), AreaAvailable: !face.exterior, Area: area}, o.check()
}

func (f *FaceWalks) copyArea(area Rational) (Rational, error) {
	o := f.owner
	n := uint64(len(area.Numerator) + len(area.Denominator))
	if err := o.reserve(n); err != nil {
		return Rational{}, err
	}
	defer func() { o.usage.Bytes -= n }()
	num, err := o.copyMagnitude(area.Numerator)
	if err != nil {
		return Rational{}, err
	}
	den, err := o.copyMagnitude(area.Denominator)
	if err != nil {
		return Rational{}, err
	}
	return Rational{Negative: area.Negative, Numerator: num, Denominator: den}, nil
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
	if cycle < 0 || cycle >= len(f.faces) {
		return PointID{}, PointID{}, ErrInvalid
	}
	if len(f.faces[cycle].cycles) != 1 {
		return PointID{}, PointID{}, ErrUnsupportedTopology
	}
	return f.boundaryEdgeLocked(cycle, 0, index)
}

// Boundary returns one signed directed cycle of a face.
func (f *FaceWalks) Boundary(face, cycle int) (BoundaryInfo, error) {
	if f == nil || f.owner == nil {
		return BoundaryInfo{}, ErrInvalid
	}
	o := f.owner
	if err := o.enter(true); err != nil {
		return BoundaryInfo{}, err
	}
	defer o.leave()
	if f.closed || f.graph.closed || f.graph.snapshot.closed {
		return BoundaryInfo{}, ErrClosed
	}
	if face < 0 || face >= len(f.faces) || cycle < 0 || cycle >= len(f.faces[face].cycles) {
		return BoundaryInfo{}, ErrInvalid
	}
	c := f.cycles[f.faces[face].cycles[cycle]]
	area, err := f.copyArea(c.area)
	if err != nil {
		return BoundaryInfo{}, err
	}
	return BoundaryInfo{Edges: c.length, Area: area}, o.check()
}

// BoundaryEdge returns the graph points for a face cycle's directed edge.
func (f *FaceWalks) BoundaryEdge(face, cycle, index int) (PointID, PointID, error) {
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
	return f.boundaryEdgeLocked(face, cycle, index)
}

func (f *FaceWalks) boundaryEdgeLocked(face, cycle, index int) (PointID, PointID, error) {
	if face < 0 || face >= len(f.faces) || cycle < 0 || cycle >= len(f.faces[face].cycles) {
		return PointID{}, PointID{}, ErrInvalid
	}
	c := f.cycles[f.faces[face].cycles[cycle]]
	if index < 0 || index >= c.length {
		return PointID{}, PointID{}, ErrInvalid
	}
	id := c.first
	for i := 0; i < index; i++ {
		if err := f.owner.charge(1, 0); err != nil {
			return PointID{}, PointID{}, err
		}
		id = f.halves[id].next
	}
	h := f.halves[id]
	if err := f.owner.check(); err != nil {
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
		f.faces = nil
		o.usage.Bytes -= f.bytes
		o.outstanding--
		f.closed = true
	}
	return nil
}
