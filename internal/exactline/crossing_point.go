package exactline

import (
	"math/bits"
	"unsafe"
)

type crossingScratch struct {
	r   [25]wideRat
	tmp [2]wideNat
}

// CrossingPoint computes the exact intersection of two properly crossing
// captured segments. Returned fractions own their bytes and may be unreduced.
// Point and overlap contacts need the subdivision consumer's separate handling.
func (s *Snapshot) CrossingPoint(first, second uint64) (Point, error) {
	if s == nil || s.owner == nil {
		return Point{}, ErrInvalid
	}
	o := s.owner
	if err := o.enter(true); err != nil {
		return Point{}, err
	}
	defer o.leave()
	if s.closed {
		return Point{}, ErrClosed
	}
	return s.crossingPointLocked(first, second, nil)
}

func (s *Snapshot) crossingPointLocked(first, second uint64, retained *uint64) (Point, error) {
	o := s.owner
	kind, err := s.segmentContactLocked(first, second)
	if err != nil {
		return Point{}, err
	}
	if kind != ContactCrossing {
		return Point{}, ErrInvalid
	}
	amount := uint64(unsafe.Sizeof(crossingScratch{}))
	if err := o.reserve(amount); err != nil {
		return Point{}, err
	}
	defer func() { o.usage.Bytes -= amount }()
	w := new(crossingScratch)
	for i, v := range [4]Vertex{{Line: first}, {Line: first, End: true}, {Line: second}, {Line: second, End: true}} {
		for k := range 2 {
			x, err := s.coordinateAt(Coordinate{Line: v.Line, End: v.End, Y: k == 1})
			if err != nil {
				return Point{}, err
			}
			if err = o.wideRatLoad(&w.r[2*i+k], x); err != nil {
				return Point{}, err
			}
		}
	}
	for i, p := range [6][2]int{{2, 0}, {3, 1}, {6, 4}, {7, 5}, {4, 0}, {5, 1}} {
		if err := o.wideRatSub(&w.r[8+i], &w.r[p[0]], &w.r[p[1]], &w.tmp); err != nil {
			return Point{}, err
		}
	}
	for _, triple := range [4][3]int{{14, 8, 11}, {15, 9, 10}, {17, 12, 11}, {18, 13, 10}} {
		if err := o.wideRatMul(&w.r[triple[0]], &w.r[triple[1]], &w.r[triple[2]]); err != nil {
			return Point{}, err
		}
	}
	for _, triple := range [2][3]int{{16, 14, 15}, {19, 17, 18}} {
		if err := o.wideRatSub(&w.r[triple[0]], &w.r[triple[1]], &w.r[triple[2]], &w.tmp); err != nil {
			return Point{}, err
		}
	}
	if err := o.wideRatQuo(&w.r[20], &w.r[19], &w.r[16]); err != nil {
		return Point{}, err
	}
	if err := o.wideRatMul(&w.r[21], &w.r[8], &w.r[20]); err != nil {
		return Point{}, err
	}
	if err := o.wideRatMul(&w.r[22], &w.r[9], &w.r[20]); err != nil {
		return Point{}, err
	}
	if err := o.wideRatCombine(&w.r[23], &w.r[0], &w.r[21], false, &w.tmp); err != nil {
		return Point{}, err
	}
	if err := o.wideRatCombine(&w.r[24], &w.r[1], &w.r[22], false, &w.tmp); err != nil {
		return Point{}, err
	}
	n := wideBytesLen(&w.r[23].n) + wideBytesLen(&w.r[23].d) + wideBytesLen(&w.r[24].n) + wideBytesLen(&w.r[24].d) + 2
	if err := o.reserve(uint64(n)); err != nil {
		return Point{}, err
	}
	transferred := false
	defer func() {
		if !transferred {
			o.usage.Bytes -= uint64(n)
		}
	}()
	x, err := o.copyWideRational(&w.r[23])
	if err != nil {
		return Point{}, err
	}
	y, err := o.copyWideRational(&w.r[24])
	if err != nil {
		return Point{}, err
	}
	if err := o.check(); err != nil {
		return Point{}, err
	}
	if retained != nil {
		*retained += uint64(n)
		transferred = true
	}
	return Point{X: x, Y: y}, nil
}

func wideBytesLen(v *wideNat) int {
	if v.n == 0 {
		return 0
	}
	return (v.n-1)*4 + (bits.Len32(v.w[v.n-1])+7)/8
}

func (o *Operation) copyWide(v *wideNat) ([]byte, error) {
	n := wideBytesLen(v)
	out := make([]byte, n)
	for start := 0; start < n; start += 256 {
		end := min(n, start+256)
		if err := o.charge(uint64(end-start), 0); err != nil {
			return nil, err
		}
		for i := start; i < end; i++ {
			out[n-1-i] = byte(v.w[i/4] >> uint(8*(i%4)))
		}
	}
	return out, nil
}

func (o *Operation) copyWideRational(v *wideRat) (Rational, error) {
	if v.n.n == 0 {
		return Rational{Denominator: []byte{1}}, nil
	}
	n, err := o.copyWide(&v.n)
	if err != nil {
		return Rational{}, err
	}
	d, err := o.copyWide(&v.d)
	if err != nil {
		return Rational{}, err
	}
	return Rational{Negative: v.neg, Numerator: n, Denominator: d}, nil
}
