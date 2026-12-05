// Package rotcover holds the internal construction of rotational covers.
package rotcover

import "github.com/lestrrat-3d/sketch/internal/coverarith"

// Interval is a closed interval whose endpoints belong to one workspace.
type Interval struct {
	Lower, Upper coverarith.Value
}

// SineCosine encloses the sine and cosine of an exact rational angle in [-8, 8].
// Each returned interval is at most width wide. A Lagrange remainder bounds
// the omitted terms. All output and intermediate records belong to w. The
// caller must budget its own stack and any interval storage separately.
//
// On error, SineCosine discards every record it created and returns zero values.
func SineCosine(w *coverarith.Workspace, angle, width coverarith.Value) (Interval, Interval, error) {
	if w == nil {
		return Interval{}, Interval{}, coverarith.ErrInvalid
	}
	mark := w.Mark()
	s, c, err := sineCosine(w, angle, width)
	if err != nil {
		_ = w.Rewind(mark)
		return Interval{}, Interval{}, err
	}
	return s, c, nil
}

func sineCosine(w *coverarith.Workspace, angle, width coverarith.Value) (Interval, Interval, error) {
	zero, err := w.Int(0)
	if err != nil {
		return Interval{}, Interval{}, err
	}
	one, err := w.Int(1)
	if err != nil {
		return Interval{}, Interval{}, err
	}
	eight, err := w.Int(8)
	if err != nil {
		return Interval{}, Interval{}, err
	}
	negativeEight, err := w.Int(-8)
	if err != nil {
		return Interval{}, Interval{}, err
	}
	if k, e := w.Compare(width, zero); e != nil {
		return Interval{}, Interval{}, e
	} else if k <= 0 {
		return Interval{}, Interval{}, coverarith.ErrInvalid
	}
	if k, e := w.Compare(angle, negativeEight); e != nil {
		return Interval{}, Interval{}, e
	} else if k < 0 {
		return Interval{}, Interval{}, coverarith.ErrInvalid
	}
	if k, e := w.Compare(angle, eight); e != nil {
		return Interval{}, Interval{}, e
	} else if k > 0 {
		return Interval{}, Interval{}, coverarith.ErrInvalid
	}
	negative, err := w.Compare(angle, zero)
	if err != nil {
		return Interval{}, Interval{}, err
	}
	absAngle := angle
	if negative < 0 {
		absAngle, err = w.Sub(zero, angle)
		if err != nil {
			return Interval{}, Interval{}, err
		}
	}
	// The power and factorial are positive; alternating signs are applied only
	// to the two partial sums. For |x| <= 8 the factorial eventually wins.
	power, factorial := one, one
	sine, cosine := zero, one
	var sineBounds, cosineBounds Interval
	sineReady, cosineReady := false, false
	for n := int64(1); n <= 256; n++ {
		power, err = w.Mul(power, absAngle)
		if err != nil {
			return Interval{}, Interval{}, err
		}
		factor, e := w.Int(n)
		if e != nil {
			return Interval{}, Interval{}, e
		}
		factorial, err = w.Mul(factorial, factor)
		if err != nil {
			return Interval{}, Interval{}, err
		}
		remainder, e := w.Quo(power, factorial)
		if e != nil {
			return Interval{}, Interval{}, e
		}
		twice, e := w.Add(remainder, remainder)
		if e != nil {
			return Interval{}, Interval{}, e
		}
		within, e := w.Compare(twice, width)
		if e != nil {
			return Interval{}, Interval{}, e
		}
		if n%2 == 0 && !sineReady && within <= 0 {
			sineBounds.Lower, err = w.Sub(sine, remainder)
			if err != nil {
				return Interval{}, Interval{}, err
			}
			sineBounds.Upper, err = w.Add(sine, remainder)
			if err != nil {
				return Interval{}, Interval{}, err
			}
			sineReady = true
		}
		if n%2 == 1 && !cosineReady && within <= 0 {
			cosineBounds.Lower, err = w.Sub(cosine, remainder)
			if err != nil {
				return Interval{}, Interval{}, err
			}
			cosineBounds.Upper, err = w.Add(cosine, remainder)
			if err != nil {
				return Interval{}, Interval{}, err
			}
			cosineReady = true
		}
		if sineReady && cosineReady {
			if negative < 0 {
				lo, e := w.Sub(zero, sineBounds.Upper)
				if e != nil {
					return Interval{}, Interval{}, e
				}
				hi, e := w.Sub(zero, sineBounds.Lower)
				if e != nil {
					return Interval{}, Interval{}, e
				}
				sineBounds = Interval{Lower: lo, Upper: hi}
			}
			// Compare checks the context before publication.
			if _, e := w.Compare(zero, zero); e != nil {
				return Interval{}, Interval{}, e
			}
			return sineBounds, cosineBounds, nil
		}
		if n%2 == 1 && !sineReady {
			if ((n-1)/2)%2 == 0 {
				sine, err = w.Add(sine, remainder)
			} else {
				sine, err = w.Sub(sine, remainder)
			}
		} else if n%2 == 0 && !cosineReady {
			if (n/2)%2 == 0 {
				cosine, err = w.Add(cosine, remainder)
			} else {
				cosine, err = w.Sub(cosine, remainder)
			}
		}
		if err != nil {
			return Interval{}, Interval{}, err
		}
	}
	return Interval{}, Interval{}, coverarith.ErrLimit
}
