package sketch

import (
	"fmt"
	"math"
	"slices"
)

// The certified system restates each supported constraint as an equation with
// the SAME zero set as the solver's residual inside the box being tested, in a
// form whose value and partial derivatives have closed-form interval
// enclosures. Krawczyk's test is invariant under row scaling and needs only
// that the zero sets agree, so a polynomial restatement is as good as the
// residual itself and far easier to bound:
//
//   - coincident, horizontal/vertical, horizontal/vertical points and the
//     signed horizontal/vertical distances are affine already.
//   - point-on-line, collinear, parallel and perpendicular divide a cross or dot
//     product by norm(), which is floored away from zero, so the residual is
//     zero exactly when the product is.
//   - a point-to-point distance |p−q| − d with d > 0 is zero exactly when
//     |p−q|² − d² is.
//   - a signed angle wrapPi(atan2(cross, dot) − θ) is zero exactly when the
//     direction (dot, cross) points along (cos θ, sin θ): cross·cos θ −
//     dot·sin θ = 0 together with cross·sin θ + dot·cos θ > 0. The inequality is
//     checked over the whole box; it also keeps (cross, dot) away from (0, 0),
//     the one point where atan2's value is a convention.
//
// Every other constraint kind refuses the whole sketch with
// ErrUncertifiedConstraint.

// certEnv is one evaluation point of the certified system: an enclosure of
// every sketch variable (a fixed variable is a degenerate interval, or its
// WithFixedBox interval) and of the driving value, with the driver's sine and
// cosine when it is an angle.
type certEnv struct {
	box        []Interval
	q          Interval
	sinQ, cosQ Interval
}

func (e *certEnv) px(p *Point) Interval { return e.box[p.xi] }
func (e *certEnv) py(p *Point) Interval { return e.box[p.yi] }

// jacWriter accumulates partial derivatives into a dense interval Jacobian
// whose columns are the free variables. A fixed variable has no column and its
// derivative is dropped; a variable named twice by one equation (a point shared
// by both vectors of a cross product) accumulates.
type jacWriter struct {
	J     [][]Interval
	col   []int
	row   int
	marks []uint8
	epoch uint8
	width int
}

// add accumulates v into the cell of equation row r and variable vi, dropping
// a fixed variable and marking the cell as written in the current epoch.
// Lean proofs depend on this function; see _proofs/trace.json.
func (w *jacWriter) add(r, vi int, v Interval) {
	c := w.col[vi]
	if c < 0 {
		return
	}
	row := w.row + r
	if w.marks == nil {
		w.J[row][c] = iadd(w.J[row][c], v)
		return
	}
	cell := row*w.width + c
	if w.marks[cell] != w.epoch {
		w.J[row][c] = iadd(pt(0), v)
		w.marks[cell] = w.epoch
		return
	}
	w.J[row][c] = iadd(w.J[row][c], v)
}

// certEquation is one supported constraint in its certified form.
type certEquation interface {
	rows() int
	eval(e *certEnv, out []Interval) []Interval
	jac(e *certEnv, w *jacWriter)
	// side reports whether the equation's side condition holds over the whole
	// box; equations without one return true.
	side(e *certEnv) bool
	// dq appends the equation's partial derivatives with respect to the driving
	// value, zero for an equation the driver does not enter.
	dq(e *certEnv, out []Interval) []Interval
}

// --- affine rows -------------------------------------------------------------

type affineTerm struct {
	vi   int
	coef float64 // ±1, so the product is exact
}

// certAffine is Σ coef·var − k, with k the driving value when useQ is set.
// k is an interval: a dimension's float64 target is a degenerate one, and a
// WithTargetRange target is the whole range.
type certAffine struct {
	terms []affineTerm
	k     Interval
	useQ  bool
}

func (a *certAffine) rows() int { return 1 }

func (a *certAffine) eval(e *certEnv, out []Interval) []Interval {
	v := pt(0)
	for _, t := range a.terms {
		v = iadd(v, imulPt(t.coef, e.box[t.vi]))
	}
	if a.useQ {
		return append(out, isub(v, e.q))
	}
	return append(out, isub(v, a.k))
}

func (a *certAffine) jac(_ *certEnv, w *jacWriter) {
	for _, t := range a.terms {
		w.add(0, t.vi, pt(t.coef))
	}
}

func (a *certAffine) side(*certEnv) bool { return true }

func (a *certAffine) dq(_ *certEnv, out []Interval) []Interval {
	if a.useQ {
		return append(out, pt(-1))
	}
	return append(out, pt(0))
}

// diff is the affine row p − q over one coordinate.
func diff(pi, qi int) []affineTerm { return []affineTerm{{pi, 1}, {qi, -1}} }

// --- cross / dot of two point differences --------------------------------------

// vecOp names the bilinear form a certProduct evaluates.
type vecOp int

const (
	opCross vecOp = iota
	opDot
)

// certProduct is cross(u, v) or dot(u, v) for u = U1 − U0 and v = V1 − V0.
type certProduct struct {
	op             vecOp
	u0, u1, v0, v1 *Point
}

func (c *certProduct) rows() int { return 1 }

func (c *certProduct) vectors(e *certEnv) (Interval, Interval, Interval, Interval) {
	ux := isub(e.px(c.u1), e.px(c.u0))
	uy := isub(e.py(c.u1), e.py(c.u0))
	vx := isub(e.px(c.v1), e.px(c.v0))
	vy := isub(e.py(c.v1), e.py(c.v0))
	return ux, uy, vx, vy
}

func (c *certProduct) eval(e *certEnv, out []Interval) []Interval {
	ux, uy, vx, vy := c.vectors(e)
	if c.op == opCross {
		return append(out, isub(imul(ux, vy), imul(uy, vx)))
	}
	return append(out, iadd(imul(ux, vx), imul(uy, vy)))
}

func (c *certProduct) jac(e *certEnv, w *jacWriter) {
	ux, uy, vx, vy := c.vectors(e)
	// Partials with respect to the components of u and v.
	dux, duy, dvx, dvy := vy, ineg(vx), ineg(uy), ux
	if c.op == opDot {
		dux, duy, dvx, dvy = vx, vy, ux, uy
	}
	writeVecPartials(w, c.u0, c.u1, c.v0, c.v1, dux, duy, dvx, dvy)
}

func (c *certProduct) side(*certEnv) bool { return true }

func (c *certProduct) dq(_ *certEnv, out []Interval) []Interval { return append(out, pt(0)) }

// writeVecPartials chains partials taken with respect to u = U1 − U0 and
// v = V1 − V0 down to the points' coordinates, for a one-row equation.
func writeVecPartials(w *jacWriter, u0, u1, v0, v1 *Point, dux, duy, dvx, dvy Interval) {
	w.add(0, u1.xi, dux)
	w.add(0, u0.xi, ineg(dux))
	w.add(0, u1.yi, duy)
	w.add(0, u0.yi, ineg(duy))
	w.add(0, v1.xi, dvx)
	w.add(0, v0.xi, ineg(dvx))
	w.add(0, v1.yi, dvy)
	w.add(0, v0.yi, ineg(dvy))
}

// --- point-to-point distance ---------------------------------------------------

// certDistance is |P1 − P2|² − d², with d the driving value when useQ is set.
// d is an interval for the same reason as certAffine's k.
type certDistance struct {
	p1, p2 *Point
	d      Interval
	useQ   bool
}

func (c *certDistance) rows() int { return 1 }

// eval appends |P1 − P2|² − d², with d the driving value when useQ is set.
//
// Lean proofs depend on this function; see _proofs/trace.json.
func (c *certDistance) eval(e *certEnv, out []Interval) []Interval {
	dx := isub(e.px(c.p1), e.px(c.p2))
	dy := isub(e.py(c.p1), e.py(c.p2))
	d := c.d
	if c.useQ {
		d = e.q
	}
	return append(out, isub(iadd(isqr(dx), isqr(dy)), isqr(d)))
}

func (c *certDistance) jac(e *certEnv, w *jacWriter) {
	dx := imulPt(2, isub(e.px(c.p1), e.px(c.p2)))
	dy := imulPt(2, isub(e.py(c.p1), e.py(c.p2)))
	w.add(0, c.p1.xi, dx)
	w.add(0, c.p2.xi, ineg(dx))
	w.add(0, c.p1.yi, dy)
	w.add(0, c.p2.yi, ineg(dy))
}

func (c *certDistance) side(*certEnv) bool { return true }

func (c *certDistance) dq(e *certEnv, out []Interval) []Interval {
	if c.useQ {
		return append(out, imul(pt(-2), e.q))
	}
	return append(out, pt(0))
}

// --- signed angle ---------------------------------------------------------------

// certAngle is cross(d1, d2)·cos θ − dot(d1, d2)·sin θ, with the side
// condition cross·sin θ + dot·cos θ > 0. θ is the driving value when useQ is
// set, else the dimension's own target (or its WithTargetRange range), whose
// sine and cosine were enclosed once when the system was built.
type certAngle struct {
	l1, l2   *Line
	sin, cos Interval
	useQ     bool
}

func (c *certAngle) rows() int { return 1 }

// trig returns the enclosures of sin θ and cos θ the row reads.
//
// Lean proofs depend on this function; see _proofs/trace.json.
func (c *certAngle) trig(e *certEnv) (Interval, Interval) {
	if c.useQ {
		return e.sinQ, e.cosQ
	}
	return c.sin, c.cos
}

// parts returns the components of d1 = L1.End − L1.Start and d2 = L2.End − L2.Start.
//
// Lean proofs depend on this function; see _proofs/trace.json.
func (c *certAngle) parts(e *certEnv) (Interval, Interval, Interval, Interval) {
	ux := isub(e.px(c.l1.End), e.px(c.l1.Start))
	uy := isub(e.py(c.l1.End), e.py(c.l1.Start))
	vx := isub(e.px(c.l2.End), e.px(c.l2.Start))
	vy := isub(e.py(c.l2.End), e.py(c.l2.Start))
	return ux, uy, vx, vy
}

// eval appends cross(d1, d2)·cos θ − dot(d1, d2)·sin θ.
//
// Lean proofs depend on this function; see _proofs/trace.json.
func (c *certAngle) eval(e *certEnv, out []Interval) []Interval {
	ux, uy, vx, vy := c.parts(e)
	cross := isub(imul(ux, vy), imul(uy, vx))
	dot := iadd(imul(ux, vx), imul(uy, vy))
	sin, cos := c.trig(e)
	return append(out, isub(imul(cross, cos), imul(dot, sin)))
}

func (c *certAngle) jac(e *certEnv, w *jacWriter) {
	ux, uy, vx, vy := c.parts(e)
	sin, cos := c.trig(e)
	// cos θ·∂cross − sin θ·∂dot, component by component.
	dux := isub(imul(cos, vy), imul(sin, vx))
	duy := isub(imul(cos, ineg(vx)), imul(sin, vy))
	dvx := isub(imul(cos, ineg(uy)), imul(sin, ux))
	dvy := isub(imul(cos, ux), imul(sin, uy))
	writeVecPartials(w, c.l1.Start, c.l1.End, c.l2.Start, c.l2.End, dux, duy, dvx, dvy)
}

// side reports whether cross(d1, d2)·sin θ + dot(d1, d2)·cos θ > 0 over the whole box.
//
// Lean proofs depend on this function; see _proofs/trace.json.
func (c *certAngle) side(e *certEnv) bool {
	ux, uy, vx, vy := c.parts(e)
	cross := isub(imul(ux, vy), imul(uy, vx))
	dot := iadd(imul(ux, vx), imul(uy, vy))
	sin, cos := c.trig(e)
	h := iadd(imul(cross, sin), imul(dot, cos))
	return h.Lo > 0
}

// dq is −cross·sin θ − dot·cos θ, the derivative of the equation in θ.
func (c *certAngle) dq(e *certEnv, out []Interval) []Interval {
	if !c.useQ {
		return append(out, pt(0))
	}
	ux, uy, vx, vy := c.parts(e)
	cross := isub(imul(ux, vy), imul(uy, vx))
	dot := iadd(imul(ux, vx), imul(uy, vy))
	return append(out, ineg(iadd(imul(cross, e.sinQ), imul(dot, e.cosQ))))
}

// --- driven dimensions -----------------------------------------------------------

// certDriven encloses one driven dimension's measured value over a box. The
// value is in base units (mm or rad); an angle is a mod-2π reading, shifted by
// whole turns to lie near ref.
type certDriven struct {
	d    Dimension
	eval func(e *certEnv) (Interval, bool)
}

// --- the system ------------------------------------------------------------------

// certSystem is a sketch's constraint set in certified form, with the driving
// dimension's value left open.
type certSystem struct {
	eqs         []certEquation
	m           int
	driven      []certDriven
	driverAngle bool
	// driverDistance marks a point-to-point distance driver, whose squared
	// equation agrees with the solver's residual only for a positive value.
	driverDistance bool
	// params holds the fixed variables that range over an interval (a
	// WithFixedBox point's coordinates), in variable order.
	params []paramVar
}

// krawczykWorkspace holds temporary matrices and vectors for one Enclose call.
// The boxes returned by krawczykBoxes alias the workspace until its next use.
// krawczyk returns copies for callers that retain both boxes.
type krawczykWorkspace struct {
	point, base []Interval
	jac         [][]Interval
	writer      jacWriter
	e0, eQ, eX  certEnv
	marks       []uint8
	epoch       uint8
	a, inverse  [][]float64
	elim        [][]float64
	f, c, z     []Interval
	x, d, k     []Interval
	result      []Interval
	rows        []int
	starts      []int
}

func newKrawczykWorkspace(nv, m, n int) *krawczykWorkspace {
	return &krawczykWorkspace{
		point:   make([]Interval, nv),
		base:    make([]Interval, nv),
		jac:     intervalMatrix(m, n),
		marks:   make([]uint8, m*n),
		epoch:   1,
		a:       floatMatrix(n, n),
		inverse: floatMatrix(n, n),
		elim:    floatMatrix(n, 2*n),
		f:       make([]Interval, m),
		c:       make([]Interval, n),
		z:       make([]Interval, n),
		x:       make([]Interval, nv),
		d:       make([]Interval, n),
		k:       make([]Interval, n),
		result:  make([]Interval, nv),
		rows:    make([]int, 0, m*n),
		starts:  make([]int, n+1),
	}
}

func intervalMatrix(rows, cols int) [][]Interval {
	m := make([][]Interval, rows)
	for i := range m {
		m[i] = make([]Interval, cols)
	}
	return m
}

func floatMatrix(rows, cols int) [][]float64 {
	m := make([][]float64, rows)
	for i := range m {
		m[i] = make([]float64, cols)
	}
	return m
}

func clearIntervals(v []Interval) {
	clear(v)
}

func clearIntervalMatrix(m [][]Interval) {
	for i := range m {
		clearIntervals(m[i])
	}
}

// paramVar is a fixed variable that reads a whole interval.
type paramVar struct {
	vi  int
	rng Interval
}

// certifiedSystem builds the certified form of every committed constraint, the
// driver's equation reading the open driving value and each ranged target its
// range. It refuses the whole sketch on the first constraint it has no
// certified form for.
func (s *Sketch) certifiedSystem(driver Dimension, targets []encloseTarget, boxes []fixedBox) (*certSystem, error) {
	sys := &certSystem{}
	for _, b := range boxes {
		sys.params = append(sys.params, paramVar{b.p.xi, b.x}, paramVar{b.p.yi, b.y})
	}
	slices.SortFunc(sys.params, func(a, b paramVar) int { return a.vi - b.vi })
	ranged := make(map[Constraint]Interval, len(targets))
	for _, tr := range targets {
		ranged[tr.d] = tr.rng
	}
	found := false
	for _, c := range s.cons {
		if d, ok := c.(Dimension); ok && d.Driven() {
			if Constraint(driver) == c {
				return nil, fmt.Errorf("%w: the driver is a driven dimension", ErrNotCertified)
			}
			dv, err := certDrivenOf(d)
			if err != nil {
				return nil, err
			}
			sys.driven = append(sys.driven, dv)
			continue
		}
		isDriver := Constraint(driver) == c
		found = found || isDriver
		rng, isRanged := ranged[c]
		eqs, err := certEquationsOf(c, isDriver, rng, isRanged)
		if err != nil {
			return nil, err
		}
		if isDriver {
			_, sys.driverAngle = c.(*Angle)
			_, sys.driverDistance = c.(*Distance)
		}
		for _, eq := range eqs {
			sys.eqs = append(sys.eqs, eq)
			sys.m += eq.rows()
		}
	}
	if !found {
		return nil, fmt.Errorf("%w: the driver is not a constraint of this sketch", ErrNotCertified)
	}
	return sys, nil
}

func uncertified(c Constraint) error {
	return fmt.Errorf("%w: %s", ErrUncertifiedConstraint, ConstraintKind(c))
}

// certEquationsOf returns the certified form of one driving constraint. A
// ranged dimension (isRanged) reads every target in rng instead of its own.
func certEquationsOf(c Constraint, isDriver bool, rng Interval, isRanged bool) ([]certEquation, error) {
	switch t := c.(type) {
	case *coincident:
		return []certEquation{
			&certAffine{terms: diff(t.P1.xi, t.P2.xi)},
			&certAffine{terms: diff(t.P1.yi, t.P2.yi)},
		}, nil
	case *horizontal:
		return []certEquation{&certAffine{terms: diff(t.L.Start.yi, t.L.End.yi)}}, nil
	case *vertical:
		return []certEquation{&certAffine{terms: diff(t.L.Start.xi, t.L.End.xi)}}, nil
	case *horizontalPoints:
		return []certEquation{&certAffine{terms: diff(t.P1.yi, t.P2.yi)}}, nil
	case *verticalPoints:
		return []certEquation{&certAffine{terms: diff(t.P1.xi, t.P2.xi)}}, nil
	case *parallel:
		return []certEquation{&certProduct{op: opCross, u0: t.L1.Start, u1: t.L1.End, v0: t.L2.Start, v1: t.L2.End}}, nil
	case *perpendicular:
		return []certEquation{&certProduct{op: opDot, u0: t.L1.Start, u1: t.L1.End, v0: t.L2.Start, v1: t.L2.End}}, nil
	case *pointOnLine:
		return []certEquation{&certProduct{op: opCross, u0: t.L.Start, u1: t.L.End, v0: t.L.Start, v1: t.P}}, nil
	case *collinear:
		l := t.L1
		return []certEquation{
			&certProduct{op: opCross, u0: l.Start, u1: l.End, v0: l.Start, v1: t.L2.Start},
			&certProduct{op: opCross, u0: l.Start, u1: l.End, v0: l.Start, v1: t.L2.End},
		}, nil
	case *Distance:
		d := targetOf(t, rng, isRanged)
		if !isDriver && !(d.Lo > 0) {
			return nil, fmt.Errorf("%w: distance dimension with target %v is not positive", ErrNotCertified, d.Lo)
		}
		return []certEquation{&certDistance{p1: t.P1, p2: t.P2, d: d, useQ: isDriver}}, nil
	case *HorizontalDistance:
		return []certEquation{&certAffine{terms: diff(t.P2.xi, t.P1.xi), k: targetOf(t, rng, isRanged), useQ: isDriver}}, nil
	case *VerticalDistance:
		return []certEquation{&certAffine{terms: diff(t.P2.yi, t.P1.yi), k: targetOf(t, rng, isRanged), useQ: isDriver}}, nil
	case *Angle:
		eq := &certAngle{l1: t.L1, l2: t.L2, useQ: isDriver}
		if !isDriver {
			th := targetOf(t, rng, isRanged)
			sin, cos, ok := sinCosRange(th)
			if !ok {
				return nil, fmt.Errorf("%w: angle target [%v, %v] rad is outside ±2^40 rad", ErrNotCertified, th.Lo, th.Hi)
			}
			eq.sin, eq.cos = sin, cos
		}
		return []certEquation{eq}, nil
	}
	return nil, uncertified(c)
}

// targetOf is a driving dimension's target as an interval: its range when it
// is ranged, else its float64 target in base units.
func targetOf(d Dimension, rng Interval, isRanged bool) Interval {
	if isRanged {
		return rng
	}
	return pt(d.base())
}

// certDrivenOf returns the evaluator of one driven dimension's measured value.
//
// Lean proofs depend on this function; see _proofs/trace.json.
func certDrivenOf(d Dimension) (certDriven, error) {
	switch t := d.(type) {
	case *HorizontalDistance:
		return certDriven{d: d, eval: func(e *certEnv) (Interval, bool) {
			return isub(e.px(t.P2), e.px(t.P1)), true
		}}, nil
	case *VerticalDistance:
		return certDriven{d: d, eval: func(e *certEnv) (Interval, bool) {
			return isub(e.py(t.P2), e.py(t.P1)), true
		}}, nil
	case *Distance:
		return certDriven{d: d, eval: func(e *certEnv) (Interval, bool) {
			dx := isub(e.px(t.P1), e.px(t.P2))
			dy := isub(e.py(t.P1), e.py(t.P2))
			return isqrtNonNeg(iadd(isqr(dx), isqr(dy))), true
		}}, nil
	case *Angle:
		return certDriven{d: d, eval: func(e *certEnv) (Interval, bool) {
			eq := certAngle{l1: t.L1, l2: t.L2}
			ux, uy, vx, vy := eq.parts(e)
			cross := isub(imul(ux, vy), imul(uy, vx))
			dot := iadd(imul(ux, vx), imul(uy, vy))
			return atan2Box(cross, dot)
		}}, nil
	}
	return certDriven{}, uncertified(d)
}

// trig encloses the driver's sine and cosine over q when the driver is an
// angle; a driver of any other kind needs neither.
// Lean proofs depend on this function; see _proofs/trace.json.
func (sys *certSystem) trig(q Interval) (Interval, Interval, bool) {
	if !sys.driverAngle {
		return Interval{}, Interval{}, true
	}
	return sinCosRange(q)
}

func (sys *certSystem) eval(e *certEnv) []Interval {
	out := make([]Interval, 0, sys.m)
	return sys.evalInto(out, e)
}

// evalInto encloses every certified equation over e, appending the rows to out
// in equation order.
// Lean proofs depend on this function; see _proofs/trace.json.
func (sys *certSystem) evalInto(out []Interval, e *certEnv) []Interval {
	out = out[:0]
	for _, eq := range sys.eqs {
		out = eq.eval(e, out)
	}
	return out
}

func (sys *certSystem) jacobian(e *certEnv, col []int, n int) [][]Interval {
	J := make([][]Interval, sys.m)
	for i := range J {
		J[i] = make([]Interval, n)
	}
	var writer jacWriter
	sys.jacobianInto(J, e, col, nil, 0, &writer)
	return J
}

// jacobianInto fills J with the certified Jacobian at e. marks lets a reused
// matrix overwrite a cell on its first write in each epoch, without clearing
// every interval. Duplicate terms in one equation still accumulate in order.
// Lean proofs depend on this function; see _proofs/trace.json.
func (sys *certSystem) jacobianInto(J [][]Interval, e *certEnv, col []int, marks []uint8, epoch uint8, w *jacWriter) {
	width := 0
	if len(J) > 0 {
		width = len(J[0])
	}
	w.J = J
	w.col = col
	w.marks = marks
	w.epoch = epoch
	w.width = width
	w.row = 0
	for _, eq := range sys.eqs {
		eq.jac(e, w)
		w.row += eq.rows()
	}
}

// dq encloses ∂F/∂q, the derivative of every equation in the driving value.
func (sys *certSystem) dq(e *certEnv) []Interval {
	out := make([]Interval, 0, sys.m)
	for _, eq := range sys.eqs {
		out = eq.dq(e, out)
	}
	return out
}

func (sys *certSystem) side(e *certEnv) bool {
	for _, eq := range sys.eqs {
		if !eq.side(e) {
			return false
		}
	}
	return true
}

// krawczykMaxIter bounds the inflate-and-test loop. A box that has not closed
// by then is refused.
const krawczykMaxIter = 20

// krawczyk returns independently owned copies of both boxes.
func (sys *certSystem) krawczyk(xt []float64, Q Interval, qMid float64, free, col []int, ws *krawczykWorkspace) ([]Interval, []Interval, string) {
	k, x, why := sys.krawczykBoxes(xt, Q, qMid, free, col, ws)
	return slices.Clone(k), slices.Clone(x), why
}

// krawczykBoxes runs the Krawczyk test for the square system F(x, q) = 0 over every
// q in Q, around the float solution xt (solved at qMid ∈ Q). On success it
// returns K, an enclosure of every sketch variable (fixed ones degenerate, or
// their WithFixedBox interval), and X ⊇ K: for every q in Q exactly one
// solution lies in X, it lies in K, and it moves continuously with q. The
// boxes stay valid until the next use of ws. On failure it returns the reason.
//
// The test is the parametric form with F(x̃, Q) in place of the split
// F(x̃, q̃) + F_q·(Q − q̃): for a fixed q the image
// x̃ − Y·F(x̃, q) + (I − Y·F_x(X, q))·(X − x̃) lies inside
// K(X) = x̃ − Y·F(x̃, Q) + (I − Y·F_x(X, Q))·(X − x̃), so K(X) ⊂ int X proves the
// single-q Krawczyk inclusion for every q at once. That inclusion also proves Y
// and every Jacobian in F_x(X, Q) nonsingular, so the implicit function theorem
// gives the continuity. Every other parameter enters the same way: a ranged
// target is already an interval inside its equation, and a ranged fixed
// variable reads its interval in both F(x̃, ·) and F_x(X, ·), so the claims hold
// for every value of each parameter jointly with every q. The box is grown by
// ε-inflation (each pass widens the previous image by 10% plus a relative
// floor, always containing x̃) until the image falls strictly inside or the
// pass budget runs out.
//
// The sums of products in c, in I − Y·F_x(X, Q) and in K run in plain float
// arithmetic, and each is widened once by a bound on its rounding error
// (sumGain) instead of being rounded outward at every step. The soundness
// proof needs only that the results enclose the exact values, not how tightly.
// Lean proofs depend on this function; see _proofs/trace.json.
func (sys *certSystem) krawczykBoxes(xt []float64, Q Interval, qMid float64, free, col []int, ws *krawczykWorkspace) ([]Interval, []Interval, string) {
	n := len(free)
	point := ws.point
	for i, v := range xt {
		point[i] = pt(v)
	}
	// base is x̃ with every ranged fixed variable widened to its interval: the
	// residual, the Jacobian over X and the published box read every value of
	// the parameter, while Y is built at the float point alone.
	base := ws.base
	copy(base, point)
	for _, p := range sys.params {
		base[p.vi] = p.rng
	}

	// Y ≈ F_x(x̃, q̃)⁻¹, in plain float arithmetic: any matrix is admissible,
	// a good one only makes the test close.
	var sinM, cosM Interval
	if sys.driverAngle {
		if !(math.Abs(qMid) <= maxTrigArg) {
			return nil, nil, "the driving value is outside the certified trigonometric range"
		}
		// J0 only chooses the trial inverse Y. The inclusion test below uses
		// certified trigonometry for both F and the box Jacobian.
		s, c := math.Sincos(qMid)
		sinM, cosM = pt(s), pt(c)
	}
	e0 := &ws.e0
	e0.box, e0.q, e0.sinQ, e0.cosQ = point, pt(qMid), sinM, cosM
	J := ws.jac
	clearIntervalMatrix(J)
	clear(ws.marks)
	ws.epoch = 1
	sys.jacobianInto(J, e0, col, ws.marks, ws.epoch, &ws.writer)
	A := ws.a
	for i := range A {
		for j := range A[i] {
			A[i][j] = J[i][j].mid()
		}
	}
	Y, ok := invertMatrixInto(A, ws.elim, ws.inverse)
	if !ok {
		return nil, nil, "the Jacobian at the float solution is singular"
	}

	sinQ, cosQ, ok := sys.trig(Q)
	if !ok {
		return nil, nil, "the driving range is outside the certified trigonometric range"
	}
	eQ := &ws.eQ
	eQ.box, eQ.q, eQ.sinQ, eQ.cosQ = base, Q, sinQ, cosQ
	F := sys.evalInto(ws.f, eQ)
	// c = −Y·F(x̃, Q): the Newton correction, spread over the driving range.
	// Each row sums the rounded endpoint products in plain float arithmetic and
	// widens the sums once by their rounding bound (sumGain).
	c := ws.c
	gc := sumGain(len(F) + 2)
	for i := range c {
		lo, hi, t := 0.0, 0.0, 0.0
		for j, f := range F {
			y := Y[i][j]
			a := float64(y * f.Lo)
			b := float64(y * f.Hi)
			if a > b {
				a, b = b, a
			}
			lo -= b
			hi -= a
			t += max(-a, b)
		}
		e := up(up(float64(t*gc)) + float64(float64(2*len(F)+4)*0x1p-1074))
		c[i] = Interval{down(lo - e), up(hi + e)}
		if !c[i].isFinite() {
			return nil, nil, "the residual enclosure is not finite"
		}
	}

	Z := ws.z
	copy(Z, c)
	X := ws.x
	copy(X, base)
	D := ws.d
	K := ws.k
	for iter := 0; iter < krawczykMaxIter; iter++ {
		for j, vi := range free {
			z := Z[j]
			w := z.Hi - z.Lo
			tiny := 1e-15 * (1 + math.Abs(xt[vi]))
			z = Interval{min(z.Lo-0.1*w-tiny, 0), max(z.Hi+0.1*w+tiny, 0)}
			X[vi] = Interval{down(xt[vi] + z.Lo), up(xt[vi] + z.Hi)}
			D[j] = isub(X[vi], pt(xt[vi]))
		}
		eX := &ws.eX
		eX.box, eX.q, eX.sinQ, eX.cosQ = X, Q, sinQ, cosQ
		if !sys.side(eX) {
			return nil, nil, "an angle's direction condition does not hold over the box"
		}
		ws.epoch++
		if ws.epoch == 0 {
			clear(ws.marks)
			ws.epoch = 1
		}
		clearIntervalMatrix(J)
		sys.jacobianInto(J, eX, col, ws.marks, ws.epoch, &ws.writer)
		// rows lists, column by column, the Jacobian rows this pass marked; an
		// unmarked cell is an exact structural zero.
		rows, starts := ws.rows[:0], ws.starts
		for j := 0; j < n; j++ {
			starts[j] = len(rows)
			for k := 0; k < n; k++ {
				if ws.marks[k*n+j] == ws.epoch {
					rows = append(rows, k)
				}
			}
		}
		starts[n] = len(rows)
		ws.rows = rows
		// Row i of K is x̃_i + c_i + Σ_j C_ij·D_j with C_ij = δ_ij − Σ_k Y_ik·JX_kj.
		// Both sums run in plain float arithmetic. A cell's float sum [lo, hi]
		// misses the exact one by at most its rounding bound e_ij, so
		// C_ij·D_j lies in [lo, hi]·D_j widened by e_ij·|D_j|. The row's own
		// rounding and every cell's e_ij·|D_j| are charged together, once:
		// kt carries the row's term magnitudes and s the cells' (t·|D_j|).
		// A cell's magnitude sum starts at 2^-990 so that it also covers the
		// cell's underflow, which does not scale with |D_j|.
		terms := 0
		for j := 0; j < n; j++ {
			terms = max(terms, starts[j+1]-starts[j])
		}
		g := sumGain(max(terms+1, n+1) + 2)
		inside := true
		for i := 0; i < n; i++ {
			Yi := Y[i]
			klo, khi := c[i].Lo, c[i].Hi
			kt := max(-klo, khi)
			s := 0.0
			for j := 0; j < n; j++ {
				lo, hi, t := 0.0, 0.0, 0x1p-990
				if i == j {
					lo, hi, t = 1, 1, 1
				}
				for _, k := range rows[starts[j]:starts[j+1]] {
					y, jk := Yi[k], J[k][j]
					a := float64(y * jk.Lo)
					b := float64(y * jk.Hi)
					if a > b {
						a, b = b, a
					}
					lo -= b
					hi -= a
					t += max(-a, b)
				}
				d := D[j]
				p1 := float64(lo * d.Lo)
				p2 := float64(lo * d.Hi)
				p3 := float64(hi * d.Lo)
				p4 := float64(hi * d.Hi)
				pl, ph := min(p1, p2, p3, p4), max(p1, p2, p3, p4)
				klo += pl
				khi += ph
				kt += max(-pl, ph)
				s += float64(t * max(-d.Lo, d.Hi))
			}
			e := up(up(float64((kt+s)*g)) + float64(float64(4*n+8)*0x1p-1074))
			xi := xt[free[i]]
			K[i] = Interval{down(xi + down(klo-e)), up(xi + up(khi+e))}
			if !K[i].isFinite() {
				return nil, nil, "the Krawczyk image is not finite"
			}
			if !K[i].strictlyInside(X[free[i]]) {
				inside = false
			}
		}
		if inside {
			out := ws.result
			copy(out, base)
			for i, vi := range free {
				out[vi] = K[i]
			}
			return out, X, ""
		}
		for i, vi := range free {
			Z[i] = isub(K[i], pt(xt[vi]))
		}
	}
	return nil, nil, "the contraction test did not close"
}

// sumGain is the factor krawczykBoxes multiplies a float magnitude sum by to bound
// the rounding error of left-to-right float sums of at most terms-2 terms, each
// exact or one product rounded to nearest (A160): 1.25·terms·2^-53, exact for
// terms below 2^50.
//
// Lean proofs depend on this function; see _proofs/trace.json.
func sumGain(terms int) float64 {
	return float64(terms) * 0x1p-53 * 1.25
}

// invertMatrix inverts A by Gauss–Jordan elimination with partial pivoting,
// reporting false on a zero pivot or a non-finite result. It is the float
// approximate inverse the Krawczyk test needs, never a certified quantity.
func invertMatrix(A [][]float64) ([][]float64, bool) {
	n := len(A)
	M := make([][]float64, n)
	for i := range M {
		M[i] = make([]float64, 2*n)
		copy(M[i], A[i])
		M[i][n+i] = 1
	}
	for col := 0; col < n; col++ {
		p := col
		for r := col + 1; r < n; r++ {
			if math.Abs(M[r][col]) > math.Abs(M[p][col]) {
				p = r
			}
		}
		if !(math.Abs(M[p][col]) > 0) {
			return nil, false
		}
		M[col], M[p] = M[p], M[col]
		inv := 1 / M[col][col]
		for j := range M[col] {
			M[col][j] *= inv
		}
		for r := 0; r < n; r++ {
			if r == col || M[r][col] == 0 {
				continue
			}
			f := M[r][col]
			for j := range M[r] {
				M[r][j] -= f * M[col][j]
			}
		}
	}
	Y := make([][]float64, n)
	for i := range Y {
		Y[i] = M[i][n:]
		for _, v := range Y[i] {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return nil, false
			}
		}
	}
	return Y, true
}

func invertMatrixInto(A, M, Y [][]float64) ([][]float64, bool) {
	n := len(A)
	for i := range n {
		copy(M[i], A[i])
		clear(M[i][n:])
		M[i][n+i] = 1
	}
	for col := range n {
		p := col
		for r := col + 1; r < n; r++ {
			if math.Abs(M[r][col]) > math.Abs(M[p][col]) {
				p = r
			}
		}
		if !(math.Abs(M[p][col]) > 0) {
			return nil, false
		}
		M[col], M[p] = M[p], M[col]
		inv := 1 / M[col][col]
		for j := range M[col] {
			M[col][j] *= inv
		}
		for r := 0; r < n; r++ {
			if r == col || M[r][col] == 0 {
				continue
			}
			f := M[r][col]
			for j := range M[r] {
				M[r][j] -= f * M[col][j]
			}
		}
	}
	for i := range n {
		for j := range n {
			v := M[i][n+j]
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return nil, false
			}
			Y[i][j] = v
		}
	}
	return Y, true
}
