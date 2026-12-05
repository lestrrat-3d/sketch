// Package coverarith provides bounded exact arithmetic for geometric proofs.
// A workspace belongs to one invocation and must not be used concurrently.
package coverarith

import (
	"context"
	"errors"
	"unsafe"
)

const (
	// MaxBytes bounds accounted workspace, record and caller reservation sizes.
	// It is not a hard bound on heap or process memory, which includes Go runtime
	// and allocator overhead and any caller allocations outside reservations.
	MaxBytes = 64 << 20
	// MaxOperations is the maximum number of charged limb operations.
	MaxOperations = 50_000_000
	// MaxBits is the maximum width of an integer, including intermediates.
	MaxBits = 8192
	limbs   = MaxBits / 64
)

var (
	ErrLimit   = errors.New("cover arithmetic limit exceeded")
	ErrInvalid = errors.New("invalid cover arithmetic argument")
)

type integer struct {
	d [limbs]uint64
	n int
}

type rational struct {
	n, d     integer
	negative bool
	serial   uint64
}

// Value identifies an immutable rational in the workspace that produced it.
type Value struct {
	owner  *Workspace
	index  int
	serial uint64
}

// Workspace owns a fixed-capacity record pool and all arithmetic scratch.
// Callers must also reserve their own temporary storage through Reserve.
//
//nolint:containedctx // Each workspace belongs to exactly one invocation.
type Workspace struct {
	ctx                         context.Context
	values                      []rational
	scratch                     [20]integer
	used                        int
	serial                      uint64
	bytes, limitBytes           uint64
	operations, limitOperations uint64
	untilCheck                  uint64
}

// New reserves the complete record pool before allocating it. Limits may be
// lowered for callers and tests, but cannot exceed the published maxima.
func New(ctx context.Context, records int, byteLimit, operationLimit uint64) (*Workspace, error) {
	if ctx == nil || records < 0 || byteLimit > MaxBytes || operationLimit > MaxOperations {
		return nil, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	base := uint64(unsafe.Sizeof(Workspace{}))
	size := uint64(unsafe.Sizeof(rational{}))
	if uint64(records) > (byteLimit-baseSafe(base, byteLimit))/size || base > byteLimit {
		return nil, ErrLimit
	}
	w := &Workspace{ctx: ctx, limitBytes: byteLimit, limitOperations: operationLimit,
		bytes: base + uint64(records)*size}
	w.values = make([]rational, records)
	return w, nil
}

func baseSafe(base, limit uint64) uint64 {
	if base > limit {
		return limit
	}
	return base
}

// Reserve accounts for caller-owned proof storage before it is allocated.
func (w *Workspace) Reserve(n uint64) error {
	if err := w.check(); err != nil {
		return err
	}
	if n > w.limitBytes-w.bytes {
		return ErrLimit
	}
	w.bytes += n
	return nil
}

// Release returns an earlier caller reservation to this workspace.
func (w *Workspace) Release(n uint64) error {
	base := uint64(unsafe.Sizeof(Workspace{})) + uint64(len(w.values))*uint64(unsafe.Sizeof(rational{}))
	if n > w.bytes-base {
		return ErrInvalid
	}
	w.bytes -= n
	return nil
}

// Usage reports accounted bytes and charged limb operations. Accounted bytes
// exclude allocator overhead and caller allocations outside reservations.
func (w *Workspace) Usage() (uint64, uint64) { return w.bytes, w.operations }

// Mark returns a point to which records may later be rewound.
func (w *Workspace) Mark() int { return w.used }

// Rewind discards records created since mark. Discarded handles become invalid.
func (w *Workspace) Rewind(mark int) error {
	if mark < 0 || mark > w.used {
		return ErrInvalid
	}
	w.used = mark
	return nil
}

func (w *Workspace) check() error { return w.ctx.Err() }

// Charge reserves work before it starts. A caller doing more than 256 units
// must call Charge between chunks, so cancellation remains observable.
func (w *Workspace) Charge(n uint64) error {
	if n > 256 {
		return ErrInvalid
	}
	if n > w.limitOperations-w.operations {
		return ErrLimit
	}
	if w.untilCheck < n || w.untilCheck == 0 {
		if err := w.check(); err != nil {
			return err
		}
		w.untilCheck = 256
	}
	w.operations += n
	w.untilCheck -= n
	return nil
}

func (w *Workspace) valid(v Value) bool {
	return v.owner == w && v.index >= 0 && v.index < w.used && w.values[v.index].serial == v.serial
}

func (w *Workspace) publish(n, d *integer, negative bool) (Value, error) {
	if err := w.check(); err != nil {
		return Value{}, err
	}
	if w.used == len(w.values) || w.serial == ^uint64(0) {
		return Value{}, ErrLimit
	}
	if err := w.Charge(uint64(n.n + d.n)); err != nil {
		return Value{}, err
	}
	w.serial++
	p := &w.values[w.used]
	copy(p.n.d[:n.n], n.d[:n.n])
	copy(p.d.d[:d.n], d.d[:d.n])
	p.n.n, p.d.n = n.n, d.n
	p.negative, p.serial = negative && n.n != 0, w.serial
	v := Value{owner: w, index: w.used, serial: w.serial}
	w.used++
	if err := w.check(); err != nil {
		w.used--
		return Value{}, err
	}
	return v, nil
}
