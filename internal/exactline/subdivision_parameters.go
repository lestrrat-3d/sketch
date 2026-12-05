package exactline

import "unsafe"

type parameterScratch struct {
	r   [6]wideRat
	tmp [2]wideNat
}

// Parameters returns a source incidence's ordered exact parameter interval.
// Its copied fractions may be unreduced; neither slice aliases the graph.
func (g *Subdivision) Parameters(edge, index int) (Rational, Rational, error) {
	if g == nil || g.owner == nil {
		return Rational{}, Rational{}, ErrInvalid
	}
	o := g.owner
	if err := o.enter(true); err != nil {
		return Rational{}, Rational{}, err
	}
	defer o.leave()
	if g.closed || g.snapshot.closed {
		return Rational{}, Rational{}, ErrClosed
	}
	if edge < 0 || edge >= len(g.edges) || index < 0 {
		return Rational{}, Rational{}, ErrInvalid
	}
	var use subdivisionUse
	found := false
	for _, u := range g.uses {
		if err := o.charge(1, 0); err != nil {
			return Rational{}, Rational{}, err
		}
		if u.edge != edge {
			continue
		}
		if index > 0 {
			index--
			continue
		}
		use = u
		found = true
		break
	}
	if !found {
		return Rational{}, Rational{}, ErrInvalid
	}
	var line Line
	found = false
	if use.open {
		for _, segment := range g.snapshot.segments {
			if err := o.charge(1, 0); err != nil {
				return Rational{}, Rational{}, err
			}
			if segment.ID == use.line {
				line = Line{ID: segment.ID, Start: segment.Start, End: segment.End}
				found = true
				break
			}
		}
	}
	for _, src := range g.snapshot.scene.Sources {
		if use.open {
			break
		}
		if err := o.charge(1, 0); err != nil {
			return Rational{}, Rational{}, err
		}
		if src.ID != use.source {
			continue
		}
		for _, loop := range src.Loops {
			if err := o.charge(1, 0); err != nil {
				return Rational{}, Rational{}, err
			}
			if loop.ID != use.loop {
				continue
			}
			for _, candidate := range loop.Lines {
				if err := o.charge(1, 0); err != nil {
					return Rational{}, Rational{}, err
				}
				if candidate.ID == use.line {
					line = candidate
					found = true
					break
				}
			}
		}
	}
	if !found {
		return Rational{}, Rational{}, ErrInvalid
	}
	e := g.edges[edge]
	a, b := g.points[e.a], g.points[e.b]
	if !use.forward {
		a, b = b, a
	}
	start, end, x, y := line.Start.X, line.End.X, a.X, b.X
	c, err := o.compareAnyRational(start, end)
	if err != nil {
		return Rational{}, Rational{}, err
	}
	if c == 0 {
		start, end, x, y = line.Start.Y, line.End.Y, a.Y, b.Y
		c, err = o.compareAnyRational(start, end)
		if err != nil {
			return Rational{}, Rational{}, err
		}
		if c == 0 {
			return Rational{}, Rational{}, ErrInvalid
		}
	}
	var held uint64
	defer func() { o.usage.Bytes -= held }()
	t0, err := o.lineParameter(x, start, end, &held)
	if err != nil {
		return Rational{}, Rational{}, err
	}
	t1, err := o.lineParameter(y, start, end, &held)
	if err != nil {
		return Rational{}, Rational{}, err
	}
	zero := Rational{Denominator: []byte{1}}
	one := Rational{Numerator: []byte{1}, Denominator: []byte{1}}
	for _, pair := range [3][2]Rational{{zero, t0}, {t0, t1}, {t1, one}} {
		v, e := o.compareAnyRational(pair[0], pair[1])
		if e != nil {
			return Rational{}, Rational{}, e
		}
		if v > 0 {
			return Rational{}, Rational{}, ErrInvalid
		}
	}
	v, err := o.compareAnyRational(t0, t1)
	if err != nil {
		return Rational{}, Rational{}, err
	}
	if v == 0 {
		return Rational{}, Rational{}, ErrInvalid
	}
	if err := o.check(); err != nil {
		return Rational{}, Rational{}, err
	}
	return t0, t1, nil
}

func (o *Operation) lineParameter(p, a, b Rational, held *uint64) (Rational, error) {
	amount := uint64(unsafe.Sizeof(parameterScratch{}))
	if err := o.reserve(amount); err != nil {
		return Rational{}, err
	}
	defer func() { o.usage.Bytes -= amount }()
	w := new(parameterScratch)
	for i, r := range [3]Rational{p, a, b} {
		if err := o.wideRatLoad(&w.r[i], r); err != nil {
			return Rational{}, err
		}
	}
	if err := o.wideRatSub(&w.r[3], &w.r[0], &w.r[1], &w.tmp); err != nil {
		return Rational{}, err
	}
	if err := o.wideRatSub(&w.r[4], &w.r[2], &w.r[1], &w.tmp); err != nil {
		return Rational{}, err
	}
	if err := o.wideRatQuo(&w.r[5], &w.r[3], &w.r[4]); err != nil {
		return Rational{}, err
	}
	n := uint64(wideBytesLen(&w.r[5].n) + wideBytesLen(&w.r[5].d) + 1)
	if err := o.reserve(n); err != nil {
		return Rational{}, err
	}
	r, err := o.copyWideRational(&w.r[5])
	if err != nil {
		o.usage.Bytes -= n
		return Rational{}, err
	}
	*held += n
	return r, nil
}
