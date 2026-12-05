package coverarith

import (
	"math"
	"math/bits"
)

// Int constructs an exact integer.
func (w *Workspace) Int(x int64) (Value, error) {
	if err := w.check(); err != nil {
		return Value{}, err
	}
	n, d := &w.scratch[0], &w.scratch[1]
	n.n = 0
	if x != 0 {
		n.n = 1
		n.d[0] = uint64(x)
		if x < 0 {
			n.d[0] = uint64(-(x + 1)) + 1
		}
	}
	d.n, d.d[0] = 1, 1
	if err := w.Charge(2); err != nil {
		return Value{}, err
	}
	return w.publish(n, d, x < 0)
}

// Float constructs the exact rational represented by a finite binary64 value.
func (w *Workspace) Float(x float64) (Value, error) {
	if err := w.check(); err != nil {
		return Value{}, err
	}
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return Value{}, ErrInvalid
	}
	b := math.Float64bits(x)
	mantissa := b & ((uint64(1) << 52) - 1)
	exponent := int((b >> 52) & 0x7ff)
	if exponent == 0 {
		exponent = -1074
	} else {
		mantissa |= uint64(1) << 52
		exponent -= 1075
	}
	if mantissa != 0 {
		zeros := bits.TrailingZeros64(mantissa)
		mantissa >>= uint(zeros)
		exponent += zeros
	}
	n, d, t := &w.scratch[0], &w.scratch[1], &w.scratch[2]
	n.n, n.d[0] = 1, mantissa
	if mantissa == 0 {
		n.n = 0
		exponent = 0
	}
	d.n, d.d[0] = 1, 1
	if err := w.Charge(2); err != nil {
		return Value{}, err
	}
	if exponent > 0 {
		if err := w.shiftInt(t, n, exponent); err != nil {
			return Value{}, err
		}
		if err := w.copyInt(n, t); err != nil {
			return Value{}, err
		}
	} else if exponent < 0 {
		if err := w.shiftInt(t, d, -exponent); err != nil {
			return Value{}, err
		}
		if err := w.copyInt(d, t); err != nil {
			return Value{}, err
		}
	}
	return w.publish(n, d, b>>63 != 0)
}

// Add returns a+b.
func (w *Workspace) Add(a, b Value) (Value, error) { return w.add(a, b, false) }

// Sub returns a-b.
func (w *Workspace) Sub(a, b Value) (Value, error) { return w.add(a, b, true) }

func (w *Workspace) add(a, b Value, subtract bool) (Value, error) {
	if err := w.check(); err != nil {
		return Value{}, err
	}
	if !w.valid(a) || !w.valid(b) {
		return Value{}, ErrInvalid
	}
	x, y := &w.values[a.index], &w.values[b.index]
	u, v, n, d := &w.scratch[0], &w.scratch[1], &w.scratch[2], &w.scratch[3]
	if err := w.mulInt(u, &x.n, &y.d); err != nil {
		return Value{}, err
	}
	if err := w.mulInt(v, &y.n, &x.d); err != nil {
		return Value{}, err
	}
	if err := w.mulInt(d, &x.d, &y.d); err != nil {
		return Value{}, err
	}
	negative := x.negative
	if x.negative == (y.negative != subtract) {
		if err := w.addInt(n, u, v); err != nil {
			return Value{}, err
		}
	} else {
		c, err := w.cmp(u, v)
		if err != nil {
			return Value{}, err
		}
		if c < 0 {
			negative = !negative
			if err := w.subInt(n, v, u); err != nil {
				return Value{}, err
			}
		} else if err := w.subInt(n, u, v); err != nil {
			return Value{}, err
		}
	}
	if err := w.reduce(n, d); err != nil {
		return Value{}, err
	}
	return w.publish(n, d, negative)
}

// Mul returns a*b.
func (w *Workspace) Mul(a, b Value) (Value, error) { return w.product(a, b, false) }

// Quo returns a/b, refusing a zero divisor.
func (w *Workspace) Quo(a, b Value) (Value, error) { return w.product(a, b, true) }

func (w *Workspace) product(a, b Value, divide bool) (Value, error) {
	if err := w.check(); err != nil {
		return Value{}, err
	}
	if !w.valid(a) || !w.valid(b) {
		return Value{}, ErrInvalid
	}
	x, y := &w.values[a.index], &w.values[b.index]
	yn, yd := &y.n, &y.d
	if divide {
		if yn.n == 0 {
			return Value{}, ErrInvalid
		}
		yn, yd = yd, yn
	}
	n, d := &w.scratch[0], &w.scratch[1]
	if err := w.mulInt(n, &x.n, yn); err != nil {
		return Value{}, err
	}
	if err := w.mulInt(d, &x.d, yd); err != nil {
		return Value{}, err
	}
	if err := w.reduce(n, d); err != nil {
		return Value{}, err
	}
	return w.publish(n, d, x.negative != y.negative)
}

// Compare returns -1, 0 or 1 according to a's order relative to b.
func (w *Workspace) Compare(a, b Value) (int, error) {
	if err := w.check(); err != nil {
		return 0, err
	}
	if !w.valid(a) || !w.valid(b) {
		return 0, ErrInvalid
	}
	if err := w.Charge(1); err != nil {
		return 0, err
	}
	x, y := &w.values[a.index], &w.values[b.index]
	if x.negative != y.negative {
		if x.negative {
			return -1, nil
		}
		return 1, nil
	}
	u, v := &w.scratch[0], &w.scratch[1]
	if err := w.mulInt(u, &x.n, &y.d); err != nil {
		return 0, err
	}
	if err := w.mulInt(v, &y.n, &x.d); err != nil {
		return 0, err
	}
	c, err := w.cmp(u, v)
	if err != nil {
		return 0, err
	}
	if x.negative {
		c = -c
	}
	if err := w.check(); err != nil {
		return 0, err
	}
	return c, nil
}

// RoundDyadic rounds x outward to a multiple of 2^-k. Upper selects the
// ceiling; otherwise the result is the floor. The grid exponent may be negative.
func (w *Workspace) RoundDyadic(x Value, k int, upper bool) (Value, error) {
	if err := w.check(); err != nil {
		return Value{}, err
	}
	if !w.valid(x) || k < -MaxBits || k > MaxBits {
		return Value{}, ErrInvalid
	}
	a := &w.values[x.index]
	n, d, q, r, shifted, t := &w.scratch[0], &w.scratch[1], &w.scratch[2],
		&w.scratch[3], &w.scratch[4], &w.scratch[5]
	if k >= 0 {
		if err := w.shiftInt(n, &a.n, k); err != nil {
			return Value{}, err
		}
		if err := w.copyInt(d, &a.d); err != nil {
			return Value{}, err
		}
	} else {
		if err := w.copyInt(n, &a.n); err != nil {
			return Value{}, err
		}
		if err := w.shiftInt(d, &a.d, -k); err != nil {
			return Value{}, err
		}
	}
	if err := w.divInt(q, r, n, d, shifted); err != nil {
		return Value{}, err
	}
	if r.n != 0 && (upper != a.negative) {
		t.n, t.d[0] = 1, 1
		if err := w.addInt(n, q, t); err != nil {
			return Value{}, err
		}
		if err := w.copyInt(q, n); err != nil {
			return Value{}, err
		}
	}
	t.n, t.d[0] = 1, 1
	if k >= 0 {
		if err := w.copyInt(n, q); err != nil {
			return Value{}, err
		}
		if err := w.shiftInt(d, t, k); err != nil {
			return Value{}, err
		}
	} else {
		if err := w.shiftInt(n, q, -k); err != nil {
			return Value{}, err
		}
		d.n, d.d[0] = 1, 1
	}
	if err := w.reduce(n, d); err != nil {
		return Value{}, err
	}
	return w.publish(n, d, a.negative)
}

// Words copies a value's little-endian magnitude limbs into caller buffers.
// It returns the used numerator and denominator lengths and the sign.
func (w *Workspace) Words(v Value, numerator, denominator []uint64) (int, int, bool, error) {
	if err := w.check(); err != nil {
		return 0, 0, false, err
	}
	if !w.valid(v) {
		return 0, 0, false, ErrInvalid
	}
	x := &w.values[v.index]
	if len(numerator) < x.n.n || len(denominator) < x.d.n {
		return 0, 0, false, ErrInvalid
	}
	if err := w.Charge(uint64(x.n.n + x.d.n)); err != nil {
		return 0, 0, false, err
	}
	if err := w.check(); err != nil {
		return 0, 0, false, err
	}
	copy(numerator, x.n.d[:x.n.n])
	copy(denominator, x.d.d[:x.d.n])
	return x.n.n, x.d.n, x.negative, nil
}
