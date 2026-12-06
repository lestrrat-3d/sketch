package exactline

// Counts returns the numbers of exact points, edges and source incidences.
func (g *Subdivision) Counts() (int, int, int, error) {
	if g == nil || g.owner == nil {
		return 0, 0, 0, ErrInvalid
	}
	o := g.owner
	if err := o.enter(true); err != nil {
		return 0, 0, 0, err
	}
	defer o.leave()
	if g.closed || g.snapshot.closed {
		return 0, 0, 0, ErrClosed
	}
	return len(g.points), len(g.edges), len(g.uses), o.check()
}

// Edge returns the snapshot-bound identities of an atomic edge's endpoints.
func (g *Subdivision) Edge(index int) (EdgeInfo, error) {
	if g == nil || g.owner == nil {
		return EdgeInfo{}, ErrInvalid
	}
	o := g.owner
	if err := o.enter(true); err != nil {
		return EdgeInfo{}, err
	}
	defer o.leave()
	if g.closed || g.snapshot.closed {
		return EdgeInfo{}, ErrClosed
	}
	if index < 0 || index >= len(g.edges) {
		return EdgeInfo{}, ErrInvalid
	}
	e := g.edges[index]
	n := 0
	for _, u := range g.uses {
		if err := o.charge(1, 0); err != nil {
			return EdgeInfo{}, err
		}
		if u.edge == index {
			n++
		}
	}
	if err := o.check(); err != nil {
		return EdgeInfo{}, err
	}
	return EdgeInfo{Start: PointID{g, e.a}, End: PointID{g, e.b}, Uses: n}, nil
}

// Use returns one source incidence of an atomic edge.
func (g *Subdivision) Use(edge, index int) (EdgeUse, error) {
	if g == nil || g.owner == nil {
		return EdgeUse{}, ErrInvalid
	}
	o := g.owner
	if err := o.enter(true); err != nil {
		return EdgeUse{}, err
	}
	defer o.leave()
	if g.closed || g.snapshot.closed {
		return EdgeUse{}, ErrClosed
	}
	if edge < 0 || edge >= len(g.edges) || index < 0 {
		return EdgeUse{}, ErrInvalid
	}
	for _, u := range g.uses {
		if err := o.charge(1, 0); err != nil {
			return EdgeUse{}, err
		}
		if u.edge != edge {
			continue
		}
		if index > 0 {
			index--
			continue
		}
		if err := o.check(); err != nil {
			return EdgeUse{}, err
		}
		return EdgeUse{SourceID: u.source, LoopID: u.loop, LineID: u.line, Forward: u.forward, Open: u.open, Label: u.label}, nil
	}
	return EdgeUse{}, ErrInvalid
}

// Point copies an exact point into caller-owned byte slices.
func (g *Subdivision) Point(id PointID) (Point, error) {
	if g == nil || g.owner == nil {
		return Point{}, ErrInvalid
	}
	o := g.owner
	if err := o.enter(true); err != nil {
		return Point{}, err
	}
	defer o.leave()
	if g.closed || g.snapshot.closed {
		return Point{}, ErrClosed
	}
	if id.owner != g {
		return Point{}, ErrForeign
	}
	if id.index < 0 || id.index >= len(g.points) {
		return Point{}, ErrInvalid
	}
	p := g.points[id.index]
	n := pointBytes(p)
	if err := o.reserve(n); err != nil {
		return Point{}, err
	}
	defer func() { o.usage.Bytes -= n }()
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
		return Point{}, err
	}
	y, err := clone(p.Y)
	if err != nil {
		return Point{}, err
	}
	if err := o.check(); err != nil {
		return Point{}, err
	}
	return Point{X: x, Y: y}, nil
}

// EventPoint returns the graph-local exact point for a captured point event.
func (g *Subdivision) EventPoint(index int) (PointID, error) {
	if g == nil || g.owner == nil {
		return PointID{}, ErrInvalid
	}
	o := g.owner
	if err := o.enter(true); err != nil {
		return PointID{}, err
	}
	defer o.leave()
	if g.closed || g.snapshot.closed {
		return PointID{}, ErrClosed
	}
	if index < 0 || index >= len(g.events) {
		return PointID{}, ErrInvalid
	}
	if err := o.check(); err != nil {
		return PointID{}, err
	}
	return PointID{g, g.events[index]}, nil
}

// Close invalidates the subdivision and releases its retained reservation.
func (g *Subdivision) Close() error {
	if g == nil {
		return nil
	}
	o := g.owner
	if o == nil {
		return ErrInvalid
	}
	if err := o.enter(false); err != nil {
		if err == ErrClosed && g.closed {
			return nil
		}
		return err
	}
	defer o.leave()
	if !g.closed {
		g.points = nil
		g.edges = nil
		g.uses = nil
		g.events = nil
		o.usage.Bytes -= g.bytes
		o.outstanding--
		g.closed = true
	}
	return nil
}
