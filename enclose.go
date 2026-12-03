package sketch

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"slices"

	"github.com/lestrrat-3d/units"
	"github.com/lestrrat-go/option/v3"
)

// ErrUncertifiedConstraint is returned (wrapped, naming the constraint kind) by
// [Sketch.Enclose] when the sketch holds a constraint the certified path has
// no certified form for. One such constraint anywhere in the sketch refuses the
// whole sketch, driving or driven, whether or not it touches the loop.
var ErrUncertifiedConstraint = errors.New("sketch: constraint kind has no certified form")

// ErrNotCertified is returned (wrapped, naming the range and the failed test)
// by [Sketch.Enclose] when no enclosure could be proven: the Krawczyk test did
// not close, the Jacobian at a float solution was singular, an angle's
// direction condition failed over a box, a driven dimension could not be
// enclosed, or the piece budget ran out. It is also returned for a call that
// cannot be answered as asked (an invalid range, a driver that is not a
// driving constraint of the sketch, a continuation that does not start where
// the previous enclosure ended). It never carries an enclosure. When the
// branch is proven to turn back inside the range, the error is a [*FoldError].
var ErrNotCertified = errors.New("sketch: enclosure not certified")

// EncloseOption tunes [Sketch.Enclose].
type EncloseOption interface {
	option.Interface
	encloseOption()
}

type encloseOption struct{ option.Interface }

func (encloseOption) encloseOption() {}

type (
	identContinuation struct{}
	identMaxPieces    struct{}
	identTargetRange  struct{}
	identFixedBox     struct{}
)

// WithContinuation continues the branch a previous enclosure certified. The
// new call must start where prev ended (lo equal to prev's upper driving
// value, exactly), use the same driver, the same [WithTargetRange] and
// [WithFixedBox] options, and run on the same unchanged sketch. It is seeded
// from prev's float solution at that value instead of the sketch's current
// geometry, and it proves that prev's certified box at the shared value lies
// inside the new first piece's uniqueness box, so the two enclosures describe
// one continuous branch.
func WithContinuation(prev *Enclosure) EncloseOption {
	return encloseOption{option.New(identContinuation{}, prev)}
}

// WithMaxPieces caps how many pieces one [Sketch.Enclose] call may split its
// range into before refusing. The default is 4096.
func WithMaxPieces(n int) EncloseOption {
	return encloseOption{option.New(identMaxPieces{}, n)}
}

// WithTargetRange makes driving dimension d's target the interval [lo, hi]
// instead of its float64 target: the enclosure's claims then hold for every
// target value in [lo, hi] at once. lo and hi are base units (mm or rad), each
// read as the exact rational the float64 represents. d must be a driving
// [Distance] (with lo > 0), [HorizontalDistance], [VerticalDistance] or [Angle]
// (within ±2^40 rad) committed to the sketch, other than the driver, and named
// by at most one such option. The float solves read the interval's midpoint;
// [Sketch.Enclose] restores the target before it returns.
//
// Use it when the value a dimension should hold is not a float64, such as the
// irrational distance between two given pins: state it as the two floats
// around it, and the enclosure covers the exact value.
func WithTargetRange(d Dimension, lo, hi float64) EncloseOption {
	return encloseOption{option.New(identTargetRange{}, targetRange{d: d, rng: Interval{lo, hi}})}
}

// WithFixedBox makes the position of p, a point the sketch has grounded with
// [Sketch.Fix], the box x × y instead of its float64 coordinates: the
// enclosure's claims then hold for every position of p in the box at once,
// and [EnclosurePiece.PointBox] reports the box for p. Each interval is in mm,
// its endpoints read as exact rationals. A point may be named by at most one
// such option. The float solves place p at the box's center; [Sketch.Enclose]
// restores it before it returns.
func WithFixedBox(p *Point, x, y Interval) EncloseOption {
	return encloseOption{option.New(identFixedBox{}, fixedBox{p: p, x: x, y: y})}
}

// targetRange is one WithTargetRange request; idx is the dimension's position
// in the sketch's constraint list once validated.
type targetRange struct {
	d   Dimension
	rng Interval
	idx int
}

// fixedBox is one WithFixedBox request.
type fixedBox struct {
	p    *Point
	x, y Interval
}

type encloseConfig struct {
	prev      *Enclosure
	maxPieces int
	targets   []targetRange
	boxes     []fixedBox
}

func defaultEncloseConfig() encloseConfig { return encloseConfig{maxPieces: 4096} }

// Enclosure is a certified enclosure of a sketch's exact solution over a range
// of one driving dimension's value, returned by [Sketch.Enclose].
//
// It is a list of pieces, each covering a sub-range of the driving value; the
// pieces cover the whole range in order, adjacent pieces sharing an endpoint.
// For each piece the claims are about the EXACT real solution of the sketch's
// constraint equations (every other dimension reading its float64 target in
// base units, the driver reading every value in the piece's sub-range):
//
//   - for every driving value q in the sub-range there is exactly one solution
//     inside the piece's box, and it moves continuously with q;
//   - every coordinate that solution takes lies in the piece's box, and every
//     driven dimension's measured value lies in the piece's interval for it.
//
// A dimension given a [WithTargetRange] reads every value in its range instead
// of its float64 target, and a point given a [WithFixedBox] takes every
// position in its box instead of its fixed coordinates. The claims then hold
// for every combination of those values with every q: exactly one solution in
// the box for each, continuous in all of them jointly.
//
// Adjacent pieces are proven to hold the same solution at their shared value,
// so across the whole range the solution is one continuous function of q. The
// whole-range readings ([Enclosure.PointBox], [Enclosure.Driven]) are the hulls
// of the pieces' readings; uniqueness is claimed inside each piece's box, never
// inside the hull.
//
// Every endpoint is outward rounded (see [Interval]). Nothing is claimed about
// solutions outside the boxes.
type Enclosure struct {
	s       *Sketch
	driver  Dimension
	rng     Interval
	pieces  []EnclosurePiece
	fp      uint64
	endVars []float64
	endBox  []Interval
	targets []encloseTarget
	boxes   []fixedBox
}

// EnclosurePiece is one piece of an [Enclosure]: a sub-range of the driving
// value and the certified box over it.
type EnclosurePiece struct {
	s      *Sketch
	rng    Interval
	box    []Interval
	driven []drivenValue
}

type drivenValue struct {
	d Dimension
	v Interval
}

// Range returns the piece's sub-range of driving values, in base units.
func (p EnclosurePiece) Range() Interval { return p.rng }

// PointBox returns the enclosures of p's x and y coordinates over the piece.
// It reports false for a nil point or one the sketch does not own. A fixed
// point's box is its exact coordinate, or its [WithFixedBox] box.
func (p EnclosurePiece) PointBox(pnt *Point) (Interval, Interval, bool) {
	if pnt == nil || p.s == nil || !p.s.owns(pnt) || pnt.xi >= len(p.box) || pnt.yi >= len(p.box) {
		return Interval{}, Interval{}, false
	}
	return p.box[pnt.xi], p.box[pnt.yi], true
}

// Driven returns the enclosure of driven dimension d's measured value over the
// piece, in base units (mm or rad). An angle is a reading mod 2π, shifted by
// whole turns to stay continuous from the dimension's target at the time of
// the call. It reports false for a dimension that was not driven in the
// sketch.
func (p EnclosurePiece) Driven(d Dimension) (Interval, bool) {
	for _, dv := range p.driven {
		if dv.d == d {
			return dv.v, true
		}
	}
	return Interval{}, false
}

// Range returns the driving range the enclosure covers, in base units.
func (e *Enclosure) Range() Interval { return e.rng }

// Pieces returns the enclosure's pieces in driving-value order.
func (e *Enclosure) Pieces() []EnclosurePiece { return slices.Clone(e.pieces) }

// PointBox returns the hull, over every piece, of p's coordinate enclosures:
// every coordinate p's exact solution takes across the whole range lies in it.
// It reports false for a nil point or one the sketch does not own.
func (e *Enclosure) PointBox(p *Point) (Interval, Interval, bool) {
	var x, y Interval
	for i, pc := range e.pieces {
		px, py, ok := pc.PointBox(p)
		if !ok {
			return Interval{}, Interval{}, false
		}
		if i == 0 {
			x, y = px, py
			continue
		}
		x, y = ihull(x, px), ihull(y, py)
	}
	return x, y, len(e.pieces) > 0
}

// Driven returns the hull, over every piece, of driven dimension d's measured
// value. For an angle the pieces are shifted to stay continuous, so the hull's
// width is how far the angle travels across the range.
func (e *Enclosure) Driven(d Dimension) (Interval, bool) {
	var out Interval
	for i, pc := range e.pieces {
		v, ok := pc.Driven(d)
		if !ok {
			return Interval{}, false
		}
		if i == 0 {
			out = v
			continue
		}
		out = ihull(out, v)
	}
	return out, len(e.pieces) > 0
}

// IsStale reports whether the sketch has changed since the enclosure was
// computed: its variables, entities, grounding, constraint set, or any
// dimension's target or driven flag. A stale enclosure describes equations the
// sketch no longer has.
func (e *Enclosure) IsStale() bool { return e.s.encloseFingerprint() != e.fp }

// Enclose certifies the sketch's exact solution while driver's value runs over
// [lo, hi], given in base units (mm for a length, rad for an angle) and read
// as the exact rationals the two float64 values represent; lo == hi asks about
// one value. The driver must be a driving [Angle], [Distance],
// [HorizontalDistance] or [VerticalDistance] committed to this sketch.
//
// The solution followed is the one the solver reaches from the sketch's
// current geometry at lo (or, with [WithContinuation], the one a previous
// enclosure ended on), carried across the range by continuation. The range is
// split into pieces as needed; each piece passes a parametric Krawczyk test in
// outward-rounded interval arithmetic. See [Enclosure] for the claims.
//
// Enclose works on a certified restatement of each constraint, so it supports
// only coincident, horizontal, vertical, horizontal and vertical points,
// parallel, perpendicular, point-on-line, collinear, distance, horizontal and
// vertical distance, and angle constraints; driven dimensions may be angles or
// distances. Any other constraint kind in the sketch refuses with
// [ErrUncertifiedConstraint]. A refusal never carries an enclosure, and its
// cause is a wrapped sentinel:
//
//   - [ErrNotConverged]: the float solve failed at lo.
//   - [ErrUnderconstrained]: degrees of freedom remain once the driver is held.
//   - [ErrRedundant]: there are more equations than unknowns.
//   - [ErrUncertifiedConstraint]: see above.
//   - [ErrNotCertified]: no enclosure could be proven over some sub-range.
//     When the pieces stop short of hi because the branch turns back, and
//     Enclose can prove that it does, the error is a [*FoldError] carrying
//     the turning value's enclosure.
//   - [ErrNonFiniteGeometry], [ErrForeignHandle]: the sketch is unreadable.
//   - ctx.Err(): the context ended.
//
// [WithTargetRange] and [WithFixedBox] widen a dimension's target or a fixed
// point's position to an interval; an invalid one refuses with
// [ErrNotCertified].
//
// Enclose moves the sketch's variables, the driver's target and every ranged
// target while it works and restores them exactly before returning, so the
// sketch reads as untouched afterwards ([Sketch.Revision] is unchanged); it
// must not run concurrently with any other call on the same sketch. Two calls
// on the same sketch state with the same arguments return bit-identical
// enclosures.
func (s *Sketch) Enclose(ctx context.Context, driver Dimension, lo, hi float64, options ...EncloseOption) (*Enclosure, error) {
	cfg := defaultEncloseConfig()
	for _, opt := range options {
		switch opt.Ident().(type) {
		case identContinuation:
			cfg.prev = option.MustGet[*Enclosure](opt)
		case identMaxPieces:
			cfg.maxPieces = option.MustGet[int](opt)
		case identTargetRange:
			cfg.targets = append(cfg.targets, option.MustGet[targetRange](opt))
		case identFixedBox:
			cfg.boxes = append(cfg.boxes, option.MustGet[fixedBox](opt))
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if driver == nil || isNilConstraint(driver) {
		return nil, fmt.Errorf("%w: nil driver", ErrNotCertified)
	}
	if !(lo <= hi) || math.IsInf(lo, 0) || math.IsInf(hi, 0) {
		return nil, fmt.Errorf("%w: [%v, %v] is not a finite ordered range", ErrNotCertified, lo, hi)
	}
	for _, c := range s.cons {
		if corruptConstraint(c) {
			return nil, fmt.Errorf("%w: a constraint has a nil operand", ErrNotCertified)
		}
		if s.foreignConstraint(c) {
			return nil, fmt.Errorf("%w: a constraint references another sketch's geometry", ErrForeignHandle)
		}
	}
	if s.hasNonFiniteVars() {
		return nil, fmt.Errorf("%w: the sketch holds a non-finite value", ErrNonFiniteGeometry)
	}
	targets, err := s.encloseTargets(driver, cfg.targets)
	if err != nil {
		return nil, err
	}
	boxes, err := s.encloseBoxes(cfg.boxes)
	if err != nil {
		return nil, err
	}
	sys, err := s.certifiedSystem(driver, targets, boxes)
	if err != nil {
		return nil, err
	}
	db, err := rangeBase(driver, lo, hi)
	if err != nil {
		return nil, err
	}
	if prev := cfg.prev; prev != nil {
		switch {
		case prev.s != s:
			return nil, fmt.Errorf("%w: the continued enclosure belongs to another sketch", ErrNotCertified)
		case prev.driver != driver:
			return nil, fmt.Errorf("%w: the continued enclosure has a different driver", ErrNotCertified)
		case prev.IsStale():
			return nil, fmt.Errorf("%w: the continued enclosure is stale", ErrNotCertified)
		case prev.rng.Hi != lo:
			return nil, fmt.Errorf("%w: the range starts at %v, the continued enclosure ends at %v", ErrNotCertified, lo, prev.rng.Hi)
		case !slices.Equal(prev.targets, targets) || !slices.Equal(prev.boxes, boxes):
			return nil, fmt.Errorf("%w: the continued enclosure has different target ranges or fixed boxes", ErrNotCertified)
		}
	}

	fp := s.encloseFingerprint()
	savedVars := slices.Clone(s.vars)
	savedDim := *db
	savedTargets := make([]dimBase, len(targets))
	for i, tr := range targets {
		savedTargets[i] = *tr.base
	}
	defer func() {
		copy(s.vars, savedVars)
		*db = savedDim
		for i, tr := range targets {
			*tr.base = savedTargets[i]
		}
	}()
	// The float solves run at the center of every range and box. A value that
	// already sits there is left alone, so a zero-width range on a dimension's
	// own target reruns exactly the call without it.
	for _, tr := range targets {
		if m := tr.rng.mid(); m != tr.d.base() {
			setBase(tr.base, m)
		}
	}
	for _, b := range boxes {
		s.vars[b.p.xi], s.vars[b.p.yi] = b.x.mid(), b.y.mid()
	}

	free := s.freeVars()
	col := make([]int, len(s.vars))
	for i := range col {
		col[i] = -1
	}
	for j, vi := range free {
		col[vi] = j
	}
	r := &encloseRun{
		s: s, sys: sys, db: db, free: free, col: col, maxPieces: cfg.maxPieces,
		workspace: newKrawczykWorkspace(len(s.vars), sys.m, len(free)),
	}
	e, err := r.run(ctx, lo, hi, cfg.prev)
	if err != nil {
		return nil, err
	}
	e.s, e.driver, e.rng, e.fp = s, driver, Interval{lo, hi}, fp
	e.targets, e.boxes = targets, boxes
	return e, nil
}

// rangeBase returns the dimension state Enclose rewrites to move a ranged
// value (the driver's, or a WithTargetRange target's), refusing a dimension
// kind or range the certified path cannot take.
func rangeBase(d Dimension, lo, hi float64) (*dimBase, error) {
	switch t := d.(type) {
	case *Angle:
		if math.Abs(lo) > maxTrigArg || math.Abs(hi) > maxTrigArg {
			return nil, fmt.Errorf("%w: angle range [%v, %v] rad is outside ±2^40 rad", ErrNotCertified, lo, hi)
		}
		return &t.dimBase, nil
	case *Distance:
		if !(lo > 0) {
			return nil, fmt.Errorf("%w: distance range [%v, %v] is not positive", ErrNotCertified, lo, hi)
		}
		return &t.dimBase, nil
	case *HorizontalDistance:
		return &t.dimBase, nil
	case *VerticalDistance:
		return &t.dimBase, nil
	}
	return nil, fmt.Errorf("%w: %s cannot take a range in an enclosure", ErrUncertifiedConstraint, ConstraintKind(d))
}

// setBase makes a dimension's target exactly v in base units.
func setBase(db *dimBase, v float64) {
	u := units.Millimeter
	if db.kind == units.Angle {
		u = units.Radian
	}
	db.setTarget(units.New(v, u))
}

// encloseTargets validates the WithTargetRange requests and returns them in
// constraint order, each carrying the dimension state Enclose rewrites.
func (s *Sketch) encloseTargets(driver Dimension, reqs []targetRange) ([]encloseTarget, error) {
	out := make([]encloseTarget, 0, len(reqs))
	for _, tr := range reqs {
		if tr.d == nil || isNilConstraint(tr.d) {
			return nil, fmt.Errorf("%w: a target range names a nil dimension", ErrNotCertified)
		}
		idx := slices.Index(s.cons, Constraint(tr.d))
		switch {
		case idx < 0:
			return nil, fmt.Errorf("%w: a target range names a dimension that is not a constraint of this sketch", ErrNotCertified)
		case Constraint(tr.d) == Constraint(driver):
			return nil, fmt.Errorf("%w: a target range names the driver", ErrNotCertified)
		case tr.d.Driven():
			return nil, fmt.Errorf("%w: a target range names a driven dimension", ErrNotCertified)
		case !(tr.rng.Lo <= tr.rng.Hi) || math.IsInf(tr.rng.Lo, 0) || math.IsInf(tr.rng.Hi, 0):
			return nil, fmt.Errorf("%w: target range [%v, %v] is not a finite ordered range", ErrNotCertified, tr.rng.Lo, tr.rng.Hi)
		}
		for _, o := range out {
			if o.idx == idx {
				return nil, fmt.Errorf("%w: two target ranges name the same %s", ErrNotCertified, ConstraintKind(tr.d))
			}
		}
		db, err := rangeBase(tr.d, tr.rng.Lo, tr.rng.Hi)
		if err != nil {
			return nil, err
		}
		tr.idx = idx
		out = append(out, encloseTarget{targetRange: tr, base: db})
	}
	slices.SortFunc(out, func(a, b encloseTarget) int { return a.idx - b.idx })
	return out, nil
}

// encloseTarget is a validated target range with the dimension state it
// rewrites. Two are equal when they range the same dimension over the same
// interval.
type encloseTarget struct {
	targetRange
	base *dimBase
}

// encloseBoxes validates the WithFixedBox requests and returns them in point
// order.
func (s *Sketch) encloseBoxes(reqs []fixedBox) ([]fixedBox, error) {
	out := make([]fixedBox, 0, len(reqs))
	for _, b := range reqs {
		switch {
		case b.p == nil || !s.owns(b.p):
			return nil, fmt.Errorf("%w: a fixed box names a point this sketch does not own", ErrNotCertified)
		case !s.fixed[b.p.xi] || !s.fixed[b.p.yi]:
			return nil, fmt.Errorf("%w: a fixed box names a point that is not fixed", ErrNotCertified)
		case !b.x.isFinite() || !b.y.isFinite():
			return nil, fmt.Errorf("%w: fixed box [%v, %v] × [%v, %v] is not finite and ordered", ErrNotCertified, b.x.Lo, b.x.Hi, b.y.Lo, b.y.Hi)
		}
		for _, o := range out {
			if o.p == b.p {
				return nil, fmt.Errorf("%w: two fixed boxes name the same point", ErrNotCertified)
			}
		}
		out = append(out, b)
	}
	slices.SortFunc(out, func(a, b fixedBox) int { return a.p.xi - b.p.xi })
	return out, nil
}

// encloseRun is the per-call state of one Enclose call.
type encloseRun struct {
	s         *Sketch
	sys       *certSystem
	db        *dimBase
	free, col []int
	maxPieces int
	workspace *krawczykWorkspace
	// plan is the residual plan every float solve of the run shares: the
	// constraint list and variable indices do not change during a run, only
	// values do, and jacobianLocalInto refuses a plan whose rows moved.
	// planned records that the build was attempted, so a refusal (nil plan) is
	// not retried.
	plan     *residualPlan
	planned  bool
	residual []float64
}

// setDriver makes the driver's target exactly q in base units.
func (r *encloseRun) setDriver(q float64) { setBase(r.db, q) }

// Float solve tolerances, as residual norms.
//
// encloseSolveTol is the solver's default. Every float solution an enclosure
// publishes or carries on is solved to it: the start at lo, each piece's end
// (its point box, the next piece's seed, and Enclosure.endVars).
//
// encloseCentreTol is the looser target of the solve at a piece's midpoint,
// whose result is only the centre x̃ of that piece's Krawczyk test. The
// soundness proof of the test (krawczyk_sound in
// _proofs/Sketch/Enclose/Krawczyk.lean) asks nothing of x̃ but that it lie in
// the box X (assumption A14), which the ε-inflation guarantees for any finite
// x̃. Accuracy only decides whether the test closes and how tight K is: a
// centre error widens K by about |I − Y·F_x(X)|·|x̃ − x*|, and at 1e-6 that stays
// far below the tightness rule's pieceSlackAbs on the Enclose benchmarks. A
// piece that fails with the loose centre is retried once with the centre
// polished to encloseSolveTol (tryPiece).
const (
	encloseSolveTol  = 1e-10
	encloseCentreTol = 1e-6
)

// solveAt runs the float solver at driving value q from seed until the
// residual norm is at most tol, and returns the solved variables, or an error
// wrapping ErrNotConverged (or the context's). seed and dst may be the same
// slice.
func (r *encloseRun) solveAt(ctx context.Context, seed []float64, q float64, dst []float64, tol float64) error {
	s := r.s
	copy(s.vars, seed)
	r.setDriver(q)
	if !r.planned {
		r.planned = true
		r.residual = s.residuals(r.residual)
		r.plan, _ = s.newResidualPlan(len(r.residual))
	}
	if _, err := s.lmPlanned(ctx, r.free, s.residuals, localJacobian, r.plan, 200, tol); err != nil {
		return err
	}
	r.residual = s.residuals(r.residual)
	norm := math.Sqrt(dot(r.residual, r.residual))
	if !(norm <= tol) {
		return fmt.Errorf("%w: residual %g at driving value %v", ErrNotConverged, norm, q)
	}
	copy(dst, s.vars)
	return nil
}

// checkStructure refuses a system that is not square and of full rank at the
// float solution x (solved at q): the Krawczyk test needs exactly as many
// equations as unknowns.
// Lean proofs depend on this function; see _proofs/trace.json.
func (r *encloseRun) checkStructure(x []float64, q float64) error {
	s := r.s
	copy(s.vars, x)
	r.setDriver(q)
	n := len(r.free)
	m := len(s.residuals(nil))
	if m != r.sys.m {
		return fmt.Errorf("%w: %d certified equations for %d residual rows", ErrNotCertified, r.sys.m, m)
	}
	rk := 0
	if m > 0 {
		var ok bool
		rk, ok = s.rank(r.free, m)
		if !ok {
			return fmt.Errorf("%w: the sketch holds a non-finite value", ErrNonFiniteGeometry)
		}
	}
	if dof := n - rk; dof > 0 {
		return fmt.Errorf("%w (DOF 0 needed, %d remaining)", ErrUnderconstrained, dof)
	}
	if m > n {
		return fmt.Errorf("%w: %d equations for %d unknowns", ErrRedundant, m, n)
	}
	return nil
}

// run certifies [lo, hi] piece by piece. Each piece [a, b] is solved at its
// midpoint, passes the parametric Krawczyk test over [a, b], and is tied to its
// neighbours: the certified point box at a (carried from the previous piece)
// and the one at b must both lie in the piece's uniqueness box, so the
// solution each neighbour holds at the shared value is the one this piece
// holds. A piece that fails is halved; a piece narrower than 2^-30 of the
// range refuses the call. A piece that succeeds doubles the next attempt.
func (r *encloseRun) run(ctx context.Context, lo, hi float64, prev *Enclosure) (*Enclosure, error) {
	x0 := make([]float64, len(r.s.vars))
	xmid := make([]float64, len(r.s.vars))
	xtrial := make([]float64, len(r.s.vars))
	var p0 []Interval
	refs := r.drivenRefs(prev)
	if prev != nil {
		copy(x0, prev.endVars)
		p0 = slices.Clone(prev.endBox)
	} else {
		if err := r.solveAt(ctx, r.s.vars, lo, x0, encloseSolveTol); err != nil {
			return nil, err
		}
	}
	if err := r.checkStructure(x0, lo); err != nil {
		return nil, err
	}
	if p0 == nil {
		K, _, why := r.sys.krawczykBoxes(x0, pt(lo), lo, r.free, r.col, r.workspace)
		if K == nil {
			return nil, fmt.Errorf("%w: at %v: %s", ErrNotCertified, lo, why)
		}
		p0 = slices.Clone(K)
	}

	e := &Enclosure{}
	if lo == hi {
		pc, err := r.piece(pt(lo), p0, refs)
		if err != nil {
			return nil, err
		}
		e.pieces, e.endVars, e.endBox = []EnclosurePiece{pc}, x0, p0
		return e, nil
	}

	minStep := (hi - lo) * 0x1p-30
	cur, xcur, pcur := lo, x0, p0
	step := hi - lo
	for cur < hi {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(e.pieces) >= r.maxPieces {
			return nil, fmt.Errorf("%w: piece budget of %d exhausted at %v", ErrNotCertified, r.maxPieces, cur)
		}
		b := cur + step
		if b >= hi || hi-b < minStep {
			b = hi
		}
		K, xb, pb, why, ratio, err := r.tryPiece(ctx, cur, b, xcur, xmid, xtrial, pcur)
		if err != nil {
			return nil, err
		}
		if K == nil {
			step = (b - cur) / 2
			if ratio > 1 {
				step = min(nextStep(b-cur, ratio), 0.9*(b-cur))
			}
			if step < minStep || !(cur+step > cur) {
				fold, err := r.certifyFold(ctx, cur, xcur, pcur, hi)
				switch {
				case err != nil:
					return nil, err
				case fold != nil:
					return nil, fold
				}
				return nil, fmt.Errorf("%w: over [%v, %v]: %s", ErrNotCertified, cur, b, why)
			}
			continue
		}
		pc, err := r.piece(Interval{cur, b}, K, refs)
		if err != nil {
			return nil, err
		}
		e.pieces = append(e.pieces, pc)
		step = nextStep(b-cur, ratio)
		cur, xcur, pcur, xtrial = b, xb, pb, xcur
	}
	e.endVars, e.endBox = xcur, pcur
	return e, nil
}

// tryPiece attempts one piece over [a, b]. It returns the piece's box with the
// float solution and certified point box at b, or a nil box and the reason the
// attempt failed. Only a context error is returned as an error.
//
// The centre is solved to encloseCentreTol first. When the piece fails with
// it, the centre is polished to encloseSolveTol and the piece is tried once
// more, so a piece never fails only because its centre was loose.
func (r *encloseRun) tryPiece(ctx context.Context, a, b float64, xa, xm, xb []float64, pa []Interval) ([]Interval, []float64, []Interval, string, float64, error) {
	mid := a + (b-a)/2
	if err := r.solveAt(ctx, xa, mid, xm, encloseCentreTol); err != nil {
		if errors.Is(err, ErrNotConverged) {
			return nil, nil, nil, err.Error(), 0, nil
		}
		return nil, nil, nil, "", 0, err
	}
	K, xbOut, pb, why, ratio, err := r.certifyPiece(ctx, a, b, mid, xm, xb, pa)
	if err != nil || K != nil {
		return K, xbOut, pb, why, ratio, err
	}
	if err := r.solveAt(ctx, xm, mid, xm, encloseSolveTol); err != nil {
		if errors.Is(err, ErrNotConverged) {
			return nil, nil, nil, err.Error(), 0, nil
		}
		return nil, nil, nil, "", 0, err
	}
	return r.certifyPiece(ctx, a, b, mid, xm, xb, pa)
}

// certifyPiece runs the Krawczyk test over [a, b] around the centre xm solved
// at mid, solves the end at b into xb, and checks both ties and the tightness
// rule. Its results are tryPiece's.
func (r *encloseRun) certifyPiece(ctx context.Context, a, b, mid float64, xm, xb []float64, pa []Interval) ([]Interval, []float64, []Interval, string, float64, error) {
	K, X, why := r.sys.krawczyk(xm, Interval{a, b}, mid, r.free, r.col, r.workspace)
	if K == nil {
		return nil, nil, nil, why, 0, nil
	}
	if !boxWithin(pa, X) {
		return nil, nil, nil, "the solution at the range start is outside the box", 0, nil
	}
	if err := r.solveAt(ctx, xm, b, xb, encloseSolveTol); err != nil {
		if errors.Is(err, ErrNotConverged) {
			return nil, nil, nil, err.Error(), 0, nil
		}
		return nil, nil, nil, "", 0, err
	}
	pb, _, why := r.sys.krawczykBoxes(xb, pt(b), b, r.free, r.col, r.workspace)
	if pb == nil {
		return nil, nil, nil, why, 0, nil
	}
	if !boxWithin(pb, X) {
		return nil, nil, nil, "the solution at the range end is outside the box", 0, nil
	}
	ratio := r.looseness(K, pa, pb, xm)
	if ratio > 1 {
		return nil, nil, nil, "the box is looser than the motion it covers", ratio, nil
	}
	return K, xb, slices.Clone(pb), "", ratio, nil
}

// Piece tightness. A Krawczyk box over a sub-range overshoots the path the
// solution actually takes by a term that shrinks with the square of the
// sub-range's width, and a consumer charges the box's whole width as travel.
// So a certified piece is still split when, for some free variable, the box
// reaches beyond the hull of its two endpoint boxes by more than
// pieceSlackRel of that hull's width plus pieceSlackAbs of the sketch's
// coordinate scale. The excess also counts the variable's genuine excursion
// past its endpoints (a follower turning back inside the piece), which shrinks
// the same way, so the split always terminates.
const (
	pieceSlackRel = 0.05
	pieceSlackAbs = 1e-7
)

// looseness measures how far K overshoots the hull of its endpoint boxes, as a
// multiple of what the tightness rule allows: a value above 1 means the piece
// must be split, and the overshoot of a piece shrinks with the square of its
// width, so the width that would just pass is about 1/sqrt(looseness) times
// this one.
func (r *encloseRun) looseness(K, pa, pb []Interval, xm []float64) float64 {
	scale := 1.0
	for _, vi := range r.free {
		scale = max(scale, 1+math.Abs(xm[vi]))
	}
	worst := 0.0
	for _, vi := range r.free {
		h := ihull(pa[vi], pb[vi])
		excess := max(h.Lo-K[vi].Lo, 0) + max(K[vi].Hi-h.Hi, 0)
		worst = max(worst, excess/(pieceSlackRel*(h.Hi-h.Lo)+pieceSlackAbs*scale))
	}
	return worst
}

// Step sizing. A piece's looseness grows with the square of its width, so a
// measured looseness ρ at width w predicts that width w·sqrt(target/ρ) lands
// at looseness target. Aiming under 1 leaves room for the overshoot varying
// along the range. A step never grows past double or shrinks below an eighth
// of the width just tried, which keeps the loop moving when the measurement is
// noisy or ρ is huge.
const stepTarget = 0.85

func nextStep(width, ratio float64) float64 {
	if !(ratio > 0) {
		return 2 * width
	}
	return width * min(2, max(0.125, math.Sqrt(stepTarget/ratio)))
}

func boxWithin(a, b []Interval) bool {
	for i := range a {
		if !a[i].within(b[i]) {
			return false
		}
	}
	return true
}

// drivenRefs seeds the whole-turn reference each driven angle's enclosure is
// shifted toward: the dimension's current target, or the last piece of the
// enclosure being continued.
func (r *encloseRun) drivenRefs(prev *Enclosure) []float64 {
	refs := make([]float64, len(r.sys.driven))
	for i, dv := range r.sys.driven {
		refs[i] = dv.d.base()
		if prev == nil || len(prev.pieces) == 0 {
			continue
		}
		if v, ok := prev.pieces[len(prev.pieces)-1].Driven(dv.d); ok {
			refs[i] = v.mid()
		}
	}
	return refs
}

// piece assembles one EnclosurePiece, enclosing every driven dimension over
// the box and advancing each angle's whole-turn reference.
//
// Lean proofs depend on this function; see _proofs/trace.json.
func (r *encloseRun) piece(q Interval, box []Interval, refs []float64) (EnclosurePiece, error) {
	e := &certEnv{box: box, q: q}
	pc := EnclosurePiece{s: r.s, rng: q, box: box}
	for i, dv := range r.sys.driven {
		v, ok := dv.eval(e)
		if !ok || !v.isFinite() {
			return EnclosurePiece{}, fmt.Errorf("%w: over [%v, %v]: the driven %s could not be enclosed", ErrNotCertified, q.Lo, q.Hi, ConstraintKind(dv.d))
		}
		if _, isAngle := dv.d.(*Angle); isAngle {
			v = shiftNear(v, refs[i])
			refs[i] = v.mid()
		}
		pc.driven = append(pc.driven, drivenValue{d: dv.d, v: v})
	}
	return pc, nil
}

// encloseFingerprint extends [Sketch.Revision] with everything else the
// certified equations read: the grounding flags and, per constraint, its kind,
// the variables its operands name, and a dimension's target and driven flag.
func (s *Sketch) encloseFingerprint() uint64 {
	h := fnv.New64a()
	var buf [8]byte
	write := func(u uint64) {
		binary.LittleEndian.PutUint64(buf[:], u)
		_, _ = h.Write(buf[:])
	}
	writePoint := func(p *Point) {
		if p == nil {
			write(math.MaxUint64)
			return
		}
		write(uint64(p.xi))
		write(uint64(p.yi))
	}
	write(s.Revision())
	for _, f := range s.fixed {
		if f {
			write(1)
			continue
		}
		write(0)
	}
	write(uint64(len(s.cons)))
	for _, c := range s.cons {
		_, _ = h.Write([]byte(ConstraintKind(c)))
		if isNilConstraint(c) {
			continue
		}
		pts, ents := constraintRefs(c)
		for _, p := range pts {
			writePoint(p)
		}
		for _, en := range ents {
			if isNilEntity(en) {
				write(math.MaxUint64)
				continue
			}
			for _, p := range entityPoints(en) {
				writePoint(p)
			}
		}
		if d, ok := c.(Dimension); ok {
			write(math.Float64bits(d.base()))
			if d.Driven() {
				write(1)
				continue
			}
			write(0)
		}
	}
	return h.Sum64()
}
