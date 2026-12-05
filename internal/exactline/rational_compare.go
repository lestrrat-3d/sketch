package exactline

import "unsafe"

// Coordinate identifies a coordinate of a directed line in snapshot order.
// It is a snapshot-local address, not a graph identity.
type Coordinate struct {
	Line uint64
	End  bool
	Y    bool
}

// product holds the product of two input-width unsigned magnitudes.
type product struct {
	w [2 * inputWords]uint32
	n int
}

// multiplyInput charges before each row, which contains at most inputWords
// limb operations. The last carry slot of each row has not been visited yet.
func (o *Operation) multiplyInput(a, b *natural) (product, error) {
	var out product
	for i := 0; i < a.n; i++ {
		if err := o.charge(uint64(b.n+1), 0); err != nil {
			return product{}, err
		}
		var carry uint64
		for j := 0; j < b.n; j++ {
			x := uint64(a.w[i])*uint64(b.w[j]) + uint64(out.w[i+j]) + carry
			out.w[i+j] = uint32(x)
			carry = x >> 32
		}
		out.w[i+b.n] = uint32(carry)
	}
	out.n = a.n + b.n
	for out.n > 0 && out.w[out.n-1] == 0 {
		out.n--
	}
	return out, nil
}

func (o *Operation) compareProducts(a, b *product) (int, error) {
	if a.n != b.n {
		if a.n < b.n {
			return -1, nil
		}
		return 1, nil
	}
	for end := a.n; end > 0; {
		start := max(0, end-128)
		if err := o.charge(uint64(end-start), 0); err != nil {
			return 0, err
		}
		for i := end - 1; i >= start; i-- {
			if a.w[i] < b.w[i] {
				return -1, nil
			}
			if a.w[i] > b.w[i] {
				return 1, nil
			}
		}
		end = start
	}
	return 0, o.check()
}

// compareRational compares canonical input-width fractions without rounding.
// Its caller holds the operation guard and reserves the four input and two
// product arrays. A failed charge returns no comparison.
func (o *Operation) compareRational(a, b Rational) (int, error) {
	if a.Negative != b.Negative {
		if a.Negative {
			return -1, o.check()
		}
		return 1, o.check()
	}
	an, err := o.readNatural(a.Numerator)
	if err != nil {
		return 0, err
	}
	ad, err := o.readNatural(a.Denominator)
	if err != nil {
		return 0, err
	}
	bn, err := o.readNatural(b.Numerator)
	if err != nil {
		return 0, err
	}
	bd, err := o.readNatural(b.Denominator)
	if err != nil {
		return 0, err
	}
	left, err := o.multiplyInput(&an, &bd)
	if err != nil {
		return 0, err
	}
	right, err := o.multiplyInput(&bn, &ad)
	if err != nil {
		return 0, err
	}
	sign, err := o.compareProducts(&left, &right)
	if a.Negative {
		sign = -sign
	}
	if err == nil {
		err = o.check()
	}
	return sign, err
}

func (s *Snapshot) coordinateAt(c Coordinate) (Rational, error) {
	index := c.Line
	for i := range s.scene.Sources {
		for j := range s.scene.Sources[i].Loops {
			if err := s.owner.charge(1, 0); err != nil {
				return Rational{}, err
			}
			lines := s.scene.Sources[i].Loops[j].Lines
			if index >= uint64(len(lines)) {
				index -= uint64(len(lines))
				continue
			}
			p := lines[index].Start
			if c.End {
				p = lines[index].End
			}
			if c.Y {
				return p.Y, nil
			}
			return p.X, nil
		}
	}
	if index < uint64(len(s.segments)) {
		p := s.segments[index].Start
		if c.End {
			p = s.segments[index].End
		}
		if c.Y {
			return p.Y, nil
		}
		return p.X, nil
	}
	return Rational{}, ErrInvalid
}

// CompareCoordinates compares two captured coordinates exactly. It returns no
// geometry or graph certificate. Both addresses refer to this snapshot.
func (s *Snapshot) CompareCoordinates(a, b Coordinate) (int, error) {
	if s == nil || s.owner == nil {
		return 0, ErrInvalid
	}
	o := s.owner
	if err := o.enter(true); err != nil {
		return 0, err
	}
	defer o.leave()
	if s.closed {
		return 0, ErrClosed
	}
	return s.compareCoordinatesLocked(a, b)
}

func (s *Snapshot) compareCoordinatesLocked(a, b Coordinate) (int, error) {
	o := s.owner
	x, err := s.coordinateAt(a)
	if err != nil {
		return 0, err
	}
	y, err := s.coordinateAt(b)
	if err != nil {
		return 0, err
	}
	return o.compareAnyRational(x, y)
}

func (o *Operation) compareAnyRational(x, y Rational) (int, error) {
	if len(x.Numerator) > inputWords*4 || len(x.Denominator) > inputWords*4 ||
		len(y.Numerator) > inputWords*4 || len(y.Denominator) > inputWords*4 {
		return o.compareWideRational(x, y)
	}
	// Four 4096-bit inputs and two 8192-bit products are live here.
	const scratchBytes = 4*inputWords*4 + 2*2*inputWords*4
	if err := o.reserve(scratchBytes); err != nil {
		return 0, err
	}
	defer func() { o.usage.Bytes -= scratchBytes }()
	return o.compareRational(x, y)
}

type compareWideScratch struct {
	r [2]wideRat
	p [2]wideNat
}

func (o *Operation) compareWideRational(a, b Rational) (int, error) {
	amount := uint64(unsafe.Sizeof(compareWideScratch{}))
	if err := o.reserve(amount); err != nil {
		return 0, err
	}
	defer func() { o.usage.Bytes -= amount }()
	w := new(compareWideScratch)
	if err := o.wideRatLoad(&w.r[0], a); err != nil {
		return 0, err
	}
	if err := o.wideRatLoad(&w.r[1], b); err != nil {
		return 0, err
	}
	if a.Negative != b.Negative {
		if a.Negative {
			return -1, o.check()
		}
		return 1, o.check()
	}
	if err := o.wideMul(&w.p[0], &w.r[0].n, &w.r[1].d); err != nil {
		return 0, err
	}
	if err := o.wideMul(&w.p[1], &w.r[1].n, &w.r[0].d); err != nil {
		return 0, err
	}
	c, err := o.wideCmp(&w.p[0], &w.p[1])
	if err != nil {
		return 0, err
	}
	if a.Negative {
		c = -c
	}
	if err := o.check(); err != nil {
		return 0, err
	}
	return c, nil
}
