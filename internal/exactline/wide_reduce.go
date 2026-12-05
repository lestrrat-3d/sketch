package exactline

import "math/bits"

type reductionScratch struct{ words [7]wideNat }

func wideBitLen(a *wideNat) int {
	if a.n == 0 {
		return 0
	}
	return (a.n-1)*32 + bits.Len32(a.w[a.n-1])
}

func (o *Operation) wideCopy(dst, src *wideNat) error {
	for start := 0; start < src.n; start += 256 {
		end := min(src.n, start+256)
		if err := o.charge(uint64(end-start), 0); err != nil {
			return err
		}
		copy(dst.w[start:end], src.w[start:end])
	}
	dst.n = src.n
	return nil
}

func (o *Operation) wideTrailing(a *wideNat) (int, error) {
	for start := 0; start < a.n; start += 256 {
		end := min(a.n, start+256)
		if err := o.charge(uint64(end-start), 0); err != nil {
			return 0, err
		}
		for i := start; i < end; i++ {
			if a.w[i] != 0 {
				return i*32 + bits.TrailingZeros32(a.w[i]), nil
			}
		}
	}
	return 0, nil
}

func (o *Operation) wideRight(a *wideNat, shift int) error {
	words, rem := shift/32, uint(shift%32)
	if words >= a.n {
		a.n = 0
		return o.charge(1, 0)
	}
	n := a.n - words
	for start := 0; start < n; start += 256 {
		end := min(n, start+256)
		if err := o.charge(uint64(end-start), 0); err != nil {
			return err
		}
		for i := start; i < end; i++ {
			v := a.w[i+words] >> rem
			if rem != 0 && i+words+1 < a.n {
				v |= a.w[i+words+1] << (32 - rem)
			}
			a.w[i] = v
		}
	}
	a.n = n
	return o.wideTrim(a)
}

// wideLeft writes to a distinct destination.
func (o *Operation) wideLeft(z, a *wideNat, shift int) error {
	if shift < 0 || a.n > 0 && shift > wideWords*32-wideBitLen(a) {
		return o.limit()
	}
	if a.n == 0 {
		z.n = 0
		return o.charge(1, 0)
	}
	n := (wideBitLen(a) + shift + 31) / 32
	for start := 0; start < n; start += 256 {
		end := min(n, start+256)
		if err := o.charge(uint64(end-start), 0); err != nil {
			return err
		}
		clear(z.w[start:end])
	}
	words, rem := shift/32, uint(shift%32)
	for start := 0; start < a.n; start += 256 {
		end := min(a.n, start+256)
		if err := o.charge(uint64(end-start), 0); err != nil {
			return err
		}
		for i := start; i < end; i++ {
			z.w[i+words] |= a.w[i] << rem
			if rem != 0 && i+words+1 < n {
				z.w[i+words+1] |= a.w[i] >> (32 - rem)
			}
		}
	}
	z.n = n
	return nil
}

// wideDivide returns exact quotient and remainder using separate work arrays.
func (o *Operation) wideDivide(q, r, a, b, shifted *wideNat) error {
	if b.n == 0 {
		return ErrInvalid
	}
	if err := o.wideCopy(r, a); err != nil {
		return err
	}
	shift := wideBitLen(a) - wideBitLen(b)
	if shift < 0 {
		q.n = 0
		return nil
	}
	q.n = shift/32 + 1
	for start := 0; start < q.n; start += 256 {
		end := min(q.n, start+256)
		if err := o.charge(uint64(end-start), 0); err != nil {
			return err
		}
		clear(q.w[start:end])
	}
	for i := shift; i >= 0; i-- {
		if err := o.wideLeft(shifted, b, i); err != nil {
			return err
		}
		c, err := o.wideCmp(r, shifted)
		if err != nil {
			return err
		}
		if c >= 0 {
			if err := o.wideDifference(r, r, shifted); err != nil {
				return err
			}
			q.w[i/32] |= uint32(1) << uint(i%32)
		}
	}
	return o.wideTrim(q)
}

// wideReduce computes a canonical positive-denominator rational in place.
// All long arithmetic loops charge and poll through the operation.
func (o *Operation) wideReduce(r *wideRat, scratch *reductionScratch) error {
	if r.d.n == 0 {
		return ErrInvalid
	}
	if r.n.n == 0 {
		r.neg = false
		r.d.n = 1
		r.d.w[0] = 1
		return o.charge(1, 0)
	}
	if r.d.n == 1 && r.d.w[0] == 1 {
		return o.charge(1, 0)
	}
	a, b, g, q, rem, shifted, saved := &scratch.words[0], &scratch.words[1], &scratch.words[2], &scratch.words[3], &scratch.words[4], &scratch.words[5], &scratch.words[6]
	if err := o.wideCopy(a, &r.n); err != nil {
		return err
	}
	if err := o.wideCopy(b, &r.d); err != nil {
		return err
	}
	at, err := o.wideTrailing(a)
	if err != nil {
		return err
	}
	bt, err := o.wideTrailing(b)
	if err != nil {
		return err
	}
	common := min(at, bt)
	if err = o.wideRight(a, at); err != nil {
		return err
	}
	if err = o.wideRight(b, bt); err != nil {
		return err
	}
	for b.n != 0 {
		c, err := o.wideCmp(a, b)
		if err != nil {
			return err
		}
		if c > 0 {
			a, b = b, a
		}
		if err := o.wideDifference(b, b, a); err != nil {
			return err
		}
		if b.n != 0 {
			z, err := o.wideTrailing(b)
			if err != nil {
				return err
			}
			if err = o.wideRight(b, z); err != nil {
				return err
			}
		}
	}
	if err := o.wideLeft(g, a, common); err != nil {
		return err
	}
	if g.n == 1 && g.w[0] == 1 {
		return nil
	}
	if err := o.wideDivide(q, rem, &r.n, g, shifted); err != nil {
		return err
	}
	if rem.n != 0 {
		return ErrInvalid
	}
	if err := o.wideCopy(saved, q); err != nil {
		return err
	}
	if err := o.wideDivide(q, rem, &r.d, g, shifted); err != nil {
		return err
	}
	if rem.n != 0 {
		return ErrInvalid
	}
	if err := o.wideCopy(&r.n, saved); err != nil {
		return err
	}
	if err := o.wideCopy(&r.d, q); err != nil {
		return err
	}
	return o.check()
}
