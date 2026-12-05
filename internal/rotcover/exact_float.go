package rotcover

import (
	"errors"
	"math"
	"math/bits"

	"github.com/lestrrat-3d/sketch/internal/coverarith"
)

// ErrUnrepresentable means the rational is not exactly representable in binary64.
var ErrUnrepresentable = errors.New("rational is not exactly representable in binary64")

// ExactFloat converts v only when a finite binary64 round-trips exactly.
// Temporary limb buffers and arithmetic records are charged to w.
func ExactFloat(w *coverarith.Workspace, v coverarith.Value) (float64, error) {
	if w == nil {
		return 0, coverarith.ErrInvalid
	}
	// Two 1024-byte limb buffers plus space for the fixed scalar scratch.
	const scratchBytes = 4096
	if err := w.Reserve(scratchBytes); err != nil {
		return 0, err
	}
	defer func() { _ = w.Release(scratchBytes) }()
	mark := w.Mark()
	defer func() { _ = w.Rewind(mark) }()
	var numerator, denominator [128]uint64
	nn, dn, negative, err := w.Words(v, numerator[:], denominator[:])
	if err != nil {
		return 0, err
	}
	if nn == 0 {
		return 0, nil
	}
	denominatorBit := -1
	for i := 0; i < dn; i++ {
		if err := w.Charge(1); err != nil {
			return 0, err
		}
		word := denominator[i]
		if word == 0 {
			continue
		}
		if denominatorBit >= 0 || bits.OnesCount64(word) != 1 {
			return 0, ErrUnrepresentable
		}
		denominatorBit = i*64 + bits.TrailingZeros64(word)
	}
	if denominatorBit < 0 {
		return 0, coverarith.ErrInvalid
	}
	first := 0
	for first < nn && numerator[first] == 0 {
		if err := w.Charge(1); err != nil {
			return 0, err
		}
		first++
	}
	trailing := first*64 + bits.TrailingZeros64(numerator[first])
	length := (nn-1)*64 + bits.Len64(numerator[nn-1])
	if length-trailing > 53 {
		return 0, ErrUnrepresentable
	}
	shift := uint(trailing % 64)
	significand := numerator[first] >> shift
	if shift != 0 && first+1 < nn {
		significand |= numerator[first+1] << (64 - shift)
	}
	f := math.Ldexp(float64(significand), trailing-denominatorBit)
	if math.IsInf(f, 0) || f == 0 {
		return 0, ErrUnrepresentable
	}
	if negative {
		f = -f
	}
	roundTrip, err := w.Float(f)
	if err != nil {
		return 0, err
	}
	cmp, err := w.Compare(v, roundTrip)
	if err != nil {
		return 0, err
	}
	if cmp != 0 {
		return 0, ErrUnrepresentable
	}
	return f, nil
}
