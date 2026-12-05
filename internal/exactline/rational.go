package exactline

import (
	"encoding/binary"
	"math/bits"
)

const inputBits = 4096
const inputWords = inputBits / 32

// Rational is a signed fraction of unsigned big-endian magnitudes.
type Rational struct {
	Negative    bool
	Numerator   []byte
	Denominator []byte
}

type natural struct {
	w [inputWords]uint32
	n int
}

func (o *Operation) readNatural(b []byte) (natural, error) {
	var x natural
	for len(b) > 0 {
		if x.n%64 == 0 {
			if err := o.charge(uint64(min(64, (len(b)+3)/4)), 0); err != nil {
				return natural{}, err
			}
		}
		start := max(0, len(b)-4)
		var word [4]byte
		copy(word[4-(len(b)-start):], b[start:])
		x.w[x.n] = binary.BigEndian.Uint32(word[:])
		x.n++
		b = b[:start]
	}
	x.trim()
	return x, nil
}

func (x *natural) trim() {
	for x.n > 0 && x.w[x.n-1] == 0 {
		x.n--
	}
}

func (x *natural) bitLen() int {
	if x.n == 0 {
		return 0
	}
	return (x.n-1)*32 + bits.Len32(x.w[x.n-1])
}

func (x *natural) trailing() int {
	for i := 0; i < x.n; i++ {
		if x.w[i] != 0 {
			return i*32 + bits.TrailingZeros32(x.w[i])
		}
	}
	return 0
}

func (o *Operation) compare(a, b *natural) (int, error) {
	if err := o.charge(uint64(max(a.n, b.n)+1), 0); err != nil {
		return 0, err
	}
	if a.n != b.n {
		if a.n < b.n {
			return -1, nil
		}
		return 1, nil
	}
	for i := a.n - 1; i >= 0; i-- {
		if a.w[i] < b.w[i] {
			return -1, nil
		}
		if a.w[i] > b.w[i] {
			return 1, nil
		}
	}
	return 0, nil
}

func (o *Operation) shiftRight(x *natural, k int) error {
	if err := o.charge(uint64(x.n+1), 0); err != nil {
		return err
	}
	words, shift := k/32, uint(k%32)
	if words >= x.n {
		*x = natural{}
		return nil
	}
	for i := 0; i < x.n-words; i++ {
		v := x.w[i+words] >> shift
		if shift != 0 && i+words+1 < x.n {
			v |= x.w[i+words+1] << (32 - shift)
		}
		x.w[i] = v
	}
	x.n -= words
	x.trim()
	return nil
}

func (o *Operation) subtract(a, b *natural) error {
	if err := o.charge(uint64(a.n+1), 0); err != nil {
		return err
	}
	var borrow uint32
	for i := 0; i < a.n; i++ {
		var v uint32
		if i < b.n {
			v = b.w[i]
		}
		a.w[i], borrow = bits.Sub32(a.w[i], v, borrow)
	}
	a.trim()
	return nil
}

// gcd uses binary GCD. Its limb loops are limited to 128 words and charge
// before each loop; the input cap bounds each individual operation.
func (o *Operation) gcd(a, b natural) (natural, error) {
	if err := o.charge(256, 0); err != nil {
		return natural{}, err
	}
	if a.n == 0 {
		return b, nil
	}
	common := min(a.trailing(), b.trailing())
	if err := o.shiftRight(&a, a.trailing()); err != nil {
		return natural{}, err
	}
	if err := o.shiftRight(&b, b.trailing()); err != nil {
		return natural{}, err
	}
	for b.n != 0 {
		c, err := o.compare(&a, &b)
		if err != nil {
			return natural{}, err
		}
		if c > 0 {
			if err := o.charge(256, 0); err != nil {
				return natural{}, err
			}
			a, b = b, a
		}
		if err := o.subtract(&b, &a); err != nil {
			return natural{}, err
		}
		if b.n != 0 {
			if err := o.shiftRight(&b, b.trailing()); err != nil {
				return natural{}, err
			}
		}
	}
	if common == 0 {
		return a, nil
	}
	var out natural
	words, shift := common/32, uint(common%32)
	if err := o.charge(uint64(a.n+1), 0); err != nil {
		return natural{}, err
	}
	for i := 0; i < a.n; i++ {
		j := i + words
		out.w[j] |= a.w[i] << shift
		if shift != 0 && j+1 < inputWords {
			out.w[j+1] |= a.w[i] >> (32 - shift)
		}
	}
	out.n = min(inputWords, a.n+words+1)
	out.trim()
	return out, nil
}

// divideExact performs binary long division after gcd has proved divisibility.
func (o *Operation) divideExact(a, d natural) (natural, error) {
	if err := o.charge(256, 0); err != nil {
		return natural{}, err
	}
	var q, rem natural
	for bit := a.bitLen() - 1; bit >= 0; bit-- {
		if err := o.charge(uint64(rem.n+2), 0); err != nil {
			return natural{}, err
		}
		var carry uint32 = (a.w[bit/32] >> uint(bit%32)) & 1
		for i := 0; i < rem.n; i++ {
			next := rem.w[i] >> 31
			rem.w[i] = rem.w[i]<<1 | carry
			carry = next
		}
		if carry != 0 {
			if rem.n == inputWords {
				return natural{}, o.limit()
			}
			rem.w[rem.n] = carry
			rem.n++
		} else if rem.n == 0 && (a.w[bit/32]>>uint(bit%32))&1 != 0 {
			rem.w[0], rem.n = 1, 1
		}
		c, err := o.compare(&rem, &d)
		if err != nil {
			return natural{}, err
		}
		if c >= 0 {
			if err := o.subtract(&rem, &d); err != nil {
				return natural{}, err
			}
			q.w[bit/32] |= uint32(1) << uint(bit%32)
		}
	}
	if rem.n != 0 {
		return natural{}, ErrInvalid
	}
	q.n = inputWords
	q.trim()
	return q, nil
}

func (o *Operation) bytes(x *natural) ([]byte, error) {
	n := (x.bitLen() + 7) / 8
	out := make([]byte, n)
	for at := 0; at < n; {
		chunk := min(256, n-at)
		if err := o.charge(uint64(chunk), 0); err != nil {
			return nil, err
		}
		for i := at; i < at+chunk; i++ {
			out[n-1-i] = byte(x.w[i/4] >> uint((i%4)*8))
		}
		at += chunk
	}
	return out, nil
}

func (o *Operation) canonical(r Rational) (Rational, error) {
	if len(r.Numerator) > inputBits/8 || len(r.Denominator) > inputBits/8 ||
		len(r.Denominator) == 0 || r.Denominator[0] == 0 ||
		(len(r.Numerator) != 0 && r.Numerator[0] == 0) ||
		(len(r.Numerator) == 0 && (r.Negative || len(r.Denominator) != 1 || r.Denominator[0] != 1)) {
		return Rational{}, ErrInvalid
	}
	n, err := o.readNatural(r.Numerator)
	if err != nil {
		return Rational{}, err
	}
	d, err := o.readNatural(r.Denominator)
	if err != nil {
		return Rational{}, err
	}
	g, err := o.gcd(n, d)
	if err != nil {
		return Rational{}, err
	}
	if g.n != 1 || g.w[0] != 1 {
		n, err = o.divideExact(n, g)
		if err != nil {
			return Rational{}, err
		}
		d, err = o.divideExact(d, g)
		if err != nil {
			return Rational{}, err
		}
	}
	nb, err := o.bytes(&n)
	if err != nil {
		return Rational{}, err
	}
	db, err := o.bytes(&d)
	if err != nil {
		return Rational{}, err
	}
	return Rational{Negative: r.Negative, Numerator: nb, Denominator: db}, nil
}
