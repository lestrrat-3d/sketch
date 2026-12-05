package coverarith

import "math/bits"

func (w *Workspace) copyInt(dst, src *integer) error {
	if err := w.Charge(uint64(src.n)); err != nil {
		return err
	}
	copy(dst.d[:src.n], src.d[:src.n])
	dst.n = src.n
	return nil
}

func (w *Workspace) cmp(a, b *integer) (int, error) {
	if a.n != b.n {
		if err := w.Charge(1); err != nil {
			return 0, err
		}
		if a.n < b.n {
			return -1, nil
		}
		return 1, nil
	}
	for i := a.n - 1; i >= 0; i-- {
		if err := w.Charge(1); err != nil {
			return 0, err
		}
		if a.d[i] < b.d[i] {
			return -1, nil
		}
		if a.d[i] > b.d[i] {
			return 1, nil
		}
	}
	return 0, nil
}

func bitLen(a *integer) int {
	if a.n == 0 {
		return 0
	}
	return (a.n-1)*64 + bits.Len64(a.d[a.n-1])
}

func normalize(a *integer) {
	for a.n > 0 && a.d[a.n-1] == 0 {
		a.n--
	}
}

func (w *Workspace) addInt(z, a, b *integer) error {
	n := max(a.n, b.n)
	if n == limbs {
		return ErrLimit // Reserve the possible carry before writing.
	}
	if err := w.Charge(uint64(n + 1)); err != nil {
		return err
	}
	var carry uint64
	for i := 0; i < n; i++ {
		var x, y uint64
		if i < a.n {
			x = a.d[i]
		}
		if i < b.n {
			y = b.d[i]
		}
		z.d[i], carry = bits.Add64(x, y, carry)
	}
	z.n = n
	if carry != 0 {
		z.d[n] = carry
		z.n++
	}
	return nil
}

// subInt requires a >= b and a distinct destination.
func (w *Workspace) subInt(z, a, b *integer) error {
	if err := w.Charge(uint64(a.n)); err != nil {
		return err
	}
	var borrow uint64
	for i := 0; i < a.n; i++ {
		var y uint64
		if i < b.n {
			y = b.d[i]
		}
		z.d[i], borrow = bits.Sub64(a.d[i], y, borrow)
	}
	z.n = a.n
	normalize(z)
	return nil
}

// mulInt requires a distinct destination.
func (w *Workspace) mulInt(z, a, b *integer) error {
	if a.n == 0 || b.n == 0 {
		z.n = 0
		return w.Charge(1)
	}
	if bitLen(a)+bitLen(b) > MaxBits {
		return ErrLimit
	}
	n := a.n + b.n
	if n > limbs {
		n = limbs
	}
	if err := w.Charge(uint64(n)); err != nil {
		return err
	}
	clear(z.d[:n])
	for i := 0; i < a.n; i++ {
		var carry uint64
		for j := 0; j < b.n; j++ {
			if err := w.Charge(1); err != nil {
				return err
			}
			hi, lo := bits.Mul64(a.d[i], b.d[j])
			var c uint64
			lo, c = bits.Add64(lo, z.d[i+j], 0)
			hi, _ = bits.Add64(hi, 0, c)
			lo, c = bits.Add64(lo, carry, 0)
			hi, _ = bits.Add64(hi, 0, c)
			z.d[i+j], carry = lo, hi
		}
		if i+b.n < n {
			z.d[i+b.n] = carry
		}
	}
	z.n = n
	normalize(z)
	return nil
}

// shiftInt requires a distinct destination and a nonnegative shift.
func (w *Workspace) shiftInt(z, a *integer, shift int) error {
	if shift < 0 || (a.n != 0 && shift > MaxBits-bitLen(a)) {
		return ErrLimit
	}
	if a.n == 0 {
		z.n = 0
		return w.Charge(1)
	}
	n := (bitLen(a) + shift + 63) / 64
	if err := w.Charge(uint64(n + a.n)); err != nil {
		return err
	}
	clear(z.d[:n])
	words, rem := shift/64, uint(shift%64)
	for i := 0; i < a.n; i++ {
		z.d[i+words] |= a.d[i] << rem
		if rem != 0 && i+words+1 < n {
			z.d[i+words+1] |= a.d[i] >> (64 - rem)
		}
	}
	z.n = n
	return nil
}

// divInt returns quotient and remainder using a shifted divisor. The five
// arguments must be distinct and the divisor must be nonzero.
func (w *Workspace) divInt(q, r, a, b, shifted *integer) error {
	if b.n == 0 {
		return ErrInvalid
	}
	if err := w.copyInt(r, a); err != nil {
		return err
	}
	q.n = 0
	shift := bitLen(a) - bitLen(b)
	if shift < 0 {
		return nil
	}
	q.n = shift/64 + 1
	if err := w.Charge(uint64(q.n)); err != nil {
		return err
	}
	clear(q.d[:q.n])
	for i := shift; i >= 0; i-- {
		if err := w.shiftInt(shifted, b, i); err != nil {
			return err
		}
		c, err := w.cmp(r, shifted)
		if err != nil {
			return err
		}
		if c < 0 {
			continue
		}
		// In-place subtraction is safe because each limb is read before writing.
		if err := w.subInt(r, r, shifted); err != nil {
			return err
		}
		q.d[i/64] |= uint64(1) << uint(i%64)
	}
	normalize(q)
	return nil
}

// reduce normalizes n/d using six scratch integers not aliasing either input.
func (w *Workspace) reduce(n, d *integer) error {
	if d.n == 0 {
		return ErrInvalid
	}
	if d.n == 1 && d.d[0] == 1 {
		return w.Charge(1)
	}
	if n.n == 0 {
		d.n, d.d[0] = 1, 1
		return w.Charge(1)
	}
	if n.n == 1 && n.d[0] == 1 {
		return w.Charge(1)
	}
	a, b, q, r, shifted, tmp := &w.scratch[10], &w.scratch[11], &w.scratch[12],
		&w.scratch[13], &w.scratch[14], &w.scratch[15]
	if err := w.copyInt(a, n); err != nil {
		return err
	}
	if err := w.copyInt(b, d); err != nil {
		return err
	}
	for b.n != 0 {
		if err := w.divInt(q, r, a, b, shifted); err != nil {
			return err
		}
		if err := w.copyInt(a, b); err != nil {
			return err
		}
		if err := w.copyInt(b, r); err != nil {
			return err
		}
	}
	if a.n == 1 && a.d[0] == 1 {
		return nil
	}
	if err := w.divInt(q, r, n, a, shifted); err != nil {
		return err
	}
	if err := w.copyInt(tmp, q); err != nil {
		return err
	}
	if err := w.divInt(q, r, d, a, shifted); err != nil {
		return err
	}
	if err := w.copyInt(n, tmp); err != nil {
		return err
	}
	return w.copyInt(d, q)
}
