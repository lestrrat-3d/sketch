package geom

import "math/big"

type integerHull struct {
	points [4][2]big.Int
	den    big.Int
}

// lift puts the coordinates over one positive denominator. The width limit
// bounds the extra arithmetic even when the input denominators are coprime.
func (h *integerHull) lift(source *exactFitHull) bool {
	const maxBits = 256
	h.den.SetInt64(1)
	var gcd, quotient big.Int
	for _, point := range source.points {
		for _, v := range point {
			d := v.Denom()
			if v.Num().BitLen() > maxBits || d.BitLen() > maxBits {
				return false
			}
			gcd.GCD(nil, nil, &h.den, d)
			quotient.Quo(d, &gcd)
			h.den.Mul(&h.den, &quotient)
			if h.den.BitLen() > maxBits {
				return false
			}
		}
	}
	for i, point := range source.points {
		for j, v := range point {
			quotient.Quo(&h.den, v.Denom())
			coord := &h.points[i][j]
			coord.Mul(&quotient, v.Num())
			if coord.BitLen() > maxBits {
				return false
			}
		}
	}
	return true
}

// integerHullNormalsApart visits the same point pairs as rationalHullNormalsApart.
// Each integer normal is the rational normal scaled by its hull's positive denominator.
func integerHullNormalsApart(a, b *integerHull) bool {
	var ax, ay, loA, hiA, loB, hiB big.Int
	for _, h := range [2]*integerHull{a, b} {
		for i := range h.points {
			for j := i + 1; j < len(h.points); j++ {
				ax.Sub(&h.points[i][1], &h.points[j][1])
				ay.Sub(&h.points[j][0], &h.points[i][0])
				if ax.Sign() == 0 && ay.Sign() == 0 {
					continue
				}
				a.project(&ax, &ay, &loA, &hiA)
				b.project(&ax, &ay, &loB, &hiB)
				// Put the projection intervals over the same positive denominator.
				loA.Mul(&loA, &b.den)
				hiA.Mul(&hiA, &b.den)
				loB.Mul(&loB, &a.den)
				hiB.Mul(&hiB, &a.den)
				if hiA.Cmp(&loB) < 0 || hiB.Cmp(&loA) < 0 {
					return true
				}
			}
		}
	}
	return false
}

func (h *integerHull) project(ax, ay, lo, hi *big.Int) {
	var x, y big.Int
	for i := range h.points {
		p := &h.points[i]
		x.Mul(ax, &p[0])
		y.Mul(ay, &p[1])
		x.Add(&x, &y)
		if i == 0 || x.Cmp(lo) < 0 {
			lo.Set(&x)
		}
		if i == 0 || x.Cmp(hi) > 0 {
			hi.Set(&x)
		}
	}
}
