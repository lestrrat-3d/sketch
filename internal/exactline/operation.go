// Package exactline contains the private rational line-scene implementation.
package exactline

import (
	"context"
	"errors"
	"sync/atomic"
)

var (
	ErrInvalid             = errors.New("exactline: invalid input")
	ErrLimit               = errors.New("exactline: operation limit exceeded")
	ErrBusy                = errors.New("exactline: operation is busy")
	ErrClosed              = errors.New("exactline: handle is closed")
	ErrOutstanding         = errors.New("exactline: outstanding handles")
	ErrForeign             = errors.New("exactline: foreign handle")
	ErrShortBuffer         = errors.New("exactline: short output buffer")
	ErrUnsupportedTopology = errors.New("exactline: unsupported topology")
)

const (
	maxWork          = uint64(1) << 34
	maxRecords       = uint64(1) << 24
	maxBytes         = uint64(1) << 29
	operationBytes   = uint64(128)
	reservationBytes = uint64(32)
)

// Limits bounds cumulative work and records and simultaneous logical bytes.
// Byte reservations do not bound the Go heap or process memory.
type Limits struct {
	Work, Records, Bytes uint64
}

// Usage reports cumulative work and records and current and peak logical bytes.
type Usage struct {
	Work, Records, Bytes, PeakBytes uint64
}

// Operation owns one context and one accounting state. Do not copy it. Entry is
// serialized by the operation, including when a context method reenters it.
//
//nolint:containedctx // The operation and its context have the same lifetime.
type Operation struct {
	ctx         context.Context
	busy        atomic.Bool
	limits      Limits
	usage       Usage
	failed      error
	closed      bool
	outstanding uint64
}

// NewOperation creates a single-use operation with positive caller limits.
func NewOperation(ctx context.Context, limits Limits) (*Operation, error) {
	if ctx == nil || limits.Work == 0 || limits.Records == 0 || limits.Bytes == 0 {
		return nil, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	limits.Work = min(limits.Work, maxWork)
	limits.Records = min(limits.Records, maxRecords)
	limits.Bytes = min(limits.Bytes, maxBytes)
	if limits.Bytes < operationBytes {
		return nil, ErrLimit
	}
	return &Operation{ctx: ctx, limits: limits, usage: Usage{Bytes: operationBytes, PeakBytes: operationBytes}}, nil
}

// enter serializes public entry. Cleanup uses work=false so it remains possible
// after cancellation and exhaustion.
func (o *Operation) enter(work bool) error {
	if o == nil {
		return ErrInvalid
	}
	if !o.busy.CompareAndSwap(false, true) {
		return ErrBusy
	}
	if o.closed {
		o.busy.Store(false)
		return ErrClosed
	}
	if work {
		if err := o.check(); err != nil {
			o.busy.Store(false)
			return err
		}
	}
	return nil
}

func (o *Operation) leave() { o.busy.Store(false) }

func (o *Operation) limit() error {
	o.failed = ErrLimit
	return ErrLimit
}

func (o *Operation) check() error {
	if o.failed != nil {
		return o.failed
	}
	if err := o.ctx.Err(); err != nil {
		o.failed = err
		return err
	}
	return nil
}

func (o *Operation) charge(work, records uint64) error {
	if err := o.check(); err != nil {
		return err
	}
	if work > o.limits.Work-o.usage.Work || records > o.limits.Records-o.usage.Records {
		return o.limit()
	}
	o.usage.Work += work
	o.usage.Records += records
	return nil
}

func (o *Operation) reserve(bytes uint64) error {
	if err := o.check(); err != nil {
		return err
	}
	if bytes > o.limits.Bytes-o.usage.Bytes {
		return o.limit()
	}
	o.usage.Bytes += bytes
	o.usage.PeakBytes = max(o.usage.PeakBytes, o.usage.Bytes)
	return nil
}

// Charge accounts for work and records before they are used.
func (o *Operation) Charge(work, records uint64) error {
	if err := o.enter(true); err != nil {
		return err
	}
	defer o.leave()
	return o.charge(work, records)
}

// Reservation holds logical bytes until closed. Do not copy it.
type Reservation struct {
	owner  *Operation
	bytes  uint64
	closed bool
}

// Reserve acquires logical bytes for a caller-owned allocation.
func (o *Operation) Reserve(bytes uint64) (*Reservation, error) {
	if err := o.enter(true); err != nil {
		return nil, err
	}
	defer o.leave()
	if bytes > maxBytes-reservationBytes {
		return nil, o.limit()
	}
	if err := o.reserve(bytes + reservationBytes); err != nil {
		return nil, err
	}
	o.outstanding++
	return &Reservation{owner: o, bytes: bytes + reservationBytes}, nil
}

// Close releases a reservation even after operation failure. Nil and repeated
// closes succeed. A concurrent operation returns ErrBusy without releasing it.
func (r *Reservation) Close() error {
	if r == nil {
		return nil
	}
	o := r.owner
	if o == nil {
		return ErrInvalid
	}
	if err := o.enter(false); err != nil {
		if errors.Is(err, ErrClosed) && r.closed {
			return nil
		}
		return err
	}
	defer o.leave()
	if !r.closed {
		o.usage.Bytes -= r.bytes
		o.outstanding--
		r.closed = true
	}
	return nil
}

// Usage returns the current accounting, including after an operation failure.
func (o *Operation) Usage() (Usage, error) {
	if err := o.enter(false); err != nil {
		return Usage{}, err
	}
	defer o.leave()
	return o.usage, nil
}

// Close closes an operation after all its reservations and objects are closed.
// Nil and repeated closes succeed.
func (o *Operation) Close() error {
	if o == nil {
		return nil
	}
	if !o.busy.CompareAndSwap(false, true) {
		return ErrBusy
	}
	defer o.leave()
	if o.closed {
		return nil
	}
	if o.outstanding != 0 {
		return ErrOutstanding
	}
	o.usage.Bytes -= operationBytes
	o.closed = true
	return nil
}
