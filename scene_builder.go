package sketch

import (
	"context"
	"errors"
)

var (
	// ErrInvalidSceneContext reports a nil context passed to bounded scene creation.
	ErrInvalidSceneContext = errors.New("sketch: nil scene construction context")
	// ErrSceneBuilderClosed reports use of a scene builder after construction ends.
	ErrSceneBuilderClosed = errors.New("sketch: scene builder is closed")
)

// SketchSceneBuilder creates points, lines, circles, and arcs for one sketch.
// Its methods are available only during [World.CreateSketchContext].
type SketchSceneBuilder struct {
	contextErr func() error
	budget     ProfileBudget
	sketch     *Sketch
	work       uint64
	records    uint64
	bytes      uint64
	err        error
	closed     bool
}

// CreateSketchContext constructs a sketch with bounded scene primitives and
// publishes it to the world only after build returns successfully. build may be
// nil to create an empty sketch. The context, budget, and plane MUST NOT be nil
// and plane MUST belong to this world. A refusal or cancellation returns no
// sketch and leaves the world unchanged.
func (w *World) CreateSketchContext(ctx context.Context, plane *Plane, budget ProfileBudget,
	build func(*SketchSceneBuilder) error) (*Sketch, error) {
	if w == nil || !w.owns(plane) {
		return nil, ErrForeignPlane
	}
	if ctx == nil {
		return nil, ErrInvalidSceneContext
	}
	if budget == nil {
		return nil, ErrProfileBudgetExceeded
	}
	builder := &SketchSceneBuilder{contextErr: ctx.Err, budget: budget}
	// The builder, sketch and origin are objects; the two variable slices each
	// reserve two slots for the origin.
	if err := builder.charge(1, 3+2*2, 1024); err != nil {
		return nil, err
	}
	s := newBoundedSketch(plane)
	s.world = w
	s.params = w.params
	builder.sketch = s
	if build != nil {
		if err := build(builder); err != nil {
			builder.close(err)
			return nil, err
		}
	}
	if builder.err != nil {
		builder.close(builder.err)
		return nil, builder.err
	}
	if err := builder.contextErr(); err != nil {
		builder.close(err)
		return nil, err
	}
	if err := builder.charge(1, 1, 16); err != nil {
		builder.close(err)
		return nil, err
	}
	if err := reserveBuilderWorldSlice(builder, w); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		builder.close(err)
		return nil, err
	}
	if !w.owns(plane) {
		builder.close(ErrForeignPlane)
		return nil, ErrForeignPlane
	}
	w.sketches = append(w.sketches, s)
	builder.close(nil)
	return s, nil
}

func (b *SketchSceneBuilder) charge(work, records, bytes uint64) error {
	if b.err != nil {
		return b.err
	}
	if b.closed {
		return ErrSceneBuilderClosed
	}
	if err := b.contextErr(); err != nil {
		b.close(err)
		return err
	}
	if work > maxBoundedSketchWork-b.work || records > maxBoundedSketchRecords-b.records ||
		bytes > maxBoundedSketchBytes-b.bytes {
		b.close(ErrProfileBudgetExceeded)
		return ErrProfileBudgetExceeded
	}
	if err := b.budget.Charge(work, records, bytes); err != nil {
		b.close(err)
		return err
	}
	// A budget callback can re-enter the builder and spend its remaining budget.
	if b.err != nil {
		return b.err
	}
	if b.closed {
		return ErrSceneBuilderClosed
	}
	if work > maxBoundedSketchWork-b.work || records > maxBoundedSketchRecords-b.records ||
		bytes > maxBoundedSketchBytes-b.bytes {
		b.close(ErrProfileBudgetExceeded)
		return ErrProfileBudgetExceeded
	}
	if err := b.contextErr(); err != nil {
		b.close(err)
		return err
	}
	b.work += work
	b.records += records
	b.bytes += bytes
	return nil
}

func (b *SketchSceneBuilder) close(err error) {
	if b.err == nil {
		b.err = err
	}
	b.closed = true
}

func (b *SketchSceneBuilder) usable() error {
	if b.err != nil {
		return b.err
	}
	if b.closed {
		return ErrSceneBuilderClosed
	}
	return nil
}

// builderCapacity reserves complete replacement slices before allocating them.
func builderCapacity(length, capacity, extra int) int {
	if extra <= capacity-length {
		return capacity
	}
	if length > maxBoundedSketchRecords-extra {
		return -1
	}
	need := length + extra
	return max(need, min(maxBoundedSketchRecords, max(1, 2*capacity)))
}

func builderGrow[T any](src []T, capacity int) []T {
	if capacity == cap(src) {
		return src
	}
	dst := make([]T, len(src), capacity)
	copy(dst, src)
	return dst
}

// reserveBuilderSlices reserves all replacements together. If the callback
// changes a slice, it recalculates before allocating any replacement.
func (b *SketchSceneBuilder) reserveBuilderSlices(vars, points, ents, cons int) error {
	s := b.sketch
	for {
		vl, vc, fl, fc := len(s.vars), cap(s.vars), len(s.fixed), cap(s.fixed)
		pl, pc, el, ec := len(s.points), cap(s.points), len(s.ents), cap(s.ents)
		cl, cc := len(s.cons), cap(s.cons)
		nv, nf := builderCapacity(vl, vc, vars), builderCapacity(fl, fc, vars)
		np, ne, nc := builderCapacity(pl, pc, points), builderCapacity(el, ec, ents), builderCapacity(cl, cc, cons)
		if nv < 0 || nf < 0 || np < 0 || ne < 0 || nc < 0 {
			b.close(ErrProfileBudgetExceeded)
			return ErrProfileBudgetExceeded
		}
		records := 0
		if nv != vc {
			records += nv
		}
		if nf != fc {
			records += nf
		}
		if np != pc {
			records += np
		}
		if ne != ec {
			records += ne
		}
		if nc != cc {
			records += nc
		}
		if records == 0 {
			return b.usable()
		}
		if err := b.charge(uint64(records), uint64(records), uint64(records)*256); err != nil {
			return err
		}
		if vl != len(s.vars) || vc != cap(s.vars) || fl != len(s.fixed) || fc != cap(s.fixed) ||
			pl != len(s.points) || pc != cap(s.points) || el != len(s.ents) || ec != cap(s.ents) ||
			cl != len(s.cons) || cc != cap(s.cons) {
			continue
		}
		s.vars, s.fixed = builderGrow(s.vars, nv), builderGrow(s.fixed, nf)
		s.points, s.ents, s.cons = builderGrow(s.points, np), builderGrow(s.ents, ne), builderGrow(s.cons, nc)
		return nil
	}
}

func reserveBuilderWorldSlice(b *SketchSceneBuilder, w *World) error {
	for {
		length, capacity := len(w.sketches), cap(w.sketches)
		next := builderCapacity(length, capacity, 1)
		if next < 0 {
			b.close(ErrProfileBudgetExceeded)
			return ErrProfileBudgetExceeded
		}
		if next == capacity {
			return b.usable()
		}
		if err := b.charge(uint64(next), uint64(next), uint64(next)*256); err != nil {
			return err
		}
		if length != len(w.sketches) || capacity != cap(w.sketches) {
			continue
		}
		w.sketches = builderGrow(w.sketches, next)
		return nil
	}
}

// CreatePoint adds a point to the pending sketch after charging its solver and
// point storage.
func (b *SketchSceneBuilder) CreatePoint(x, y float64) (*Point, error) {
	if err := b.usable(); err != nil {
		return nil, err
	}
	if err := b.charge(1, 5, 256); err != nil {
		return nil, err
	}
	if err := b.reserveBuilderSlices(2, 1, 0, 0); err != nil {
		return nil, err
	}
	return b.sketch.CreatePoint(x, y), nil
}

// CreateLine adds a line whose endpoints belong to the pending sketch.
func (b *SketchSceneBuilder) CreateLine(start, end *Point) (*Line, error) {
	if err := b.usable(); err != nil {
		return nil, err
	}
	if !b.sketch.owns(start) || !b.sketch.owns(end) {
		return nil, ErrForeignPoint
	}
	if err := b.charge(1, 2, 512); err != nil {
		return nil, err
	}
	if err := b.reserveBuilderSlices(0, 0, 1, 0); err != nil {
		return nil, err
	}
	if !b.sketch.owns(start) || !b.sketch.owns(end) {
		return nil, ErrForeignPoint
	}
	return b.sketch.CreateLine(start, end), nil
}

// CreateCircle adds a circle whose center belongs to the pending sketch.
func (b *SketchSceneBuilder) CreateCircle(center *Point, radius float64) (*Circle, error) {
	if err := b.usable(); err != nil {
		return nil, err
	}
	if !b.sketch.owns(center) {
		return nil, ErrForeignPoint
	}
	if err := b.charge(1, 4, 640); err != nil {
		return nil, err
	}
	if err := b.reserveBuilderSlices(1, 0, 1, 0); err != nil {
		return nil, err
	}
	if !b.sketch.owns(center) {
		return nil, ErrForeignPoint
	}
	return b.sketch.CreateCircle(center, radius), nil
}

// CreateArc adds an arc whose defining points belong to the pending sketch,
// together with its internal radius constraint.
func (b *SketchSceneBuilder) CreateArc(center, start, end *Point) (*Arc, error) {
	if err := b.usable(); err != nil {
		return nil, err
	}
	if !b.sketch.owns(center) || !b.sketch.owns(start) || !b.sketch.owns(end) {
		return nil, ErrForeignPoint
	}
	if err := b.charge(1, 3, 768); err != nil {
		return nil, err
	}
	if err := b.reserveBuilderSlices(0, 0, 1, 1); err != nil {
		return nil, err
	}
	if !b.sketch.owns(center) || !b.sketch.owns(start) || !b.sketch.owns(end) {
		return nil, ErrForeignPoint
	}
	return b.sketch.CreateArc(center, start, end), nil
}
