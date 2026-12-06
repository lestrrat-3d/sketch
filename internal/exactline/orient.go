package exactline

import (
	"math/bits"
	"unsafe"
)

const wideWords = 65536 / 32

// wideNat has the graph design's 65536-bit intermediate ceiling.
type wideNat struct {
	w [wideWords]uint32
	n int
}

type wideRat struct {
	n, d wideNat
	neg  bool
}

// orientationScratch owns all intermediate arrays. Each operation reserves
// this exact allocation before creating it and releases it on every path.
type orientationScratch struct {
	r   [13]wideRat
	tmp [2]wideNat
}

func (o *Operation) wideLoad(dst *wideNat, src []byte) error {
	if len(src) > wideWords*4 {
		return o.limit()
	}
	dst.n = (len(src) + 3) / 4
	for start := 0; start < dst.n; start += 256 {
		end := min(dst.n, start+256)
		if err := o.charge(uint64(end-start), 0); err != nil {
			return err
		}
		clear(dst.w[start:end])
	}
	for i := 0; i < len(src); i++ {
		if i%256 == 0 {
			if err := o.charge(uint64(min(256, len(src)-i)), 0); err != nil {
				return err
			}
		}
		dst.w[i/4] |= uint32(src[len(src)-1-i]) << uint(8*(i%4))
	}
	return nil
}

func (o *Operation) wideRatLoad(dst *wideRat, src Rational) error {
	dst.neg = src.Negative
	if err := o.wideLoad(&dst.n, src.Numerator); err != nil {
		return err
	}
	return o.wideLoad(&dst.d, src.Denominator)
}

func (o *Operation) wideCmp(a, b *wideNat) (int, error) {
	if err := o.charge(1, 0); err != nil {
		return 0, err
	}
	if a.n < b.n {
		return -1, nil
	}
	if a.n > b.n {
		return 1, nil
	}
	for end := a.n; end > 0; {
		start := max(0, end-256)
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
	return 0, nil
}

func (o *Operation) wideTrim(a *wideNat) error {
	for a.n > 0 {
		start := max(0, a.n-256)
		if err := o.charge(uint64(a.n-start), 0); err != nil {
			return err
		}
		for a.n > start && a.w[a.n-1] == 0 {
			a.n--
		}
		if a.n > start {
			break
		}
	}
	return nil
}

// wideMul requires a zeroed destination distinct from both inputs.
func (o *Operation) wideMul(z, a, b *wideNat) error {
	if a.n == 0 || b.n == 0 {
		z.n = 0
		return o.charge(1, 0)
	}
	if a.n+b.n > wideWords {
		return o.limit()
	}
	n := a.n + b.n
	for i := 0; i < n; i += 256 {
		end := min(n, i+256)
		if err := o.charge(uint64(end-i), 0); err != nil {
			return err
		}
		clear(z.w[i:end])
	}
	for i := 0; i < a.n; i++ {
		var carry uint64
		for start := 0; start < b.n; start += 256 {
			end := min(b.n, start+256)
			if err := o.charge(uint64(end-start), 0); err != nil {
				return err
			}
			for j := start; j < end; j++ {
				v := uint64(a.w[i])*uint64(b.w[j]) + uint64(z.w[i+j]) + carry
				z.w[i+j] = uint32(v)
				carry = v >> 32
			}
		}
		z.w[i+b.n] = uint32(carry)
	}
	z.n = n
	return o.wideTrim(z)
}

// wideSum computes a+b. Its destination must not alias the inputs.
func (o *Operation) wideSum(z, a, b *wideNat) error {
	n := max(a.n, b.n)
	if n >= wideWords {
		return o.limit()
	}
	var carry uint32
	for start := 0; start < n; start += 256 {
		end := min(n, start+256)
		if err := o.charge(uint64(end-start), 0); err != nil {
			return err
		}
		for i := start; i < end; i++ {
			var x, y uint32
			if i < a.n {
				x = a.w[i]
			}
			if i < b.n {
				y = b.w[i]
			}
			z.w[i], carry = bits.Add32(x, y, carry)
		}
	}
	z.n = n
	if carry != 0 {
		z.w[n] = carry
		z.n++
	}
	return nil
}

// wideDifference computes a-b for a>=b. The destination is distinct.
func (o *Operation) wideDifference(z, a, b *wideNat) error {
	var borrow uint32
	for start := 0; start < a.n; start += 256 {
		end := min(a.n, start+256)
		if err := o.charge(uint64(end-start), 0); err != nil {
			return err
		}
		for i := start; i < end; i++ {
			var y uint32
			if i < b.n {
				y = b.w[i]
			}
			z.w[i], borrow = bits.Sub32(a.w[i], y, borrow)
		}
	}
	z.n = a.n
	return o.wideTrim(z)
}

func (o *Operation) wideRatSub(z, a, b *wideRat, tmp *[2]wideNat) error {
	return o.wideRatCombine(z, a, b, true, tmp)
}

// wideRatCombine computes a+b or a-b without changing the input signs.
func (o *Operation) wideRatCombine(z, a, b *wideRat, subtract bool, tmp *[2]wideNat) error {
	if err := o.wideMul(&tmp[0], &a.n, &b.d); err != nil {
		return err
	}
	if err := o.wideMul(&tmp[1], &b.n, &a.d); err != nil {
		return err
	}
	if err := o.wideMul(&z.d, &a.d, &b.d); err != nil {
		return err
	}
	if a.neg == (b.neg != subtract) {
		z.neg = a.neg
		if err := o.wideSum(&z.n, &tmp[0], &tmp[1]); err != nil {
			return err
		}
	} else {
		c, err := o.wideCmp(&tmp[0], &tmp[1])
		if err != nil {
			return err
		}
		if c >= 0 {
			z.neg = a.neg
			if err := o.wideDifference(&z.n, &tmp[0], &tmp[1]); err != nil {
				return err
			}
		} else {
			z.neg = !a.neg
			if err := o.wideDifference(&z.n, &tmp[1], &tmp[0]); err != nil {
				return err
			}
		}
	}
	if z.n.n == 0 {
		z.neg = false
	}
	return nil
}

func (o *Operation) wideRatQuo(z, a, b *wideRat) error {
	if b.n.n == 0 {
		return ErrInvalid
	}
	if err := o.wideMul(&z.n, &a.n, &b.d); err != nil {
		return err
	}
	if err := o.wideMul(&z.d, &a.d, &b.n); err != nil {
		return err
	}
	z.neg = a.neg != b.neg && z.n.n != 0
	return nil
}

func (o *Operation) wideRatMul(z, a, b *wideRat) error {
	if err := o.wideMul(&z.n, &a.n, &b.n); err != nil {
		return err
	}
	if err := o.wideMul(&z.d, &a.d, &b.d); err != nil {
		return err
	}
	z.neg = a.neg != b.neg && z.n.n != 0
	return nil
}

// Vertex identifies a captured line endpoint, not a graph vertex handle.
type Vertex struct {
	Line uint64
	End  bool
}

// Orientation returns the exact sign of the three captured points' oriented
// area. It reports no result when the operation is cancelled or exhausted.
func (s *Snapshot) Orientation(a, b, c Vertex) (int, error) {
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
	return s.orientationLocked(a, b, c)
}

func (s *Snapshot) orientationLocked(a, b, c Vertex) (int, error) {
	o := s.owner
	var points [3]Point
	for i, v := range [3]Vertex{a, b, c} {
		for k := range 2 {
			x, err := s.coordinateAt(Coordinate{Line: v.Line, End: v.End, Y: k == 1})
			if err != nil {
				return 0, err
			}
			if k == 0 {
				points[i].X = x
			} else {
				points[i].Y = x
			}
		}
	}
	return o.orientationPoints(points[0], points[1], points[2])
}

func (o *Operation) orientationPoints(a, b, c Point) (int, error) {
	values := [6]Rational{a.X, a.Y, b.X, b.Y, c.X, c.Y}
	amount := uint64(unsafe.Sizeof(orientationScratch{}))
	if err := o.reserve(amount); err != nil {
		return 0, err
	}
	defer func() { o.usage.Bytes -= amount }()
	w := new(orientationScratch)
	for i, v := range values {
		if err := o.wideRatLoad(&w.r[i], v); err != nil {
			return 0, err
		}
	}
	for i, pair := range [4][2]int{{2, 0}, {3, 1}, {4, 0}, {5, 1}} {
		if err := o.wideRatSub(&w.r[6+i], &w.r[pair[0]], &w.r[pair[1]], &w.tmp); err != nil {
			return 0, err
		}
	}
	if err := o.wideRatMul(&w.r[10], &w.r[6], &w.r[9]); err != nil {
		return 0, err
	}
	if err := o.wideRatMul(&w.r[11], &w.r[7], &w.r[8]); err != nil {
		return 0, err
	}
	if err := o.wideRatSub(&w.r[12], &w.r[10], &w.r[11], &w.tmp); err != nil {
		return 0, err
	}
	if err := o.check(); err != nil {
		return 0, err
	}
	if w.r[12].n.n == 0 {
		return 0, nil
	}
	if w.r[12].neg {
		return -1, nil
	}
	return 1, nil
}
