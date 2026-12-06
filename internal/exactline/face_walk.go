package exactline

import "unsafe"

type halfEdge struct{ from, to, twin, next, cycle int }
type graphPort struct{ from, to, half int }
type faceCycle struct {
	first, length int
	area          Rational
	exterior      bool
	component     int
	face          int
}
type faceRecord struct {
	cycles   []int
	area     Rational
	exterior bool
}

// FaceWalks owns oriented boundary cycles of one subdivision. The initial
// implementation refuses disconnected, nested and zero-area arrangements.
type FaceWalks struct {
	owner  *Operation
	graph  *Subdivision
	halves []halfEdge
	cycles []faceCycle
	faces  []faceRecord
	bytes  uint64
	closed bool
}

func (g *Subdivision) portHalf(origin, endpoint int) (bool, error) {
	o := g.owner
	a, b := g.points[origin], g.points[endpoint]
	y, err := o.compareAnyRational(b.Y, a.Y)
	if err != nil {
		return false, err
	}
	if y != 0 {
		return y < 0, nil
	}
	x, err := o.compareAnyRational(b.X, a.X)
	if err != nil {
		return false, err
	}
	if x == 0 {
		return false, ErrInvalid
	}
	return x < 0, nil
}

func (g *Subdivision) portLess(a, b graphPort) (bool, error) {
	o := g.owner
	if err := o.charge(1, 0); err != nil {
		return false, err
	}
	if a.from != b.from {
		return a.from < b.from, nil
	}
	x, err := g.portHalf(a.from, a.to)
	if err != nil {
		return false, err
	}
	y, err := g.portHalf(b.from, b.to)
	if err != nil {
		return false, err
	}
	if x != y {
		return !x, nil
	}
	sign, err := o.orientationPoints(g.points[a.from], g.points[a.to], g.points[b.to])
	if err != nil {
		return false, err
	}
	if sign == 0 {
		return false, ErrUnsupportedTopology
	}
	return sign > 0, nil
}

// WalkFaces constructs all oriented cycles. One exterior cycle and positive
// bounded cycles are required until disconnected nesting is implemented.
func (g *Subdivision) WalkFaces() (*FaceWalks, error) {
	if g == nil || g.owner == nil {
		return nil, ErrInvalid
	}
	o := g.owner
	if err := o.enter(true); err != nil {
		return nil, err
	}
	defer o.leave()
	if g.closed || g.snapshot.closed {
		return nil, ErrClosed
	}
	amount := uint64(unsafe.Sizeof(FaceWalks{}))
	if err := o.charge(1, 1); err != nil {
		return nil, err
	}
	if err := o.reserve(amount); err != nil {
		return nil, err
	}
	f := &FaceWalks{owner: o, graph: g, bytes: amount}
	ok := false
	defer func() {
		if !ok {
			o.usage.Bytes -= f.bytes
		}
	}()
	var ports []graphPort
	var temp uint64
	defer func() { o.usage.Bytes -= temp }()
	var seen []int
	for range g.points {
		var err error
		seen, err = appendAccounted(o, &temp, seen, -1)
		if err != nil {
			return nil, err
		}
	}
	for _, e := range g.edges {
		base := len(f.halves)
		var err error
		f.halves, err = appendAccounted(o, &f.bytes, f.halves, halfEdge{from: e.a, to: e.b, twin: base + 1, next: -1, cycle: -1})
		if err != nil {
			return nil, err
		}
		f.halves, err = appendAccounted(o, &f.bytes, f.halves, halfEdge{from: e.b, to: e.a, twin: base, next: -1, cycle: -1})
		if err != nil {
			return nil, err
		}
		ports, err = appendAccounted(o, &temp, ports, graphPort{from: e.a, to: e.b, half: base})
		if err != nil {
			return nil, err
		}
		ports, err = appendAccounted(o, &temp, ports, graphPort{from: e.b, to: e.a, half: base + 1})
		if err != nil {
			return nil, err
		}
	}
	for i := 1; i < len(ports); i++ {
		p := ports[i]
		j := i
		for j > 0 {
			less, err := g.portLess(p, ports[j-1])
			if err != nil {
				return nil, err
			}
			if !less {
				break
			}
			ports[j] = ports[j-1]
			j--
		}
		ports[j] = p
	}
	for i := range f.halves {
		twin := f.halves[i].twin
		at := -1
		for j, p := range ports {
			if err := o.charge(1, 0); err != nil {
				return nil, err
			}
			if p.half == twin {
				at = j
				break
			}
		}
		if at < 0 {
			return nil, ErrInvalid
		}
		prev := at - 1
		if prev < 0 || ports[prev].from != ports[at].from {
			prev = at
			for prev+1 < len(ports) && ports[prev+1].from == ports[at].from {
				if err := o.charge(1, 0); err != nil {
					return nil, err
				}
				prev++
			}
		}
		f.halves[i].next = ports[prev].half
	}
	for i := range f.halves {
		if f.halves[i].cycle >= 0 {
			continue
		}
		cycle := len(f.cycles)
		cur := i
		length := 0
		for {
			if err := o.charge(1, 0); err != nil {
				return nil, err
			}
			if cur < 0 || cur >= len(f.halves) {
				return nil, ErrInvalid
			}
			if f.halves[cur].cycle >= 0 {
				if cur != i {
					return nil, ErrInvalid
				}
				break
			}
			v := f.halves[cur].from
			if seen[v] == cycle {
				return nil, ErrUnsupportedTopology
			}
			seen[v] = cycle
			f.halves[cur].cycle = cycle
			length++
			cur = f.halves[cur].next
		}
		area, stored, err := f.cycleArea(i, length)
		if err != nil {
			return nil, err
		}
		f.bytes += stored
		if len(area.Numerator) == 0 {
			return nil, ErrUnsupportedTopology
		}
		exterior := area.Negative
		f.cycles, err = appendAccounted(o, &f.bytes, f.cycles, faceCycle{first: i, length: length, area: area, exterior: exterior})
		if err != nil {
			return nil, err
		}
	}
	if err := f.groupFaces(); err != nil {
		return nil, err
	}
	if err := o.check(); err != nil {
		return nil, err
	}
	o.outstanding++
	ok = true
	return f, nil
}

type areaScratch struct {
	r       [9]wideRat
	tmp     [2]wideNat
	doubled wideNat
	reduce  reductionScratch
}

func (f *FaceWalks) cycleArea(first, length int) (Rational, uint64, error) {
	o := f.owner
	amount := uint64(unsafe.Sizeof(areaScratch{}))
	if err := o.reserve(amount); err != nil {
		return Rational{}, 0, err
	}
	defer func() { o.usage.Bytes -= amount }()
	w := new(areaScratch)
	w.r[7].d.n = 1
	w.r[7].d.w[0] = 1
	acc, next := 7, 8
	cur := first
	for k := 0; k < length; k++ {
		if err := o.charge(1, 0); err != nil {
			return Rational{}, 0, err
		}
		h := f.halves[cur]
		a, b := f.graph.points[h.from], f.graph.points[h.to]
		for i, r := range [4]Rational{a.X, a.Y, b.X, b.Y} {
			if err := o.wideRatLoad(&w.r[i], r); err != nil {
				return Rational{}, 0, err
			}
			if err := o.wideReduce(&w.r[i], &w.reduce); err != nil {
				return Rational{}, 0, err
			}
		}
		if err := o.wideRatMul(&w.r[4], &w.r[0], &w.r[3]); err != nil {
			return Rational{}, 0, err
		}
		if err := o.wideRatMul(&w.r[5], &w.r[1], &w.r[2]); err != nil {
			return Rational{}, 0, err
		}
		if err := o.wideRatSub(&w.r[6], &w.r[4], &w.r[5], &w.tmp); err != nil {
			return Rational{}, 0, err
		}
		if err := o.wideReduce(&w.r[6], &w.reduce); err != nil {
			return Rational{}, 0, err
		}
		if err := o.wideRatCombine(&w.r[next], &w.r[acc], &w.r[6], false, &w.tmp); err != nil {
			return Rational{}, 0, err
		}
		if err := o.wideReduce(&w.r[next], &w.reduce); err != nil {
			return Rational{}, 0, err
		}
		acc, next = next, acc
		cur = h.next
	}
	if cur != first {
		return Rational{}, 0, ErrInvalid
	}
	if err := o.wideSum(&w.doubled, &w.r[acc].d, &w.r[acc].d); err != nil {
		return Rational{}, 0, err
	}
	n := uint64(wideBytesLen(&w.r[acc].n) + wideBytesLen(&w.doubled) + 1)
	if err := o.reserve(n); err != nil {
		return Rational{}, 0, err
	}
	num, err := o.copyWide(&w.r[acc].n)
	if err != nil {
		o.usage.Bytes -= n
		return Rational{}, 0, err
	}
	den, err := o.copyWide(&w.doubled)
	if err != nil {
		o.usage.Bytes -= n
		return Rational{}, 0, err
	}
	if len(num) == 0 {
		o.usage.Bytes -= n
		return Rational{}, 0, nil
	}
	return Rational{Negative: w.r[acc].neg, Numerator: num, Denominator: den}, n, nil
}
