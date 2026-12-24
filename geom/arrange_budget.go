package geom

import (
	"errors"
	"math"
)

// ErrUnsupportedLineScene reports that a bounded line arrangement cannot
// account for the supplied scene. It never denotes an exhausted work budget.
var ErrUnsupportedLineScene = unsupportedLineSceneError{}

// ErrArrangementLimit reports that a bounded arrangement exceeded its finite
// work, record, or memory allowance.
var ErrArrangementLimit = errors.New("geom: bounded arrangement limit exceeded")

type unsupportedLineSceneError struct{}

func (unsupportedLineSceneError) Error() string { return "unsupported bounded line scene" }

type arrangeBudget struct {
	contextErr                        func() error
	charge                            func(uint64) error
	resources                         func(uint64, uint64) error
	limitErr                          error
	spent                             uint64
	records                           uint64
	bytes                             uint64
	workLimit, recordLimit, byteLimit uint64
	snapshotClass                     bool
	// customLimits marks limits stated by WithBoundedLimits, where a zero
	// limit allows nothing rather than selecting the default.
	customLimits bool
	// batched is set by WithBatchedCharges. It is never set with snapshotClass,
	// whose entry point takes no options.
	batched bool
}

const maxArrangementWork = 1 << 22
const maxArrangementRecords = 1 << 16
const maxArrangementBytes = 1 << 26

// snapshotOnly selects the stricter accounting without changing the legacy
// bounded entry point's resource charges.
func (b *arrangeBudget) snapshotOnly() *arrangeBudget {
	if b != nil && b.snapshotClass {
		return b
	}
	return nil
}

func (b *arrangeBudget) limits() (uint64, uint64, uint64) {
	if b.workLimit == 0 && !b.customLimits {
		return maxArrangementWork, maxArrangementRecords, maxArrangementBytes
	}
	return b.workLimit, b.recordLimit, b.byteLimit
}

type arrangeAbort struct{ err error }

// statedLimits reports whether the call runs under limits stated by
// WithBoundedLimits.
func (b *arrangeBudget) statedLimits() bool { return b != nil && b.customLimits }

func (b *arrangeBudget) step(n uint64) {
	if b == nil {
		return
	}
	b.stepBounded(n)
}

func (b *arrangeBudget) stepBounded(n uint64) {
	if err := b.contextErr(); err != nil {
		panic(arrangeAbort{err})
	}
	if n == 0 {
		return
	}
	if n > 256 {
		panic(arrangeAbort{ErrUnsupportedLineScene})
	}
	b.spend(n)
}

// spend checks n units of work against the limit, charges them in one call and adds
// them to the total.
func (b *arrangeBudget) spend(n uint64) {
	workLimit, _, _ := b.limits()
	if n > workLimit-b.spent {
		if b.limitErr != nil {
			panic(arrangeAbort{b.limitErr})
		}
		panic(arrangeAbort{ErrUnsupportedLineScene})
	}
	if err := b.charge(n); err != nil {
		panic(arrangeAbort{err})
	}
	b.spent += n
}

func (b *arrangeBudget) preflight(n int) int {
	if b != nil {
		_, records, _ := b.limits()
		if n < 0 || uint64(n) > records {
			panic(arrangeAbort{b.limitError()})
		}
		if b.snapshotClass {
			b.reserveRecords(uint64(n))
		}
		b.reserveBytes(uint64(n) * 256)
		b.reserve(uint64(n))
	}
	return n
}

func (b *arrangeBudget) limitError() error {
	if b.limitErr != nil {
		return b.limitErr
	}
	return ErrUnsupportedLineScene
}

func (b *arrangeBudget) reserveRecords(n uint64) {
	if b == nil || n == 0 {
		return
	}
	_, records, _ := b.limits()
	if n > records-b.records {
		panic(arrangeAbort{b.limitError()})
	}
	if b.resources != nil {
		if err := b.resources(n, 0); err != nil {
			panic(arrangeAbort{err})
		}
	}
	b.records += n
}

func (b *arrangeBudget) reserveBytes(n uint64) {
	if b == nil || n == 0 {
		return
	}
	_, _, bytes := b.limits()
	if n > bytes-b.bytes {
		panic(arrangeAbort{b.limitError()})
	}
	if b.resources != nil {
		if err := b.resources(0, n); err != nil {
			panic(arrangeAbort{err})
		}
	}
	b.bytes += n
}

// reserve charges n units of work ahead of the work itself: in one charge under
// WithBatchedCharges, otherwise in charges of at most 256 units.
func (b *arrangeBudget) reserve(n uint64) {
	if b == nil {
		return
	}
	if b.batched && n > 0 {
		b.step(0) // cancellation
		b.spend(n)
		return
	}
	for n > 0 {
		part := min(n, 256)
		b.step(part)
		n -= part
	}
}

// reservePairs charges the records and bytes of n listed candidate pairs. The
// work of listing them is charged separately.
func (b *arrangeBudget) reservePairs(n uint64) {
	b.reserveRecords(n)
	b.reserveBytes(n * 256)
}

// reserveSort charges a conservative bound before a comparator that cannot
// return an error. The size guards keep n*n inside uint64, including under a
// record limit stated by the caller.
func (b *arrangeBudget) reserveSort(n int) {
	if b == nil || n < 2 {
		return
	}
	_, records, _ := b.limits()
	if uint64(n) > records || uint64(n) > math.MaxUint32 {
		panic(arrangeAbort{ErrUnsupportedLineScene})
	}
	if b.snapshotClass {
		b.reserveRecords(2)
		b.reserveBytes(uint64(n) * 64)
	}
	b.reserve(uint64(n) * uint64(n))
}

// chargedBatch is the most entries a loop of fixed-cost entries charges at once
// under WithBatchedCharges. Such a loop charges each batch before it reads it, polls
// for cancellation once a batch, and adds up to a charge for each entry.
const chargedBatch = 256

// batches reports whether loops of fixed-cost entries may charge in batches. A call
// without a budget charges nothing, so it always may.
func (b *arrangeBudget) batches() bool { return b == nil || b.batched }

// scanBatch is the number of entries such a loop charges at once.
func (b *arrangeBudget) scanBatch() int {
	if b.batches() {
		return chargedBatch
	}
	return 1
}

// stepEach charges one unit for each of n entries that one test of their common box
// rules out together. The charges are the ones that testing each entry would make.
func (b *arrangeBudget) stepEach(n int) {
	if b == nil {
		return
	}
	for size := b.scanBatch(); n > 0; n -= size {
		b.stepBounded(uint64(min(n, size)))
	}
}

// stepKept charges n entries of a batch that a filter keeps in the list it reads.
// The totals are those of one chargedAppend for each entry.
func (b *arrangeBudget) stepKept(n int) {
	if b == nil || n == 0 {
		return
	}
	b.reserveRecords(uint64(n))
	b.stepBounded(uint64(n))
}

func firstBudget(budgets []*arrangeBudget) *arrangeBudget {
	if len(budgets) == 0 {
		return nil
	}
	return budgets[0]
}

func cloneArrangementSlice[T any](src []T) []T {
	if src == nil {
		return nil
	}
	dst := make([]T, len(src))
	copy(dst, src)
	return dst
}

func chargedAppend[T any](b *arrangeBudget, dst []T, values ...T) []T {
	if b == nil {
		return append(dst, values...)
	}
	return chargedAppendBounded(b, dst, values)
}

func chargedAppendBounded[T any](b *arrangeBudget, dst, values []T) []T {
	if b.snapshotClass {
		return appendSnapshotRecords(b, dst, values)
	}
	_, records, _ := b.limits()
	if uint64(len(dst)) > records || uint64(len(values)) > records-uint64(len(dst)) {
		panic(arrangeAbort{b.limitError()})
	}
	for len(values) > 0 {
		n := min(len(values), 256)
		b.reserveRecords(uint64(n))
		newLen := len(dst) + n
		if newLen > cap(dst) {
			newCap := newLen
			if cap(dst) > 0 && newLen < cap(dst)*2 {
				newCap = cap(dst) * 2
			}
			b.reserveBytes(uint64(newCap) * 256)
		}
		b.step(uint64(n))
		dst = append(dst, values[:n]...)
		values = values[n:]
	}
	return dst
}

// appendSnapshotRecords charges each backing allocation once, including capacity
// reserved before the first element is appended.
func appendSnapshotRecords[T any](b *arrangeBudget, dst, values []T) []T {
	_, limit, _ := b.limits()
	if uint64(len(dst)) > limit || uint64(len(values)) > limit-uint64(len(dst)) {
		panic(arrangeAbort{b.limitError()})
	}
	for len(values) > 0 {
		n := min(len(values), 256)
		b.step(uint64(n))
		newLen := len(dst) + n
		if newLen > cap(dst) {
			newCap := newLen
			if cap(dst) > 0 && newLen < cap(dst)*2 {
				newCap = cap(dst) * 2
			}
			b.reserveRecords(uint64(newCap))
			b.reserveBytes(uint64(newCap) * 256)
			b.reserve(uint64(len(dst)))
			grown := make([]T, len(dst), newCap)
			copy(grown, dst)
			dst = grown
		}
		dst = append(dst, values[:n]...)
		values = values[n:]
	}
	return dst
}
