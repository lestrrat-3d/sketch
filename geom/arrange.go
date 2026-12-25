package geom

import (
	"cmp"
	"context"
	"math"
	"slices"
	"sort"
)

// Regions builds the planar arrangement of the given open curves (lines and
// arcs) and closed primitives (circles and ellipses), splitting every curve at
// its bare crossings with the others, and returns the minimal bounded regions
// — each an outer boundary plus any holes, with a net area and source-curve
// back-references — together with self-intersection signals.
//
// SourceIndex on a returned BoundaryEdge indexes curves for an open curve, or
// len(curves)+k for the k-th entry of closed. The arrangement is built on an
// adaptive polyline sampling of each curve, so a region's topology is exact for
// well-separated geometry; areas of line/arc/circle regions are computed in
// closed form (sampling-independent).
//
// Two curves on the SAME carrier (same centre and radius) that share exactly ONE
// span of it, at least one of them stopping short of the full turn, report that
// span under a single SourceIndex — the lower of the pair's two input positions.
// The higher-indexed curve emits no edge there, and the rest of it is arranged as
// usual. Closed curves index after every open one, so a circle never takes a span
// from an arc. Two LINES on one carrier that overlap in a span of positive length
// are resolved the same way — the shared wall of two outlines drawn edge to edge —
// when both lie on a closed loop of curves joined end to end through shared *Point
// values and are not two edges of one simple loop. A line that dangles from such a
// loop, an open run that doubles back over itself, and a single loop that doubles
// back over its own edge are left Degenerate instead. Every other same-carrier
// overlap is left Degenerate with nothing suppressed — neither curve loses a span to
// the other, but neither is guaranteed an edge in the returned regions either, since
// coincident edges can be walked only once and the coincidence can destroy the
// region outright: two curves sharing more than one disjoint span, two that each
// cover the full turn, carriers equal only to within the near-tangency band (for
// lines, the vertex-merge band) rather than at round-off, and a span whose two ends
// do not come out of the split as distinct bounds of both curves.
//
// Input order decides which of the two is named, and everything this report says
// about that span follows from the naming. Among the outputs that move are the
// SourceIndex, TStart/TEnd, the Whole flag, the Polyline, how the boundary is cut into
// edges, which sources appear on the boundary at all, and the number and area of the
// regions returned; that is a set of examples, not an inventory.
// Treat the whole report for such a scene as
// order-dependent, and read the span's source off the edge rather than looking for a
// source you expect.
func Regions(curves []Curve, closed []ClosedCurve, opts ...Option) *Arrangement {
	cfg := arrangeConfig{}
	for _, o := range opts {
		o(&cfg)
	}
	return regionsWithBudget(curves, closed, cfg, nil)
}

// RegionsBounded builds an arrangement while charging work, records, and
// estimated allocation bytes before each unit begins. The shared caller budget
// must be safe for all concurrent calls that use it. A refusal returns no
// arrangement and preserves the callback's error. The arrangement also stops
// with ErrArrangementLimit at its own total work, record and byte limits; use
// [WithBoundedLimits] to state other ones.
func RegionsBounded(ctx context.Context, curves []Curve, closed []ClosedCurve,
	charge func(work, records, bytes uint64) error, opts ...Option) (*Arrangement, error) {
	return regionsBounded(ctx, curves, closed, charge, false, opts...)
}

// RegionsBoundedSnapshot uses the finite limits of the bounded profile snapshot
// class. It captures the input after its first successful charge, before any
// further charge. It shares the arrangement and accounting of RegionsBounded.
func RegionsBoundedSnapshot(ctx context.Context, curves []Curve, closed []ClosedCurve,
	charge func(work, records, bytes uint64) error) (*Arrangement, error) {
	if ctx == nil || charge == nil || len(curves)+len(closed) > boundedSnapshotMaxCurves {
		return nil, ErrArrangementLimit
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := charge(2048, boundedSnapshotCaptureRecords, 1<<17); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	frozen, err := freezeBoundedScene(curves, closed)
	if err != nil {
		return nil, err
	}
	arr, err := regionsBounded(ctx, frozen.open, frozen.closed, charge, true)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !frozen.matches(curves, closed) {
		return nil, ErrArrangementLimit
	}
	return arr, nil
}

func regionsBounded(ctx context.Context, curves []Curve, closed []ClosedCurve,
	charge func(work, records, bytes uint64) error, snapshot bool, opts ...Option) (*Arrangement, error) {
	if ctx == nil || charge == nil {
		return nil, ErrArrangementLimit
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg := arrangeConfig{}
	for _, o := range opts {
		o(&cfg)
	}
	budget := &arrangeBudget{
		contextErr: ctx.Err,
		charge: func(n uint64) error {
			return charge(n, 0, 0)
		},
		resources: func(records, bytes uint64) error {
			return charge(0, records, bytes)
		},
		limitErr: ErrArrangementLimit,
	}
	if l := cfg.limits; l != nil {
		budget.workLimit, budget.recordLimit, budget.byteLimit = l.work, l.records, l.bytes
		budget.customLimits = true
	}
	budget.batched = cfg.batched
	if snapshot {
		budget.workLimit, budget.recordLimit, budget.byteLimit = 1<<25, 1<<18, 1<<26
		budget.snapshotClass = true
		budget.spent, budget.records, budget.bytes = 2048, boundedSnapshotCaptureRecords, 1<<17
		if len(curves)+len(closed) > boundedSnapshotMaxCurves {
			return nil, ErrArrangementLimit
		}
		finitePoint := func(p *Point) bool { return p != nil && finitePt([2]float64{p.X, p.Y}) }
		for _, curve := range curves {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if err := charge(1, 0, 0); err != nil {
				return nil, err
			}
			budget.spent++
			switch c := curve.(type) {
			case *Line:
				if c == nil || !finitePoint(c.Start) || !finitePoint(c.End) {
					return nil, ErrArrangementLimit
				}
			case *Arc:
				if c == nil || !finitePoint(c.Center) || !finitePoint(c.Start) || !finitePoint(c.End) {
					return nil, ErrArrangementLimit
				}
			default:
				return nil, ErrArrangementLimit
			}
		}
		for _, curve := range closed {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if err := charge(1, 0, 0); err != nil {
				return nil, err
			}
			budget.spent++
			c, ok := curve.(*Circle)
			if !ok || c == nil || !finitePoint(c.Center) || math.IsNaN(c.Radius) || math.IsInf(c.Radius, 0) {
				return nil, ErrArrangementLimit
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	var arr *Arrangement
	var err error
	func() {
		defer func() {
			if v := recover(); v != nil {
				if abort, ok := v.(arrangeAbort); ok {
					arr, err = nil, abort.err
					return
				}
				panic(v)
			}
		}()
		arr = regionsWithBudget(curves, closed, cfg, budget)
	}()
	return arr, err
}

func regionsWithBudget(curves []Curve, closed []ClosedCurve, cfg arrangeConfig, budget *arrangeBudget) *Arrangement {
	return regionsWithBudgetPairFilter(curves, closed, cfg, budget, true)
}

func regionsWithBudgetPairFilter(curves []Curve, closed []ClosedCurve, cfg arrangeConfig, budget *arrangeBudget, filter bool) *Arrangement {
	a := newArrangerWithBudget(curves, closed, cfg, budget)
	a.densify()
	a.intersectWithLinePairFilter(filter)
	a.nearMissGuard()
	a.split()
	a.certifyLineLineCrossings()
	a.certifyLineCircleCrossings()
	// The line-line tokens are not judged again after prune: only loose ends can go
	// missing there.
	a.prune()
	a.certifyLineCircleCrossings()
	a.buildGraph()
	return a.extract()
}

// RegionsLinesBounded arranges at most 64 finite line sources. The charge
// callback accounts for work before it begins. A failed call returns no
// arrangement; the callback's error is returned unchanged.
func RegionsLinesBounded(ctx context.Context, curves []Curve, charge func(uint64) error) (out *Arrangement, err error) {
	if ctx == nil || charge == nil {
		return nil, ErrUnsupportedLineScene
	}
	if len(curves) > 64 {
		return nil, ErrUnsupportedLineScene
	}
	b := &arrangeBudget{contextErr: ctx.Err, charge: charge}
	defer func() {
		if v := recover(); v != nil {
			if abort, ok := v.(arrangeAbort); ok {
				out, err = nil, abort.err
				return
			}
			panic(v)
		}
	}()
	for _, c := range curves {
		b.step(1)
		line, ok := c.(*Line)
		if !ok || line == nil || line.Start == nil || line.End == nil ||
			!finitePt([2]float64{line.Start.X, line.Start.Y}) ||
			!finitePt([2]float64{line.End.X, line.End.Y}) {
			return nil, ErrUnsupportedLineScene
		}
	}
	a := newArrangerWithBudget(curves, nil, arrangeConfig{}, b)
	a.densify()
	a.intersect()
	a.nearMissGuard()
	a.split()
	a.certifyLineLineCrossings()
	// Only lines are admitted, so no line-circle token can exist here.
	a.prune()
	a.buildGraph()
	out = a.extract()
	b.step(1)
	return out, nil
}

// Option configures Regions.
type Option func(*arrangeConfig)

type arrangeConfig struct {
	vertexMerge float64 // 0 => derived from the scene scale
	segsPerTurn int     // 0 => adaptive from the scene scale
	faceGraph   bool    // publish Arrangement.FaceGraph
	limits      *boundedLimits
	batched     bool // charge RegionsBounded in batches
}

type boundedLimits struct{ work, records, bytes uint64 }

// WithBoundedLimits replaces the total work, record and byte limits of
// [RegionsBounded]. Each value is the most that call may charge; zero allows
// nothing. The limits do not change which regions a successful call returns.
// [Regions] has no limits and ignores this option.
func WithBoundedLimits(work, records, bytes uint64) Option {
	return func(c *arrangeConfig) {
		c.limits = &boundedLimits{work: work, records: records, bytes: bytes}
	}
}

// WithBatchedCharges lets [RegionsBounded] combine work charges, so that it calls
// the charge callback less often. Use it only when the callback enforces plain
// totals: it adds up what it is charged and refuses once a total would pass its
// limit, whatever the size or order of the charges. The totals of a successful call,
// and so the totals that admit it, are the same with and without this option.
//
// A charge may then cover any amount of work. A scan charges up to 256 entries
// before it reads them, and charges the records of the entries it keeps after, so it
// can read up to 256 entries before a record limit stops it. When more than one
// limit is too low, the option may change which of them is reported, and a refused
// call may have charged a different amount. [Regions] ignores this option.
func WithBatchedCharges() Option {
	return func(c *arrangeConfig) { c.batched = true }
}

// WithVertexMerge overrides the distance below which two arrangement points are
// treated as one vertex. Zero (the default) derives it from the scene size.
func WithVertexMerge(eps float64) Option {
	return func(c *arrangeConfig) { c.vertexMerge = eps }
}

// WithSegmentsPerTurn overrides the number of straight segments a full circle
// (or 2π of arc/ellipse) is sampled into. Zero (the default) chooses adaptively.
func WithSegmentsPerTurn(n int) Option {
	return func(c *arrangeConfig) { c.segsPerTurn = n }
}

// source carries enough of an input curve to evaluate a point at a natural
// parameter t∈[0,1] and the exact area contribution of one of its fragments.
type source struct {
	kind   srcKind
	closed bool
	// line
	ax, ay, bx, by float64
	// arc / circle / ellipse
	cx, cy      float64
	r           float64 // arc/circle radius
	phi0, sweep float64 // arc start angle and signed sweep (circle: 0, 2π)
	rx, ry, rot float64 // ellipse
	// elliptical arc: the exact boundary points, used to pin t=0/t=1 (the
	// eccentric-angle sampling would otherwise project an off-ellipse endpoint).
	pinEnds            bool
	e0x, e0y, e1x, e1y float64
	// conic: the rational-quadratic-Bézier control points and apex weight
	// w = rho/(1−rho). The bulge uses these directly via the closed form.
	conStart, conApex, conEnd [2]float64
	conW                      float64
	// spline: control-point coordinates for Cox–de Boor evaluation.
	ctrl [][2]float64
	// fit-point spline: a prebuilt natural-cubic interpolant (the tridiagonal
	// solve runs once when the source is created, then is reused per sample).
	fitEval *fitEvaluator
	// NURBS: the general rational B-spline (degree/knots/weights/control). The
	// natural parameter t in [0, 1] maps linearly across the knot domain.
	nurbs *NURBS
	// extent is THIS source's own bounding-box extent, measured over its sampled
	// polyline by densify with the same formula the scene scale uses. It is the
	// SOURCE-LOCAL yardstick the identity band is stated in (vertexCertifies,
	// endpointReproduces), so that band is a property of the curve under test and
	// cannot be widened by geometry drawn somewhere else. Zero for a source that
	// samples to a single point (a degenerate one contributes no segments), which
	// admits only an exact match — the same conservative choice polylineChordAt
	// makes for a vertex with no chord.
	extent float64
}

type srcKind int

const (
	srcLine srcKind = iota
	srcArc
	srcCircle
	srcEllipse
	srcEllipticalArc // an ellipse restricted to an eccentric-angle sweep
	srcConic         // a rational quadratic Bézier (open; convex-hull-bounded, cannot self-cross)
	srcSpline        // a clamped cubic B-spline (open; may self-cross)
	srcClosedSpline  // a periodic cubic B-spline (closed loop; may self-cross)
	srcFitSpline     // a natural-cubic interpolating spline (open; may self-cross)
	srcNURBS         // a general clamped rational B-spline (open; may self-cross)
	srcDegenerate    // unsupported / nil input; contributes no geometry
)

// at returns the source point at natural parameter t.
func (s *source) at(t float64) [2]float64 {
	switch s.kind {
	case srcLine:
		return [2]float64{s.ax + t*(s.bx-s.ax), s.ay + t*(s.by-s.ay)}
	case srcArc:
		ang := s.phi0 + t*s.sweep
		return [2]float64{s.cx + s.r*math.Cos(ang), s.cy + s.r*math.Sin(ang)}
	case srcCircle:
		ang := 2 * math.Pi * t
		return [2]float64{s.cx + s.r*math.Cos(ang), s.cy + s.r*math.Sin(ang)}
	case srcEllipticalArc:
		return s.ellipsePoint(s.phi0 + t*s.sweep)
	case srcConic:
		return s.conicPoint(t)
	case srcSpline:
		// control-point count is guaranteed valid by the source builder.
		x, y, _ := EvalCubicBSpline(s.ctrl, t)
		return [2]float64{x, y}
	case srcClosedSpline:
		x, y, _ := EvalPeriodicCubicBSpline(s.ctrl, t)
		return [2]float64{x, y}
	case srcFitSpline:
		return s.fitEval.at(t)
	case srcNURBS:
		lo, hi := s.nurbs.domain()
		x, y := s.nurbs.Eval(lo + (hi-lo)*t)
		return [2]float64{x, y}
	default: // ellipse
		return s.ellipsePoint(2 * math.Pi * t)
	}
}

// ellipsePoint evaluates the source's ellipse at eccentric angle ang.
func (s *source) ellipsePoint(ang float64) [2]float64 {
	return ellipsePointAt(s.cx, s.cy, s.rx, s.ry, s.rot, ang)
}

// conicPoint evaluates the source's rational quadratic Bézier at parameter t.
func (s *source) conicPoint(t float64) [2]float64 {
	return conicEvalRaw(s.conStart, s.conApex, s.conEnd, s.conW, t)
}

// differential returns the first and second derivatives of the source's position
// with respect to its natural parameter t, for the kinds with a closed-form
// tangent/curvature (line/circle/arc). ok=false for the sampled-only kinds
// (ellipse/spline/elliptical-arc), which keep chord-based half-edge ordering. This
// is the exact local geometry the analytic port ordering needs at a shared vertex,
// where chord directions tie (a tangency) and would branch-swap the face walk.
func (s *source) differential(t float64) ([2]float64, [2]float64, bool) {
	switch s.kind {
	case srcLine:
		return [2]float64{s.bx - s.ax, s.by - s.ay}, [2]float64{0, 0}, true
	case srcCircle:
		ang := 2 * math.Pi * t
		w := 2 * math.Pi
		sin, cos := math.Sin(ang), math.Cos(ang)
		d1 := [2]float64{-w * s.r * sin, w * s.r * cos}
		d2 := [2]float64{-w * w * s.r * cos, -w * w * s.r * sin}
		return d1, d2, true
	case srcArc:
		ang := s.phi0 + t*s.sweep
		w := s.sweep
		sin, cos := math.Sin(ang), math.Cos(ang)
		d1 := [2]float64{-w * s.r * sin, w * s.r * cos}
		d2 := [2]float64{-w * w * s.r * cos, -w * w * s.r * sin}
		return d1, d2, true
	}
	return [2]float64{}, [2]float64{}, false
}

// tinySeg is one straight segment of a source's polyline, tagged with the
// source and the natural parameters at its endpoints.
type tinySeg struct {
	src    int
	pa, pb float64
	ax, ay float64
	bx, by float64
	cuts   []cut // segment-local crossings that split it
}

// cut is a crossing that splits a tiny segment at segment-local parameter t, with
// the EXACT crossing point (px,py). A sampled crossing stores the segment
// intersection point (identical to chord interpolation, so the sampled path is
// unchanged); an ANALYTIC crossing stores the exact curve intersection point, so
// two sources cut at the same event canonicalize to ONE vertex (chord
// interpolation of two different sources' params would otherwise miss).
type cut struct {
	t           float64
	px, py      float64
	cross       *LineLineCrossing
	circleCross *LineCircleCrossing
	// exact is true when this cut came from the closed-form kernel (an analytic
	// crossing), so t is the true source parameter and px,py the true intersection
	// point. It is false for a SAMPLED cut, whose t is interpolated between two
	// sample params and whose point is the chord-chord intersection — off the true
	// curve by the chord sagitta. It propagates to BoundaryEdge.TExact so a consumer
	// can tell a trustworthy parameter range from a sampling-accurate one.
	exact bool
	// srcEnd is the boundary's PROVENANCE: true only for a bound that IS the source
	// curve's own domain end (an open curve's endpoint, or a closed curve's seam),
	// false for a bound a cut or a distance weld put there. It propagates to
	// BoundaryEdge.Whole, which is exactly "both of my bounds are the curve's own
	// ends" — a structural fact known when the boundary is built, never re-derived by
	// comparing a parameter against 0/1 afterwards (no float compare can tell "this
	// bound IS the endpoint" from "this bound is a crossing that landed very near
	// it"). Only split's two synthetic segment-endpoint bounds can carry it; every
	// real cut leaves it false.
	srcEnd bool
}

// arranger holds the working state of one Regions call.
type arranger struct {
	budget  *arrangeBudget
	sources []source
	segs    []tinySeg
	// segDev is the PROVEN upper bound, per tiny segment, on how far its source
	// departs from that segment's own chord over the segment's parameter span —
	// +Inf for a span no bound could be proven for. densify fills it; nearMissGuard
	// is its only reader. See geom/near_miss.go.
	segDev []float64
	cfg    arrangeConfig
	scale  float64
	merge  float64

	verts vertexTable
	edges []arrEdge // undirected arrangement edges
	// pruned holds the edges prune dropped, in the order it dropped them. They
	// bound no face, so the region pass is done with them — but they are exactly
	// the open runs Chains publishes, so they are kept rather than discarded. See
	// buildChains.
	pruned []arrEdge
	// dedupPlan is the coincident-line collapse buildGraph applied, kept for the face
	// graph's covering sets. Nothing else reads it.
	dedupPlan *coincidentDedupPlan
	halfs     []halfEdge // directed half-edges (two per edge)
	// cycleOf maps a half-edge to the face-walk cycle that traverses it, filled by
	// extract. Only the chain pass reads it.
	cycleOf []int

	selfX     [][2]float64     // self-intersection points
	selfXc    map[int]struct{} // components that self-intersect
	notSimple map[int]struct{} // core components that are NOT a simple closed loop (some vertex degree != 2)
	core      []bool           // per source: part of the cycle-bearing core (not a dangling spur)
	comp      []int            // per source: core component id, or -1 if not core
	degen     []degenRecord    // degenerate (collinear-overlap / unresolvable) conditions
	degenSet  bool

	// Analytic-arrangement state (increment 2): the events the analytic
	// classification found for each handled pair (so a distance-weld between the
	// pair's sample vertices can be audited against them), and a per-source segment
	// index for mapping an analytic event's source parameter to the tiny segment it
	// cuts. events holds only pairs that MEET: a handled pair the kernel found apart
	// has no key, and every reader treats a missing key as an empty event list. Which
	// pairs are handled is not stored at all — see handled.
	events     map[[2]int][]xEvent
	sourceSegs [][]int
	// Circle witnesses share one conservative full-carrier box per source;
	// retaining a fresh copy on every secant would cost cubic space.
	circleBounds                         [][4]float64
	circleBoundsReady, circleBoundsValid bool

	// segBoxes is every tiny segment's reach-expanded bounding box (see
	// arrange_broad_phase.go), computed once on first use and shared by
	// candidatePairs' sweep and sampledCrossingsExplained's box reject so neither
	// pays for it twice. sourceBoxes is their union per source, used to reject a
	// whole source pair before sampledCrossingsExplained scans its segment pairs.
	// Filled by segBoxCache and sourceBoxCache.
	segBoxes, sourceBoxes []segBox

	// Curve/curve crossings the incidence certificate REFUSED, so the pair fell back
	// to the sampled path (see analyticCrossingsCertified), and the contacts the
	// SAMPLED loop actually recorded between two sources — a crossing it found, or a
	// weld of their sample vertices. The fallback is only sound while the sampled map
	// represents those crossings; where it does not, the map is fused and no fragment
	// of the affected component may report an exact parameter. refuseExactOnFusedMap
	// compares the two and fills exactRefused. deferredCross has a second reader:
	// extract's discarded-cycle scan consults it alongside events, because a
	// deferred crossing loses the same face a certified one does and this is the
	// only ledger carrying it.
	deferredCross   map[[2]int][]xEvent
	sampledContacts map[[2]int][][2]float64

	// exactRefused withdraws exact authority per SOURCE: split() forces every bound of
	// such a source to exact:false, whatever its own cut records say. Nil when nothing
	// is refused (the common case).
	exactRefused []bool

	// exactAllowed gates EVERY exact bound this arrangement emits, ahead of any
	// per-source or per-pair reasoning. It starts true only when every source is
	// a line, circle or arc. certifyFitCircleScene can also set it for its narrow
	// fit-spline/root-circle scene after proving every pair contact on or outside
	// the root circle. Fragments below that circle remain inexact. buildPairLedger
	// can also set it for a scene whose only free-form sources are fit splines, when
	// every pair of a spline with another source is proven disjoint or endpoint-only.
	// Other free-form scenes publish no exact bound anywhere.
	//
	// A free-form source reaches the planar map only as chords, so a curve with a lobe
	// between two consecutive samples can cross another curve entirely between them
	// (measured on a knot-clustered degree-3 NURBS at the default sampling: a
	// midpoint-sampled deviation of 2.1e-05 against a true 4.7e-01 maximum deviation on
	// the same segment). That crossing is missing from the map, the regions it separates
	// FUSE, and the analytic pairs of the same scene — certified on their own merits and
	// cut exactly — then publish the fused map with every bound exact.
	//
	// nearMissGuard now reports that fusion as Degenerate, from the per-segment
	// deviation bounds in segDev, but it does NOT certify the crossing set where it
	// stays silent: an approach beside a contact the sampled map already recorded is
	// excused, and a free-form crossing's parameter is a sampled one whatever the
	// topology. So exactness keeps the SOURCE-KIND gate, which needs no threshold and no
	// estimate; in an all-analytic scene there is no sampled-only pair to reason about
	// at all, and the only remaining reconciliation is the refused-crossing one below,
	// whose bound errs toward withdrawing exactness.
	//
	// What it costs is exactness on the analytic sources sharing a scene with a
	// free-form one. Topology, areas and the reported parameter ranges are untouched,
	// and an all-analytic scene is unaffected. Lifting it needs a sampler that certifies
	// its own deviation per source — a separate change to densify, not a wider estimate
	// here.
	exactAllowed bool
	// exactVeto records that a source was dropped or the scene overflowed, which
	// withholds exact bounds scene-wide and which no certificate may lift.
	exactVeto bool
	// ledger holds the pair verdicts of a scene with fit splines (see
	// arrange_pair_ledger.go). ledgerOn is true once buildPairLedger lifted the
	// source-kind gate on their strength.
	ledger   map[[2]int]pairEntry
	ledgerOn bool
	// fitExactAbove keeps fragments below a certified root-circle crossing
	// sampled when neighbouring teeth meet inside the root circle.
	fitExactAbove map[int]float64
	// specialHandled holds pairs certified by the bounded fit/circle scene proof.
	specialHandled map[[2]int]struct{}

	// Certified analytic tangency contacts (increment 3): the exact points where
	// the rotation system must order coincident-tangent ports by curvature instead
	// of by chord direction. Used ONLY at these vertices — at a sampled crossing the
	// edges are chords, so chord ordering (not exact tangents) matches the geometry
	// the face walk traverses.
	exactPortVerts [][2]float64

	// overlaps holds one record per resolved coincident-carrier overlap (see
	// resolveCoincidentOverlap and docs/coincident-carrier-resolution-design.md), and
	// suppressed indexes them by LOSING source so split() can find a fragment's
	// windows in one lookup. A single source can lose against several different named
	// sources (e.g. one hub circle coincident with every tooth's root arc in a gear),
	// so each source maps to a slice of records.
	overlaps   []coincidentOverlap
	suppressed map[int][]int
}

// coincidentOverlap is one resolved coincident-carrier overlap: the pair, the
// window's two boundary points (where BOTH sources were cut), the angular window
// suppressed on the losing source, and a locator for the degeneracy flag should the
// resolution be withdrawn.
//
// refused is written by certifySuppression, which runs inside split() with the
// emitted fragments in hand: the window is a CLAIM at analytic-pass time, and only
// the fragments split actually produces can settle whether it holds. A refused
// record suppresses nothing, so the losing source emits its coincident span exactly
// as it did before this design, and the pair is flagged degenerate like any other
// out-of-scope overlap.
type coincidentOverlap struct {
	named, losing int
	loX, loY      float64
	hiX, hiY      float64
	// repX/repY is the event's own window MIDPOINT — never a cut site, only where
	// flagDegenerate points when the resolution is withdrawn.
	repX, repY float64
	win        suppressionWindow
	refused    bool
}

// suppressionWindow is the span of a LOSING source that a resolved coincident-carrier
// overlap omits from split()'s emitted edges. covers reports whether the losing
// source s, at natural parameter p, lies inside it. The window is an angularWindow
// for a circular carrier and a paramWindow for a line carrier.
type suppressionWindow interface {
	covers(s *source, p float64) bool
}

// paramWindow is a suppression range on a LINE source that shares its carrier with a
// lower-indexed line: the closed range [lo, hi] of the losing line's own natural
// parameter. A line's parameter is linear and never wraps, so the range needs none of
// the angle-space bookkeeping angularWindow carries. It is tested exactly, with no
// slop, for the reason angularWindow.contains gives.
type paramWindow struct {
	lo, hi float64
}

func (w paramWindow) covers(_ *source, p float64) bool {
	return p >= w.lo && p <= w.hi
}

// covers evaluates s at p and tests that point (see contains).
func (w angularWindow) covers(s *source, p float64) bool {
	pt := s.at(p)
	return w.contains(pt[0], pt[1])
}

// angularWindow is a suppression range on a source that shares a coincident carrier
// with a lower-indexed source: the portion of the source's own sweep, expressed as
// an absolute angle around the shared carrier's center (so it needs no per-source
// natural-parameter sign/wrap bookkeeping — the two sources sweep independently and
// a closed carrier's parameter range wraps through its seam, while the angle is one
// quantity both agree on; see step 3 of "Resolution" in
// docs/coincident-carrier-resolution-design.md), to omit from split()'s emitted
// edges.
type angularWindow struct {
	cx, cy       float64
	angLo, width float64
}

// contains reports whether the point (x,y) — evaluated on the shared carrier —
// falls inside the window, wrapping by a full turn.
//
// The window is tested EXACTLY, with no outward slop, and the asymmetry is
// load-bearing. A fragment that genuinely lies inside the window is separated from
// either end of it by at least half its own angular extent, because both window
// boundaries are boundaries of the losing source's own emitted fragments, so no
// emitted fragment straddles one — and it therefore needs no margin to be
// recognised. That premise is not predicted, it is CHECKED against the emitted
// fragments themselves: certifySuppression withdraws any window whose two
// boundaries did not survive split's dedup as distinct shared fragment bounds, so a
// window that survives to be tested here has the property this test needs.
// A fragment OUTSIDE the window, by contrast, can sit arbitrarily close to it: the
// losing source's own gap beyond the overlap is a real span of any width, and it is
// the only thing left to close a region when the overlap covers nearly the whole
// carrier. An outward slop of arcParamEps deleted exactly that fragment for every
// gap up to twice it, taking the region with it and leaving nothing flagged.
//
// The point handed in must be the source EVALUATED at the fragment's parameter
// midpoint, never the midpoint of the fragment's chord: a fragment spanning half a
// circle has its chord midpoint AT the carrier centre, where the angle this test
// reads is meaningless (see fragmentSuppressed).
func (w angularWindow) contains(x, y float64) bool {
	ang := math.Atan2(y-w.cy, x-w.cx)
	d := math.Mod(ang-w.angLo, 2*math.Pi)
	if d < 0 {
		d += 2 * math.Pi
	}
	return d <= w.width
}

// arrEdge is an undirected arrangement edge between two canonical vertices,
// carrying its source and the natural param range along that source.
type arrEdge struct {
	u, v             int
	src              int
	pu, pv           float64
	crossU, crossV   *LineLineCrossing
	circleU, circleV *LineCircleCrossing
	// exactU/exactV report whether the param at that end is the true source
	// parameter (an analytic cut, a sample vertex, or the curve's own endpoint)
	// rather than a sampled crossing's interpolated one. See cut.exact — and note
	// split ANDs in vertexCertifies, so a bound whose graph vertex is not where the
	// bound says it is (a distance weld, however it was chained) is never exact.
	exactU, exactV bool
	// endU/endV report whether that end is the source curve's own domain end (or a
	// closed curve's seam) rather than a cut/weld. See cut.srcEnd.
	endU, endV bool
}

func newArranger(curves []Curve, closed []ClosedCurve, cfg arrangeConfig) *arranger {
	return newArrangerWithBudget(curves, closed, cfg, nil)
}

func newArrangerWithBudget(curves []Curve, closed []ClosedCurve, cfg arrangeConfig, budget *arrangeBudget) *arranger {
	if budget.snapshotOnly() != nil {
		budget.reserve(2)
		budget.reserveRecords(2)
		budget.reserveBytes(1024)
	}
	a := &arranger{cfg: cfg, selfXc: map[int]struct{}{}, budget: budget}
	a.sources = make([]source, 0, a.budget.preflight(len(curves)+len(closed)))

	// Safe endpoints per curve (handles a typed-nil Curve or nil endpoints
	// without dereferencing). ok=false marks an unusable curve.
	ends := make([][2]*Point, a.budget.preflight(len(curves)))
	endsOK := make([]bool, a.budget.preflight(len(curves)))
	for i, c := range curves {
		a.budget.step(1)
		p, q, ok := safeEndpoints(c)
		ends[i] = [2]*Point{p, q}
		endsOK[i] = ok && p != nil && q != nil
	}

	// Identify the cycle-bearing "core": iteratively drop curves that have a
	// degree-1 endpoint (dangling spurs and trees). Self-intersection and the
	// simple-loop test are judged on this core, so a bowtie with a spur attached
	// is still recognised as a self-crossing loop once the spur is pruned.
	core := make([]bool, a.budget.preflight(len(curves)))
	for i := range curves {
		a.budget.step(1)
		core[i] = endsOK[i]
	}
	for {
		a.budget.step(1)
		if a.budget.snapshotOnly() != nil {
			a.budget.preflight(2 * len(curves))
		}
		deg := map[*Point]int{}
		for i := range curves {
			a.budget.step(1)
			if !core[i] {
				continue
			}
			deg[ends[i][0]]++
			deg[ends[i][1]]++
		}
		changed := false
		for i := range curves {
			a.budget.step(1)
			if core[i] && (deg[ends[i][0]] <= 1 || deg[ends[i][1]] <= 1) {
				core[i] = false
				changed = true
			}
		}
		if !changed {
			break
		}
	}

	// Connected components + per-point degree over the core only.
	var uf unionFind
	if budget := a.budget.snapshotOnly(); budget != nil {
		budget.preflight(5 * len(curves))
		uf = newBoundedUnionFind(len(curves), budget)
	} else {
		uf = newUnionFind(len(curves))
	}
	coreDeg := map[*Point]int{}
	endpoint := map[*Point]int{}
	for i := range curves {
		a.budget.step(1)
		if !core[i] {
			continue
		}
		for _, e := range ends[i] {
			a.budget.step(1)
			coreDeg[e]++
			if j, ok := endpoint[e]; ok {
				uf.union(i, j)
			} else {
				endpoint[e] = i
			}
		}
	}
	// A core component is a simple loop unless one of its vertices has degree != 2.
	notSimple := map[int]struct{}{}
	for i := range curves {
		a.budget.step(1)
		if !core[i] {
			continue
		}
		if coreDeg[ends[i][0]] != 2 || coreDeg[ends[i][1]] != 2 {
			notSimple[uf.find(i)] = struct{}{}
		}
	}
	a.notSimple = notSimple
	total := len(curves) + len(closed)
	a.core = make([]bool, a.budget.preflight(total))
	a.comp = make([]int, a.budget.preflight(total))
	for i := range curves {
		a.budget.step(1)
		a.core[i] = core[i]
		if core[i] {
			a.comp[i] = uf.find(i)
		} else {
			a.comp[i] = -1
		}
	}

	for _, c := range curves {
		a.budget.step(1)
		s := source{}
		switch t := c.(type) {
		case *Line:
			if t == nil || t.Start == nil || t.End == nil {
				a.flagDegenerate(0, 0)
				s.kind = srcDegenerate
				break
			}
			// A line whose endpoints coincide has no geometric extent — it is a
			// point, not a curve. splitFragments would drop its collapsed segment
			// with no record at all, leaving the arrangement reporting itself
			// clean while an input curve silently vanished. The threshold is the
			// absolute one the spline families use: splineExtent over a two-point
			// set IS this endpoint separation, and the scene scale is not known
			// until densify has run.
			if math.Hypot(t.End.X-t.Start.X, t.End.Y-t.Start.Y) < 1e-9 {
				a.flagDegenerate(t.Start.X, t.Start.Y)
				s.kind = srcDegenerate
				break
			}
			s.kind = srcLine
			s.ax, s.ay, s.bx, s.by = t.Start.X, t.Start.Y, t.End.X, t.End.Y
		case *Arc:
			if t == nil || t.Center == nil || t.Start == nil || t.End == nil {
				a.flagDegenerate(0, 0)
				s.kind = srcDegenerate
				break
			}
			if r := t.Radius(); !posFinite(r) { // start coincides with center
				a.flagDegenerate(t.Center.X, t.Center.Y)
				s.kind = srcDegenerate
				break
			}
			s.kind = srcArc
			s.cx, s.cy = t.Center.X, t.Center.Y
			s.r = t.Radius()
			s.phi0 = t.StartAngle()
			s.sweep = t.Sweep()
		case *EllipticalArc:
			if t == nil || t.Center == nil || t.Start == nil || t.End == nil ||
				!posFinite(t.Rx) || !posFinite(t.Ry) {
				if t != nil && t.Center != nil {
					a.flagDegenerate(t.Center.X, t.Center.Y)
				} else {
					a.flagDegenerate(0, 0)
				}
				s.kind = srcDegenerate
				break
			}
			s.kind = srcEllipticalArc
			s.cx, s.cy = t.Center.X, t.Center.Y
			s.rx, s.ry, s.rot = t.Rx, t.Ry, t.Rotation
			s.phi0 = t.StartParam()
			s.sweep = t.Sweep()
			s.pinEnds = true
			s.e0x, s.e0y, s.e1x, s.e1y = t.Start.X, t.Start.Y, t.End.X, t.End.Y
		case *Conic:
			if t == nil || t.Start == nil || t.Apex == nil || t.End == nil ||
				!(t.Rho > 0 && t.Rho < 1) {
				a.flagDegenerate(0, 0)
				s.kind = srcDegenerate
				break
			}
			// Defining points that span no extent: the rational quadratic
			// collapses to a point, so it is no curve either. Screened by the
			// same measure, on the same absolute threshold and for the same
			// reason as the line above — splineExtent over start/apex/end. The
			// extent is over the whole SET, never each point's distance from
			// start: an apex and an end straddling start by 0.9e-9 each are both
			// inside that distance while the set spans 1.8e-9, and flagging that
			// curve invalidates every region in the arrangement.
			if splineExtent([][2]float64{
				{t.Start.X, t.Start.Y},
				{t.Apex.X, t.Apex.Y},
				{t.End.X, t.End.Y},
			}) < 1e-9 {
				a.flagDegenerate(t.Start.X, t.Start.Y)
				s.kind = srcDegenerate
				break
			}
			s.kind = srcConic
			s.conStart = [2]float64{t.Start.X, t.Start.Y}
			s.conApex = [2]float64{t.Apex.X, t.Apex.Y}
			s.conEnd = [2]float64{t.End.X, t.End.Y}
			s.conW = t.Rho / (1 - t.Rho)
		case *Spline:
			cc, ok := splineControlCoords(t)
			if !ok {
				a.flagDegenerate(0, 0)
				s.kind = srcDegenerate
				break
			}
			// A spline whose control points are all coincident has no geometric
			// extent — it is a point, not a curve. Flag it rather than silently
			// dropping its collapsed (zero-length) segments.
			if splineExtent(cc) < 1e-9 {
				a.flagDegenerate(cc[0][0], cc[0][1])
				s.kind = srcDegenerate
				break
			}
			s.kind = srcSpline
			s.ctrl = cc
		case *FitSpline:
			coords, ok := fitSplineCoords(t)
			if !ok {
				a.flagDegenerate(0, 0)
				s.kind = srcDegenerate
				break
			}
			if splineExtent(coords) < 1e-9 { // all-coincident fit points: a point
				a.flagDegenerate(coords[0][0], coords[0][1])
				s.kind = srcDegenerate
				break
			}
			s.kind = srcFitSpline
			s.fitEval = newFitEvaluator(coords)
		case *NURBS:
			nb, ok := nurbsSnapshot(t)
			if !ok {
				a.flagDegenerate(0, 0)
				s.kind = srcDegenerate
				break
			}
			if nurbsExtent(nb) < 1e-9 { // all-coincident controls: a point
				a.flagDegenerate(nb.Control[0].X, nb.Control[0].Y)
				s.kind = srcDegenerate
				break
			}
			s.kind = srcNURBS
			s.nurbs = nb
		default:
			a.flagDegenerate(0, 0) // unknown Curve implementation
			s.kind = srcDegenerate
		}
		a.sources = chargedAppend(a.budget, a.sources, s)
	}
	base := len(curves)
	for k, cc := range closed {
		a.budget.step(1)
		s := source{closed: true}
		a.core[base+k] = true
		a.comp[base+k] = base + k // each closed curve is its own component
		switch t := cc.(type) {
		case *Circle:
			if t == nil || t.Center == nil || !posFinite(t.Radius) {
				if t != nil && t.Center != nil {
					a.flagDegenerate(t.Center.X, t.Center.Y)
				} else {
					a.flagDegenerate(0, 0)
				}
				s.kind = srcDegenerate
				break
			}
			s.kind = srcCircle
			s.cx, s.cy, s.r = t.Center.X, t.Center.Y, t.Radius
		case *Ellipse:
			if t == nil || t.Center == nil || !posFinite(t.Rx) || !posFinite(t.Ry) {
				if t != nil && t.Center != nil {
					a.flagDegenerate(t.Center.X, t.Center.Y)
				} else {
					a.flagDegenerate(0, 0)
				}
				s.kind = srcDegenerate
				break
			}
			s.kind = srcEllipse
			s.cx, s.cy = t.Center.X, t.Center.Y
			s.rx, s.ry, s.rot = t.Rx, t.Ry, t.Rotation
		case *ClosedSpline:
			coords, ok := closedSplineControlCoords(t)
			if !ok {
				a.flagDegenerate(0, 0)
				s.kind = srcDegenerate
				break
			}
			if splineExtent(coords) < 1e-9 { // all-coincident controls: a point
				a.flagDegenerate(coords[0][0], coords[0][1])
				s.kind = srcDegenerate
				break
			}
			s.kind = srcClosedSpline
			s.ctrl = coords
		default:
			a.flagDegenerate(0, 0) // unsupported ClosedCurve implementation
			s.kind = srcDegenerate
		}
		a.sources = chargedAppend(a.budget, a.sources, s)
	}
	// Default whole-scene gate. A later narrow certificate can admit the
	// bounded fit-spline/circle scene after sampling and pair checks.
	a.exactAllowed = true
	for i := range a.sources {
		a.budget.step(1)
		if !analyticKind(a.sources[i].kind) {
			a.exactAllowed = false
			break
		}
	}
	return a
}

// safeEndpoints returns a curve's endpoints, handling a typed-nil or
// unsupported Curve without dereferencing (ok=false then).
func safeEndpoints(c Curve) (*Point, *Point, bool) {
	switch t := c.(type) {
	case *Line:
		if t == nil {
			return nil, nil, false
		}
		return t.Start, t.End, true
	case *Arc:
		if t == nil {
			return nil, nil, false
		}
		return t.Start, t.End, true
	case *EllipticalArc:
		if t == nil {
			return nil, nil, false
		}
		return t.Start, t.End, true
	case *Conic:
		if t == nil || t.Start == nil || t.End == nil {
			return nil, nil, false
		}
		return t.Start, t.End, true
	case *Spline:
		if _, ok := splineControlCoords(t); !ok {
			return nil, nil, false
		}
		return t.Control[0], t.Control[len(t.Control)-1], true
	case *FitSpline:
		if _, ok := fitSplineCoords(t); !ok {
			return nil, nil, false
		}
		return t.Fit[0], t.Fit[len(t.Fit)-1], true
	case *NURBS:
		if !nurbsValid(t) {
			return nil, nil, false
		}
		return t.Control[0], t.Control[len(t.Control)-1], true
	default:
		return nil, nil, false
	}
}

// nurbsValid reports whether a NURBS is structurally well-formed enough for the
// arrangement to evaluate: non-nil, degree >= 1, at least degree+1 control
// points (none nil), a clamped non-decreasing knot vector of the right length
// spanning a non-empty domain, and — when Weights is non-nil — one weight per
// control point, each > 0. The sketch entity's CreateNURBS validates all of
// those up front (and knot finiteness besides), so this is a defensive guard
// against a hand-built or typed-nil snapshot.
func nurbsValid(c *NURBS) bool {
	if c == nil || c.Degree < 1 || len(c.Control) < c.Degree+1 {
		return false
	}
	if len(c.Knots) != len(c.Control)+c.Degree+1 {
		return false
	}
	for _, p := range c.Control {
		if p == nil {
			return false
		}
	}
	for i := 1; i < len(c.Knots); i++ {
		if c.Knots[i] < c.Knots[i-1] {
			return false
		}
	}
	p := c.Degree
	n := len(c.Control) - 1
	for i := 0; i <= p; i++ {
		if c.Knots[i] != c.Knots[0] || c.Knots[len(c.Knots)-1-i] != c.Knots[len(c.Knots)-1] {
			return false
		}
	}
	if c.Knots[p] >= c.Knots[n+1] { // empty domain
		return false
	}
	if c.Weights != nil {
		if len(c.Weights) != len(c.Control) {
			return false
		}
		for _, w := range c.Weights {
			if !(w > 0) {
				return false
			}
		}
	}
	return true
}

// nurbsSnapshot validates a NURBS and returns a defensive copy (control points,
// knots and weights) the arranger can hold without aliasing the caller's slices.
// ok is false for any degenerate/typed-nil input.
func nurbsSnapshot(c *NURBS) (*NURBS, bool) {
	if !nurbsValid(c) {
		return nil, false
	}
	ctrl := make([]*Point, len(c.Control))
	for i, p := range c.Control {
		ctrl[i] = &Point{X: p.X, Y: p.Y}
	}
	knots := append([]float64(nil), c.Knots...)
	var weights []float64
	if c.Weights != nil {
		weights = append([]float64(nil), c.Weights...)
	}
	return &NURBS{Degree: c.Degree, Control: ctrl, Knots: knots, Weights: weights}, true
}

// nurbsExtent returns the largest pairwise control-point separation along either
// axis — used to reject an all-coincident (zero-extent) NURBS that is a point,
// not a curve.
func nurbsExtent(c *NURBS) float64 {
	minX, minY := c.Control[0].X, c.Control[0].Y
	maxX, maxY := minX, minY
	for _, p := range c.Control {
		minX, maxX = math.Min(minX, p.X), math.Max(maxX, p.X)
		minY, maxY = math.Min(minY, p.Y), math.Max(maxY, p.Y)
	}
	return math.Max(maxX-minX, maxY-minY)
}

// fitSplineCoords validates a fit-point spline's points and returns their
// coordinates. ok is false for a typed-nil spline, fewer than two fit points,
// any nil fit point, or any non-finite fit point coordinate.
//
// The non-finite check has to sit HERE, on the raw fit points, rather than
// relying on densify's evaluated-sample screen the way every other curve
// family can: newFitEvaluator's coincidence filter compares consecutive fit
// points with math.Hypot(...) > fitChordEps, a comparison that is FALSE
// against a NaN, so a non-finite fit point reads as "coincident with its
// predecessor" and is silently dropped before the evaluator ever computes a
// sample. The curve then interpolates a different, perfectly finite curve
// through the remaining points, and densify never sees a non-finite value to
// catch. Screening the raw points here — before newFitEvaluator ever runs —
// closes that hole exactly like the nil-point check already does.
func fitSplineCoords(sp *FitSpline) ([][2]float64, bool) {
	if sp == nil || len(sp.Fit) < 2 {
		return nil, false
	}
	cc := make([][2]float64, len(sp.Fit))
	for i, p := range sp.Fit {
		if p == nil {
			return nil, false
		}
		cc[i] = [2]float64{p.X, p.Y}
		if !finitePt(cc[i]) {
			return nil, false
		}
	}
	return cc, true
}

// splineControlCoords validates a spline's control points and returns their
// coordinates. ok is false for a typed-nil spline, fewer than four control
// points, or any nil control point — all degenerate inputs the arrangement
// must not dereference.
func splineControlCoords(sp *Spline) ([][2]float64, bool) {
	if sp == nil || len(sp.Control) < 4 {
		return nil, false
	}
	cc := make([][2]float64, len(sp.Control))
	for i, p := range sp.Control {
		if p == nil {
			return nil, false
		}
		cc[i] = [2]float64{p.X, p.Y}
	}
	return cc, true
}

// closedSplineControlCoords validates a closed spline's control points and
// returns their coordinates. ok is false for a typed-nil spline, fewer than
// three control points, or any nil control point.
func closedSplineControlCoords(sp *ClosedSpline) ([][2]float64, bool) {
	if sp == nil || len(sp.Control) < 3 {
		return nil, false
	}
	cc := make([][2]float64, len(sp.Control))
	for i, p := range sp.Control {
		if p == nil {
			return nil, false
		}
		cc[i] = [2]float64{p.X, p.Y}
	}
	return cc, true
}

// splineExtent returns the bounding-box diagonal of a source's defining
// points — a spline family's control or fit points, or a conic's start, apex
// and end. A near-zero extent means the source has collapsed to a point and is
// no curve at all. It is the whole SET that is measured, never each point's
// distance from the first: two points straddling the first by just under the
// threshold each are a real curve whose extent is twice that.
func splineExtent(cc [][2]float64) float64 {
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, p := range cc {
		minX, maxX = math.Min(minX, p[0]), math.Max(maxX, p[0])
		minY, maxY = math.Min(minY, p[1]), math.Max(maxY, p[1])
	}
	return math.Hypot(maxX-minX, maxY-minY)
}

// posFinite reports whether v is a positive, finite number — the requirement
// for a usable radius or semi-axis.
func posFinite(v float64) bool { return v > 0 && !math.IsInf(v, 1) }

// finitePt reports whether both coordinates of an evaluated sample are finite.
func finitePt(p [2]float64) bool {
	return !math.IsNaN(p[0]) && !math.IsNaN(p[1]) &&
		!math.IsInf(p[0], 0) && !math.IsInf(p[1], 0)
}

// degenRecord is one degenerate condition: a representative point and the sources
// it involves. An EMPTY srcs means the condition could not be attributed to any
// geometry that reaches the arrangement — an unusable input curve, dropped before
// it could form an edge — and every region carries it, since whatever that curve
// would have subdivided is unknown.
type degenRecord struct {
	x, y float64
	srcs []int
}

// flagDegenerate records a degenerate condition at (x,y) involving the given
// sources; the arrangement's regions are then not trustworthy.
//
// Pass every source the condition involves. A region is reported degenerate when
// its boundary uses one of them (see Region.Degenerate), so omitting them widens
// the blame to the whole arrangement — which is what a source-level failure (an
// unusable input curve, contributing no edge at all) wants and nothing else does.
func (a *arranger) flagDegenerate(x, y float64, srcs ...int) {
	a.degenSet = true
	a.degen = chargedAppend(a.budget, a.degen, degenRecord{x: x, y: y, srcs: srcs})
}

func (a *arranger) flagDegeneratePair(x, y float64, first, second int) {
	if a.budget.snapshotOnly() != nil {
		a.budget.preflight(2)
	}
	a.flagDegenerate(x, y, first, second)
}

// densify samples each source into tiny segments and computes the scene scale,
// each source's own extent and the vertex-merge tolerance.
func (a *arranger) densify() {
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	// Per-source bounds, accumulated from the same sample points as the scene's, so
	// source.extent is the scene scale's formula applied to ONE source (see the field).
	var sMinX, sMinY, sMaxX, sMaxY float64
	note := func(p [2]float64) {
		minX, maxX = math.Min(minX, p[0]), math.Max(maxX, p[0])
		minY, maxY = math.Min(minY, p[1]), math.Max(maxY, p[1])
		sMinX, sMaxX = math.Min(sMinX, p[0]), math.Max(sMaxX, p[0])
		sMinY, sMaxY = math.Min(sMinY, p[1]), math.Max(sMaxY, p[1])
	}
	// Every usable source's sample parameters are drawn up front, so the segment
	// lists are sized once for the whole scene instead of growing by append.
	allParams := make([][]float64, a.budget.snapshotOnly().preflight(len(a.sources)))
	nSegs := 0
	for si := range a.sources {
		if a.sources[si].kind == srcDegenerate {
			continue
		}
		allParams[si] = a.sampleParams(&a.sources[si])
		nSegs += len(allParams[si]) - 1
		if a.budget != nil && a.budget.snapshotClass && nSegs > 3072 {
			panic(arrangeAbort{a.budget.limitError()})
		}
	}
	if a.budget.snapshotOnly() != nil {
		a.segs = make([]tinySeg, 0, a.budget.preflight(nSegs))
		a.segDev = make([]float64, 0, a.budget.preflight(nSegs))
	} else {
		a.segs = slices.Grow(a.segs, nSegs)
		a.segDev = slices.Grow(a.segDev, nSegs)
	}
	var splineScratch splineHullScratch
	for si := range a.sources {
		a.budget.step(1)
		s := &a.sources[si]
		if s.kind == srcDegenerate {
			continue
		}
		sMinX, sMinY = math.Inf(1), math.Inf(1)
		sMaxX, sMaxY = math.Inf(-1), math.Inf(-1)
		params := allParams[si]
		last := len(params) - 1
		atParam := func(i int) [2]float64 {
			// Pin an elliptical arc's ends to its exact boundary points so it
			// joins its neighbours by shared-endpoint identity (the eccentric
			// sampling would otherwise project an off-ellipse endpoint).
			if s.pinEnds {
				if i == 0 {
					return [2]float64{s.e0x, s.e0y}
				}
				if i == last {
					return [2]float64{s.e1x, s.e1y}
				}
			}
			return s.at(params[i])
		}
		// A source whose EVALUATED samples are not finite contributes nothing the
		// arrangement can compare: every ordered test against a NaN is false, so it
		// forms no vertex, no cut and no edge — the curve vanishes with no signal
		// anywhere. Sample the whole source first and drop it as degenerate if any
		// point is non-finite, the same handling an unusable input curve already
		// gets in newArranger. This is the ONLY place that sees evaluated samples,
		// so it is the only place a stored-value check (a NaN interior knot, a NaN
		// control point) cannot reach. A dropped source never reaches note(), so the
		// scene bounding box below is accumulated from finite samples only.
		pts := make([][2]float64, a.budget.preflight(last+1))
		bad := false
		for i := 0; i <= last; i++ {
			a.budget.step(1)
			pts[i] = atParam(i)
			if !finitePt(pts[i]) {
				bad = true
			}
		}
		if bad {
			a.flagDegenerate(0, 0)
			s.kind = srcDegenerate
			// A dropped source withholds exact bounds scene-wide, the same rule
			// newArranger applies to a source it could not use.
			a.exactAllowed = false
			a.exactVeto = true
			continue
		}
		atParam = func(i int) [2]float64 { return pts[i] }
		prev := atParam(0)
		note(prev)
		for i := 1; i <= last; i++ {
			a.budget.step(1)
			cur := atParam(i)
			note(cur)
			a.segs = chargedAppend(a.budget, a.segs, tinySeg{
				src: si, pa: params[i-1], pb: params[i],
				ax: prev[0], ay: prev[1], bx: cur[0], by: cur[1],
			})
			q0, q1 := prev, cur
			if s.pinEnds && i == 1 {
				q0 = s.at(params[i-1])
			}
			if s.pinEnds && i == last {
				q1 = s.at(params[i])
			}
			dev, ok := chordDeviationWithScratch(s, params[i-1], params[i], prev[0], prev[1], cur[0], cur[1], q0, q1, &splineScratch)
			if !ok {
				dev = math.Inf(1)
			}
			a.segDev = chargedAppend(a.budget, a.segDev, dev)
			prev = cur
		}
		s.extent = math.Max(sMaxX-sMinX, sMaxY-sMinY)
		if !(s.extent > 0) || math.IsInf(s.extent, 1) {
			s.extent = 0
		}
	}
	a.scale = math.Max(maxX-minX, maxY-minY)
	// Every sample that reached note() passed finitePt, so an infinite extent here
	// is a FINITE scene whose bounding box overflowed float64 — not a poisoned
	// sample. Nothing downstream can be stated against that scene: the merge
	// tolerance, the identity bands and extract's magnitude screen all depend on
	// the scale, and the substitute below is a stand-in that keeps them finite,
	// not a measurement. Record it as an unattributable degeneracy (it reaches
	// every region and every chain) and withhold exact bounds scene-wide, then
	// keep the substitute so the later passes still have a number to work with.
	if math.IsInf(a.scale, 1) {
		a.flagDegenerate(0, 0)
		a.exactAllowed = false
		a.exactVeto = true
	}
	if !(a.scale > 0) || math.IsInf(a.scale, 1) {
		a.scale = 1
	}
	a.merge = a.cfg.vertexMerge
	if a.merge <= 0 {
		a.merge = a.scale * 1e-7
	}
	a.verts = newVertexTable(a.merge)
	a.verts.budget = a.budget
}

// sampleParams returns the natural parameters at which to sample a source.
func (a *arranger) sampleParams(s *source) []float64 {
	switch s.kind {
	case srcLine:
		a.budget.snapshotOnly().preflight(2)
		return []float64{0, 1}
	case srcSpline, srcClosedSpline, srcFitSpline, srcNURBS:
		// No analytic crossings: sample densely enough that the polyline tracks
		// the curve and a self-crossing is captured. Scale with control/fit count;
		// an explicit WithSegmentsPerTurn can only raise it. A closed spline
		// closes because at(1) == at(0) (the last sample equals the first).
		var n int
		switch s.kind {
		case srcClosedSpline:
			n = 16 * len(s.ctrl)
		case srcFitSpline:
			n = 16 * len(s.fitEval.x) // active (deduplicated) fit-point count
		case srcNURBS:
			n = 16 * len(s.nurbs.Control)
		default:
			n = 16 * (len(s.ctrl) - 3)
		}
		if n < 64 {
			n = 64
		}
		if a.cfg.segsPerTurn > n {
			n = a.cfg.segsPerTurn
		}
		out := make([]float64, a.budget.preflight(n+1))
		for i := 0; i <= n; i++ {
			a.budget.step(1)
			out[i] = float64(i) / float64(n)
		}
		return out
	default:
		segs := a.cfg.segsPerTurn
		if segs <= 0 {
			// Adaptive: bound the chord sagitta to ~1e-4 of the scene; capped.
			segs = 256
		}
		var turn float64
		if s.kind == srcArc || s.kind == srcEllipticalArc {
			turn = s.sweep / (2 * math.Pi)
		} else {
			turn = 1
		}
		n := int(math.Ceil(float64(segs) * turn))
		if n < 2 {
			n = 2
		}
		out := make([]float64, a.budget.preflight(n+1))
		for i := 0; i <= n; i++ {
			a.budget.step(1)
			out[i] = float64(i) / float64(n)
		}
		return out
	}
}

// intersect finds every bare crossing between tiny segments and records the
// split parameters, classifying same-component interior crossings as
// self-intersections.
//
// The pairs it visits come from candidatePairs, a conservative broad phase: it
// may only ever return a SUPERSET of the pairs this loop's body acts on.
// forEachMergedEnd, segParams and collinearOverlap remain the sole deciders of
// what actually happens — candidatePairs decides only which pairs are worth
// asking.
func (a *arranger) intersect() {
	a.intersectWithLinePairFilter(true)
}

func (a *arranger) intersectWithLinePairFilter(filter bool) {
	// Stated limits can admit a prepass over many millions of source pairs for a
	// scene whose pair list they then refuse, so list the pairs first. A scene of
	// circles only keeps the usual order: disjointCircleSources, which may make
	// the list unnecessary, needs the prepass's source index.
	var cand [][]int
	listed := a.budget.statedLimits() &&
		slices.ContainsFunc(a.sources, func(s source) bool { return s.kind != srcCircle })
	if listed {
		cand = a.candidatePairs()
	}
	a.analyticPrepassWithLinePairFilter(filter)
	skipPairs := a.disjointCircleSources()
	if !skipPairs && !listed {
		cand = a.candidatePairs()
	}
	for i := range a.segs {
		a.budget.step(1)
		if skipPairs {
			continue
		}
		for _, j := range cand[i] {
			a.budget.step(1)
			si, sj := &a.segs[i], &a.segs[j]
			if si.src != sj.src {
				// The planar map canonicalizes vertices by DISTANCE (a.merge), while the
				// crossing test below accepts a contact only inside a parametric window
				// (segEps). Two sample vertices of different sources that merge into one
				// graph vertex therefore split both sources even when the segment test
				// declines the pair — a near-miss just outside the window, or a parallel
				// pair that never reaches the test at all. Taint on the map's own merge
				// rule so no split can hide in that gap.
				if a.handled(si.src, sj.src) {
					// Supported source pairs (line/circle/arc) were classified analytically
					// in the pre-pass; their crossings are authoritative, so the sampled
					// segment test must not add contradictory ones. But the vertex table
					// still welds their sample vertices by DISTANCE, and a weld the kernel
					// found no event for is a split nothing exact explains — so audit the
					// welds against the pair's events instead of trusting the pair
					// wholesale (see auditMergedEndpoints).
					a.auditMergedEndpoints(si, sj)
					continue
				}
				a.taintMergedEndpoints(si, sj)
			}
			sameSpline := false
			if si.src == sj.src {
				// A simple source's own polyline never self-crosses. A spline (open
				// or closed periodic) can, so for a spline source test non-adjacent
				// sampled segments; adjacent ones (j == i+1) merely share a
				// subdivision vertex. The closure seam (first meets last segment) is
				// handled by the param-{0,1} check in the endpoint-meeting branch.
				k := a.sources[si.src].kind
				if (k != srcSpline && k != srcClosedSpline && k != srcFitSpline && k != srcNURBS) || j == i+1 {
					continue
				}
				sameSpline = true
			}
			p, ok := segParams(si, sj)
			if !ok {
				// Parallel: a collinear overlap is a duplicated/coincident edge
				// that corrupts the planar map — flag it rather than miscount.
				if mx, my, over := collinearOverlap(si, sj); over {
					a.flagDegeneratePair(mx, my, si.src, sj.src)
				}
				continue
			}
			interiorI := p.ti > segEps && p.ti < 1-segEps
			interiorJ := p.tj > segEps && p.tj < 1-segEps
			if !interiorI && !interiorJ {
				// Two segments meeting only at endpoints is normally a join/corner.
				// But two NON-ADJACENT segments of the same spline meeting anywhere
				// means the curve revisits that point — a self-touch we must still
				// flag, since the exact crossing can land on a sample vertex. No cut
				// is recorded (the shared point is already a sample vertex).
				if !sameSpline {
					// Between two DIFFERENT sources this is a join only where each side
					// sits at its SOURCE curve's own endpoint. A T-junction — one side at
					// its curve's endpoint, the other at an interior SAMPLE VERTEX of a
					// free-form curve — DOES split that curve in the graph (the shared
					// vertex reaches degree > 2, so its fragments stop coalescing). No cut
					// record belongs here either way (the vertex already exists), and the
					// split itself is recorded by taintMergedEndpoints above, which runs
					// on the vertex table's own merge rule before this branch is reached.
					continue
				}
				// Exception: the natural closure seam of an endpoint-closed spline
				// (S(0) == S(1)) — its first and last sampled segments meet at the
				// shared endpoint. That is the intended closure, not a crossing.
				cpi := si.pa + p.ti*(si.pb-si.pa)
				cpj := sj.pa + p.tj*(sj.pb-sj.pa)
				if lo, hi := math.Min(cpi, cpj), math.Max(cpi, cpj); lo < segEps && hi > 1-segEps {
					continue
				}
			}
			// A near-tangent interior crossing is ill-conditioned at the current
			// sampling (the two curves graze rather than cleanly cross); the
			// region topology there cannot be trusted, so flag it.
			if p.sin < 1e-3 {
				a.flagDegeneratePair(p.x, p.y, si.src, sj.src)
			}
			a.noteSampledContact(si.src, sj.src, p.x, p.y)
			// exact:false — a sampled chord-chord crossing. Both the parameter and
			// the point are approximations that converge with sampling density.
			//
			// A crossing that lands ON a sample vertex (a tiny-segment boundary) needs
			// no new cut record — the vertex already exists — but the boundary's
			// parameter there must still read as sampled (see taintSampledVertex).
			if interiorI {
				si.cuts = chargedAppend(a.budget, si.cuts, cut{t: p.ti, px: p.x, py: p.y, exact: false})
			} else {
				a.taintSampledVertex(si.src, si.pa+p.ti*(si.pb-si.pa))
			}
			if interiorJ {
				sj.cuts = chargedAppend(a.budget, sj.cuts, cut{t: p.tj, px: p.x, py: p.y, exact: false})
			} else {
				a.taintSampledVertex(sj.src, sj.pa+p.tj*(sj.pb-sj.pa))
			}
			// Self-intersection: a single simple closed loop (its core vertices
			// all degree 2) crossing or touching itself away from those vertices.
			// A crossing between two separate boundaries, or within a branched
			// wire (degree > 2 — a legitimate subdivision), is not self-
			// intersection. Judged on the pruned core, so a bowtie with a spur
			// still registers once the spur is pruned away.
			si0, sj0 := si.src, sj.src
			if a.core[si0] && a.core[sj0] {
				ci, cj := a.comp[si0], a.comp[sj0]
				if _, ns := a.notSimple[ci]; ci == cj && !ns {
					a.selfXc[ci] = struct{}{}
					a.selfX = chargedAppend(a.budget, a.selfX, [2]float64{p.x, p.y})
				}
			}
		}
	}
	a.refuseExactOnFusedMap()
}

// analyticPrepass classifies every supported (line/circle/arc) source pair with
// the analytic event kernel and applies the result authoritatively: a transverse
// crossing forces an exact cut on each source; a coincident overlap or an
// unresolvable (ambiguous) classification flags degeneracy; a clean tangency does
// not flag degeneracy and normally does not split either source. An arc endpoint
// tangent to a line cuts the line at that endpoint so both share a graph vertex.
// A tangency does flag degeneracy if it would merge into
// a shared vertex between two cycle-bearing sources (where buildGraph's chord-angle
// sort could branch-swap) AND a LINE is one of the two sources, which is
// conservatively flagged degenerate; both curved cases (external and
// internal/containment) are certified instead. The sampled segment loop skips
// handled pairs (see handled).
//
// The pass visits every analytic pair, so it writes per-pair state only for the
// rare pair that needs it: events for a pair that meets, deferredCross for a
// refused crossing. A pair that is merely handled leaves no record.
func (a *arranger) analyticPrepass() {
	a.analyticPrepassWithLinePairFilter(true)
}

func (a *arranger) analyticPrepassWithLinePairFilter(filter bool) {
	if a.budget.snapshotOnly() != nil {
		a.budget.reserve(3)
		a.budget.reserveRecords(3)
		a.budget.reserveBytes(768)
	}
	a.events = make(map[[2]int][]xEvent)
	a.deferredCross = make(map[[2]int][]xEvent)
	a.sampledContacts = make(map[[2]int][][2]float64)
	a.sourceSegs = make([][]int, a.budget.preflight(len(a.sources)))
	for i := range a.segs {
		a.budget.step(1)
		a.sourceSegs[a.segs[i].src] = chargedAppend(a.budget, a.sourceSegs[a.segs[i].src], i)
	}
	operands := make([]operand, a.budget.snapshotOnly().preflight(len(a.sources)))
	for i := range a.sources {
		a.budget.snapshotOnly().step(1)
		if analyticKind(a.sources[i].kind) {
			operands[i] = operandOf(&a.sources[i])
		}
	}
	linePairMargin, linePairFilterOK := 0.0, false
	if filter {
		linePairMargin, linePairFilterOK = analyticLineBoxMargin(a.sources, a.scale, a.merge, a.budget)
		if linePairFilterOK {
			for i := range operands {
				if !operands[i].isLine {
					continue
				}
				a.budget.step(1)
				operands[i].lineBox = analyticLineBoxExpand(operands[i].lineBox, linePairMargin)
			}
		}
	}
	for i := 0; i < len(a.sources); i++ {
		a.budget.step(1)
		si := &a.sources[i]
		if !analyticKind(si.kind) {
			continue
		}
		for j := i + 1; j < len(a.sources); j++ {
			a.budget.step(1)
			sj := &a.sources[j]
			if !analyticKind(sj.kind) {
				continue
			}
			if linePairFilterOK && analyticLineBoxesDisjoint(operands[i].lineBox, operands[j].lineBox) {
				continue
			}
			// Two axis-parallel lines that the kernel would answer with no event
			// and no ambiguity: such a pair does nothing below, so it is skipped
			// before the kernel runs. axisParallelLinesMiss repeats the kernel's
			// own decision; it does not rely on the boxes.
			if filter && operands[i].isLine && operands[j].isLine &&
				axisParallelLinesMiss(&operands[i], &operands[j], a.scale) {
				continue
			}
			if a.budget.snapshotOnly() != nil {
				a.budget.reserve(64)
				a.budget.reserveRecords(4)
				a.budget.reserveBytes(2048)
			}
			events, ambiguous, ok := analyticEventsOf(si, sj, operands[i], operands[j], a.scale)
			if !ok {
				continue
			}
			a.certifySharedCuspEnds(i, j)
			nCross, nTangent := 0, 0
			for _, e := range events {
				a.budget.step(1)
				if e.kind == evCross {
					nCross++
				}
				if e.kind == evTangent {
					nTangent++
				}
			}
			// An INTERNAL curved tangency (one circle/arc inside the other, touching
			// at one point) is blessed via exact containment: the inner is a hole of
			// the outer, resolved by the exact point-in-region test in hole assignment.
			// The inner's chord polygon pokes outside the outer near the contact (so the
			// consistency gate would flag it, and a sampled containment would miss the
			// hole) — both artifacts the exact path is immune to. So exempt it from the
			// consistency gate below and certify its shared contact for exact
			// tangent-port ordering (the merged-contact branch further down), which
			// separates the inner cycle from the outer; exact hole assignment then nests
			// them into the annulus + inner disk.
			internalTan := nTangent > 0 && a.internalCurvedTangency(i, j)
			// A curve/curve TRANSVERSE crossing (both sources circle/arc) takes analytic
			// authority only when the incidence certificate below passes. Unlike a
			// line-involved pair — whose line operand is reproduced exactly, so its
			// sampled crossing tracks the analytic one — BOTH polylines here are chord
			// approximations, and an exact cut bumps each of them outward by up to its
			// own sagitta. That is safe exactly when the bumped polylines still meet
			// only at the injected points, and cross there; when they do not, the map
			// would fuse regions (the round-2 bug) while reading clean.
			//
			// The fallback is the SAMPLED path, not a degeneracy: leave the pair
			// unhandled and let the sampled loop resolve it exactly as before the lift.
			// What the lift buys is the exact cut parameter (BoundaryEdge.TExact) and the
			// exact area, so a pair too coarsely sampled to certify loses only that, and
			// no caller that was blessed before the lift is refused after it.
			//
			// The sampled path resolves such a pair correctly wherever it finds the
			// crossing at all — and below that density it does not find it, fusing the
			// regions the crossing separates. That fusion is the sampled path's own
			// pre-existing density limit, but the OTHER pairs of the same component,
			// certified on their own merits, would then hand out exact bounds describing
			// the fused map. So each refused crossing is recorded here and reconciled
			// against the sampled map after the sampled loop (refuseExactOnFusedMap).
			curveCrossPair := nCross > 0 && isCurvedKind(si.kind) && isCurvedKind(sj.kind)
			if curveCrossPair && !a.analyticCrossingsCertified(i, j, events) {
				if ambiguous {
					rx, ry := sourceRep(si)
					sx, sy := sourceRep(sj)
					a.flagDegeneratePair((rx+sx)/2, (ry+sy)/2, i, j)
				}
				var crossings []xEvent
				for _, e := range events {
					a.budget.step(1)
					if e.kind == evCross {
						crossings = chargedAppend(a.budget, crossings, e)
					}
				}
				if a.budget.snapshotOnly() != nil {
					a.budget.reserveBytes(256)
					a.budget.reserveRecords(1)
				}
				a.deferredCross[pairKey(i, j)] = crossings
				continue
			}
			if len(events) > 0 {
				if a.budget.snapshotOnly() != nil {
					a.budget.reserveBytes(256)
					a.budget.reserveRecords(1)
				}
				a.events[[2]int{i, j}] = events
			}
			// Consistency gate (curved pairs only): the sampled polyline must host
			// the analytic contacts faithfully, or injecting exact cuts would warp
			// the planar map (a vanished disk, a tangled face) while reading clean.
			// Three parts, and which of the first two applies to a contact turns on
			// whether it INSERTS a vertex (crossNeedsSampledWitness). (1) A crossing
			// that inserts one on both sources must be WITNESSED on its own host
			// segment-pair — a coarse chord that never reaches the true crossing hosts
			// nothing (analyticCrossHosted). (2) A contact the sampled map already
			// carries a vertex for needs no witness, and cannot have one, but two of
			// them inside ONE chord put a whole cap below the sampling
			// (contactsResolved). (3) Every crossing of the two sampled polylines must
			// be EXPLAINED by an analytic contact within one curved chord of it — a
			// leftover one is the chords disagreeing with the geometry, and the face
			// walk has no vertex for it (sampledCrossingsExplained). Failing any,
			// conservatively flag degeneracy. Pure line/line pairs are exact
			// (sample == geometry), so a clean shallow crossing is never false-flagged.
			// A coincident-carrier OVERLAP pair carries no crossing to witness — the two
			// sources' sampled polylines cross each other all along the shared arc, an
			// artifact of the coincidence itself, not something this gate can or should
			// judge — so it is exempted here; resolveCoincidentOverlap below is its own,
			// separate, sample-density-independent soundness argument (see "Determinism"
			// in docs/coincident-carrier-resolution-design.md).
			// A certified curve/curve crossing pair is exempt: analyticCrossingsCertified
			// already answered the same question directly, on the geometry the cuts
			// actually produce, and answered it without the strict host-segment-pair
			// requirement that a second, independently sampled curve makes fragile.
			isOverlapPair := len(events) == 1 && events[0].kind == evOverlap
			if !curveCrossPair && (isCurvedKind(si.kind) || isCurvedKind(sj.kind)) && !internalTan && !isOverlapPair {
				if !a.analyticCrossHosted(i, j, events) ||
					!a.contactsResolved(i, j, events) ||
					!a.sampledCrossingsExplained(i, j, events) {
					rx, ry := sourceRep(si)
					sx, sy := sourceRep(sj)
					a.flagDegeneratePair((rx+sx)/2, (ry+sy)/2, i, j)
				}
			}
			if ambiguous {
				rx, ry := sourceRep(si)
				sx, sy := sourceRep(sj)
				a.flagDegeneratePair((rx+sx)/2, (ry+sy)/2, i, j)
			}
			for _, e := range events {
				a.budget.step(1)
				switch e.kind {
				case evOverlap:
					// A certified, single-window, at-least-one-arc coincidence, or a
					// collinear line pair identical at round-off (see
					// docs/coincident-carrier-resolution-design.md) is RESOLVED — cut,
					// suppress the losing source's edges over the shared span, and mark
					// handled rather than degenerate. Everything else that reaches this
					// arm (both operands covering the full turn, multi-window, or
					// carriers equal only within the classification band rather than at
					// round-off) keeps the original unconditional flag — e.overlap is nil
					// there. Whether the resolution actually holds is NOT decided here:
					// certifySuppression settles it in split(), against the fragments
					// split emits, and flags the pair degenerate there if the window's
					// boundaries did not survive.
					//
					// A LINE pair is resolved only when it is a wall shared by two
					// outlines (sharedWall); every other collinear overlap stays flagged
					// so the authoring defect remains visible.
					if e.overlap == nil || (si.kind == srcLine && !a.sharedWall(i, j)) {
						a.flagDegeneratePair(e.x, e.y, i, j)
						break
					}
					a.resolveCoincidentOverlap(i, j, e)
				case evCross:
					var crossing *LineLineCrossing
					var circleCrossing *LineCircleCrossing
					if si.kind == srcLine && sj.kind == srcLine && !ambiguous {
						if a.budget.snapshotOnly() != nil {
							a.budget.preflight(1)
						}
						crossing = &LineLineCrossing{sources: [2]int{i, j}, point: [2]float64{e.x, e.y}}
					} else if !ambiguous {
						circleCrossing = a.lineCircleCrossing(i, j, e)
					}
					a.applyAnalyticCutCross(i, e.ti, e.x, e.y, crossing, circleCrossing)
					a.applyAnalyticCutCross(j, e.tj, e.x, e.y, crossing, circleCrossing)
					// Two sources meeting only at their endpoints is a normal join /
					// corner, not a self-crossing. Replicate the sampled path, which
					// skips endpoint-endpoint contacts: self-intersection needs at least
					// one interior contact.
					if !atSourceEnd(si, e.ti) || !atSourceEnd(sj, e.tj) {
						a.analyticSelfX(i, j, e.x, e.y)
					}
				case evTangent:
					// The arc endpoint is already a vertex. Its contact with the
					// interior of a line must also split that line; otherwise the
					// face walk passes the contact without joining the two sources.
					if si.kind == srcLine && sj.kind == srcArc && atSourceEnd(sj, e.tj) {
						a.applyAnalyticCut(i, e.ti, e.x, e.y)
					}
					if sj.kind == srcLine && si.kind == srcArc && atSourceEnd(si, e.ti) {
						a.applyAnalyticCut(j, e.tj, e.x, e.y)
					}
					// A tangency at a SHARED ENDPOINT of both sources is a join, not a
					// cut: a G1 join (a slot flank meeting its end cap, a fillet) needs
					// nothing, and a cusp of two curved sources is certified for exact
					// port order by certifySharedCuspEnds, whether or not this event
					// was found.
					if atSourceEnd(si, e.ti) && atSourceEnd(sj, e.tj) {
						break
					}
					// An interior clean contact is no cut, no degeneracy — UNLESS it
					// would canonicalize as a shared vertex between two cycle-bearing
					// sources, where the rotation system must order coincident-tangent
					// ports. buildGraph's exact tangent-port ordering now certifies both
					// CURVED cases there — an EXTERNAL circle/arc tangency (the two loops
					// separate by opposite curvature sign) and an INTERNAL one (the outer
					// cycle and the inner, which exact hole assignment nests). A
					// line-involved merged tangency stays conservatively degenerate
					// pending later increments.
					if a.core[i] && a.core[j] &&
						a.sourceHasVertexNear(i, e.x, e.y) && a.sourceHasVertexNear(j, e.x, e.y) {
						switch {
						case internalTan || a.externalCurvedTangency(i, j):
							// Certify this shared contact for exact tangent-port ordering;
							// buildGraph orders its coincident-tangent ports by curvature so
							// the loops separate (external → two disks; internal → the outer
							// cycle and the inner cycle, which exact hole assignment nests
							// into an annulus + inner disk).
							a.exactPortVerts = chargedAppend(a.budget, a.exactPortVerts, [2]float64{e.x, e.y})
						default:
							a.flagDegeneratePair(e.x, e.y, i, j)
						}
					}
				}
			}
		}
	}
	if a.budget.snapshotOnly() == nil {
		a.certifyFitCircleScene()
	}
	a.buildPairLedger()
}

// sharedWall reports whether two collinear, overlapping LINE sources i and j are a
// wall shared by two outlines, the only line overlap analyticPrepass resolves: both
// lines lie in the cycle-bearing core (each on a closed loop of curves joined end to
// end through shared *Point values), and they are not two edges of ONE simple loop.
//
// The excluded cases bound no region, so suppressing one line would only hide the
// defect. A line outside the core is a duplicated stroke dangling on an outline's
// edge, or part of an open walk that doubles back over itself. Two edges of one
// simple loop sharing a span are that loop doubling back over itself; the smallest
// is two lines drawn there and back, which encloses nothing. Two distinct closed
// outlines never form one simple loop: joined at a shared point they give it degree
// four, and otherwise they are separate components.
func (a *arranger) sharedWall(i, j int) bool {
	if !a.core[i] || !a.core[j] {
		return false
	}
	if a.comp[i] != a.comp[j] {
		return true
	}
	_, branched := a.notSimple[a.comp[i]]
	return branched
}

// handled reports whether analyticPrepass classified the pair of distinct
// sources i and j authoritatively, so the sampled segment loop must not add
// crossings of its own. That is every pair of line/circle/arc sources
// (analyticEvents answers ok for exactly those) except a curve/curve pair whose
// crossings the incidence certificate refused, which the pass hands back to the
// sampled path by recording it in deferredCross. Answering from those two facts
// instead of a per-pair set spares analyticPrepass a write for every pair it
// visits, which on a many-sided outline dominated its cost.
func (a *arranger) handled(i, j int) bool {
	if _, ok := a.specialHandled[pairKey(i, j)]; ok {
		return true
	}
	if !analyticKind(a.sources[i].kind) || !analyticKind(a.sources[j].kind) {
		return false
	}
	_, deferred := a.deferredCross[pairKey(i, j)]
	return !deferred
}

func pairKey(i, j int) [2]int {
	if i < j {
		return [2]int{i, j}
	}
	return [2]int{j, i}
}

// isCurvedKind reports whether an analytic source kind is a curve sampled by
// chords (circle/arc) rather than reproduced exactly (a line). Only curved
// sources can have the sampled polyline disagree with the exact geometry.
func isCurvedKind(k srcKind) bool {
	return k == srcCircle || k == srcArc
}

// sampledCrossingsExplained reports whether every crossing of the two sampled
// polylines answers to an analytic contact — the third part of the consistency
// gate.
//
// The exact map is built from the kernel's contacts, so a sampled crossing with no
// contact behind it is the chord approximation disagreeing with the geometry: two
// arcs that merely touch slicing through each other, or a coarse chord cutting a
// line where the true curve does not. The face walk has no vertex for it, so it
// must not be blessed.
//
// A crossing is explained when it sits within one CURVED chord of a contact. That
// bound is where the chord approximation's own error lives — a curve's chord runs
// inside it, so a line reaching a contact ON the curve starts in the sliver between
// chord and arc and has to cross that chord to leave it (the inward gear spur is
// exactly this: one contact at the line's endpoint, one sampled crossing beside it
// that no analytic crossing corresponds to). A line contributes no bound at all:
// its polyline IS the line, so it deviates nowhere. The bound shrinks with sampling
// density, so this only ever forgives what the sampling itself produced.
//
// This function is a CONJUNCTION over segment pairs — every sampled crossing found
// must be explained, or the whole pair is refused (Degenerate) — so skipping a pair
// must never be able to hide a real, unexplained crossing: that would flip an
// unsafe "false" into a wrongly-blessed "true". A pair whose segments cannot
// possibly cross at all contributes nothing to the conjunction either way, so it is
// the only kind of pair safe to skip. The reach-expanded boxes candidatePairs uses
// for exactly this reason (geom/arrange_broad_phase.go, broadPhaseRel) are a proven
// superset of every pair segParams can accept — segsCrossInteriorAt's interior-only
// hit set is a subset of that, so the same box reject is safe here too: it can only
// ever skip a pair segsCrossInteriorAt would have refused anyway.
func (a *arranger) sampledCrossingsExplained(i, j int, events []xEvent) bool {
	if len(a.sourceSegs[i]) == 0 || len(a.sourceSegs[j]) == 0 {
		return true
	}
	sourceBoxes := a.sourceBoxCache()
	if !boxesOverlap(sourceBoxes[i], sourceBoxes[j]) {
		return true
	}
	boxes := a.segBoxCache()
	for _, ii := range a.sourceSegs[i] {
		a.budget.step(1)
		if !boxesOverlap(boxes[ii], sourceBoxes[j]) {
			a.budget.stepEach(len(a.sourceSegs[j]))
			continue
		}
		for _, jj := range a.sourceSegs[j] {
			a.budget.step(1)
			if !boxesOverlap(boxes[ii], boxes[jj]) {
				continue
			}
			p, ok := a.segsCrossInteriorAt(ii, jj)
			if !ok {
				continue
			}
			var tol float64
			if isCurvedKind(a.sources[i].kind) {
				tol = math.Max(tol, a.segLen(ii))
			}
			if isCurvedKind(a.sources[j].kind) {
				tol = math.Max(tol, a.segLen(jj))
			}
			explained := false
			for _, e := range events {
				a.budget.step(1)
				if math.Hypot(e.x-p.x, e.y-p.y) <= tol {
					explained = true
					break
				}
			}
			if !explained {
				return false
			}
		}
	}
	return true
}

// segLen is a tiny segment's chord length.
func (a *arranger) segLen(si int) float64 {
	s := &a.segs[si]
	return math.Hypot(s.bx-s.ax, s.by-s.ay)
}

// contactsResolved reports whether the sampling separates the pair's contacts on
// each curved source: two of them falling inside ONE chord of a curve mean the
// sampling cannot resolve the geometry between them, so whatever the exact cuts
// produce there cannot be blessed.
//
// That stretch is a sub-sample cap. The plainest failure is a line whose BOTH ends
// lie on a circle within one sampled chord: neither contact needs a sampled witness
// (each sits at the line's own endpoint), so the host check passes vacuously, yet
// the whole line runs through the sliver OUTSIDE the sampled polygon and the planar
// map collapses — the disk vanishes while the arrangement reads clean. Contacts
// that DO need a witness are held to this too: hosting says the chords cross where
// the curves do, not that the cap between two crossings is resolved at all. A
// caller who wants such a contact blessed raises WithSegmentsPerTurn.
//
// Only CURVED sources are checked. A line is reproduced exactly by its single
// segment, so two contacts sharing it (an ordinary secant) say nothing about
// resolution.
func (a *arranger) contactsResolved(i, j int, events []xEvent) bool {
	for _, src := range [2]int{i, j} {
		a.budget.step(1)
		if !isCurvedKind(a.sources[src].kind) {
			continue
		}
		seen := map[int]struct{}{}
		for _, e := range events {
			a.budget.step(1)
			if a.budget.snapshotOnly() != nil {
				a.budget.reserveBytes(128)
				a.budget.reserveRecords(1)
			}
			t := e.ti
			if src == j {
				t = e.tj
			}
			seg := a.segContaining(src, t)
			if seg < 0 {
				continue
			}
			if _, dup := seen[seg]; dup {
				return false
			}
			seen[seg] = struct{}{}
		}
	}
	return true
}

// segsCrossInterior reports whether two tiny segments cross at a point strictly
// interior to both — the transverse-crossing predicate the consistency gate uses.
// Requiring both-interior (not merely one) excludes a tangential touch at a shared
// sample vertex — a line grazing a circle exactly at a polygon vertex is interior
// to the line but sits at the circle's vertex, a contact the analytic kernel
// correctly reports as a tangency, not a transverse crossing.
func (a *arranger) segsCrossInterior(ii, jj int) bool {
	_, ok := a.segsCrossInteriorAt(ii, jj)
	return ok
}

// segsCrossInteriorAt is segsCrossInterior with the hit itself, for a caller that
// needs where the two chords crossed.
func (a *arranger) segsCrossInteriorAt(ii, jj int) (segHit, bool) {
	p, ok := segParams(&a.segs[ii], &a.segs[jj])
	if !ok {
		return segHit{}, false
	}
	if p.ti <= segEps || p.ti >= 1-segEps || p.tj <= segEps || p.tj >= 1-segEps {
		return segHit{}, false
	}
	return p, true
}

// segContaining returns the index of the source's tiny segment whose natural
// parameter range contains t, or -1 if none. Segments partition [0,1] in source
// parameter; a closed circle's seam sits at a sample vertex (param 0≡1), so no
// segment wraps it.
func (a *arranger) segContaining(src int, t float64) int {
	for _, si := range a.sourceSegs[src] {
		a.budget.step(1)
		s := &a.segs[si]
		lo, hi := s.pa, s.pb
		if hi < lo {
			lo, hi = hi, lo
		}
		if t >= lo-segEps && t <= hi+segEps {
			return si
		}
	}
	return -1
}

// analyticCrossHosted reports whether every analytic transverse crossing of the
// pair has a SAMPLED transverse crossing on the very segments that carry its
// source parameters. Equal crossing counts are not enough: at coarse sampling two
// circles can both show two polygon crossings that sit nowhere near the exact
// intersections (the chords cross where the circles do not). Requiring each exact
// crossing to be witnessed on its own host segment-pair certifies the sampled map
// has the SAME crossing incidence the analytic kernel found — the precondition
// buildGraph needs to resolve faces correctly. Any crossing whose host segments do
// not themselves cross means the sampling is too coarse to host it.
func (a *arranger) analyticCrossHosted(i, j int, events []xEvent) bool {
	for _, e := range events {
		a.budget.step(1)
		if e.kind != evCross {
			continue
		}
		// A crossing the sampled map already carries a vertex for needs no
		// transverse witness — see crossNeedsSampledWitness.
		if !a.crossNeedsSampledWitness(i, j, e) {
			continue
		}
		si := a.segContaining(i, e.ti)
		sj := a.segContaining(j, e.tj)
		if si < 0 || sj < 0 || !a.segsCrossInterior(si, sj) {
			return false
		}
	}
	return true
}

// analyticCrossingsCertified reports whether the pair's exact transverse crossings
// can be injected into the sampled map without changing its topology — the
// incidence certificate for a CURVE/CURVE crossing, where analyticCrossHosted's
// strict host-segment-pair witness does not carry.
//
// It asks the question directly, on the geometry the cut phase actually emits:
// splice each exact crossing point into BOTH sources' polylines at the site
// applyAnalyticCut would use (postCutPolyline, so the gate can never test something
// the cut phase does not do), then require
//
//   - the two spliced polylines to meet ONLY at those points — every contact between
//     them belongs to a crossing point BOTH host segments are incident to
//     (polylinesMeetOnlyAtSharedVertices). A leftover contact has no vertex in the
//     planar map, because a handled pair's sampled crossings are never recorded, so the
//     face walk would run two edges through each other and fuse the regions on either
//     side. That is the round-2 failure exactly. The membership is decided by shared
//     INCIDENCE — an index question, needing no tolerance and no length — never by where
//     the contact sits along its host segments: an arc's own endpoint resting on the
//     interior of the other source's chord, and a transverse pass-through that lands on
//     a sample vertex of one polyline, are both contacts with no node, and a
//     segment-endpoint band admits both of them.
//   - each contact to sit AT the polyline vertex it was mapped to (contactIsVertex).
//     A spliced point satisfies this by construction; a contact postCutPolyline mapped
//     onto an EXISTING vertex need not, because that mapping is decided in the source's
//     parameter and a parameter that close still admits a position gap far above
//     round-off. Where the gap is real the vertex, not the contact, is what the
//     remaining checks and the emitted parameter would describe; where the contact IS
//     the vertex the two are one point and the bound is the true crossing parameter.
//   - the four chord departures at each injected point to ALTERNATE between the two
//     sources (portsCross), in the same rotation order buildGraph sorts by. Meeting
//     at a point is not crossing at it: if both of one source's chords leave on the
//     same side of the other's, the loops touch, and the face walk pairs the wrong
//     half-edges. A contact at an open source's own ENDPOINT has only three
//     departures and so can never pass — the sampled fallback owns that case.
//
// Together those are the polygonal statement of "the sampled map has the same
// crossing incidence as the exact geometry", which is what injecting an exact cut
// needs and all it needs. The first and third are threshold-free — no tolerance, no
// chord-length bound, no crossing-angle floor — so a shallow crossing is judged by
// whether the chords actually resolve it, not by how shallow it is. Only the second
// compares a position, and it decides only "one point or two", with the same identity
// band vertexCertifies uses, bounded by the vertex's own chord as vertexCertifies is
// bounded by its source's own extent, so a distant object cannot widen it. No
// crossing-angle or chord-length threshold enters any of the three.
//
// Why analyticCrossHosted is not that statement for this pair: it requires the
// crossing to be witnessed on the very segment pair carrying its two source
// parameters. The sampled crossing sits off the exact one by roughly the sagitta
// divided by the sine of the crossing angle, so whenever that offset carries it into
// a neighbouring segment the witness is looked for in the wrong place. With a line
// operand only one grid can be off (the line's polyline IS the line, one segment
// covering it); with two sampled curves both can, and the miss rate stops falling
// with density in any useful way — it aliases against the two sampling grids.
func (a *arranger) analyticCrossingsCertified(i, j int, events []xEvent) bool {
	var ti, tj []float64
	var pts [][2]float64
	for _, e := range events {
		a.budget.step(1)
		if e.kind != evCross {
			continue
		}
		ti = chargedAppend(a.budget, ti, e.ti)
		tj = chargedAppend(a.budget, tj, e.tj)
		pts = chargedAppend(a.budget, pts, [2]float64{e.x, e.y})
	}
	if len(pts) == 0 {
		return true
	}
	pi, ci := a.postCutPolyline(i, ti, pts)
	pj, cj := a.postCutPolyline(j, tj, pts)
	if pi == nil || pj == nil {
		return false // a contact the sampled polyline has no place for
	}
	if !polylinesMeetOnlyAtSharedVertices(pi, ci, a.sources[i].closed, pj, cj, a.sources[j].closed, a.budget.snapshotOnly()) {
		return false
	}
	for k := range pts {
		a.budget.step(1)
		if !a.contactIsVertex(pi, ci[k], pts[k]) || !a.contactIsVertex(pj, cj[k], pts[k]) {
			return false
		}
		if a.budget.snapshotOnly() != nil {
			a.budget.reserveBytes(128)
			a.budget.reserveRecords(4)
		}
		if !portsCross(pi, ci[k], a.sources[i].closed, pj, cj[k], a.sources[j].closed) {
			return false
		}
	}
	return true
}

// contactIsVertex reports whether the polyline vertex a contact was mapped to IS the
// contact point, at the round-off identity band — bounded by TWO yardsticks at once, the
// scene's own scale and the CHORD the vertex sits on, exactly as carriersIdentical bounds
// a carrier match by both the scene band and the carrier-local one.
//
// For a spliced contact this holds by construction — the vertex is the contact point, at
// zero distance. It is load-bearing for a contact cutSite reported as already carrying a
// vertex: that decision is made in the source's PARAMETER (within segEps of a segment
// boundary), and a parameter that close still admits a POSITION gap of up to a few times
// segEps·segment length, orders of magnitude above the identity band. Certifying a contact
// with a real gap hands the sampled vertex's own parameter — a plain sample fraction i/n —
// out as an exact bound, describing a point the crossing is not at. A curve/curve pair has
// no second safety net here: certification exempts it from the taint passes that would
// otherwise mark a weld inexact, so the certificate itself has to refuse. Refusing means
// the sampled fallback, where the parameter is reported inexact and the topology is
// unchanged. A contact that IS the vertex passes and keeps its exact bound: the sample
// fraction and the true crossing parameter are then the same number, and evaluating it
// reproduces the emitted point, which is all TExact claims.
//
// The CHORD-LOCAL band is what keeps the question about THIS contact. a.scale is the whole
// scene's bounding-box extent, so an unrelated object far away widens it: with a circle of
// radius 5 the verdict flips at a scene extent of about 24.5·r, so ONE construction line
// parked 100 units away turns a contact 1.1e-10 off its vertex — a gap the same pair
// correctly refuses when drawn alone — into a certified one, publishing the vertex's own
// sample fraction as an exact crossing parameter. Nothing about the pair changed; only the
// scene did. The gap is measured against the chord the vertex belongs to, which is the
// only length the mapping decision (a segEps window on that chord's parameter) is stated
// in, and no distant object can inflate it.
func (a *arranger) contactIsVertex(p [][2]float64, k int, pt [2]float64) bool {
	if k < 0 || k >= len(p) {
		return false
	}
	gap := math.Hypot(p[k][0]-pt[0], p[k][1]-pt[1])
	return gap <= weldIdentEps*a.scale && gap <= weldIdentEps*polylineChordAt(p, k)
}

// polylineChordAt returns the longer of the chords meeting at the polyline's k-th vertex —
// the local length scale of the mapping that put a contact there. The longer of the two is
// the one whose segEps parameter window admits the widest position gap, so it is the bound
// the check has to be stated against; a lone vertex (no chord) has no local scale and
// admits only an exact match.
func polylineChordAt(p [][2]float64, k int) float64 {
	out := 0.0
	if k > 0 {
		out = math.Max(out, math.Hypot(p[k][0]-p[k-1][0], p[k][1]-p[k-1][1]))
	}
	if k+1 < len(p) {
		out = math.Max(out, math.Hypot(p[k+1][0]-p[k][0], p[k+1][1]-p[k][1]))
	}
	return out
}

// noteSampledContact records that the SAMPLED loop put a contact between two DIFFERENT
// sources at (x,y): a chord/chord crossing, or a weld of their sample vertices (the
// shape a crossing takes when it lands on a sample vertex of both). It is the evidence
// refuseExactOnFusedMap reconciles a refused analytic crossing against
// (sampledRepresents).
func (a *arranger) noteSampledContact(i, j int, x, y float64) {
	if i == j {
		return
	}
	k := pairKey(i, j)
	if a.budget.snapshotOnly() != nil {
		a.budget.reserveBytes(256)
		a.budget.reserveRecords(1)
	}
	a.sampledContacts[k] = chargedAppend(a.budget, a.sampledContacts[k], [2]float64{x, y})
}

// refuseExactOnFusedMap withdraws exact authority from every source of a connected
// component whose planar map may be FUSED — one carrying a crossing that is missing
// from the sampled map the pair was handed back to.
//
// The pair handed back is a curve/curve crossing the incidence certificate REFUSED
// (deferredCross). It rests on the sampled path, which is sound only while that path
// RESOLVES the crossing. Below the density where the two chord polylines meet at all,
// it does not: the crossing disappears, the regions it separates fuse, and nothing
// flags it (this is the sampled path's own pre-existing sampling limit — the region
// count changes with WithSegmentsPerTurn either way, and repairing that is not what
// this pass is for). What this pass prevents is the fused map being published as EXACT.
// The other pairs of the same component are certified on their own merits and cut
// exactly, so every surviving fragment reports TExact — describing a topology that is
// wrong. Three r=5 circles in general position show it directly: two pairs certify, the
// third pair's shallow crossing is below the sampling, and the arrangement reports five
// regions with every bound exact where seven is the truth.
//
// A SAMPLED-ONLY pair — one involving an ellipse, conic, spline or NURBS — can hide a
// crossing the same way. Its exactness is answered a whole level up, by the exactAllowed
// scene gate (such a pair only exists in a scene that publishes no exact bound at all),
// and its DEGENERACY by nearMissGuard. Nothing here estimates how far a chord runs from
// its curve; the bounds that do are in geom/near_miss.go and are read only there.
//
// The unit is the CONNECTED COMPONENT, not the offending pair: a fused crossing moves
// the face boundaries of every cycle it takes part in, so a fragment of ANY source
// reachable through contacts is describing the fused map. Sources are joined here by
// CONTACT — an analytic event of a handled pair, a refused crossing, or a sampled
// contact. A handled pair with NO event is not a contact and must not join: the kernel
// classified those two sources and found they never meet, so an untouched cluster
// elsewhere in the scene keeps its exactness however busy the rest of the drawing is.
//
// Refusal costs only the exactness FLAG. Topology, areas and degeneracy are untouched,
// and the reported ranges stay the sampled ones, which is exactly what the same
// geometry reported before curve/curve crossings could certify at all.
func (a *arranger) refuseExactOnFusedMap() {
	if len(a.deferredCross) == 0 && !a.ledgerOn {
		return
	}
	a.auditPairLedger()
	var uf unionFind
	if budget := a.budget.snapshotOnly(); budget != nil {
		budget.preflight(len(a.sources))
		uf = newBoundedUnionFind(len(a.sources), budget)
	} else {
		uf = newUnionFind(len(a.sources))
	}
	for k, evs := range a.events {
		a.budget.step(1)
		if len(evs) == 0 {
			continue // classified and found not to meet — no contact, no component edge
		}
		uf.union(k[0], k[1])
	}
	for k := range a.deferredCross {
		a.budget.step(1)
		uf.union(k[0], k[1])
	}
	for k := range a.sampledContacts {
		a.budget.step(1)
		uf.union(k[0], k[1])
	}
	fused := map[int]struct{}{}
	// An unproven ledger pair may hide a contact the sampled map does not carry, so
	// its component is withdrawn exactly like a refused crossing's. The pair joins
	// the component first, so the two sources land in one.
	for k, e := range a.ledger {
		a.budget.step(1)
		if e.verdict == verdictUnproven {
			uf.union(k[0], k[1])
		}
	}
	for k, e := range a.ledger {
		a.budget.step(1)
		if e.verdict == verdictUnproven {
			fused[uf.find(k[0])] = struct{}{}
		}
	}
	for k, evs := range a.deferredCross {
		a.budget.step(1)
		for _, e := range evs {
			a.budget.step(1)
			if a.sampledRepresents(k[0], k[1], e) {
				continue
			}
			fused[uf.find(k[0])] = struct{}{}
			break
		}
	}
	if len(fused) == 0 {
		return
	}
	a.exactRefused = make([]bool, a.budget.preflight(len(a.sources)))
	for s := range a.sources {
		a.budget.step(1)
		if _, bad := fused[uf.find(s)]; bad {
			a.exactRefused[s] = true
		}
	}
}

// sampledRepresents reports whether the sampled map carries a contact for a refused
// analytic crossing of the pair.
//
// The sampled crossing does not sit ON the exact one — it is displaced by roughly the
// chord sagitta divided by the sine of the crossing angle — so the question is asked
// within one chord of the two host segments (the same bound sampledCrossingsExplained
// uses, and where the chord approximation's own error lives), floored at the vertex
// merge tolerance for a contact the sampling recorded as a weld. Judging a represented
// crossing unrepresented costs only the exactness flag on that component; the reverse
// would publish a fused map as exact, so the bound is deliberately the tight one.
func (a *arranger) sampledRepresents(i, j int, e xEvent) bool {
	tol := a.merge
	if si := a.segContaining(i, e.ti); si >= 0 {
		tol = math.Max(tol, a.segLen(si))
	}
	if sj := a.segContaining(j, e.tj); sj >= 0 {
		tol = math.Max(tol, a.segLen(sj))
	}
	for _, p := range a.sampledContacts[pairKey(i, j)] {
		a.budget.step(1)
		if math.Hypot(p[0]-e.x, p[1]-e.y) <= tol {
			return true
		}
	}
	return false
}

// postCutPolyline returns source src's sampled polyline with the given exact contact
// points spliced in — the geometry split() emits once applyAnalyticCut has run — plus
// the index each contact occupies in it.
//
// The splice sites come from cutSite, the same call applyAnalyticCut acts on, so the
// polyline this builds is the one the cut phase produces and not an idealization of
// it: a contact the sampled map already has a vertex for (a source endpoint, a sample
// vertex) is NOT inserted — it maps to that existing vertex, exactly as
// applyAnalyticCut records nothing there, and WHICH vertex is read off cutSite's local
// parameter. A nil polyline means some contact sits on no sampled segment at all,
// which no splice can represent. The mapped vertex is not assumed to BE the contact:
// the caller checks that (contactIsVertex), because the parameter cutSite decided on
// bounds no position gap.
func (a *arranger) postCutPolyline(src int, ts []float64, pts [][2]float64) ([][2]float64, []int) {
	segs := a.sourceSegs[src]
	if len(segs) == 0 {
		return nil, nil
	}
	type site struct {
		seg   int     // index into a.segs
		pos   int     // that segment's position along the source
		local float64 // local chord parameter within it
		atVtx bool    // the sampled map already carries a vertex here
		k     int     // index into the caller's contact list
	}
	pos := make(map[int]int, a.budget.preflight(len(segs)))
	for n, si := range segs {
		a.budget.step(1)
		pos[si] = n
	}
	sites := make([]site, 0, a.budget.preflight(len(ts)))
	for k, t := range ts {
		a.budget.step(1)
		seg, local, atVtx := a.cutSite(src, t)
		n, ok := pos[seg]
		if seg < 0 || !ok {
			return nil, nil
		}
		sites = chargedAppend(a.budget, sites, site{seg: seg, pos: n, local: local, atVtx: atVtx, k: k})
	}
	a.budget.reserveSort(len(sites))
	sort.Slice(sites, func(x, y int) bool {
		a.budget.step(1)
		if sites[x].pos != sites[y].pos {
			return sites[x].pos < sites[y].pos
		}
		return sites[x].local < sites[y].local
	})
	out := make([][2]float64, 0, a.budget.preflight(len(segs)+1+len(sites)))
	at := make([]int, a.budget.preflight(len(ts)))
	segStart := make([]int, a.budget.preflight(len(segs)))
	for n, si := range segs {
		a.budget.step(1)
		s := &a.segs[si]
		segStart[n] = len(out)
		out = chargedAppend(a.budget, out, [2]float64{s.ax, s.ay})
		for _, c := range sites {
			a.budget.step(1)
			if c.pos == n && !c.atVtx {
				out = chargedAppend(a.budget, out, pts[c.k])
				at[c.k] = len(out) - 1
			}
		}
	}
	end := &a.segs[segs[len(segs)-1]]
	lastIdx := len(out)
	out = chargedAppend(a.budget, out, [2]float64{end.bx, end.by})
	// A contact already carrying a vertex maps to it: the segment's own start when
	// its local parameter sits at 0, else the vertex that begins the next segment
	// (the last segment's end being the polyline's own end).
	for _, c := range sites {
		a.budget.step(1)
		if !c.atVtx {
			continue
		}
		switch {
		case c.local <= 0.5:
			at[c.k] = segStart[c.pos]
		case c.pos+1 < len(segs):
			at[c.k] = segStart[c.pos+1]
		default:
			at[c.k] = lastIdx
		}
	}
	return out, at
}

// polylinesMeetOnlyAtSharedVertices reports whether the two spliced polylines meet ONLY
// at the injected contact points — every contact between a segment of one and a segment
// of the other belongs to a contact both segments are INCIDENT to. Contact k is the
// vertex ci[k] of pi and the vertex cj[k] of pj (postCutPolyline's second return), so a
// contacting segment pair is admissible exactly when some k has ci[k] as an end of the
// pi segment and cj[k] as an end of the pj segment.
//
// The test is COMBINATORIAL, and that is the point: no tolerance, no scene scale and no
// chord length enters it. Two segments sharing an endpoint meet only there unless they
// are collinear, and collinearOverlap refuses collinearity outright below, so shared
// incidence admits exactly the contacts that ARE an injected crossing point. Comparing
// the contact's POSITION against the injected points instead — which is what this
// predicate used to do — needs a band to compare within, and the only one available here
// is weldIdentEps·scale, the whole scene's bounding-box extent: unlike contactIsVertex
// (bounded by the vertex's own chord) and vertexCertifies (bounded by the source's own
// extent), this predicate has no single source or vertex to state a local yardstick
// against, so a distant unrelated object widened what counts as one point HERE. The
// chord/chord intersection segParams computes is displaced from the true crossing by
// roughly the chord sagitta over the sine of the crossing angle, so no chord-local band
// could replace the scene one either. Asking which vertices the segments meet at needs
// no band at all.
//
// Incidence is decided by INDEX, never by where the contact sits along its host
// segments. Excluding a contact whose segment parameter sits within segEps of either
// segment's end — an earlier form of this part — is a different question, and the gap
// between the two admits contacts that carry no node in the planar map:
//
//   - a source's own ENDPOINT resting on the INTERIOR of the other source's chord. The
//     endpoint is one segment's parameter 1, so the band excused it, while the contact
//     is a real meeting of the two polylines that the exact geometry does not have.
//   - a genuine transverse PASS-THROUGH that happens to land on a sample vertex of one
//     of the polylines. It is the same crossing the gate exists to refuse, waved
//     through for sitting at a vertex of one source rather than being a vertex of both.
//
// PARALLEL pairs never reach segParams at all: it rejects a pair by its determinant
// before any range test, so a collinear OVERLAP — two chords sharing a whole span rather
// than a point — arrives as silence. collinearOverlap is the same coincident-edge test
// the sampled loop uses, and an overlap of positive length is never a transverse
// crossing, so it is refused outright — and refusing it first is what lets the shared
// endpoint above stand for "these two segments meet nowhere else".
//
// Refusing costs the sampled fallback, which keeps the correct sampled topology and
// reports TExact=false; accepting one of these publishes a fused map as exact.
// polylineSegmentBox uses the same reach as the arrangement broad phase for
// segParams and collinearOverlap. A cut changes a chord's length, so the box
// is built from the two points those predicates actually read.
func polylineSegmentBox(a, b [2]float64) segBox {
	r := broadPhaseRel * math.Hypot(b[0]-a[0], b[1]-a[1])
	return segBox{min(a[0], b[0]) - r, min(a[1], b[1]) - r,
		max(a[0], b[0]) + r, max(a[1], b[1]) + r}
}

func polylinesMeetOnlyAtSharedVertices(pi [][2]float64, ci []int, iClosed bool, pj [][2]float64, cj []int, jClosed bool, budgets ...*arrangeBudget) bool {
	budget := firstBudget(budgets)
	boxesJ := make([]segBox, budget.preflight(len(pj)-1))
	var boxJ segBox // of the whole polyline pj
	for y := range boxesJ {
		budget.step(1)
		boxesJ[y] = polylineSegmentBox(pj[y], pj[y+1])
		if y == 0 {
			boxJ = boxesJ[0]
		}
		boxJ = boxJ.union(boxesJ[y])
	}
	shared := func(x, y int) bool {
		for k := range ci {
			budget.step(1)
			if segIncident(pi, iClosed, ci[k], x) && segIncident(pj, jClosed, cj[k], y) {
				return true
			}
		}
		return false
	}
	for x := 0; x+1 < len(pi); x++ {
		budget.step(1)
		si := tinySeg{ax: pi[x][0], ay: pi[x][1], bx: pi[x+1][0], by: pi[x+1][1]}
		boxI := polylineSegmentBox(pi[x], pi[x+1])
		if !boxesOverlap(boxI, boxJ) {
			budget.stepEach(len(boxesJ))
			continue
		}
		for y := 0; y+1 < len(pj); y++ {
			budget.step(1)
			if !boxesOverlap(boxI, boxesJ[y]) {
				continue
			}
			sj := tinySeg{ax: pj[y][0], ay: pj[y][1], bx: pj[y+1][0], by: pj[y+1][1]}
			if _, _, ok := collinearOverlap(&si, &sj); ok {
				return false
			}
			if _, ok := segParams(&si, &sj); !ok {
				continue
			}
			if !shared(x, y) {
				return false
			}
		}
	}
	return true
}

// segIncident reports whether the polyline's seg-th segment — the one spanning vertices
// seg and seg+1 — has vertex v as one of its ends.
//
// A CLOSED source's polyline repeats its seam vertex at index 0 and at the end (the two
// copies differ by round-off, so they can only be recognized as one by the flag, never by
// comparing coordinates), and polylinePorts already reads either index as naming the one
// seam vertex. Both segments meeting there are incident to it, so a contact the seam
// carries must admit both — reading only the index it was reported at would refuse the
// pair for its own second neighbour.
func segIncident(p [][2]float64, closed bool, v, seg int) bool {
	if v < 0 || v >= len(p) {
		return false
	}
	if closed && len(p) >= 3 && (v == 0 || v == len(p)-1) {
		return seg == 0 || seg == len(p)-2
	}
	return seg == v || seg+1 == v
}

// portsCross reports whether the two polylines genuinely cross at the vertex each
// carries the contact at: their four chord departures must alternate between the
// sources in angular order — the rotation order buildGraph itself sorts half-edges
// by, so this is the map's own criterion, not a proxy for it.
//
// Anything that is not four departures fails. An index of -1 (no such vertex) has
// none. A vertex with a SINGLE departure is an open curve's ENDPOINT: the curve stops
// there, so it contributes one direction, the four cannot alternate, and there is no
// crossing here to certify — the contact is a T-junction, which the exact geometry may
// well have but which this predicate has no evidence about. Passing it certified the
// injected cut against nothing, and the cut then bent the other source's chord through
// the endpoint and silently erased a region; such a contact takes the sampled fallback
// instead. A CLOSED source's seam is not the endpoint case and must not be read as one
// — hence the per-polyline closed flag.
func portsCross(pi [][2]float64, a int, aClosed bool, pj [][2]float64, b int, bClosed bool) bool {
	di := polylinePorts(pi, a, aClosed)
	dj := polylinePorts(pj, b, bClosed)
	if len(di) != 2 || len(dj) != 2 {
		return false
	}
	angs := [4]float64{
		math.Atan2(di[0][1], di[0][0]), math.Atan2(di[1][1], di[1][0]),
		math.Atan2(dj[0][1], dj[0][0]), math.Atan2(dj[1][1], dj[1][0]),
	}
	src := [4]int{0, 0, 1, 1}
	for x := 1; x < 4; x++ {
		for y := x; y > 0 && angs[y] < angs[y-1]; y-- {
			angs[y], angs[y-1] = angs[y-1], angs[y]
			src[y], src[y-1] = src[y-1], src[y]
		}
	}
	return src[0] != src[1] && src[1] != src[2] && src[2] != src[3]
}

// polylinePorts returns the chord departure vectors at the polyline's k-th vertex.
// An interior vertex has two and an OPEN curve's endpoint has one. A CLOSED source's
// polyline repeats its seam vertex at index 0 and at the end, so either index names
// the one seam vertex, whose two departures are its two distinct neighbours.
func polylinePorts(p [][2]float64, k int, closed bool) [][2]float64 {
	if k < 0 || k >= len(p) {
		return nil
	}
	if closed && len(p) >= 3 && (k == 0 || k == len(p)-1) {
		return [][2]float64{
			{p[1][0] - p[0][0], p[1][1] - p[0][1]},
			{p[len(p)-2][0] - p[len(p)-1][0], p[len(p)-2][1] - p[len(p)-1][1]},
		}
	}
	if len(p) < 2 {
		return nil
	}
	out := make([][2]float64, 0, 2)
	if k > 0 {
		out = append(out, [2]float64{p[k-1][0] - p[k][0], p[k-1][1] - p[k][1]})
	}
	if k+1 < len(p) {
		out = append(out, [2]float64{p[k+1][0] - p[k][0], p[k+1][1] - p[k][1]})
	}
	return out
}

// crossNeedsSampledWitness reports whether an analytic transverse crossing has to
// be witnessed by a sampled interior crossing of the two polylines.
//
// A witness is needed only when the crossing inserts a NEW vertex on both sources.
// That is the case the gate exists for: the injected point sits on the true curve,
// off the chord by up to the sagitta, so at coarse sampling it can bend the polygon
// through the other curve the wrong way (the vanished disk) — and the sampled map
// hosting the same crossing is the evidence it does not.
//
// A crossing that lands where the sampled map ALREADY has a vertex inserts nothing
// there (cutSite says so, and applyAnalyticCut acts on exactly that answer), so
// there is nothing to bend and nothing to witness. Two ordinary arrangements reach
// this, and both used to be flagged degenerate:
//
//   - a contact at a source's own ENDPOINT — a corner join between two curves, or a
//     spur ending on a circle (the gear flank meeting its root circle). It splits
//     only the other source, at the exact point the endpoint's own vertex welds to.
//   - a contact at an interior SAMPLE VERTEX — the sample vertex IS the true
//     crossing point (the vertex is the source evaluated at that parameter, and the
//     parameters agree), so the polyline already passes through it.
//
// The sampled interior predicate can never host either one (a contact at a segment
// boundary is not interior to that segment), so requiring a witness there asks for
// evidence that cannot exist. What such contacts get instead is contactsResolved,
// which checks the sampling is fine enough to separate them.
func (a *arranger) crossNeedsSampledWitness(i, j int, e xEvent) bool {
	segI, _, vertI := a.cutSite(i, e.ti)
	segJ, _, vertJ := a.cutSite(j, e.tj)
	if segI < 0 || segJ < 0 {
		// The crossing parameter sits on no tiny segment at all. Demand a witness so
		// analyticCrossHosted rejects it, rather than blessing a contact the sampled
		// map has no place for.
		return true
	}
	return !vertI && !vertJ
}

// cutSite locates the tiny segment of source src carrying an analytic contact at
// source parameter t, returning that segment's index and the contact's local chord
// parameter. The index is -1 when no segment covers t.
//
// atVertex reports that the contact needs no cut because the sampled map already
// has a vertex there: the source's own endpoint (a join, which never splits it), or
// a tiny-segment boundary (a sample vertex, which is already at the true parameter).
// It is the single place that decision is made — applyAnalyticCut acts on it, and
// crossNeedsSampledWitness reads it — so what the gate expects can never drift from
// what the cut phase does.
//
// The local parameter is reported for a SOURCE END too, and it is the real one — 0
// at the source's start, 1 at an open source's end — not a placeholder. postCutPolyline
// reads it to decide WHICH sampled vertex the contact occupies, and a hardcoded 0 named
// the far end of the last segment for a contact at t=1: the certificate then ran on a
// vertex a whole chord away from the contact, which has the two departures the real
// endpoint does not, and blessed a crossing the injected cut went on to erase a region
// over.
func (a *arranger) cutSite(src int, t float64) (int, float64, bool) {
	if atSourceEnd(&a.sources[src], t) {
		si := a.segContaining(src, t)
		if si < 0 {
			return -1, 0, true
		}
		return si, segLocal(&a.segs[si], t), true
	}
	for _, si := range a.sourceSegs[src] {
		a.budget.step(1)
		s := &a.segs[si]
		lo, hi := s.pa, s.pb
		if hi < lo {
			lo, hi = hi, lo
		}
		if t < lo-segEps || t > hi+segEps {
			continue
		}
		local := segLocal(s, t)
		return si, local, local <= segEps || local >= 1-segEps
	}
	return -1, 0, false
}

// segLocal maps a source parameter onto the segment's local chord parameter, clamped
// to [0,1] — a source parameter reaches this a hair outside the segment's own span
// (both the atSourceEnd band and the segEps slack in the scan admit that), and a local
// parameter outside [0,1] names no point of the chord.
func segLocal(s *tinySeg, t float64) float64 {
	if s.pb == s.pa {
		return 0
	}
	local := (t - s.pa) / (s.pb - s.pa)
	return math.Min(1, math.Max(0, local))
}

// applyAnalyticCut records an exact cut at source-parameter t (event point x,y) on
// the tiny segment of source src that contains t. A cut at a segment boundary or a
// source endpoint reuses the existing vertex and records nothing — the vertex is
// already there, at the true parameter, so the fragment bounds it yields stay exact.
func (a *arranger) applyAnalyticCut(src int, t, x, y float64) {
	a.applyAnalyticCutCross(src, t, x, y, nil, nil)
}

func (a *arranger) applyAnalyticCutCross(src int, t, x, y float64,
	cross *LineLineCrossing, circleCross *LineCircleCrossing) {
	si, local, atVertex := a.cutSite(src, t)
	if si < 0 || atVertex {
		return
	}
	a.segs[si].cuts = chargedAppend(a.budget, a.segs[si].cuts, cut{
		t: local, px: x, py: y, exact: true, cross: cross, circleCross: circleCross,
	})
}

// resolveCoincidentOverlap cuts both sources of a certified, single-window
// coincident-carrier overlap at its two boundary points and records a
// suppression window on the LOSING source (j, always the higher of the pair's
// indices — analyticPrepass's own i<j iteration order — see "The SourceIndex
// decision" in docs/coincident-carrier-resolution-design.md), so split() omits
// its edges over the shared span; the NAMED source i represents it instead.
//
// Both boundary points are exact — each is one operand's own domain end or the
// other's, never a solved root — and both cuts are stamped exact:true on BOTH
// sources even though each point lies on only one operand's own curve. That is
// sound only because the event is emitted only for carriers identical at round-off
// (carriersIdentical for circles, linesIdentical for lines), which bounds how far
// the point can sit off the other operand's own curve.
//
// Recording the window is a CLAIM, not the resolution: nothing here predicts what
// the cut phase and split's per-segment dedup will make of these two boundaries.
// certifySuppression settles that inside split(), with the emitted fragments in
// hand, and withdraws the record — flagging the pair degenerate, exactly as every
// other out-of-scope overlap is flagged — when the boundaries did not survive as
// distinct fragment bounds shared by both sources.
func (a *arranger) resolveCoincidentOverlap(i, j int, e xEvent) {
	ov := e.overlap
	a.applyAnalyticCut(i, ov.loTi, ov.loX, ov.loY)
	a.applyAnalyticCut(i, ov.hiTi, ov.hiX, ov.hiY)
	a.applyAnalyticCut(j, ov.loTj, ov.loX, ov.loY)
	a.applyAnalyticCut(j, ov.hiTj, ov.hiX, ov.hiY)
	if a.suppressed == nil {
		a.suppressed = map[int][]int{}
	}
	var win suppressionWindow = angularWindow{cx: a.sources[j].cx, cy: a.sources[j].cy, angLo: ov.angLo, width: ov.width}
	if a.sources[j].kind == srcLine {
		win = paramWindow{lo: math.Min(ov.loTj, ov.hiTj), hi: math.Max(ov.loTj, ov.hiTj)}
	}
	if a.budget.snapshotOnly() != nil {
		a.budget.reserveBytes(256)
		a.budget.reserveRecords(1)
	}
	a.suppressed[j] = chargedAppend(a.budget, a.suppressed[j], len(a.overlaps))
	a.overlaps = chargedAppend(a.budget, a.overlaps, coincidentOverlap{
		named: i, losing: j,
		loX: ov.loX, loY: ov.loY, hiX: ov.hiX, hiY: ov.hiY,
		repX: e.x, repY: e.y,
		win: win,
	})
}

// certifySuppression is the POSTCONDITION each recorded coincident-carrier
// suppression window must clear before split() acts on it, and the reason the
// window's boundaries are no longer predicted anywhere earlier.
//
// The window is stated at analytic-pass time in exact angles, but suppression is
// only sound while both of its boundaries really are boundaries of the losing
// source's emitted fragments AND of the named source's — that is what makes "no
// emitted fragment straddles a window boundary" (angularWindow.contains) true, and
// what lets the named source's surviving edge attach where the losing source's kept
// fragments end. Every earlier attempt to predict that outcome disagreed with it by
// a different route: applyAnalyticCut records nothing when cutSite judges — in
// PARAMETER space — that a vertex is already there, and split's per-segment dedup
// then drops any boundary a COMPETING cut lands within segEps of, a global decision
// over every cut on that segment that no per-boundary precondition can see.
//
// So the check is made where the outcome is known: over the fragments split has
// already built and canonicalized. Both boundaries must resolve to a graph vertex
// that bounds a fragment of the losing source AND a fragment of the named source —
// the SAME vertex on both, since a vertex is exactly what the two sources have to
// share for the loop to close — and the two must be DISTINCT vertices, or the span
// between them was never emitted. Identity is decided by vertex, never by distance;
// a.merge only locates which vertex a boundary point belongs to, which is the
// welding radius by definition.
//
// A window that fails is withdrawn rather than repaired: the losing source then
// emits its coincident span exactly as it did before this design, and the pair is
// flagged degenerate — the conservative verdict a caller can act on, in place of a
// silently deleted region.
func (a *arranger) certifySuppression(frags []splitFrag) {
	if len(a.overlaps) == 0 {
		return
	}
	bounds := make([]map[int]struct{}, a.budget.preflight(len(a.sources)))
	// Only overlap participants are queried below. The bounded path retains
	// its original collection and work charges.
	if a.budget == nil {
		for _, o := range a.overlaps {
			if bounds[o.named] == nil {
				bounds[o.named] = make(map[int]struct{})
			}
			if bounds[o.losing] == nil {
				bounds[o.losing] = make(map[int]struct{})
			}
		}
	}
	for _, f := range frags {
		a.budget.step(1)
		src := a.segs[f.seg].src
		if bounds[src] == nil {
			if a.budget == nil {
				continue
			}
			if a.budget.snapshotOnly() != nil {
				a.budget.reserveBytes(256)
				a.budget.reserveRecords(1)
			}
			bounds[src] = map[int]struct{}{}
		}
		if a.budget.snapshotOnly() != nil {
			a.budget.reserveBytes(128)
			a.budget.reserveRecords(2)
		}
		bounds[src][f.u] = struct{}{}
		bounds[src][f.v] = struct{}{}
	}
	for k := range a.overlaps {
		a.budget.step(1)
		o := &a.overlaps[k]
		vLoN, okLoN := a.boundVertexAt(bounds[o.named], o.loX, o.loY)
		vHiN, okHiN := a.boundVertexAt(bounds[o.named], o.hiX, o.hiY)
		vLoL, okLoL := a.boundVertexAt(bounds[o.losing], o.loX, o.loY)
		vHiL, okHiL := a.boundVertexAt(bounds[o.losing], o.hiX, o.hiY)
		if okLoN && okHiN && okLoL && okHiL && vLoN == vLoL && vHiN == vHiL && vLoL != vHiL {
			continue
		}
		o.refused = true
		a.flagDegeneratePair(o.repX, o.repY, o.named, o.losing)
	}
}

// boundVertexAt returns the graph vertex, among those bounding a source's emitted
// fragments, that the point (x,y) belongs to: the nearest one within the vertex
// table's own merge tolerance, which is precisely the radius at which canon would
// have welded the point onto it. Ties break to the lower vertex id so the answer
// does not depend on map iteration order.
//
// The merge-tolerance reject is exactly canon's own weld radius, and splitFragments'
// canonical insertion order is chosen to keep it so: it reorders the points canon sees
// without touching canon's rule, so a vertex still carries the coordinates of one
// member of its cluster and every member still lies within a.merge of it. A weld that
// dropped that bound — pooling a cluster of unbounded span into one representative —
// would put a window boundary outside this radius of the vertex it certifies against,
// and the window would be withdrawn for a reason that has nothing to do with the
// geometry.
func (a *arranger) boundVertexAt(verts map[int]struct{}, x, y float64) (int, bool) {
	best, bestD := -1, math.Inf(1)
	for v := range verts {
		a.budget.step(1)
		vx, vy := a.verts.coord(v)
		d := math.Hypot(vx-x, vy-y)
		if d > a.merge {
			continue
		}
		if d < bestD || (d == bestD && v < best) {
			best, bestD = v, d
		}
	}
	return best, best >= 0
}

// fragmentSuppressed reports whether the fragment of source src spanning natural
// parameters p0..p1 falls inside a suppression window still standing for src (one
// certifySuppression withdrew suppresses nothing).
//
// The fragment is classified by the source EVALUATED at its parameter midpoint — a
// point on the source by construction, whatever the fragment's extent. Its CHORD
// midpoint is not a substitute: for a fragment spanning half a circle the chord is a
// diameter and its midpoint is the carrier centre itself, where the window's angle
// test reads atan2(0,0) = 0 and suppresses (or keeps) the fragment for a reason that
// has nothing to do with where it lies. A tiny segment never wraps a closed source's
// seam, so the midpoint parameter is genuinely between p0 and p1.
func (a *arranger) fragmentSuppressed(src int, p0, p1 float64) bool {
	ks := a.suppressed[src]
	if len(ks) == 0 {
		return false
	}
	s := &a.sources[src]
	mid := (p0 + p1) / 2
	for _, k := range ks {
		a.budget.step(1)
		if !a.overlaps[k].refused && a.overlaps[k].win.covers(s, mid) {
			return true
		}
	}
	return false
}

// taintMergedEndpoints taints the sample vertices of two DIFFERENT sources whose
// tiny-segment endpoints canonicalize to the same graph vertex (they lie within the
// vertex-merge tolerance). Such a vertex is shared, so every source incident to it
// at an interior sample vertex is split there — and the contact was found by the
// sampled polyline, not the closed-form kernel, so its parameter must read sampled.
//
// The merge tolerance is the SAME one buildGraph's vertex table uses, which is what
// makes this exhaustive: the sampled crossing test can only see a contact inside its
// parametric window, so it alone cannot guarantee every merged vertex is accounted
// for. taintSampledVertex no-ops at a source's own endpoint, so an ordinary
// end-to-end join between two curves stays a join.
func (a *arranger) taintMergedEndpoints(si, sj *tinySeg) {
	a.forEachMergedEnd(si, sj, func(e mergedEnd) {
		// A weld IS a contact the sampled map made between the two sources — the
		// shape a crossing takes when it lands on a sample vertex of both rather
		// than interior to a chord of each. refuseExactOnFusedMap reads it as such.
		a.noteSampledContact(si.src, sj.src, e.xi, e.yi)
		a.taintSampledVertex(si.src, e.ti)
		a.taintSampledVertex(sj.src, e.tj)
	})
}

// auditMergedEndpoints is taintMergedEndpoints for a pair the analytic pre-pass
// HANDLED. Being handled means the closed-form kernel is authoritative about where
// the two sources meet — but the vertex table still welds sample vertices by
// DISTANCE, and the two rules do not agree: a line whose true circle intersections
// sit just OUTSIDE its segment produces no analytic event at all, yet its endpoint
// can still land within the merge tolerance of a circle sample vertex and weld. The
// weld splits the circle in the graph all the same, and nothing exact explains where.
//
// So each weld is audited against the pair's own events: a weld an analytic event
// sits at keeps its honest exactness (the kernel found a real contact there, and the
// parameter at that vertex is the true one — an exact cut must not be laundered into
// a sampled one), while a weld NO event explains is a distance-only split and is
// tainted, exactly like the sampled path. Never the reverse: a distance weld is not
// evidence of an analytic contact.
func (a *arranger) auditMergedEndpoints(si, sj *tinySeg) {
	events := a.events[pairKey(si.src, sj.src)]
	a.forEachMergedEnd(si, sj, func(e mergedEnd) {
		if a.eventExplains(events, e) {
			return
		}
		a.taintSampledVertex(si.src, e.ti)
		a.taintSampledVertex(sj.src, e.tj)
	})
}

// eventExplains reports whether some analytic event of the pair IS the vertex the two
// sample endpoints welded at — i.e. whether the event canonicalizes to that same graph
// vertex.
//
// The predicate mirrors vertexTable.canon, which decides identity by DISTANCE to an
// existing vertex's stored coordinates (<= a.merge). The welded vertex's coordinates
// are those of one MEMBER of the cluster the two endpoints joined — the cluster's
// representative — and every member, these two included, lies within a.merge of it.
// Which member that is, splitFragments' canonical insertion order decides, and this
// pass runs before that order is even built, so it is not known here. Requiring the
// event to be within a.merge of BOTH endpoints is therefore the conservative rule: it
// is the canonicalization test against either endpoint, so it holds whichever of the
// two represents the vertex.
//
// Chained welds are the residue the rule cannot settle on its own: the representative
// may be a THIRD point that neither endpoint is, and an event within a.merge of both
// endpoints need not be within a.merge of it. That is not this pass's job to catch.
// split takes the last word on exactness after canonicalization, against the vertex a
// bound actually landed on (vertexCertifies), which is the only place a chain is
// visible at all.
//
// A looser window (a multiple of a.merge, or a distance to the endpoints' midpoint)
// approximates canonicalization rather than mirroring it, and would let an unrelated
// analytic event merely NEAR the weld — but a separate graph vertex of its own —
// suppress the taint, leaving a bound that really came from a distance weld wearing
// exact:true. The failure of that direction is a false certification, so the predicate
// must be the canonicalization rule itself.
//
// An event's CONTACT POINTS are what must be tested, and for a resolvable
// coincident-carrier overlap those are the window's two BOUNDARY points, not e.x/e.y:
// the boundary points are where the two carriers exactly touch, and where
// resolveCoincidentOverlap cuts both sources when it takes the resolution, while
// e.x/e.y is only the window midpoint, a locator for the degeneracy flag and never a
// cut site. Testing the midpoint alone tainted the very cuts the resolution had just
// made exact, whenever an overlap boundary happened to weld onto a sample vertex.
func (a *arranger) eventExplains(events []xEvent, m mergedEnd) bool {
	for _, e := range events {
		a.budget.step(1)
		contacts, n := eventContacts(e)
		for _, p := range contacts[:n] {
			a.budget.step(1)
			if math.Hypot(p[0]-m.xi, p[1]-m.yi) <= a.merge && math.Hypot(p[0]-m.xj, p[1]-m.yj) <= a.merge {
				return true
			}
		}
	}
	return false
}

// eventContacts returns the points an analytic event places a contact at: the
// event's own point, plus — for a resolvable coincident-carrier overlap — the two
// boundary points of its window (see resolveCoincidentOverlap). They are contacts of
// the geometry, so they answer the weld audit whether or not the resolution was
// ultimately taken.
func eventContacts(e xEvent) ([3][2]float64, int) {
	if e.overlap == nil {
		return [3][2]float64{{e.x, e.y}}, 1
	}
	return [3][2]float64{
		{e.x, e.y},
		{e.overlap.loX, e.overlap.loY},
		{e.overlap.hiX, e.overlap.hiY},
	}, 3
}

// mergedEnd is one weld: the tiny-segment endpoints of two DIFFERENT sources that the
// vertex table canonicalizes into a single graph vertex, with each side's natural
// source parameter (ti, tj) and its own coordinates (xi,yi / xj,yj). The two
// coordinates are kept separate — not averaged — because vertex identity is decided by
// distance to one of them, never to their midpoint.
type mergedEnd struct {
	ti, tj         float64
	xi, yi, xj, yj float64
}

// forEachMergedEnd calls fn for every pair of tiny-segment endpoints — one from each
// of two DIFFERENT sources — that lie within the merge tolerance of each other, which
// is the pairwise condition for the vertex table to weld them into a single graph
// vertex.
//
// It is the pairwise VIEW of the weld, never its verdict, and the two differ in both
// directions: two endpoints this far apart can still canonicalize apart (each welding
// onto a nearer earlier vertex of its own), and two endpoints farther apart than the
// tolerance can still land together through a chain. splitFragments' canonical
// insertion order changes neither — it fixes WHICH point of a cluster represents it,
// not which pairs this enumeration reports — so the authority on where a bound ended
// up stays the vertex table, read after canonicalization by vertexCertifies.
func (a *arranger) forEachMergedEnd(si, sj *tinySeg, fn func(mergedEnd)) {
	type end struct{ x, y, t float64 }
	iEnds := [2]end{{si.ax, si.ay, si.pa}, {si.bx, si.by, si.pb}}
	jEnds := [2]end{{sj.ax, sj.ay, sj.pa}, {sj.bx, sj.by, sj.pb}}
	for _, ei := range iEnds {
		a.budget.step(1)
		for _, ej := range jEnds {
			a.budget.step(1)
			if math.Hypot(ei.x-ej.x, ei.y-ej.y) > a.merge {
				continue
			}
			fn(mergedEnd{ti: ei.t, tj: ej.t, xi: ei.x, yi: ei.y, xj: ej.x, yj: ej.y})
		}
	}
}

// taintSampledVertex records a contact that landed ON an existing sample vertex of
// source src (a tiny-segment boundary at source parameter t) rather than interior to
// a segment, and that NO closed-form event certifies — a sampled crossing, or a
// distance-weld the vertex table made on its own. No cut record is needed there (the
// vertex already exists), but the boundary parameter at that vertex must read as
// SAMPLED, not exact: a fragment bounded by it would otherwise report TExact,
// blessing an approximate range as certified.
//
// It says nothing about whether the source is split — that is read off each emitted
// fragment's own range in makeCycle, so a contact whose partner is later pruned away
// cannot leave a phantom Partial behind.
//
// A contact at the source's OWN endpoint is a join, not a split — the same rule
// applyAnalyticCut applies — so no marker is pushed there: a marker at an endpoint
// would AND away that bound's source-end PROVENANCE (cut.srcEnd) in split's dedup and
// falsely demote a whole curve to a fragment. Endpoint EXACTNESS is a separate
// question, and it is NOT decided here: split audits every bound — endpoints included
// — against the vertex it actually canonicalized to (vertexCertifies), which is the only
// place that can see a weld chained through a third vertex. So an endpoint dragged
// onto another curve's vertex loses its exactness there while keeping its provenance,
// and one this pass cannot even see (canon is not transitive) is caught all the same.
func (a *arranger) taintSampledVertex(src int, t float64) {
	s := &a.sources[src]
	if atSourceEnd(s, t) {
		return
	}
	a.taintSegBoundary(src, t)
	// A closed source's seam is a single vertex reachable as both t≈0 and t≈1, so
	// taint both incident segments: a fragment ending there from either side must
	// read as sampled.
	if s.closed {
		switch {
		case t <= segEps:
			a.taintSegBoundary(src, 1)
		case t >= 1-segEps:
			a.taintSegBoundary(src, 0)
		}
	}
}

// taintSegBoundary marks the sample vertex at source parameter t inexact on every
// tiny segment of src incident to it (the two segments meeting there, or the one at
// a closed source's seam end).
//
// The marker is a cut at that segment's own boundary (local param exactly 0 or 1)
// carrying the SEGMENT ENDPOINT's coordinates, so split's dedup collapses it into
// that endpoint: no new vertex, no extra or zero-length edge, identical edge
// parameters. The only thing that moves is the ANDed exactness of the surviving
// boundary.
func (a *arranger) taintSegBoundary(src int, t float64) {
	for _, si := range a.sourceSegs[src] {
		a.budget.step(1)
		s := &a.segs[si]
		lo, hi := s.pa, s.pb
		if hi < lo {
			lo, hi = hi, lo
		}
		if t < lo-segEps || t > hi+segEps {
			continue
		}
		switch local := (t - s.pa) / (s.pb - s.pa); {
		case local <= segEps:
			s.cuts = chargedAppend(a.budget, s.cuts, cut{t: 0, px: s.ax, py: s.ay, exact: false})
		case local >= 1-segEps:
			s.cuts = chargedAppend(a.budget, s.cuts, cut{t: 1, px: s.bx, py: s.by, exact: false})
		}
	}
}

// atSourceEnd reports whether a natural source parameter is at a curve endpoint
// (t≈0 or t≈1). A closed source (circle, ellipse, closed spline) has no endpoint —
// its seam (t≈0/1) is a topologically interior point — so a crossing there still
// splits it.
func atSourceEnd(s *source, t float64) bool {
	if s.closed {
		return false
	}
	return t <= sourceEndEps || t >= 1-sourceEndEps
}

const sourceEndEps = 1e-7

// certifySharedCuspEnds certifies, for exact tangent-port ordering, every end
// that curved sources i and j share and leave along one tangent ray: an arc
// inside another (internal) or beside it (external), both ending where they
// touch. Their first chords leave on one ray to rounding (both are densified
// with one angular step per turn), so chord order is decided by rounding and the
// face walk can lose the cells between them. The certificate rests on the shared
// end alone, never on the pair's analytic events: at such an end the two circles
// are tangent only to rounding, and the event solver may report the touch, two
// crossings beside it, or nothing. Two ends are shared when they lie within the
// vertex-merge distance, the distance at which they weld into one graph vertex.
// A line and an arc on one ray keep chord order: the line's chord lies on the
// ray and the arc's first chord half an angular step off it, toward the side
// the arc bends, so the chords already order them as the curves do.
func (a *arranger) certifySharedCuspEnds(i, j int) {
	si, sj := &a.sources[i], &a.sources[j]
	if si.kind != srcArc || sj.kind != srcArc {
		return
	}
	// The two predicates compare centre distance with the larger radius only;
	// they say on which side the carriers lie, not that they touch. Tangency
	// comes from the test below: two arcs whose ends lie within the merge
	// distance and whose departures are parallel within dirParallelEps are
	// tangent at that end to within those tolerances.
	if !a.internalCurvedTangency(i, j) && !a.externalCurvedTangency(i, j) {
		return
	}
	for _, ti := range [2]float64{0, 1} {
		pi := si.at(ti)
		for _, tj := range [2]float64{0, 1} {
			a.budget.step(1)
			pj := sj.at(tj)
			if math.Hypot(pi[0]-pj[0], pi[1]-pj[1]) > a.merge {
				continue
			}
			if !sharedEndSameRay(si, ti, sj, tj) {
				continue
			}
			a.exactPortVerts = chargedAppend(a.budget, a.exactPortVerts,
				[2]float64{(pi[0] + pj[0]) / 2, (pi[1] + pj[1]) / 2})
		}
	}
}

// sharedEndSameRay reports whether sources si and sj, each touched at an end
// (natural parameters ti and tj, both atSourceEnd), leave that shared point
// along one tangent ray: the departures point the same way and are parallel
// within dirParallelEps, the same-ray test sortExactPorts clusters with. A
// departure with no tangent (a zero-length source) reports false.
func sharedEndSameRay(si *source, ti float64, sj *source, tj float64) bool {
	di, ok := endDeparture(si, ti)
	if !ok {
		return false
	}
	dj, ok := endDeparture(sj, tj)
	if !ok {
		return false
	}
	dot := di[0]*dj[0] + di[1]*dj[1]
	cr := di[0]*dj[1] - di[1]*dj[0]
	return dot > 0 && math.Abs(cr) <= dirParallelEps*math.Hypot(di[0], di[1])*math.Hypot(dj[0], dj[1])
}

// endDeparture is the direction source s leaves its end at natural parameter
// t: along increasing parameter from its start, along decreasing from its end.
func endDeparture(s *source, t float64) ([2]float64, bool) {
	d1, _, ok := s.differential(t)
	if !ok || (d1[0] == 0 && d1[1] == 0) {
		return [2]float64{}, false
	}
	if t >= 1-sourceEndEps {
		return [2]float64{-d1[0], -d1[1]}, true
	}
	return d1, true
}

// analyticSelfX replicates the sampled self-intersection rule for an analytic
// crossing between two different sources: a crossing within one simple cycle-
// bearing component (not a branched/subdivided wire) is a self-touch.
func (a *arranger) analyticSelfX(i, j int, x, y float64) {
	if !a.core[i] || !a.core[j] {
		return
	}
	ci, cj := a.comp[i], a.comp[j]
	if ci != cj {
		return
	}
	if _, ns := a.notSimple[ci]; ns {
		return
	}
	a.selfXc[ci] = struct{}{}
	a.selfX = chargedAppend(a.budget, a.selfX, [2]float64{x, y})
}

// sourceHasVertexNear reports whether source src has a sampled vertex within the
// merge tolerance of (x,y) — i.e. a contact there would canonicalize onto an
// existing vertex of that source.
func (a *arranger) sourceHasVertexNear(src int, x, y float64) bool {
	for _, si := range a.sourceSegs[src] {
		a.budget.step(1)
		s := &a.segs[si]
		if math.Hypot(s.ax-x, s.ay-y) <= a.merge || math.Hypot(s.bx-x, s.by-y) <= a.merge {
			return true
		}
	}
	return false
}

// sourceRep returns a representative interior point of a source, used only to
// locate a degeneracy flag when the analytic classification is ambiguous.
func sourceRep(s *source) (float64, float64) {
	if s.kind == srcLine {
		return (s.ax + s.bx) / 2, (s.ay + s.by) / 2
	}
	return s.cx, s.cy
}

const segEps = 1e-9

// atDomainEnd reports whether a SAMPLE parameter — a tiny segment's own endpoint,
// never a cut's — sits at the source's domain boundary: an open curve's endpoint, or
// a closed curve's seam (which is a domain end of the PARAMETERIZATION even though it
// is topologically interior, so a fragment bounded by it on both sides still covers
// the whole curve). Sample params are the exact fractions i/n (see sampleParams), so
// only the first and last can be within an epsilon of 0/1 — this is a structural test
// on the sampling grid, NOT a numeric tolerance applied to a crossing parameter.
func atDomainEnd(t float64) bool {
	return t <= segEps || t >= 1-segEps
}

// param maps a tiny segment's local chord parameter to its source's natural
// parameter. At the segment's own endpoints the answer IS the sample param, returned
// verbatim: interpolating there would only add rounding, and a whole curve's reported
// range must be its exact domain [0,1], not [0, 1-1ulp].
func (s *tinySeg) param(t float64) float64 {
	switch t {
	case 0:
		return s.pa
	case 1:
		return s.pb
	}
	return s.pa + t*(s.pb-s.pa)
}

type segHit struct {
	x, y   float64
	ti, tj float64
	sin    float64 // |sin| of the crossing angle (0 = parallel/tangent)
}

// segParams intersects two tiny segments, returning the hit with each segment's
// local parameter and the crossing angle's sine. Endpoints count.
func segParams(s, t *tinySeg) (segHit, bool) {
	x1, y1 := s.ax, s.ay
	d1x, d1y := s.bx-x1, s.by-y1
	x2, y2 := t.ax, t.ay
	d2x, d2y := t.bx-x2, t.by-y2
	den := d1x*d2y - d1y*d2x
	mag := math.Hypot(d1x, d1y) * math.Hypot(d2x, d2y)
	if math.Abs(den) <= 1e-12*mag {
		return segHit{}, false
	}
	ti := ((x2-x1)*d2y - (y2-y1)*d2x) / den
	tj := ((x2-x1)*d1y - (y2-y1)*d1x) / den
	if ti < -segEps || ti > 1+segEps || tj < -segEps || tj > 1+segEps {
		return segHit{}, false
	}
	return segHit{x: x1 + ti*d1x, y: y1 + ti*d1y, ti: ti, tj: tj, sin: math.Abs(den) / mag}, true
}

// collinearOverlap reports whether two segments are collinear and overlap along
// more than a single point (coincident/duplicated edges), returning a
// representative point of the overlap.
func collinearOverlap(s, t *tinySeg) (float64, float64, bool) {
	d1x, d1y := s.bx-s.ax, s.by-s.ay
	d2x, d2y := t.bx-t.ax, t.by-t.ay
	len1 := math.Hypot(d1x, d1y)
	len2 := math.Hypot(d2x, d2y)
	if len1 == 0 || len2 == 0 {
		return 0, 0, false
	}
	if math.Abs(d1x*d2y-d1y*d2x) > 1e-9*len1*len2 {
		return 0, 0, false // not parallel
	}
	// t.Start must lie on s's infinite line (collinear).
	if math.Abs((t.ax-s.ax)*d1y-(t.ay-s.ay)*d1x) > 1e-7*len1*math.Max(len1, len2) {
		return 0, 0, false
	}
	// Project both of t's endpoints onto s, as fractions of len1².
	dd := d1x*d1x + d1y*d1y
	pa := ((t.ax-s.ax)*d1x + (t.ay-s.ay)*d1y) / dd
	pb := ((t.bx-s.ax)*d1x + (t.by-s.ay)*d1y) / dd
	lo, hi := math.Min(pa, pb), math.Max(pa, pb)
	ov0, ov1 := math.Max(0, lo), math.Min(1, hi)
	if ov1-ov0 <= 1e-9 {
		return 0, 0, false // touch at a point or disjoint
	}
	m := (ov0 + ov1) / 2
	return s.ax + m*d1x, s.ay + m*d1y, true
}

// splitFrag is one fragment split built before any suppression decision: the tiny
// segment it came from, its two deduped boundaries, and the canonical vertices those
// boundaries landed on.
//
// Building every fragment first is what lets certifySuppression judge a suppression
// window against the outcome instead of predicting it. Canonicalization is
// unconditional — a boundary is welded into the vertex table whether or not its
// fragment is ultimately emitted — so the vertex table, and every vertex identity the
// certification reasons about, is exactly what it would be with no suppression at all.
type splitFrag struct {
	seg    int
	b0, b1 *cut // the segment's boundary list entries, which outlive the fragments
	u, v   int
}

// split cuts each tiny segment at its crossing parameters and emits the final
// arrangement edges between canonical vertices, minus the fragments a still-standing
// coincident-carrier suppression window covers.
func (a *arranger) split() {
	frags := a.splitFragments()
	if a.budget.snapshotOnly() != nil {
		a.edges = make([]arrEdge, 0, a.budget.preflight(len(frags)))
	} else {
		a.edges = slices.Grow(a.edges, len(frags))
	}
	a.certifySuppression(frags)
	for _, f := range frags {
		a.budget.step(1)
		s := &a.segs[f.seg]
		// A fragment inside a resolved coincident-carrier overlap's suppression
		// window belongs to the LOSING source (see resolveCoincidentOverlap): the
		// NAMED source's own edge over the identical span already covers it, so
		// this one is omitted rather than emitted as a duplicate boundary. The two
		// boundary points are canonicalized regardless (both sources were cut at the
		// SAME exact event point), so the named source's edge still has valid
		// endpoints to attach to. The fragment is classified by the source evaluated
		// at its PARAMETER midpoint — never its chord midpoint, which for a
		// half-circle fragment is the carrier centre itself (see fragmentSuppressed)
		// — and testing that ONE point answers for the whole fragment because
		// certifySuppression has already confirmed both window boundaries are
		// distinct shared fragment bounds, so no emitted fragment straddles one (see
		// angularWindow.contains, which is why the window is tested with no slop).
		if a.fragmentSuppressed(s.src, s.param(f.b0.t), s.param(f.b1.t)) {
			continue
		}
		// Exactness is decided HERE, against the vertex the boundary actually
		// canonicalized to — see vertexCertifies. A bound whose graph vertex sits
		// somewhere else, with nothing exact to explain the move, cannot carry an
		// exact parameter, whatever its own record says. Provenance (srcEnd) is NOT
		// audited: it is a fact about the source's parameterization ("this bound IS
		// the curve's domain end"), which a weld does not change, and Whole must not
		// be lost to one.
		//
		// Scene and source withdrawals apply to every bound of this fragment. The SCENE gate
		// (exactAllowed) withholds exactness from the whole arrangement when any source
		// is free-form; the per-source one (exactRefused) withholds it from a component
		// whose map may be fused (refuseExactOnFusedMap). Either is applied wholesale,
		// cut records and vertex identity notwithstanding: the bounds are individually
		// right about their own curve and may collectively describe a topology that is
		// missing a crossing. Neither changes what is emitted — only whether its
		// parameter is published as exact. A certified gear scene also withholds
		// exactness from the portions of fit splines below the root circle, where
		// neighbouring flanks can cross through the sampled path.
		refused := !a.exactAllowed || (a.exactRefused != nil && a.exactRefused[s.src])
		if rootCut, ok := a.fitExactAbove[s.src]; ok &&
			math.Min(s.param(f.b0.t), s.param(f.b1.t)) < rootCut {
			refused = true
		}
		exactU := !refused && f.b0.exact && a.vertexCertifies(&a.sources[s.src], f.u, f.b0.px, f.b0.py)
		exactV := !refused && f.b1.exact && a.vertexCertifies(&a.sources[s.src], f.v, f.b1.px, f.b1.py)
		a.edges = chargedAppend(a.budget, a.edges, arrEdge{u: f.u, v: f.v, src: s.src,
			pu: s.param(f.b0.t), pv: s.param(f.b1.t),
			exactU: exactU, exactV: exactV,
			endU: f.b0.srcEnd, endV: f.b1.srcEnd,
			crossU:  crossingAtVertex(*f.b0, exactU, &a.verts, f.u),
			crossV:  crossingAtVertex(*f.b1, exactV, &a.verts, f.v),
			circleU: circleCrossingAtVertex(*f.b0, exactU, &a.verts, f.u),
			circleV: circleCrossingAtVertex(*f.b1, exactV, &a.verts, f.v)})
	}
}

// splitFragments dedups each tiny segment's boundaries and canonicalizes every
// surviving fragment's two bounds into graph vertices, returning the fragments split
// would emit if nothing were suppressed.
//
// Canonicalization runs as a PRE-PASS over every boundary point of every segment, in
// one CANONICAL order: the points are collected first, sorted by canonPointCompare —
// lexicographically by (x, y) value, with the raw bit patterns as the final tie-break —
// and fed to vertexTable.canon in that order. Only then are the fragments built, and by
// then every point already has its vertex, so the per-fragment canon calls below only
// look one up.
//
// That order is TOTAL, which is what the pre-pass rests on: the sort is unstable, so the
// relative order of a pair the comparator left tied is the sorter's to choose, and that
// choice can still depend on the collection order — the authoring order. Only the bit
// tie-break closes that — see canonPointCompare.
//
// The order matters because canon welds a point onto the FIRST vertex within the merge
// tolerance of it and keeps that vertex's coordinates. Fed in segment order — which is
// the order the caller authored the curves in — the representative of a near-coincident
// cluster is whichever member was drawn first, so a cluster whose span EXCEEDS the merge
// tolerance welds differently depending on authoring order alone: the same drawing then
// publishes a different region count and different areas with nothing flagged. Sorting
// the points first makes the representative a property of the points themselves.
//
// This orders the WELD only. Order dependence upstream of it remains by design —
// intersect's pair enumeration, the keep-the-first cut dedup below, and the
// coincident-carrier rule that names the lower-indexed source — so the cut set a
// permutation produces can still differ, and this pre-pass makes no claim about that.
//
// The weld's own invariant is untouched, because canon's algorithm is untouched: every
// point welded into a vertex lies within a.merge of that vertex's coordinates.
// boundVertexAt's reject and eventExplains' argument both rest on that bound, and both
// keep it verbatim.
func (a *arranger) splitFragments() []splitFrag {
	lengths := make([]int, a.budget.preflight(len(a.segs)))
	// One slab holds every segment's boundary list: each needs its two endpoints
	// plus its cuts at most.
	slabLen := 0
	for i := range a.segs {
		slabLen += 2 + len(a.segs[i].cuts)
	}
	slab := make([]cut, a.budget.preflight(slabLen))
	at := 0
	for i := range a.segs {
		a.budget.step(1)
		n := 2 + len(a.segs[i].cuts)
		bs := a.segBoundaries(i, slab[at:at+n:at+n])
		lengths[i] = len(bs)
		at += n
	}
	// The totals are known now, so the point and fragment lists are sized once
	// instead of growing by append (the budget is charged the same either way).
	nPts, nFrags := 0, 0
	for _, n := range lengths {
		nPts += n
		nFrags += max(n-1, 0)
	}
	pts := make([][2]float64, 0, a.budget.preflight(nPts))
	at = 0
	for i := range a.segs {
		for _, b := range slab[at : at+lengths[i]] {
			a.budget.step(1)
			pts = chargedAppend(a.budget, pts, [2]float64{b.px, b.py})
		}
		at += 2 + len(a.segs[i].cuts)
	}
	if !math.IsNaN(a.merge) {
		pts = dedupBoundaryPoints(a.budget, pts)
	}
	// The sort algorithm is unstable, so anything this comparator leaves tied is
	// ordered at the sorter's discretion, and that order can still come out of the
	// order it was collected in — the authoring order the pre-pass exists to remove.
	// The value compare alone does leave one pair tied, so the comparator falls
	// through to the raw bit patterns (see canonPointCompare).
	a.budget.reserveSort(len(pts))
	slices.SortFunc(pts, func(p, q [2]float64) int {
		a.budget.step(1)
		return canonPointCompare(p, q)
	})
	if math.IsNaN(a.merge) {
		// A NaN merge tolerance never welds points, so keep every insertion.
		if a.budget.snapshotOnly() != nil {
			a.verts.xs = make([]float64, 0, a.budget.preflight(nPts))
			a.verts.ys = make([]float64, 0, a.budget.preflight(nPts))
			a.verts.nextID = make([]int, 0, a.budget.preflight(nPts))
		} else {
			a.verts.xs = slices.Grow(a.verts.xs, nPts)
			a.verts.ys = slices.Grow(a.verts.ys, nPts)
			a.verts.nextID = slices.Grow(a.verts.nextID, nPts)
		}
		a.verts.reserveCells(nPts)
		for _, p := range pts {
			a.budget.step(1)
			a.verts.canon(p[0], p[1])
		}
	} else {
		if a.budget.snapshotOnly() != nil {
			a.verts.xs = make([]float64, 0, a.budget.preflight(len(pts)))
			a.verts.ys = make([]float64, 0, a.budget.preflight(len(pts)))
			a.verts.nextID = make([]int, 0, a.budget.preflight(len(pts)))
		} else {
			a.verts.xs = slices.Grow(a.verts.xs, len(pts))
			a.verts.ys = slices.Grow(a.verts.ys, len(pts))
			a.verts.nextID = slices.Grow(a.verts.nextID, len(pts))
		}
		a.verts.reserveCells(nPts)
		for _, p := range pts {
			a.budget.step(1)
			a.verts.canon(p[0], p[1])
		}
	}

	frags := make([]splitFrag, 0, a.budget.snapshotOnly().preflight(nFrags))
	at = 0
	for i := range a.segs {
		a.budget.step(1)
		uniq := slab[at : at+lengths[i]]
		at += 2 + len(a.segs[i].cuts)
		for k := 1; k < len(uniq); k++ {
			a.budget.step(1)
			b0, b1 := uniq[k-1], uniq[k]
			u := a.verts.canon(b0.px, b0.py)
			v := a.verts.canon(b1.px, b1.py)
			if u == v {
				continue // collapsed to a point
			}
			frags = chargedAppend(a.budget, frags, splitFrag{seg: i, b0: &uniq[k-1], b1: &uniq[k], u: u, v: v})
		}
	}
	return frags
}

// dedupBoundaryPoints keeps the first occurrence of each bit-identical point. The
// caller sorts the result by canonPointCompare, so this preserves canonical insertion
// order while avoiding sort work for repeated segment boundaries.
func dedupBoundaryPoints(budget *arrangeBudget, points [][2]float64) [][2]float64 {
	if budget != nil {
		budget.snapshotOnly().reserveRecords(uint64(len(points)))
		budget.reserveBytes(uint64(len(points)) * 32)
	}
	seen := make(map[[2]uint64]struct{}, len(points))
	unique := points[:0]
	for _, p := range points {
		budget.step(1)
		key := [2]uint64{math.Float64bits(p[0]), math.Float64bits(p[1])}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		unique = append(unique, p)
	}
	return unique
}

// canonPointCompare is the TOTAL order splitFragments canonicalizes boundary points in:
// lexicographic by (x, y) VALUE, then — only for a pair those two compares leave tied —
// by the coordinates' raw bit patterns.
//
// The bit tie-break is what makes the order total, and total is the whole property the
// pre-pass rests on: the sort is unstable, so any pair it leaves tied is ordered at the
// sorter's discretion, and that order can still come out of the collection order — the
// authoring order. A value compare leaves exactly one KIND of pair among the
// coordinates that can reach this sort tied — a negative zero against a positive zero,
// which `==` reports equal on both x and y; every other pair the sort can see is separated by `<` on one
// coordinate or the other. So two boundary points at opposite-signed zeros kept their
// authoring order, and
// since canon publishes its representative's coordinates, the same half disk published
// its shared vertex as (-0, -0) drawn one way and (+0, +0) drawn the other (see
// TestWeldRepresentativeBitsMatchEveryOrder). Reaching the vertex table with the
// sign intact is what a reproduction has to arrange. An elliptical arc pins its ends to
// the authored Start/End, so its coordinate arrives verbatim; a line's is recomputed as
// ax + t*(bx-ax), which at t=0 keeps a negative zero only when the direction component
// is itself negative (-0 + -0 = -0) and loses it when the line runs the other way
// (-0 + +0 = +0). A line scene can reproduce it, but only on that direction; the
// elliptical arc is why the regression scene does not depend on it. The cost is
// confined to the sign bit (region count, areas, Whole, TStart/TEnd/TExact and every
// other coordinate agree) but not to bit-level consumers: %v and strconv render -0, so
// a golden file or a hash flips with authoring order, and an atan2 or a division on that
// coordinate changes sign.
//
// NaN is the other value `<` cannot
// order, and it cannot reach here: densify drops any source with a non-finite evaluated
// sample as srcDegenerate before it emits a tiny segment, and every boundary point is
// either such a segment's endpoint, a bounded affine combination of two of them
// (segParams confines its hit to the chords), or a closed-form intersection of sources
// that survived that screen. cmp.Compare puts a NaN ahead of every number but reports
// two NaNs equal, so the raw-bit tie-break — not cmp.Compare — is what would separate
// distinct payloads;
// the comparator is total without resting on the screen. With the
// bit tie-break and that screen, the comparator returns 0 only for a bit-identical
// pair, so no tie between DISTINCT points ever reaches the sorter and its discretion is
// never exercised.
//
// The bits are consulted ONLY after both value compares tie, never as the primary key,
// so every pair the previous value-only comparator already ordered keeps that order:
// the tie-break decides the ±0 pair and nothing else.
func canonPointCompare(p, q [2]float64) int {
	if c := cmp.Compare(p[0], q[0]); c != 0 {
		return c
	}
	if c := cmp.Compare(p[1], q[1]); c != 0 {
		return c
	}
	if c := cmp.Compare(math.Float64bits(p[0]), math.Float64bits(q[0])); c != 0 {
		return c
	}
	return cmp.Compare(math.Float64bits(p[1]), math.Float64bits(q[1]))
}

func samePointBits(p, q [2]float64) bool {
	return math.Float64bits(p[0]) == math.Float64bits(q[0]) &&
		math.Float64bits(p[1]) == math.Float64bits(q[1])
}

// segBoundaries returns tiny segment i's boundaries in increasing local parameter,
// deduped: the two endpoints (chord positions) plus every cut, each carrying the EXACT
// point to canonicalize the vertex at.
//
// A segment endpoint is exact only when evaluating its source at the endpoint's
// reported parameter reproduces the emitted coordinate — the general form that makes
// TExact's meaning ("eval(reported param) == emitted polyline endpoint") hold BY
// CONSTRUCTION for every source, evaluated or pinned. For all but one source densify
// stored the endpoint AS s.at(param), so the reproduction is bit-exact; but an
// elliptical arc PINS its ends to their sketch Start/End points, which sit off the
// parametric ellipse by solver tolerance, so s.at(param) does NOT reproduce them —
// identity of the welded vertex to the pinned coordinate would then pass
// vertexCertifies while the reported parameter misses the endpoint, the round-8 false
// certification this test guards against. The two endpoints also carry the source-end
// PROVENANCE (cut.srcEnd) when the segment endpoint is the source's own domain end —
// the fact Whole is read from (unchanged by this: Whole is topology, not parameter
// reproduction).
//
// The answer depends only on segment i, so splitFragments computes it once and both
// walks it: the canonicalization pre-pass needs every boundary POINT before any
// fragment is built, and the fragment loop needs the same boundaries again.
func (a *arranger) segBoundaries(i int, bs []cut) []cut {
	s := &a.segs[i]
	src := &a.sources[s.src]
	bs = bs[:2]
	bs[0] = cut{t: 0, px: s.ax, py: s.ay, exact: a.endpointReproduces(src, s.param(0), s.ax, s.ay), srcEnd: atDomainEnd(s.pa)}
	bs[1] = cut{t: 1, px: s.bx, py: s.by, exact: a.endpointReproduces(src, s.param(1), s.bx, s.by), srcEnd: atDomainEnd(s.pb)}
	bs = chargedAppend(a.budget, bs, s.cuts...)
	// An uncut segment's two boundaries are already t=0 then t=1, in order — the
	// sort would be a no-op, so skip it. Do not replace sort.Slice with a
	// different algorithm for the cut case below: it is unstable, and the dedup
	// keeps the FIRST of near-equal parameters, so a different order of equal ts
	// changes which coordinates survive.
	if len(s.cuts) > 0 {
		a.budget.reserveSort(len(bs))
		sort.Slice(bs, func(i, j int) bool {
			a.budget.step(1)
			return bs[i].t < bs[j].t
		})
	}
	// dedup near-equal local params (keep the first, which for an analytic cut at
	// a seg boundary keeps the endpoint's exact point). Exactness and source-end
	// provenance are ANDed into the survivor: a boundary coincident with a sampled
	// cut is only as trustworthy as that cut, and a domain end a cut lands on is a
	// cut — so the merge never launders inexact into exact, nor a cut into a
	// curve's own end.
	//
	// The survivors are written over the front of bs: the walk never writes past
	// the element it is reading, so no second list is needed.
	if a.budget == nil || !a.budget.snapshotClass {
		a.budget.preflight(len(bs))
	}
	uniq := bs[:0]
	for _, b := range bs {
		a.budget.step(1)
		if len(uniq) == 0 || b.t-uniq[len(uniq)-1].t > segEps {
			uniq = chargedAppend(a.budget, uniq, b)
			continue
		}
		last := &uniq[len(uniq)-1]
		last.exact = last.exact && b.exact
		last.srcEnd = last.srcEnd && b.srcEnd
		if last.cross != b.cross {
			last.cross = nil
		}
		if last.circleCross != b.circleCross {
			last.circleCross = nil
		}
	}
	return uniq
}

// vertexCertifies reports whether the canonical vertex v that boundary point (px,py)
// of source src landed on is one the bound's parameter may be certified against: the
// vertex must BE that point (coordinate identity). Exactness means the reported
// parameter reproduces the emitted geometry — and the bound's own point IS the
// evaluation of its reported parameter (split sets pu = s.param(b.t) alongside
// px,py = the point at b.t). So "the vertex equals (px,py)" is precisely "eval(the
// reported parameter) equals the emitted polyline endpoint", which is the definition
// of exact. Anything looser certifies the wrong question.
//
// This is the exactness audit against what the vertex table ACTUALLY did, and it is
// needed because vertexTable.canon is NOT transitive: it welds a point onto the first
// vertex within a.merge of it and keeps THAT vertex's coordinates, so two points
// farther apart than merge can still land on one vertex through a third one inserted
// first. Canonicalizing in splitFragments' lexicographic order does not remove those
// chains — it only makes "first" a property of the points instead of a property of
// the order the caller drew them in, so the same boundary-point multiset forms the same
// chain every time. No pairwise
// reasoning over the cuts — which endpoints are within merge of
// which, which analytic event explains which weld (eventExplains) — can see that
// chain; only the vertex table knows where the vertex ended up. So the last word on
// exactness is taken here, after canonicalization: an unexplained move of the vertex
// away from the bound's own point means the reported parameter does not describe the
// emitted geometry, and the bound is not exact. This is also what covers the one bound
// the taint passes deliberately leave alone — a source's OWN endpoint, which is never
// cut (an end-to-end contact is a join, not a split) yet can still be dragged onto
// another curve's vertex by a weld, chained or not.
//
// It is NOT enough for the vertex to sit at an analytic CONTACT of src: a sample-param
// bound (its parameter a sample fraction i/n) whose sample point welds onto a nearby
// analytic contact reports the SAMPLE parameter, which evaluates back to the sample
// point — not to the contact the vertex moved to. The vertex being a certified contact
// says nothing about whether the bound's OWN parameter reproduces it, so the only sound
// test is identity between the vertex and the bound's own point. (For a genuine analytic
// CUT the two coincide anyway: the cut's point IS the contact, so identity holds by
// construction and needs no separate contact list.)
//
// Identity is tested at round-off, NOT at the merge tolerance: a genuine shared
// endpoint (the only way this engine expresses topology — two curves holding the same
// Point) reaches the arrangement through each curve's own evaluation of that
// coordinate, so the two agree to within evaluation round-off (a line reproduces the
// point exactly; an arc/ellipse/spline rebuilds it through trig or basis functions, a
// few ulps out). weldIdentEps·scale is ~1e4 ulps of the scene — comfortably above that
// round-off, and five orders of magnitude BELOW the default merge (1e-7·scale), so no
// distance weld (a gap the caller's TOLERANCE forgave, not a coincidence) can pass as
// identity. A weld tighter than round-off is identity.
//
// The band is bounded by TWO yardsticks at once — the scene's extent and the SOURCE's
// own — the same two-band shape carriersIdentical uses for a coincident carrier and for
// the same reason. a.scale is the whole scene's bounding-box extent, so on the scene
// band alone an object drawn somewhere else widens what counts as identity here: a
// circle of radius 5 whose crossing welds 1e-9 away from a sample vertex correctly
// reports that bound inexact when drawn with its chord alone, and ONE unrelated line
// parked at x=1000 flips it to exact — reachable through Sketch.Profiles() with no
// options at all, publishing a parameter that misses the emitted polyline endpoint by
// the whole 1e-9. Nothing about the source changed; only the scene did. The gap is a
// displacement along the curve whose parameter is being certified, so the curve's own
// size is the length it has to be judged against, and no distant object can inflate it
// (TestExactBoundIdentityBandIsSourceLocal).
func (a *arranger) vertexCertifies(src *source, v int, px, py float64) bool {
	vx, vy := a.verts.coord(v)
	gap := math.Hypot(vx-px, vy-py)
	return gap <= weldIdentEps*a.scale && gap <= weldIdentEps*src.extent
}

// endpointReproduces reports whether evaluating source src at parameter p reproduces
// the emitted polyline coordinate (x,y) within the identity band. It is the exactness
// test for a tiny segment's synthetic endpoint bound: TExact certifies that eval(the
// reported parameter) equals the emitted polyline endpoint, so a bound may only be
// exact when the source's own evaluation at its reported parameter lands back on the
// coordinate densify actually emitted. For an evaluated endpoint (densify stored
// s.at(p) verbatim) this is bit-exact; for a PINNED endpoint — an elliptical arc's
// Start/End are pinned to sketch points off the parametric ellipse — s.at(p) misses
// the pinned coordinate, so the bound is correctly inexact. The band is the same
// round-off identity band vertexCertifies uses (five orders below the merge tolerance),
// so a tolerance gap can never pass as exact reproduction — including its SOURCE-LOCAL
// half, which this test needs for the same reason and measures the same way: the
// quantity here is how far this source's own evaluation lands from this source's own
// emitted endpoint, so geometry drawn elsewhere must not decide whether that miss is
// round-off (TestEndpointReproductionBandIsSourceLocal).
func (a *arranger) endpointReproduces(src *source, p, x, y float64) bool {
	q := src.at(p)
	gap := math.Hypot(q[0]-x, q[1]-y)
	return gap <= weldIdentEps*a.scale && gap <= weldIdentEps*src.extent
}

// weldIdentEps is the round-off band, as a fraction of a length, within which two
// coordinates are the SAME point rather than two points a tolerance welded together.
// Every user states it against TWO lengths and requires both: the scene's scale, and a
// length local to the geometry the decision is about — the source's own extent
// (vertexCertifies, endpointReproduces), the vertex's chord (contactIsVertex), the
// carriers' radii (carriersIdentical). The scene band alone lets an unrelated distant
// object widen a verdict about geometry it has nothing to do with.
const weldIdentEps = 1e-12

// prune iteratively drops arrangement edges that have a degree-1 endpoint, so
// dangling spurs and open trees (which bound no region) never enter a face
// boundary. Only edges that lie on a cycle survive.
//
// A dropped edge is kept in a.pruned rather than thrown away: it is still a
// real fragment of a real source curve, and the open chains [Chain] publishes
// are assembled from exactly these (plus the surviving edges no region ends up
// using). Nothing else reads a.pruned, so the region pass is unaffected.
func (a *arranger) prune() {
	var deg []int
	for {
		a.budget.step(1)
		// Vertex ids are non-negative indices into the vertex table, so the degree
		// count is a slice sized by the largest id an edge names, reused across
		// passes. A map keyed by id costs a hash per edge end on every pass.
		top := 0
		for _, e := range a.edges {
			a.budget.snapshotOnly().step(1)
			top = max(top, e.u, e.v)
		}
		if a.budget.snapshotOnly() != nil {
			if cap(deg) < top+1 {
				deg = make([]int, a.budget.preflight(top+1))
			} else {
				deg = deg[:top+1]
			}
		} else {
			deg = slices.Grow(deg[:0], top+1)[:top+1]
		}
		clear(deg)
		for _, e := range a.edges {
			a.budget.step(1)
			deg[e.u]++
			deg[e.v]++
		}
		kept := a.edges[:0]
		removed := false
		for _, e := range a.edges {
			a.budget.step(1)
			if deg[e.u] <= 1 || deg[e.v] <= 1 {
				removed = true
				a.pruned = chargedAppend(a.budget, a.pruned, e)
				continue
			}
			kept = chargedAppend(a.budget, kept, e)
		}
		a.edges = kept
		if !removed {
			break
		}
	}
}

// halfEdge is a directed traversal of an arrangement edge.
type halfEdge struct {
	from, to int
	edge     int     // index into arranger.edges
	next     int     // index into arranger.halfs
	angle    float64 // chord departure angle (the sampled fallback ordering key)
	tx, ty   float64 // exact source-tangent departure direction (when exact)
	kappa    float64 // exact signed curvature in the departure direction (when exact)
	forward  bool
	exact    bool // tx/ty/kappa are valid (a line/circle/arc fragment)
	prepared bool // exact tangent data has been requested for this port
	visited  bool
}

// portKey returns the exact outgoing tangent direction and signed curvature of a
// source fragment leaving a vertex: at natural parameter t, traversed in the
// direction dir (+1 along increasing param, −1 along decreasing). Reversing
// traversal negates both the tangent direction and the signed curvature.
// ok=false for a sampled-only source (ellipse/spline) or a zero-velocity point.
func (a *arranger) portKey(src int, t, dir float64) (float64, float64, float64, bool) {
	d1, d2, ok := a.sources[src].differential(t)
	if !ok {
		return 0, 0, 0, false
	}
	n1 := math.Hypot(d1[0], d1[1])
	if n1 == 0 {
		return 0, 0, 0, false
	}
	kappa := dir * (d1[0]*d2[1] - d1[1]*d2[0]) / (n1 * n1 * n1)
	return dir * d1[0], dir * d1[1], kappa, true
}

// preparePort fills one half-edge's exact tangent key when exact ordering needs
// it. Most vertices keep their chord order, so their source differential is not
// evaluated.
func (a *arranger) preparePort(hi int) bool {
	h := &a.halfs[hi]
	if h.prepared {
		return h.exact
	}
	h.prepared = true
	e := a.edges[h.edge]
	if a.sources[e.src].kind == srcLine {
		fromX, fromY := a.verts.coord(h.from)
		toX, toY := a.verts.coord(h.to)
		h.tx, h.ty = toX-fromX, toY-fromY
		h.exact = h.tx != 0 || h.ty != 0
		return h.exact
	}
	t, dir := e.pu, 1.0
	if !h.forward {
		t, dir = e.pv, -1
	}
	tx, ty, kappa, ok := a.portKey(e.src, t, dir)
	if !ok {
		return false
	}
	vx, vy := a.verts.coord(h.from)
	if !a.certifiedPortVertex(vx, vy) {
		if dx, dy, ok := a.curvedPortDir(e, vx, vy); ok {
			tx, ty = dx, dy
		}
	}
	h.tx, h.ty, h.kappa, h.exact = tx, ty, kappa, true
	return true
}

const (
	dirParallelEps  = 1e-9
	kappaCertifyEps = 1e-7
)

// sortExactPorts orders the outgoing half-edges of a certified tangency vertex CCW
// by exact tangent, breaking a shared tangent (a tangency) by signed curvature. To
// keep the comparator a valid strict-weak ordering (an ε-band direction compare is
// intransitive for a chain of near-parallel directions), ports are first CLUSTERED
// into same-ray groups, every member of a group is stamped with ONE shared group
// angle, and the sort then uses only EXACT keys: lexicographic (groupAngle, kappa,
// index). ε appears only in the clustering and the osculation flag, never in an
// ordering decision. A genuine osculation (two same-ray ports with indistinguishable
// scaled curvature) is flagged degenerate.
func (a *arranger) sortExactPorts(v int, ring []int) {
	n := len(ring)
	groupAng := make([]float64, a.budget.preflight(n))
	stamped := make([]bool, a.budget.preflight(n))
	for i := 0; i < n; i++ {
		a.budget.step(1)
		if stamped[i] {
			continue
		}
		hi := &a.halfs[ring[i]]
		ang := math.Atan2(hi.ty, hi.tx)
		groupAng[i] = ang
		stamped[i] = true
		ni := math.Hypot(hi.tx, hi.ty)
		for j := i + 1; j < n; j++ {
			a.budget.step(1)
			if stamped[j] {
				continue
			}
			hj := &a.halfs[ring[j]]
			dot := hi.tx*hj.tx + hi.ty*hj.ty
			cr := hi.tx*hj.ty - hi.ty*hj.tx
			if dot > 0 && math.Abs(cr) <= dirParallelEps*ni*math.Hypot(hj.tx, hj.ty) {
				groupAng[j] = ang // same ray → one shared angle for the whole group
				stamped[j] = true
			}
		}
	}
	order := make([]int, a.budget.preflight(n))
	for i := range order {
		a.budget.step(1)
		order[i] = i
	}
	a.budget.reserveSort(len(order))
	sort.SliceStable(order, func(x, y int) bool {
		a.budget.step(1)
		px, py := order[x], order[y]
		if groupAng[px] != groupAng[py] {
			return groupAng[px] < groupAng[py]
		}
		kx, ky := a.halfs[ring[px]].kappa, a.halfs[ring[py]].kappa
		if kx != ky {
			return kx < ky // exact curvature order (a curve bending further CCW comes later)
		}
		return px < py
	})
	sorted := make([]int, a.budget.preflight(n))
	for i, oi := range order {
		a.budget.step(1)
		sorted[i] = ring[oi]
	}
	// Detect osculation on the reordered ring. A genuine osculation has EXACTLY
	// parallel tangents (cross ≈ 0), so its two ports cluster together and land
	// adjacent after the angle sort; test adjacent pairs by actual tangent direction
	// and flag when the scaled curvatures are indistinguishable. (A pair more than the
	// parallel epsilon apart is not the same ray, hence not an osculation.)
	for i := 0; i < n; i++ {
		a.budget.step(1)
		hi := &a.halfs[sorted[i]]
		hj := &a.halfs[sorted[(i+1)%n]]
		dot := hi.tx*hj.tx + hi.ty*hj.ty
		cr := hi.tx*hj.ty - hi.ty*hj.tx
		if dot <= 0 || math.Abs(cr) > dirParallelEps*math.Hypot(hi.tx, hi.ty)*math.Hypot(hj.tx, hj.ty) {
			continue // not the same tangent ray
		}
		if math.Abs(hi.kappa-hj.kappa)*a.scale <= kappaCertifyEps {
			vx, vy := a.verts.coord(v)
			a.flagDegeneratePair(vx, vy, a.edges[hi.edge].src, a.edges[hj.edge].src)
			break
		}
	}
	copy(ring, sorted)
}

// prepareExactPorts reports whether vertex v should be ordered by exact tangent
// ports rather than chord direction, and prepares those tangent keys when needed.
// Every incident half-edge must be an exact line/circle/arc fragment, and one of
// two things must hold:
//
//   - the vertex is a certified analytic tangency contact (exactPortVerts), where
//     the chord directions tie because the contact is a double root; or
//   - two of the ring's chord departure angles are EQUAL as float64 while their
//     exact tangent rays genuinely differ.
//
// The second door is what an arc fragment spanning two graph vertices with no
// interior sample vertex between them needs: its emitted edge IS the chord between
// those vertices, so a straight edge between the same two vertices departs at a
// bit-identical angle. The rotation sort's fallback is sort.Slice on that angle,
// which is unstable and cannot separate them, and at one of the two vertices it
// orders the arc ahead of the chord where counter-clockwise order needs the
// reverse — the next pointers are then not a planar embedding and the face walk
// loses every bounded face. The tangents answer it: 1.5708 for the arc against
// 1.5795 for the chord, with signed curvature 1 against 0.
//
// It is deliberately narrow. A tie whose tangent rays AGREE is left on chord
// order, so two collinear straight fragments — a coincident-carrier overlap, a
// duplicated line — are untouched: for a straight fragment the tangent IS the
// chord direction, so tying on the chord angle means tying on the tangent too, and
// a ring of straight fragments alone can never open this door. Only a curved
// fragment, whose chord lags its own tangent, can. Everywhere else — sampled
// crossings, polygon corners, ellipse/spline vertices — chord ordering matches the
// polyline geometry the face walk traverses, so exact tangents must NOT be used.
func (a *arranger) prepareExactPorts(v int, ring []int) bool {
	vx, vy := a.verts.coord(v)
	certified := false
	for _, p := range a.exactPortVerts {
		a.budget.step(1)
		if math.Hypot(p[0]-vx, p[1]-vy) <= a.merge {
			certified = true
			break
		}
	}
	// flagRing flags the vertex against every source in its ring, so each region
	// walking any of its ports reads degenerate, the tangent ports included.
	flagRing := func() {
		srcs := make([]int, 0, a.budget.snapshotOnly().preflight(len(ring)))
		for _, hi := range ring {
			a.budget.snapshotOnly().step(1)
			srcs = append(srcs, a.edges[a.halfs[hi].edge].src)
		}
		a.flagDegenerate(vx, vy, srcs...)
	}
	for _, hi := range ring {
		a.budget.step(1)
		switch a.sources[a.edges[a.halfs[hi].edge].src].kind {
		case srcLine, srcArc, srcCircle:
		default:
			// A certified tangency vertex whose ring also holds a sampled port
			// cannot be ordered exactly, and chord order cannot separate the
			// tangent ports it was certified for: flag it rather than walk it.
			if certified {
				flagRing()
			}
			return false
		}
	}
	if certified {
		for _, hi := range ring {
			if !a.preparePort(hi) {
				flagRing()
				return false
			}
		}
		return true
	}
	for i := 0; i < len(ring); i++ {
		a.budget.step(1)
		hi := &a.halfs[ring[i]]
		for j := i + 1; j < len(ring); j++ {
			a.budget.step(1)
			hj := &a.halfs[ring[j]]
			if hi.angle != hj.angle {
				continue
			}
			// At least one of the pair must be CURVED. Two straight fragments that
			// emit the same chord are the same segment in the traversed map, so
			// their source tangents describe where each LINE would run, not what
			// the face walk walks — ordering by them corrupts the map, which is
			// exactly what the scope rule warns of. Welding is what makes this
			// reachable: it moves a fragment's endpoints onto other vertices, so a
			// straight fragment's emitted chord stops matching its own source
			// direction and two near-parallel lines can emit one identical chord.
			// A curved fragment is the opposite case: its chord is a secant of a
			// curve that departs along a different ray, so the tangent carries the
			// geometry the chord has lost.
			ki := a.sources[a.edges[hi.edge].src].kind
			kj := a.sources[a.edges[hj.edge].src].kind
			if ki == srcLine && kj == srcLine {
				continue
			}
			if !a.preparePort(ring[i]) || !a.preparePort(ring[j]) {
				return false
			}
			if hi.kappa == 0 && hj.kappa == 0 {
				continue
			}
			// Same-ray test, the one sortExactPorts clusters with: a tie whose
			// tangents are the same ray is a tie the tangents cannot break either.
			dot := hi.tx*hj.tx + hi.ty*hj.ty
			cr := hi.tx*hj.ty - hi.ty*hj.tx
			if dot > 0 && math.Abs(cr) <= dirParallelEps*math.Hypot(hi.tx, hi.ty)*math.Hypot(hj.tx, hj.ty) {
				continue
			}
			for _, hi := range ring {
				if !a.preparePort(hi) {
					return false
				}
			}
			return true
		}
	}
	return false
}

// internalCurvedTangency reports whether sources i and j are two circle/arc
// carriers in INTERNAL tangency — one inside the other (centre distance below the
// larger radius), touching at one point (d = |R−r|). The inner is a hole of the
// outer, resolved by exact containment in hole assignment.
func (a *arranger) internalCurvedTangency(i, j int) bool {
	si, sj := &a.sources[i], &a.sources[j]
	if !isCurvedKind(si.kind) || !isCurvedKind(sj.kind) {
		return false
	}
	d := math.Hypot(si.cx-sj.cx, si.cy-sj.cy)
	return d < math.Max(si.r, sj.r)
}

// externalCurvedTangency reports whether sources i and j are two circle/arc
// carriers in EXTERNAL tangency (centre distance beyond the larger radius). Their
// loops separate cleanly under exact tangent-port ordering (opposite curvature
// sign at the contact), so the merged shared vertex no longer needs a conservative
// degeneracy flag. An INTERNAL tangency is certified at that vertex too, by
// internalCurvedTangency above — this predicate answers only the external case.
func (a *arranger) externalCurvedTangency(i, j int) bool {
	si, sj := &a.sources[i], &a.sources[j]
	if !isCurvedKind(si.kind) || !isCurvedKind(sj.kind) {
		return false
	}
	d := math.Hypot(si.cx-sj.cx, si.cy-sj.cy)
	return d > math.Max(si.r, sj.r)
}

// curvedPortDir gives a CURVED fragment's departure ray as the direction from the
// graph vertex (vx, vy) to the fragment's own parametric midpoint. dir selects which
// end departs: +1 leaves e.u, -1 leaves e.v.
//
// portKey's exact tangent is taken at the PARAMETRIC endpoint, and welding moves the
// graph vertex off that point — so for a fragment short enough that the weld
// displacement is comparable to its own chord, the tangent lands on the wrong side of
// the chord it shares with a straight edge and the ring sorts backwards. The
// threshold is arithmetic rather than incidental: a fragment of chord length L on
// radius r, welded by d, crosses over once L < sqrt(2*r*d), so ordinary scenes reach
// it. Aiming from the VERTEX at a point the walk genuinely reaches keeps the ray on
// the correct side, and it is the same principle as keying a straight port by its
// emitted chord: use a direction the walk traverses, never one the source asserts
// about a point the walk no longer visits.
//
// The midpoint needs no bound. Both ends of an edge aim at the SAME point from
// opposite sides, so their rays are mirrored by construction whatever the weld, and
// splitFragments emits at most one edge per sampler step, so an edge can never span
// a whole closed curve — the degenerate case of a circle cut once, whose midpoint is
// the antipode and would hand both half-edges one ray, is not reachable.
// certifiedPortVertex reports whether (vx, vy) is a certified analytic tangency
// contact — the FIRST of prepareExactPorts' two doors. Ordering there rests on the
// incident exact tangents being one ray, so a port at such a vertex keeps portKey's
// tangent rather than a vertex-anchored ray.
func (a *arranger) certifiedPortVertex(vx, vy float64) bool {
	for _, p := range a.exactPortVerts {
		a.budget.step(1)
		if math.Hypot(p[0]-vx, p[1]-vy) <= a.merge {
			return true
		}
	}
	return false
}

func (a *arranger) curvedPortDir(e arrEdge, vx, vy float64) (float64, float64, bool) {
	s := &a.sources[e.src]
	if !isCurvedKind(s.kind) {
		return 0, 0, false
	}
	span := e.pv - e.pu
	if span == 0 {
		return 0, 0, false
	}
	p := s.at(e.pu + 0.5*span)
	dx, dy := p[0]-vx, p[1]-vy
	if dx == 0 && dy == 0 {
		return 0, 0, false
	}
	return dx, dy, true
}

// dedupCoincidentStraightEdges collapses a coincident-emitted-edge condition:
// two or more STRAIGHT (srcLine) arrangement edges whose canonicalized
// endpoints are the identical pair of graph vertices. Two points determine one
// line, so any two such edges are not merely close — they trace the exact same
// traversed chord, at BOTH shared vertices, with no departure-angle difference
// for the rotation sort to find because there genuinely is none. A weld is what
// makes this reachable: two near-parallel lines cut close to a shared corner
// can weld their stub fragments onto the same two vertices while still
// differing at their own far ends.
//
// Left without an equality rule, a chord-angle sort gives no guarantee that the
// two shared vertices resolve the tie the same way. When they don't, the next
// pointers stop describing a planar embedding and the face walk can return one
// near-zero-area cycle over every half-edge instead of the bounded faces, losing
// them all with Degenerate false — see
// TestCoincidentEmittedLinesKeepBothRegions and
// TestProfilesCoincidentEmittedLinesKeepBothProfiles.
//
// Only a straight/straight tie is collapsed here — the class this repairs.
// Every other pairing already has its own answer and is deliberately left
// alone:
//
//   - A CURVED fragment's chord is a secant of a curve departing along a
//     different ray than a straight one sharing its endpoints, so it carries
//     information a merge would destroy. prepareExactPorts' own curvature-gated
//     door already orders a straight/curved or curved/curved tie correctly
//     (TestArcSpanningOneChordKeepsItsFaces,
//     TestWeldedArcPortKeepsTheLargeFace, TestInnerTangentArcKeepsBothFaces).
//   - A coincident-CARRIER pair (e.g. an arc on its hub circle) is already
//     resolved earlier, in split() via resolveCoincidentOverlap, and never
//     reaches here as two edges over the shared span.
//   - A duplicate SAMPLED fragment (ellipse/spline/conic/NURBS) never
//     qualifies for exact ordering at all — prepareExactPorts requires every
//     incident half-edge to be exact — so it already falls back to chord
//     order, the honest verdict for a source the map only holds as chords.
//
// A canonical key over the authored line and its fragment, both normalized to
// ignore source direction, selects the survivor and orders tied straight ports in
// wireGraph. Source index breaks the tie only when those geometries are identical.
// A permutation therefore keeps the same geometric source rather than whichever
// source moved to the lowest input position.
//
// A group ISOLATED at both its vertices — nothing else in the arrangement
// touches u or v besides the tied group's own members — is left alone
// entirely: that is a fully duplicate open curve, the same line authored more
// than once, which chains.go deliberately reports as one Chain PER source
// (TestChainsCoincidentWalksOrderByName and its neighbors). Collapsing that
// case would silently drop chains a consumer already relies on seeing one
// per curve. The isolation check (degree-at-u/v equals the tied group's own
// size) is what tells the two conditions apart: the coincident-emitted-edge
// case this dedup targets is always EMBEDDED — some other curve also meets
// the pair at one or both of its shared vertices.
//
// Each collapse is provisional. After wiring, a survivor whose two directed
// half-edges belong to the same face walk is a bridge in that rotation graph:
// the duplicate edges carried a boundary passage the collapsed graph cannot
// represent. The group is restored, the graph is rewired to expose any next
// bridge, and the unresolved tie is reported as degenerate rather than silently
// deleting the face that uses it.
func (a *arranger) compareCoincidentStraightEdges(ei, ej arrEdge) int {
	geometry := func(e arrEdge) [4][2]float64 {
		s := &a.sources[e.src]
		start := [2]float64{s.ax, s.ay}
		end := [2]float64{s.bx, s.by}
		fragStart := s.at(e.pu)
		fragEnd := s.at(e.pv)
		if canonPointCompare(end, start) < 0 {
			start, end = end, start
			fragStart, fragEnd = fragEnd, fragStart
		}
		return [4][2]float64{start, end, fragStart, fragEnd}
	}

	gi, gj := geometry(ei), geometry(ej)
	for k := range gi {
		a.budget.step(1)
		if c := canonPointCompare(gi[k], gj[k]); c != 0 {
			return -c
		}
	}
	return cmp.Compare(ei.src, ej.src)
}

type coincidentStraightGroup struct {
	u, v int
	idxs []int
	keep int
}

type coincidentDedupPlan struct {
	original []arrEdge
	drop     map[int]struct{}
	groups   []coincidentStraightGroup
}

// midpointCoordinate returns the midpoint of two finite coordinates without
// overflowing when the endpoints have opposite signs.
func midpointCoordinate(a, b float64) float64 {
	if math.Signbit(a) != math.Signbit(b) {
		return a/2 + b/2
	}
	return a + (b-a)/2
}

func (a *arranger) dedupCoincidentStraightEdges() *coincidentDedupPlan {
	type vpair struct{ u, v int }
	if a.budget.snapshotOnly() != nil {
		a.budget.preflight(4 * len(a.edges))
	}
	groups := map[vpair][]int{}
	var keys []vpair
	for i, e := range a.edges {
		a.budget.step(1)
		if a.sources[e.src].kind != srcLine {
			continue
		}
		u, v := e.u, e.v
		if u > v {
			u, v = v, u
		}
		key := vpair{u, v}
		if _, ok := groups[key]; !ok {
			keys = chargedAppend(a.budget, keys, key)
		}
		groups[key] = chargedAppend(a.budget, groups[key], i)
	}
	if len(groups) == 0 {
		return nil
	}
	// deg counts EVERY arrangement edge at a vertex (the same count prune() uses),
	// which is what tells an EMBEDDED coincident-emitted-edge pair — a fragment of a
	// longer, differently-routed curve, meeting other geometry at one or both of its
	// shared vertices — from a fully ISOLATED cluster of duplicate open curves that
	// touch nothing else. See the isolation check below for why that distinction is
	// load-bearing.
	deg := map[int]int{}
	for _, e := range a.edges {
		a.budget.step(1)
		deg[e.u]++
		deg[e.v]++
	}
	a.budget.reserveSort(len(keys))
	budget := a.budget
	slices.SortFunc(keys, func(a, b vpair) int {
		budget.step(1)
		if c := cmp.Compare(a.u, b.u); c != 0 {
			return c
		}
		return cmp.Compare(a.v, b.v)
	})
	var drop map[int]struct{}
	var collapsed []coincidentStraightGroup
	for _, k := range keys {
		a.budget.step(1)
		idxs := groups[k]
		if len(idxs) < 2 {
			continue
		}
		// A group ISOLATED at both vertices — nothing touches u or v besides the tied
		// group itself — is a fully duplicate open curve: the same line authored more
		// than once, coordinates and all, with nothing else in the scene to embed it
		// in a real face. chains.go deliberately reports that case as one Chain PER
		// source rather than one for the whole cluster (see "coincident duplicate
		// geometry" there, and TestChainsCoincidentWalksOrderByName), so collapsing it
		// here would silently drop chains a consumer already relies on seeing one per
		// curve. The coincident-emitted-edge condition this dedup targets is instead
		// always EMBEDDED — some other curve (an arc, a third line, the rest of a
		// bigger drawing) also meets the pair at one or both of its shared vertices,
		// which is exactly what degree-over-group-size, at either end, detects.
		if deg[k.u] == len(idxs) && deg[k.v] == len(idxs) {
			continue
		}
		keep := idxs[0]
		for _, i := range idxs[1:] {
			a.budget.step(1)
			if a.compareCoincidentStraightEdges(a.edges[i], a.edges[keep]) < 0 {
				keep = i
			}
		}
		if drop == nil {
			drop = make(map[int]struct{})
		}
		for _, i := range idxs {
			a.budget.step(1)
			if i != keep {
				drop[i] = struct{}{}
			}
		}
		if a.budget.snapshotOnly() != nil {
			a.budget.preflight(len(idxs))
		}
		var copied []int
		if a.budget.snapshotOnly() != nil {
			copied = cloneArrangementSlice(idxs)
		} else {
			copied = slices.Clone(idxs)
		}
		collapsed = chargedAppend(a.budget, collapsed, coincidentStraightGroup{
			u: k.u, v: k.v, idxs: copied, keep: keep,
		})
	}
	if len(drop) == 0 {
		return nil
	}
	if a.budget.snapshotOnly() != nil {
		a.budget.preflight(len(a.edges))
		a.budget.preflight(1)
	}
	var original []arrEdge
	if a.budget.snapshotOnly() != nil {
		original = cloneArrangementSlice(a.edges)
	} else {
		original = slices.Clone(a.edges)
	}
	plan := &coincidentDedupPlan{
		original: original,
		drop:     drop,
		groups:   collapsed,
	}
	kept := make([]arrEdge, 0, a.budget.preflight(len(a.edges)-len(drop)))
	for i, e := range a.edges {
		a.budget.step(1)
		if _, ok := drop[i]; ok {
			continue
		}
		kept = chargedAppend(a.budget, kept, e)
	}
	a.edges = kept
	return plan
}

// restoreCoincidentBridgeGroups restores the first collapsed group whose survivor
// has both directions in the same provisional face walk. Such an edge is a bridge
// in the rotation graph: collapsing its parallel partner removed a boundary
// passage. Restoring one group per call ensures every later decision uses the graph
// rewired after that restoration. The unresolved group stays in the final graph and
// is reported as degenerate.
func (a *arranger) restoreCoincidentBridgeGroups(plan *coincidentDedupPlan) bool {
	cycleOf := make([]int, a.budget.preflight(len(a.halfs)))
	seen := make([]bool, a.budget.preflight(len(a.halfs)))
	cycle := 0
	for hi := range a.halfs {
		a.budget.step(1)
		if seen[hi] {
			continue
		}
		for cur := hi; !seen[cur]; cur = a.halfs[cur].next {
			a.budget.step(1)
			seen[cur] = true
			cycleOf[cur] = cycle
		}
		cycle++
	}

	oldToNew := make([]int, a.budget.preflight(len(plan.original)))
	next := 0
	for i := range plan.original {
		a.budget.step(1)
		if _, dropped := plan.drop[i]; dropped {
			oldToNew[i] = -1
			continue
		}
		oldToNew[i] = next
		next++
	}

	for _, group := range plan.groups {
		a.budget.step(1)
		collapsed := false
		for _, i := range group.idxs {
			a.budget.step(1)
			if _, dropped := plan.drop[i]; dropped {
				collapsed = true
				break
			}
		}
		if !collapsed {
			continue
		}
		survivor := oldToNew[group.keep]
		if cycleOf[2*survivor] != cycleOf[2*survivor+1] {
			continue
		}
		srcs := make([]int, 0, a.budget.preflight(len(group.idxs)))
		for _, i := range group.idxs {
			a.budget.step(1)
			delete(plan.drop, i)
			srcs = chargedAppend(a.budget, srcs, plan.original[i].src)
		}
		ux, uy := a.verts.coord(group.u)
		vx, vy := a.verts.coord(group.v)
		a.flagDegenerate(midpointCoordinate(ux, vx), midpointCoordinate(uy, vy), srcs...)

		a.edges = make([]arrEdge, 0, a.budget.preflight(len(plan.original)-len(plan.drop)))
		for i, e := range plan.original {
			a.budget.step(1)
			if _, ok := plan.drop[i]; ok {
				continue
			}
			a.edges = chargedAppend(a.budget, a.edges, e)
		}
		return true
	}
	return false
}

// buildGraph wires the doubly-connected edge list: two half-edges per edge, the
// rotation system at each vertex, and the next pointers (face on the left).
func (a *arranger) buildGraph() {
	plan := a.dedupCoincidentStraightEdges()
	a.dedupPlan = plan
	a.wireGraph()
	for plan != nil && a.restoreCoincidentBridgeGroups(plan) {
		a.budget.step(1)
		a.wireGraph()
	}
}

// sortChordPorts orders a fallback ring by chord angle, then orders every set of
// straight ports within an equal-angle block by the reverse canonical key. Dedup
// keeps the lowest key, so restored copies precede that survivor and its provisional
// boundary passage keeps the same neighbors. The whole tied set is ordered because
// another collinear port can share the restored pair's angle at one endpoint.
//
// Both endpoint rings use the same key order. Their half-edges traverse the members
// in opposite directions, which pairs the restored multiplicity consistently. A
// non-straight port keeps the position assigned by the angle sort, so this tie rule
// does not change the existing mixed and sampled cases.
func (a *arranger) sortChordPorts(ring []int) {
	a.budget.reserveSort(len(ring))
	switch len(ring) {
	case 0, 1:
		return
	case 2:
		if a.halfs[ring[1]].angle < a.halfs[ring[0]].angle {
			ring[0], ring[1] = ring[1], ring[0]
		}
	default:
		slices.SortFunc(ring, func(i, j int) int {
			a.budget.step(1)
			return cmp.Compare(a.halfs[i].angle, a.halfs[j].angle)
		})
	}
	for lo := 0; lo < len(ring); {
		a.budget.step(1)
		hi := lo + 1
		for hi < len(ring) && a.halfs[ring[hi]].angle == a.halfs[ring[lo]].angle {
			a.budget.step(1)
			hi++
		}
		var positions []int
		var straight []int
		for pos := lo; pos < hi; pos++ {
			a.budget.step(1)
			half := &a.halfs[ring[pos]]
			if a.sources[a.edges[half.edge].src].kind != srcLine {
				continue
			}
			positions = chargedAppend(a.budget, positions, pos)
			straight = chargedAppend(a.budget, straight, ring[pos])
		}
		a.budget.reserveSort(len(straight))
		slices.SortFunc(straight, func(i, j int) int {
			a.budget.step(1)
			return -a.compareCoincidentStraightEdges(a.edges[a.halfs[i].edge], a.edges[a.halfs[j].edge])
		})
		for i, pos := range positions {
			a.budget.step(1)
			ring[pos] = straight[i]
		}
		lo = hi
	}
}

func (a *arranger) wireGraph() {
	a.halfs = make([]halfEdge, 0, a.budget.preflight(len(a.edges)*2))
	for ei, e := range a.edges {
		a.budget.step(1)
		ux, uy := a.verts.coord(e.u)
		vx, vy := a.verts.coord(e.v)
		// Chord directions order the usual case. Exact source tangents are built
		// lazily only for rings where a certified contact or an angle tie needs them.
		a.halfs = chargedAppend(a.budget, a.halfs, halfEdge{from: e.u, to: e.v, edge: ei, forward: true, angle: math.Atan2(vy-uy, vx-ux), next: -1})
		a.halfs = chargedAppend(a.budget, a.halfs, halfEdge{from: e.v, to: e.u, edge: ei, forward: false, angle: math.Atan2(uy-vy, ux-vx), next: -1})
	}
	// Outgoing half-edges per vertex, sorted CCW by departure direction. When every
	// incident half-edge is an exact (line/circle/arc) fragment, order by the exact
	// source tangent and, for ports sharing a tangent (a tangency), by signed
	// curvature — this is what stops a shared tangent vertex from branch-swapping.
	// A vertex with any sampled (ellipse/spline) fragment keeps the chord order.
	//
	// The rings are laid out flat: ring(v) is ringBuf[start[v]:start[v+1]], filled
	// in half-edge order, which is the order the per-vertex lists were appended in.
	nv := len(a.verts.xs)
	start := make([]int, a.budget.preflight(nv+1))
	for hi := range a.halfs {
		a.budget.step(1)
		start[a.halfs[hi].from+1]++
	}
	for v := 0; v < nv; v++ {
		a.budget.snapshotOnly().step(1)
		start[v+1] += start[v]
	}
	ringBuf := make([]int, a.budget.preflight(len(a.halfs)))
	var fill []int
	if a.budget == nil && len(a.halfs) >= nv {
		fill = make([]int, len(a.halfs))
		copy(fill, start[:nv])
	} else {
		if a.budget.snapshotOnly() != nil {
			a.budget.preflight(nv)
		}
		if a.budget.snapshotOnly() != nil {
			fill = cloneArrangementSlice(start[:nv])
		} else {
			fill = slices.Clone(start[:nv])
		}
	}
	for hi := range a.halfs {
		a.budget.step(2)
		from := a.halfs[hi].from
		ringBuf[fill[from]] = hi
		fill[from]++
	}
	ringOf := func(v int) []int { return ringBuf[start[v]:start[v+1]:start[v+1]] }
	for v := 0; v < nv; v++ {
		list := ringOf(v)
		if len(list) == 0 {
			continue
		}
		a.budget.step(1)
		if a.prepareExactPorts(v, list) {
			a.sortExactPorts(v, list)
		} else {
			a.sortChordPorts(list)
		}
	}
	// Reuse the unbounded fill buffer for half-edge positions once all rings are filled.
	var pos []int
	if a.budget == nil && len(fill) == len(a.halfs) {
		pos = fill
	} else {
		pos = make([]int, a.budget.preflight(len(a.halfs)))
	}
	for v := 0; v < nv; v++ {
		list := ringOf(v)
		if len(list) == 0 {
			continue
		}
		a.budget.step(1)
		for idx, hi := range list {
			a.budget.step(1)
			pos[hi] = idx
		}
	}
	twin := func(hi int) int {
		if hi%2 == 0 {
			return hi + 1
		}
		return hi - 1
	}
	// next(e): at the head of e, take the outgoing edge immediately clockwise
	// from e's twin, so the face stays on the left and bounded faces wind CCW.
	for hi := range a.halfs {
		a.budget.step(1)
		w := a.halfs[hi].to
		t := twin(hi)
		ring := ringOf(w)
		k := pos[t]
		a.halfs[hi].next = ring[(k-1+len(ring))%len(ring)]
	}
}

// extract walks the next cycles, classifies them into faces and holes, builds
// the regions, and returns the arrangement.
func (a *arranger) extract() *Arrangement {
	var cycles []cycle
	// cycleOf maps each half-edge to the cycle that walks it — one int per
	// half-edge, which is what lets the chain pass ask "did a published region use
	// this edge" without every cycle carrying an edge list of its own.
	a.cycleOf = make([]int, a.budget.preflight(len(a.halfs)))
	for hi := range a.halfs {
		a.budget.step(1)
		if a.halfs[hi].visited {
			continue
		}
		var hs []int
		for cur := hi; !a.halfs[cur].visited; cur = a.halfs[cur].next {
			a.budget.step(1)
			a.halfs[cur].visited = true
			hs = chargedAppend(a.budget, hs, cur)
		}
		for _, part := range a.splitInternalTangentCycle(hs) {
			a.budget.step(1)
			id := len(cycles)
			for _, edge := range part {
				a.budget.step(1)
				a.cycleOf[edge] = id
			}
			c := a.makeCycle(part)
			c.id = id
			cycles = chargedAppend(a.budget, cycles, c)
		}
	}

	// Keep the scene-scale overflow screen: crossing arithmetic is not reliable
	// beyond this band. Use only boundary geometry to classify each cycle, so an
	// unrelated distant source cannot make a bounded face disappear.
	sceneFloor := a.scale * a.scale * 1e-12
	if math.IsInf(sceneFloor, 1) {
		a.flagDegenerate(0, 0)
	}
	var faces []*cycle
	var holes []*cycle
	if a.budget.snapshotOnly() != nil {
		a.budget.preflight(len(a.sources) * len(a.sources))
	}
	flaggedCross := map[[2]int]struct{}{}
	for i := range cycles {
		a.budget.step(1)
		c := &cycles[i]
		c.areaFloor = a.cycleAreaFloor(c)
		if math.IsInf(c.areaFloor, 1) {
			a.flagDegenerate(0, 0)
			// When the scene extent overflowed, densify substituted scale=1.
			// Keep publishing a finite face area under that fallback floor.
			c.areaFloor = sceneFloor
		}
		if math.IsNaN(c.area) || math.IsInf(c.area, 0) {
			a.flagDegenerate(0, 0)
		}
		switch {
		case c.area > c.areaFloor:
			faces = chargedAppend(a.budget, faces, c)
		case c.area < -c.areaFloor:
			holes = chargedAppend(a.budget, holes, c)
		default:
			// A cycle enclosing exactly zero area bounds nothing, so the floor
			// discarded no face and there is nothing to report. The lens this
			// arm exists for carries a small but nonzero area.
			if c.area == 0 {
				continue
			}
			// A cycle discarded by the area floor can contain the only face made
			// by a crossing. Keep pruning it, but report the missing topology on
			// the two sources that crossed.
			//
			// This arm sees floor-discarded CYCLES and nothing else, so it is not
			// a general net for every face the arrangement loses. A face lost to
			// VERTEX-MERGE FUSION never reaches here at all: the merge welds the
			// sampled polylines before the cut, so no cycle is built and none is
			// discarded. That loss is the sampled path's own limit, described on
			// refuseExactOnFusedMap and pinned by
			// TestAnalyticFusedComponentWithdrawsLineAndArcBounds; it predates
			// this scan and is not something widening the scan could catch.
			//
			// The scan is driven by THIS cycle's own sources, and consults both
			// crossing ledgers. Driving it from the cycle keeps the cost O(k²)
			// lookups in the k distinct sources on the cycle — scanning a.events
			// instead is O(N²) per discarded cycle, hence cubic in a scene whose
			// discarded cycles grow with N. Reading a.deferredCross as well as
			// a.events is what makes the arm reachable at all for a pair handed
			// back to the sampled path: analyticPrepass records such a pair ONLY
			// in a.deferredCross, so an events-only scan can never fire for it,
			// while the face it loses is the same one a certified crossing loses.
			// Sources are sorted so a cycle carrying several crossing pairs
			// publishes their degeneracy records in a stable order.
			var srcs []int
			for _, f := range c.frags {
				a.budget.step(1)
				if !slices.Contains(srcs, f.src) {
					srcs = chargedAppend(a.budget, srcs, f.src)
				}
			}
			a.budget.reserveSort(len(srcs))
			slices.SortFunc(srcs, func(x, y int) int {
				a.budget.step(1)
				return cmp.Compare(x, y)
			})
			for x := 0; x < len(srcs); x++ {
				a.budget.step(1)
				for y := x + 1; y < len(srcs); y++ {
					a.budget.step(1)
					pair := pairKey(srcs[x], srcs[y])
					if _, flagged := flaggedCross[pair]; flagged {
						continue
					}
					for _, events := range [2][]xEvent{a.events[pair], a.deferredCross[pair]} {
						a.budget.step(1)
						for _, e := range events {
							a.budget.step(1)
							if e.kind != evCross {
								continue
							}
							a.flagDegeneratePair(e.x, e.y, pair[0], pair[1])
							flaggedCross[pair] = struct{}{}
							break
						}
						if _, flagged := flaggedCross[pair]; flagged {
							break
						}
					}
				}
			}
		}
	}

	if a.budget.snapshotOnly() != nil {
		a.budget.preflight(1)
	}
	arr := &Arrangement{SelfIntersections: a.selfX, Degenerate: a.degenSet}
	for _, d := range a.degen {
		a.budget.step(1)
		arr.Degeneracies = chargedAppend(a.budget, arr.Degeneracies, [2]float64{d.x, d.y})
	}
	// stamped is how many conditions the arrangement and its regions are stamped
	// with here; the chain walk below can still raise one (a non-finite Length),
	// and everything stamped before it is re-stamped if it does.
	stamped := len(a.degen)
	// Assign each hole to the smallest-area face that strictly contains it. The
	// containment probe is a point guaranteed interior to the hole (not a
	// boundary vertex), so a hole touching a face boundary still resolves.
	holeOf := make([][]*cycle, a.budget.preflight(len(faces)))
	var cycleFace []int
	if a.cfg.faceGraph {
		cycleFace = make([]int, len(cycles))
		for i := range cycleFace {
			cycleFace[i] = FaceUnknown
		}
	}
	for _, h := range holes {
		a.budget.step(1)
		probe, ok := a.cycleInteriorPoint(h)
		if !ok {
			continue
		}
		exactProbe := a.perturbContainmentProbe(probe, h)
		best := -1
		for fi, f := range faces {
			a.budget.step(1)
			// A genuine hole is strictly smaller than the face that nests it
			// (the face's area is the hole's area plus whatever remains once
			// the hole is cut out, which must be positive), so a face no
			// bigger than the hole can never legitimately contain it. That
			// magnitude compare stays — it does real, general work (the
			// nested-square/nested-disk cases below rest on it) — but it is
			// NOT enough on its own: a vertex weld can shrink a cycle's
			// computed magnitude below a genuinely smaller face's without
			// changing which edges the two cycles share, and that is exactly
			// what lets a face's own unbounded/adjacent boundary — every one
			// of whose edges the face itself already walks, the sharpest
			// case being the face's own outer-boundary twin — through this
			// compare as if it were an unrelated, smaller, nested hole.
			// cyclesShareEdge closes that gap structurally, off the
			// arrangement's own topology rather than a magnitude a weld can
			// distort: two cycles that walk opposite sides of the same raw
			// edge are directly adjacent, never one genuinely nested inside
			// the other with boundary to spare between them.
			if f.area <= -h.area+math.Max(f.areaFloor, h.areaFloor) {
				continue // not strictly larger than the hole
			}
			if cyclesShareEdge(f, h, a.budget) {
				continue // f and h are directly adjacent, not nested
			}
			if !a.exactPointInRegion(probe, exactProbe, f) {
				continue
			}
			if best < 0 || faces[best].area > f.area {
				best = fi
			}
		}
		if best >= 0 {
			// Verify analytic containment independently of the interior probe.
			// ok is false wherever the check has no analytic bound to offer —
			// see holeLiesInFace for that set — and the probe's verdict stands.
			if contained, ok := a.holeLiesInFace(h, faces[best]); ok && !contained {
				var srcs []int
				for _, fr := range h.frags {
					a.budget.step(1)
					srcs = chargedAppend(a.budget, srcs, fr.src)
				}
				for _, fr := range faces[best].frags {
					a.budget.step(1)
					srcs = chargedAppend(a.budget, srcs, fr.src)
				}
				a.flagDegenerate(probe[0], probe[1], srcs...)
				continue
			}
		}
		if best >= 0 {
			holeOf[best] = chargedAppend(a.budget, holeOf[best], h)
		} else if cycleFace != nil {
			// No face holds this hole: it is the outer boundary of a component that
			// stands in the unbounded face.
			cycleFace[h.id] = FaceOuter
		}
	}

	// published marks the cycles a region actually reports — every face plus the
	// hole cycles assigned to one. The edges of the rest, together with the edges
	// prune dropped, are what the chain pass publishes, so an edge is never
	// reported both as part of a region and as part of a chain. A cycle that is
	// neither a face nor a hole, and a hole no face contains, are reported nowhere,
	// so their edges stay available to the chain pass.
	published := make([]bool, a.budget.preflight(len(cycles)))
	for fi, f := range faces {
		a.budget.step(1)
		if a.budget.snapshotOnly() != nil {
			a.budget.preflight(1)
		}
		reg := &Region{Outer: f.boundary, Area: f.area, SelfIntersecting: f.selfX}
		published[f.id] = true
		if cycleFace != nil {
			cycleFace[f.id] = fi
		}
		for _, h := range holeOf[fi] {
			a.budget.step(1)
			if cycleFace != nil {
				cycleFace[h.id] = fi
			}
			reg.Holes = chargedAppend(a.budget, reg.Holes, h.boundary)
			reg.Area -= -h.area // h.area is negative
			if h.selfX {
				reg.SelfIntersecting = true
			}
			published[h.id] = true
		}
		reg.Degenerate = a.regionDegenerate(reg)
		arr.Regions = chargedAppend(a.budget, arr.Regions, reg)
	}
	used := make([]bool, a.budget.preflight(len(a.edges)))
	for hi := range a.halfs {
		a.budget.step(1)
		if published[a.cycleOf[hi]] {
			used[a.halfs[hi].edge] = true
		}
	}
	arr.Chains = a.buildChains(used)
	if cycleFace != nil {
		defer func() { arr.FaceGraph = a.buildFaceGraph(arr, cycleFace) }()
	}
	if len(a.degen) > stamped {
		// The chain walk raised a condition after the arrangement and every region
		// were stamped, and the chains walked before it were stamped without it
		// too. Re-stamp all three from the full record so the flag a consumer
		// gates on, and the per-boundary attribution, agree with what was found.
		arr.Degenerate = a.degenSet
		arr.Degeneracies = arr.Degeneracies[:0]
		for _, d := range a.degen {
			a.budget.step(1)
			arr.Degeneracies = chargedAppend(a.budget, arr.Degeneracies, [2]float64{d.x, d.y})
		}
		for _, reg := range arr.Regions {
			a.budget.step(1)
			reg.Degenerate = a.regionDegenerate(reg)
		}
		for _, c := range arr.Chains {
			a.budget.step(1)
			c.Degenerate = a.chainDegenerate(c)
		}
	}
	return arr
}

// splitInternalTangentCycle separates two full circle boundaries that the face
// walk joins at their sole shared vertex. The two loops run in opposite
// directions and bound one face, but Region reports its outer boundary and hole
// independently. Keep all other face walks intact.
func (a *arranger) splitInternalTangentCycle(hs []int) [][]int {
	if len(hs) < 2 {
		return [][]int{hs}
	}
	var turns []int
	for i := range hs {
		a.budget.step(1)
		prev := a.edges[a.halfs[hs[(i+len(hs)-1)%len(hs)]].edge].src
		curr := a.edges[a.halfs[hs[i]].edge].src
		if prev != curr {
			turns = chargedAppend(a.budget, turns, i)
		}
	}
	if len(turns) != 2 {
		return [][]int{hs}
	}
	i, j := turns[0], turns[1]
	first := a.halfs[hs[i]]
	second := a.halfs[hs[j]]
	firstSource := a.edges[first.edge].src
	secondSource := a.edges[second.edge].src
	if first.forward == second.forward || a.sources[firstSource].kind != srcCircle ||
		a.sources[secondSource].kind != srcCircle || !a.internalCurvedTangency(firstSource, secondSource) {
		return [][]int{hs}
	}
	v := first.from
	if v != second.from {
		return [][]int{hs}
	}
	x, y := a.verts.coord(v)
	if !a.certifiedPortVertex(x, y) {
		return [][]int{hs}
	}
	return [][]int{hs[i:j], chargedAppend(a.budget, chargedAppend(a.budget, []int(nil), hs[j:]...), hs[:i]...)}
}

// chainDegenerate is regionDegenerate's twin for a published chain: whether any
// recorded degenerate condition reaches a boundary built from the chain's own
// sources, by the same degenReaches rule walkChain stamps with.
func (a *arranger) chainDegenerate(c *Chain) bool {
	if len(a.degen) == 0 {
		return false
	}
	if a.budget.snapshotOnly() != nil {
		a.budget.preflight(len(c.Edges))
	}
	srcs := map[int]struct{}{}
	for _, e := range c.Edges {
		a.budget.step(1)
		srcs[e.SourceIndex] = struct{}{}
	}
	return a.degenReaches(srcs)
}

// regionDegenerate reports whether any recorded degenerate condition reaches this
// region: one involving a curve the region's own boundary is built from, or one
// that could not be attributed to any curve at all.
//
// Attribution is by SOURCE, not by where the condition's representative point
// landed. The point is only a locator — several are a midpoint between two sources
// rather than the contact itself — while the curve identity is exact, and a
// condition can only corrupt the faces its curves bound. A region built from
// entirely different curves is unaffected, which is why a spur touching one circle
// no longer invalidates a second circle across the sketch.
//
// The arrangement-wide [Arrangement.Degenerate] is unchanged: a condition that
// produces no region at all (or destroys one) still has to be reported somewhere,
// so a consumer gating on trustworthiness reads that, and this only refines WHICH
// regions are implicated.
func (a *arranger) regionDegenerate(reg *Region) bool {
	if len(a.degen) == 0 {
		return false
	}
	if a.budget.snapshotOnly() != nil {
		n := len(reg.Outer)
		for _, h := range reg.Holes {
			a.budget.step(1)
			n += len(h)
		}
		a.budget.preflight(n)
	}
	srcs := map[int]struct{}{}
	for _, e := range reg.Outer {
		a.budget.step(1)
		srcs[e.SourceIndex] = struct{}{}
	}
	for _, h := range reg.Holes {
		a.budget.step(1)
		for _, e := range h {
			a.budget.step(1)
			srcs[e.SourceIndex] = struct{}{}
		}
	}
	return a.degenReaches(srcs)
}

// degenReaches reports whether any recorded degenerate condition reaches a
// boundary built from the given sources: one involving a curve in that set, or
// one that could not be attributed to any curve at all. It is the attribution
// rule [Region.Degenerate] and [Chain.Degenerate] share, so an open chain is
// scoped exactly the way a region is.
func (a *arranger) degenReaches(srcs map[int]struct{}) bool {
	for _, d := range a.degen {
		a.budget.step(1)
		if len(d.srcs) == 0 {
			return true // unattributable: every published boundary carries it
		}
		for _, s := range d.srcs {
			a.budget.step(1)
			if _, ok := srcs[s]; ok {
				return true
			}
		}
	}
	return false
}

// cycle is one next-cycle: its coalesced boundary edges, dense polygon, signed
// area, and whether any contributing source self-intersects.
type cycle struct {
	boundary []BoundaryEdge
	dense    [][2]float64
	frags    []cycFrag // source + natural-param range of each boundary fragment
	// id is this cycle's index in extract's own cycle list, which is what
	// arranger.cycleOf names. Publishing a cycle marks it, and the edges of the
	// unmarked ones are what the chain pass takes.
	id        int
	area      float64
	areaFloor float64
	selfX     bool
	// rawEdges is the set of arranger.edges indices this cycle's half-edges walk
	// (the RAW arrangement edges, before makeCycle coalesces consecutive same-
	// source ones into boundary/frags). A raw edge's two half-edges belong to
	// at most two cycles total — the one that walks it forward and the one that
	// walks it backward — so two cycles sharing a rawEdges member are the SAME
	// physical edge seen from its two sides: directly adjacent, never a face
	// nested inside the other. See cyclesShareEdge, which this field exists for.
	rawEdges []int // ascending, without duplicates
}

// cycleAreaFloor measures the sliver threshold from this boundary's sampled
// extent and its curved sources' extents. The latter keeps the floor above
// sampling slivers on a large curve whose small fragment bounds a tiny cycle.
func (a *arranger) cycleAreaFloor(c *cycle) float64 {
	if len(c.dense) == 0 {
		return 0
	}
	minX, maxX := c.dense[0][0], c.dense[0][0]
	minY, maxY := c.dense[0][1], c.dense[0][1]
	for _, p := range c.dense[1:] {
		a.budget.step(1)
		minX, maxX = math.Min(minX, p[0]), math.Max(maxX, p[0])
		minY, maxY = math.Min(minY, p[1]), math.Max(maxY, p[1])
	}
	scale := math.Max(maxX-minX, maxY-minY)
	for _, f := range c.frags {
		a.budget.step(1)
		s := &a.sources[f.src]
		if s.kind != srcLine {
			scale = math.Max(scale, s.extent)
		}
	}
	return scale * scale * 1e-12
}

// cyclesShareEdge reports whether a and b walk opposite sides of the same raw
// arrangement edge. Every raw edge's two half-edges belong to at most two
// cycles — the walk that uses it forward and the walk that uses it backward
// — so a shared member of rawEdges means a and b are directly adjacent along
// that edge, never one nested inside the other with boundary to spare between
// them. Extract uses this to keep a face's own unbounded/exterior twin (and
// any cycle that otherwise borders a face directly) out of that face's hole
// candidacy, structurally rather than by comparing magnitudes a vertex weld
// can distort.
func cyclesShareEdge(a, b *cycle, budget *arrangeBudget) bool {
	small, big := a.rawEdges, b.rawEdges
	if len(big) < len(small) {
		small, big = big, small
	}
	for _, e := range small {
		budget.step(1)
		if _, ok := slices.BinarySearch(big, e); ok {
			return true
		}
	}
	return false
}

// boundaryFrag is a run of consecutive arrangement edges from one source,
// coalesced into what becomes a single [BoundaryEdge]. Both boundary walks build
// it — the cycle walk in makeCycle and the open-chain walk in buildChains — so an
// edge of a chain and an edge of a region boundary mean the same thing by
// construction rather than by two implementations agreeing.
type boundaryFrag struct {
	src      int
	pStart   float64
	pEnd     float64
	dense    [][2]float64
	reversed bool
	// exactStart/exactEnd track the trustworthiness of pStart/pEnd, and
	// endStart/endEnd their source-end provenance. Only the fragment's two OUTER
	// bounds matter: an interior boundary coalesced away is not reported, so
	// neither its exactness nor its provenance is folded in.
	exactStart, exactEnd   bool
	endStart, endEnd       bool
	crossStart, crossEnd   *LineLineCrossing
	circleStart, circleEnd *LineCircleCrossing
}

// appendBoundaryFrag extends frags by one traversed arrangement edge, from
// vertex coordinate from to coordinate to over the source's natural parameters
// pStart→pEnd. Consecutive edges of the SAME source whose parameters meet
// coalesce into the previous fragment; anything else starts a new one.
func appendBoundaryFrag(frags []boundaryFrag, src int, pStart, pEnd float64,
	exStart, exEnd, enStart, enEnd bool, crossStart, crossEnd *LineLineCrossing,
	circleStart, circleEnd *LineCircleCrossing,
	from, to [2]float64, budget *arrangeBudget) []boundaryFrag {
	return appendBoundaryFragWithCapacity(frags, src, pStart, pEnd, exStart, exEnd, enStart, enEnd,
		crossStart, crossEnd, circleStart, circleEnd, from, to, 0, budget)
}

func appendBoundaryFragWithCapacity(frags []boundaryFrag, src int, pStart, pEnd float64,
	exStart, exEnd, enStart, enEnd bool, crossStart, crossEnd *LineLineCrossing,
	circleStart, circleEnd *LineCircleCrossing,
	from, to [2]float64, denseCapacity int, budget *arrangeBudget) []boundaryFrag {
	if n := len(frags); n > 0 && frags[n-1].src == src && approx(frags[n-1].pEnd, pStart, 1e-9) {
		frags[n-1].pEnd = pEnd
		frags[n-1].exactEnd = exEnd
		frags[n-1].endEnd = enEnd
		frags[n-1].crossEnd = crossEnd
		frags[n-1].circleEnd = circleEnd
		frags[n-1].dense = chargedAppend(budget, frags[n-1].dense, to)
		return frags
	}
	if denseCapacity > 0 && budget != nil {
		budget.snapshotOnly().reserveRecords(uint64(denseCapacity))
		budget.reserveBytes(uint64(denseCapacity) * 256)
	}
	dense := make([][2]float64, 0, denseCapacity)
	dense = chargedAppend(budget, dense, from, to)
	return chargedAppend(budget, frags, boundaryFrag{src: src, pStart: pStart, pEnd: pEnd,
		exactStart: exStart, exactEnd: exEnd,
		endStart: enStart, endEnd: enEnd,
		crossStart: crossStart, crossEnd: crossEnd,
		circleStart: circleStart, circleEnd: circleEnd,
		dense: dense})
}

// boundaryEdgeOf publishes one coalesced fragment as a [BoundaryEdge]: the
// parameter range in the source's NATURAL direction (so TStart < TEnd always,
// and Reversed is what carries walk order), exactness ANDed over both surviving
// bounds, and Whole read off their provenance.
//
// Whole is read off the fragment's OWN surviving bounds — the one thing that is
// actually true of the edge being emitted — not off a per-source "was it cut
// anywhere" flag (which outlives pruning and reports a phantom fragment on a
// whole curve), and NOT off a numeric comparison of the range against [0,1]
// (which cannot tell a bound that IS the curve's end from a crossing that landed
// 1e-10 away from it, and so would bless a sampled-bounded fragment as the whole
// curve — the unsafe direction).
//
// Instead each bound carries its PROVENANCE (cut.srcEnd → arrEdge.endU/endV): it
// is either the source curve's own domain end, or a cut/weld. The edge is the
// whole curve exactly when BOTH of its bounds are the curve's own ends. Deciding
// here — after pruning and after the coalescing above — is what makes that agree
// with the emitted geometry: a contact whose partner was pruned away, or a split
// vertex the walk runs straight through, leaves a degree-2 vertex the fragments
// coalesce back across, so the curve's own ends are the surviving bounds again
// and it correctly reads whole. A CLOSED source cut once coalesces the same way
// (the walk leaves the contact and returns to it), and the surviving bounds are
// its seam — the curve's own domain ends — so it too reads whole. The lone
// conservative corner is a closed source whose single cut lands ON the seam: both
// bounds are then cuts, so it reads as a fragment spanning [0,1]. That errs
// toward Partial (a consumer re-derives the same curve from the range either way)
// and never toward a false Whole, which is the only direction that can mislead.
func boundaryEdgeOf(f boundaryFrag) BoundaryEdge {
	reversed := f.pEnd < f.pStart
	tStart, tEnd := f.pStart, f.pEnd
	exStart, exEnd := f.exactStart, f.exactEnd
	if reversed {
		tStart, tEnd = tEnd, tStart
		exStart, exEnd = exEnd, exStart
	}
	return BoundaryEdge{
		SourceIndex: f.src, Whole: f.endStart && f.endEnd, Reversed: reversed,
		Polyline: f.dense, TStart: tStart, TEnd: tEnd, TExact: exStart && exEnd,
		crossStart: f.crossStart, crossEnd: f.crossEnd,
		circleStart: f.circleStart, circleEnd: f.circleEnd,
	}
}

// cycFrag is one boundary fragment of a cycle: its source and the natural-param
// range it spans (pStart→pEnd, reversed if pEnd<pStart). It carries the exact
// geometry needed for the exact point-in-region (winding/ray-cast) containment
// test, independent of how finely the fragment was densified.
type cycFrag struct {
	src          int
	pStart, pEnd float64
}

// makeCycle coalesces a run of half-edges into BoundaryEdges, builds the dense
// polygon, and computes the exact signed area.
func (a *arranger) makeCycle(hs []int) cycle {
	var c cycle
	c.rawEdges = make([]int, 0, a.budget.preflight(len(hs)))
	// Count each source-contiguous run first so its sampled points fit in one
	// backing array instead of growing once per half-edge.
	capacity := len(hs)
	if a.budget == nil {
		capacity = 0
		var src int
		var end float64
		for i, hi := range hs {
			h := a.halfs[hi]
			e := a.edges[h.edge]
			start, nextEnd := e.pu, e.pv
			if !h.forward {
				start, nextEnd = nextEnd, start
			}
			if i == 0 || src != e.src || !approx(end, start, 1e-9) {
				capacity++
			}
			src, end = e.src, nextEnd
		}
	}
	a.budget.snapshotOnly().reserveRecords(uint64(capacity))
	a.budget.reserveBytes(uint64(len(hs)) * 256)
	denseCapacities := make([]int, 0, capacity)
	var previousSrc int
	var previousEnd float64
	for i, hi := range hs {
		a.budget.step(1)
		h := a.halfs[hi]
		e := a.edges[h.edge]
		pStart, pEnd := e.pu, e.pv
		if !h.forward {
			pStart, pEnd = pEnd, pStart
		}
		if i == 0 || previousSrc != e.src || !approx(previousEnd, pStart, 1e-9) {
			denseCapacities = chargedAppend(a.budget, denseCapacities, 2)
		} else {
			denseCapacities[len(denseCapacities)-1]++
		}
		previousSrc, previousEnd = e.src, pEnd
	}
	if n := len(denseCapacities); n > 1 && len(hs) > 0 {
		first := a.halfs[hs[0]]
		last := a.halfs[hs[len(hs)-1]]
		firstEdge := a.edges[first.edge]
		lastEdge := a.edges[last.edge]
		firstStart := firstEdge.pu
		lastEnd := lastEdge.pv
		if !first.forward {
			firstStart = firstEdge.pv
		}
		if !last.forward {
			lastEnd = lastEdge.pu
		}
		if firstEdge.src == lastEdge.src && approx(lastEnd, firstStart, 1e-9) {
			denseCapacities[n-1] += denseCapacities[0] - 1
		}
	}
	a.budget.snapshotOnly().reserveRecords(uint64(len(hs)))
	a.budget.reserveBytes(uint64(len(hs)) * 256)
	c.dense = make([][2]float64, 0, len(hs))
	// Coalesce consecutive half-edges that share a source into one BoundaryEdge.
	var frags []boundaryFrag
	run := 0
	for _, hi := range hs {
		a.budget.step(1)
		h := a.halfs[hi]
		c.rawEdges = append(c.rawEdges, h.edge)
		e := a.edges[h.edge]
		var pStart, pEnd float64
		var exStart, exEnd bool
		var enStart, enEnd bool
		crossStart, crossEnd := e.crossU, e.crossV
		circleStart, circleEnd := e.circleU, e.circleV
		if h.forward {
			pStart, pEnd = e.pu, e.pv
			exStart, exEnd = e.exactU, e.exactV
			enStart, enEnd = e.endU, e.endV
		} else {
			pStart, pEnd = e.pv, e.pu
			exStart, exEnd = e.exactV, e.exactU
			enStart, enEnd = e.endV, e.endU
			crossStart, crossEnd = crossEnd, crossStart
			circleStart, circleEnd = circleEnd, circleStart
		}
		fx, fy := a.verts.coord(h.from)
		tx, ty := a.verts.coord(h.to)
		startsRun := len(frags) == 0 || frags[len(frags)-1].src != e.src ||
			!approx(frags[len(frags)-1].pEnd, pStart, 1e-9)
		capacity := 0
		if startsRun {
			capacity = denseCapacities[run]
			run++
		}
		frags = appendBoundaryFragWithCapacity(frags, e.src, pStart, pEnd, exStart, exEnd, enStart, enEnd,
			crossStart, crossEnd,
			circleStart, circleEnd,
			[2]float64{fx, fy}, [2]float64{tx, ty}, capacity, a.budget)
		if cm := a.comp[e.src]; cm >= 0 {
			if _, ok := a.selfXc[cm]; ok {
				c.selfX = true
			}
		}
	}
	// A closed loop's first and last fragment may share a source; merge them.
	if n := len(frags); n > 1 && frags[0].src == frags[n-1].src && approx(frags[n-1].pEnd, frags[0].pStart, 1e-9) {
		frags[n-1].pEnd = frags[0].pEnd
		frags[n-1].exactEnd = frags[0].exactEnd
		frags[n-1].endEnd = frags[0].endEnd
		frags[n-1].crossEnd = frags[0].crossEnd
		frags[n-1].circleEnd = frags[0].circleEnd
		frags[n-1].dense = chargedAppend(a.budget, frags[n-1].dense, frags[0].dense[1:]...)
		frags = frags[1:]
	}

	chord := make([][2]float64, 0, a.budget.preflight(len(frags)))
	var truePath, heldPath [][2]float64
	curved := false
	analytic := true
	for _, f := range frags {
		a.budget.step(1)
		kind := a.sources[f.src].kind
		curved = curved || kind == srcArc || kind == srcCircle
		analytic = analytic && (kind == srcLine || kind == srcArc || kind == srcCircle)
	}
	collapsed := curved && analytic
	if collapsed {
		var distinct [3][2]float64
		count := 0
		for _, f := range frags {
			a.budget.step(1)
			for _, p := range f.dense[:len(f.dense)-1] {
				a.budget.step(1)
				seen := false
				for _, q := range distinct[:count] {
					a.budget.step(1)
					seen = seen || p == q
				}
				if !seen {
					distinct[count] = p
					count++
				}
				if count == 3 {
					break
				}
			}
			if count == 3 {
				break
			}
		}
		collapsed = count < 3
	}
	var bulge float64
	for _, f := range frags {
		a.budget.step(1)
		s := &a.sources[f.src]
		if collapsed {
			// Two comparison paths for the orientation check below. truePath always
			// takes the fragment's TRUE parameter endpoints. heldPath differs on one
			// case only: a LINE fragment a weld moved off its own parametric endpoint
			// is held to its EMITTED chord, because such a line follows that chord and
			// its original endpoint cannot say which side of it the emitted cycle
			// bounds.
			ts, te := s.at(f.pStart), s.at(f.pEnd)
			truePath = chargedAppend(a.budget, truePath, ts, te)
			if s.kind == srcLine && len(f.dense) > 1 &&
				(!a.endpointReproduces(s, f.pStart, f.dense[0][0], f.dense[0][1]) ||
					!a.endpointReproduces(s, f.pEnd, f.dense[len(f.dense)-1][0], f.dense[len(f.dense)-1][1])) {
				heldPath = chargedAppend(a.budget, heldPath, f.dense[0], f.dense[len(f.dense)-1])
			} else {
				heldPath = chargedAppend(a.budget, heldPath, ts, te)
			}
		}
		// TStart/TEnd are reported in the source's NATURAL parameter direction, so
		// TStart < TEnd always; Reversed is what says the walk traverses the fragment
		// backwards, and both bounds must be trustworthy for TExact. That publication
		// — including how Whole is decided — is shared with the open-chain walk; see
		// boundaryEdgeOf.
		c.boundary = chargedAppend(a.budget, c.boundary, boundaryEdgeOf(f))
		c.frags = chargedAppend(a.budget, c.frags, cycFrag{src: f.src, pStart: f.pStart, pEnd: f.pEnd})
		c.dense = chargedAppend(a.budget, c.dense, f.dense[:len(f.dense)-1]...)
		chord = chargedAppend(a.budget, chord, f.dense[0])
		// Area between this fragment's true curve and its chord. Every curved
		// source contributes an exact, sampling-independent correction: arc/circle
		// and ellipse/elliptical-arc via the closed-form circular/elliptical
		// segment; a spline via the exact ½∫(x·y′−y·x′) integral of its piecewise
		// cubic ([splineBulge], 3-point Gauss–Legendre per knot span). A line is
		// its own chord (zero bulge). The eccentric-angle span of a circular/
		// elliptical fragment is its natural-param fraction times the source sweep.
		switch s.kind {
		case srcArc:
			bulge += chordArcCorrection(s.r, f.pEnd-f.pStart, s.sweep)
		case srcCircle:
			bulge += chordArcCorrection(s.r, f.pEnd-f.pStart, 2*math.Pi)
		case srcEllipse:
			bulge += chordEllipseCorrection(s.rx, s.ry, f.pEnd-f.pStart, 2*math.Pi)
		case srcEllipticalArc:
			bulge += chordEllipseCorrection(s.rx, s.ry, f.pEnd-f.pStart, s.sweep)
		case srcConic:
			// Exact, sampling-independent area between the conic fragment
			// (parameters f.pStart→f.pEnd in walk order) and its chord. The closed
			// form is signed by the parameter order, exactly like the arc/ellipse
			// cases (a reversed fragment has pEnd < pStart, flipping the sign).
			bulge += conicBulgeSpan(s.conStart, s.conApex, s.conEnd, s.conW, f.pStart, f.pEnd)
		case srcSpline, srcClosedSpline, srcFitSpline:
			a0 := f.dense[0]
			a1 := f.dense[len(f.dense)-1]
			bulge += s.splineBulge(f.pStart, f.pEnd, a0[0], a0[1], a1[0], a1[1])
		case srcNURBS:
			// Exact (non-rational) / numerically exact (rational) area between the
			// NURBS fragment and its chord, integrated on the true curve.
			a0 := f.dense[0]
			a1 := f.dense[len(f.dense)-1]
			bulge += nurbsBulgeSpan(s.nurbs, f.pStart, f.pEnd, a0[0], a0[1], a1[0], a1[1])
		}
	}
	c.area = signedPolyArea(chord, a.budget) + bulge
	if collapsed {
		// A weld can collapse the chord polygon and reverse a curved cycle's
		// orientation. Use its true fragment endpoints and the short joins
		// between them only when they reverse the side classification. A
		// weld-moved line endpoint on its own cannot decide that side, so the
		// reversal must survive holding every such line to its emitted chord:
		// both paths must flip the sign before the substitution fires. The held
		// path is a SIGN test only — its magnitude describes a boundary that
		// mixes emitted and true endpoints, so the substituted value is always
		// the true-endpoint area.
		trueArea := signedPolyArea(truePath, a.budget) + bulge
		heldArea := signedPolyArea(heldPath, a.budget) + bulge
		if c.area*trueArea < 0 && c.area*heldArea < 0 {
			c.area = trueArea
		}
	}
	if a.budget.snapshotOnly() == nil {
		slices.Sort(c.rawEdges)
		c.rawEdges = slices.Compact(c.rawEdges)
	} else {
		a.budget.reserveSort(len(c.rawEdges))
		slices.SortFunc(c.rawEdges, func(x, y int) int {
			a.budget.step(1)
			return cmp.Compare(x, y)
		})
		c.rawEdges = slices.CompactFunc(c.rawEdges, func(x, y int) bool {
			a.budget.step(1)
			return x == y
		})
	}
	return c
}

// cycleInteriorPoint first tries the sampled polygon. If that has no interior,
// an analytic curved cycle tries points between fragment midpoints and chords,
// then between pairs of fragment midpoints.
func (a *arranger) cycleInteriorPoint(c *cycle) ([2]float64, bool) {
	if q, ok := interiorPoint(c.dense, a.budget); ok {
		return q, true
	}
	curved := false
	for _, f := range c.frags {
		a.budget.step(1)
		switch a.sources[f.src].kind {
		case srcLine:
		case srcArc, srcCircle:
			curved = true
		default:
			return [2]float64{}, false
		}
	}
	if !curved {
		return [2]float64{}, false
	}
	var midpoints [][2]float64
	for _, f := range c.frags {
		a.budget.step(1)
		s := &a.sources[f.src]
		m := s.at((f.pStart + f.pEnd) / 2)
		midpoints = chargedAppend(a.budget, midpoints, m)
		if s.kind == srcLine {
			continue
		}
		start, end := s.at(f.pStart), s.at(f.pEnd)
		chordMid := [2]float64{(start[0] + end[0]) / 2, (start[1] + end[1]) / 2}
		q := [2]float64{(m[0] + chordMid[0]) / 2, (m[1] + chordMid[1]) / 2}
		if finitePt(q) && a.exactPointInRegion(q, q, c) {
			return q, true
		}
	}
	for i, m := range midpoints {
		a.budget.step(1)
		for _, n := range midpoints[:i] {
			a.budget.step(1)
			q := [2]float64{(m[0] + n[0]) / 2, (m[1] + n[1]) / 2}
			if finitePt(q) && a.exactPointInRegion(q, q, c) {
				return q, true
			}
		}
	}
	return [2]float64{}, false
}

// perturbContainmentProbe moves a hole's interior point by a small fraction of
// the hole's own narrower span. It checks the sampled hole boundary and, when
// available, its exact boundary before accepting the move, so a narrow or
// near-boundary hole keeps its probe.
// A distant source never changes this offset.
func (a *arranger) perturbContainmentProbe(q [2]float64, h *cycle) [2]float64 {
	lo, hi := h.dense[0], h.dense[0]
	for _, p := range h.dense[1:] {
		a.budget.step(1)
		lo[0], lo[1] = math.Min(lo[0], p[0]), math.Min(lo[1], p[1])
		hi[0], hi[1] = math.Max(hi[0], p[0]), math.Max(hi[1], p[1])
	}
	span := math.Min(hi[0]-lo[0], hi[1]-lo[1])
	if span <= 0 || math.IsInf(span, 0) {
		return q
	}
	for range 32 {
		a.budget.step(1)
		for _, direction := range [2]float64{1, -1} {
			a.budget.step(1)
			candidate := [2]float64{
				q[0] + direction*span*4.131e-9,
				q[1] + direction*span*9.073e-9,
			}
			if candidate[1] == q[1] {
				candidate[1] = math.Nextafter(q[1], math.Copysign(math.Inf(1), direction))
			}
			if finitePt(candidate) && pointInPolygon(candidate, h.dense, a.budget) &&
				a.exactPointInRegion(candidate, candidate, h) {
				return candidate
			}
		}
		span *= 0.5
	}
	return q
}

// exactPointInRegion reports whether a probe is inside the cycle, by ray-casting a
// horizontal +x ray and counting EXACT crossings with each boundary fragment
// (closed-form for line/circle/arc). This is immune to the chord poke-out that
// defeats the sampled pointInPolygon at a tangency (the inner circle's chord
// polygon dips outside the outer's near the contact). Falls back to the chord
// polygon when any boundary fragment is an ellipse/spline (no closed-form ray
// crossing here, and those are not the poke-out case). exactQ is the locally
// perturbed probe used only for exact ray casting; the sampled fallback keeps q.
func (a *arranger) exactPointInRegion(q, exactQ [2]float64, c *cycle) bool {
	for _, f := range c.frags {
		a.budget.step(1)
		switch a.sources[f.src].kind {
		case srcLine, srcCircle, srcArc:
		default:
			return pointInPolygon(q, c.dense, a.budget)
		}
	}
	crossings := 0
	for _, f := range c.frags {
		a.budget.step(1)
		crossings += a.rayFragCrossings(exactQ, rayDirs[0], f)
	}
	return crossings%2 == 1
}

// exactFragBounds returns fragment f's true axis-aligned bounding box: exact for
// a line (its own two endpoints) and for a circle/arc (the endpoints plus
// whichever of the four cardinal angles angInFragment says the fragment's own
// sweep covers — the same closed-form test rayFragCrossings rests on, so this
// bound is trustworthy exactly where that test is). ok is false for every other
// source kind (no closed form here); the caller then has no exact bound to use.
func (a *arranger) exactFragBounds(f cycFrag) ([2]float64, [2]float64, bool) {
	var lo, hi [2]float64
	s := &a.sources[f.src]
	switch s.kind {
	case srcLine, srcCircle, srcArc:
	default:
		return lo, hi, false
	}
	A, B := s.at(f.pStart), s.at(f.pEnd)
	lo = [2]float64{math.Min(A[0], B[0]), math.Min(A[1], B[1])}
	hi = [2]float64{math.Max(A[0], B[0]), math.Max(A[1], B[1])}
	if s.kind == srcLine {
		return lo, hi, true
	}
	for _, ang := range [4]float64{0, math.Pi / 2, math.Pi, -math.Pi / 2} {
		a.budget.step(1)
		if !a.angInFragment(s, f, ang) {
			continue
		}
		x, y := s.cx+s.r*math.Cos(ang), s.cy+s.r*math.Sin(ang)
		lo[0], lo[1] = math.Min(lo[0], x), math.Min(lo[1], y)
		hi[0], hi[1] = math.Max(hi[0], x), math.Max(hi[1], y)
	}
	return lo, hi, true
}

// cycleBounds returns the exact axis-aligned bounding box of the whole cycle c —
// the union of exactFragBounds over its fragments — or ok=false the moment any
// fragment has no closed-form bound (an ellipse/spline/conic/NURBS is part of the
// boundary), in which case the caller has no exact bound to check against.
func (a *arranger) cycleBounds(c *cycle) ([2]float64, [2]float64, bool) {
	var lo, hi [2]float64
	for i, f := range c.frags {
		a.budget.step(1)
		flo, fhi, fok := a.exactFragBounds(f)
		if !fok {
			return lo, hi, false
		}
		if i == 0 {
			lo, hi = flo, fhi
			continue
		}
		lo[0], lo[1] = math.Min(lo[0], flo[0]), math.Min(lo[1], flo[1])
		hi[0], hi[1] = math.Max(hi[0], fhi[0]), math.Max(hi[1], fhi[1])
	}
	return lo, hi, len(c.frags) > 0
}

// unitRoundoff is float64's unit round-off, 2⁻⁵³: the largest RELATIVE error one
// correctly-rounded arithmetic operation can introduce.
const unitRoundoff = 1.0 / (1 << 53)

// boundsRoundoffUlpsLine is how many unitRoundoffs of a LINE fragment's own
// defining magnitude bound the round-off in the box coordinates exactFragBounds
// computes for it. It is DERIVED from the operations that code performs — not
// picked as a round number, and not a band wide enough to swallow a real gap.
// Write u for unitRoundoff below. The circle/arc bound is not a single ulp count
// and is derived on cycleBoundsRoundoff.
//
// A line evaluates at(t) = ax + t*(bx-ax) with M = max(|ax|,|ay|,|bx|,|by|).
// |bx-ax| ≤ 2M, so fl(bx-ax) is off by ≤ 2uM; multiplying by t ∈ [0,1] carries
// that through and adds u|t(bx-ax)| ≤ 2uM; the final sum adds u|result| ≤ uM
// (the point lies on the segment, so |result| ≤ M). That is 5uM, and the box is
// a min/max of such coordinates, which introduces nothing further. 8 is that
// bound with margin.
const boundsRoundoffUlpsLine = 8

// boundsRoundoffCentreUlpsArc and boundsRoundoffRadiusUlpsArc are the two ulp
// counts the circle/arc bound charges, each against its OWN magnitude:
// boundsRoundoffCentreUlpsArc against max(|cx|,|cy|) and
// boundsRoundoffRadiusUlpsArc against |r|. Their derivation is on
// cycleBoundsRoundoff, which is their only user.
const (
	boundsRoundoffCentreUlpsArc = 4
	boundsRoundoffRadiusUlpsArc = 58
)

// cycleBoundsRoundoff returns an upper bound on the absolute float64 round-off in
// any coordinate of cycle c's exact bounding box (cycleBounds). Every coordinate
// exactFragBounds computes is a short expression in one source's OWN defining
// numbers — a line's two endpoint coordinates, or a circle/arc's centre plus
// radius·{cos,sin} — so those numbers bound the magnitudes that fragment's
// extrema are evaluated at, and the derivations here and above bound the
// round-off accumulated there. It is a property of c's own sources alone:
// geometry drawn somewhere else never enters it. Callers must have a true box
// from cycleBounds first, which is what restricts the fragments here to
// line/circle/arc.
//
// A circle/arc evaluates at(t) = cx + r*cos(phi0+t*sweep), and the cardinal-angle
// extrema the same way. Its two error sources scale with DIFFERENT magnitudes,
// so they are bounded SEPARATELY rather than through one shared magnitude. Write
// u for unitRoundoff and ctr for max(|cx|,|cy|). The angle is off by
// ≤ u(|ang|+2|sweep|) ≤ 7πu < 22u; cos carries an angle error through undamped
// (|cos′| ≤ 1) and adds its own error, ≤ 2 ulps of a result of magnitude ≤ 1,
// i.e. ≤ 4u; multiplying by r gives ≤ 26ur plus u|r·cos| ≤ ur, so 27ur in all,
// and that term sees the RADIUS only. Only the final sum sees the centre, and it
// adds u|result| ≤ u(ctr+r). Charging the first term 2x and the second 4x, the
// bound is u·(4(ctr+r) + 54r) = boundsRoundoffCentreUlpsArc·u·ctr +
// boundsRoundoffRadiusUlpsArc·u·r — the extra margin on the radius term covering
// a platform trig function less accurate than 2 ulps. The code scales by u
// FIRST, which is the same value in exact arithmetic and is what keeps a centre
// past 4.5e307 from overflowing the product to +Inf and handing back an infinite
// "bound". That form is never looser than the single-magnitude 64u·max(ctr,r) it
// replaces: 4ctr+58r ≤ 62·max(ctr,r) either way round.
//
// Charging ONE magnitude m = max(ctr,r) for both terms billed a small circle for
// how far from the origin it was drawn: a radius-5e-9 circle at ctr=1e6 was
// charged 64 ulps of 1e6, a band 2400x its own evaluation error, and a hole
// overshooting its face by 3e-9 passed the box check, left no classifiable
// witness, and was published (TestRegionsRejectsHoleThatExitsItsFace). Merely
// lowering the ulp count cannot fix that: the band has to be scale-correct, or
// it swallows the real exit at one setting and starts trusting an interior
// witness whose far partner is still swallowed at the next.
//
// Stating the slack against the SCENE instead let an object drawn somewhere else
// decide how big a gap counts as round-off HERE, and the widening was unbounded:
// a face triangle and a second triangle 1.0 apart in minY, plus ONE open line
// parked at x=1e9 that touches neither, put the scene scale past 1e9 and so the
// slack past the whole 1.0 gap — the guard then accepted a hole lying entirely
// outside its face and recorded nothing
// (TestRegionsHoleContainmentSlackIsLocalToTheTwoCycles). This is the same
// source-local rule weldIdentEps's users follow, derived rather than tuned
// because it bounds a different quantity.
func (a *arranger) cycleBoundsRoundoff(c *cycle) float64 {
	worst := 0.0
	for _, f := range c.frags {
		a.budget.step(1)
		s := &a.sources[f.src]
		if s.kind == srcLine {
			m := math.Max(math.Abs(s.ax), math.Max(math.Abs(s.ay),
				math.Max(math.Abs(s.bx), math.Abs(s.by))))
			worst = math.Max(worst, boundsRoundoffUlpsLine*unitRoundoff*m)
			continue
		}
		ctr := math.Max(math.Abs(s.cx), math.Abs(s.cy))
		r := math.Abs(s.r)
		worst = math.Max(worst, boundsRoundoffCentreUlpsArc*unitRoundoff*ctr+
			boundsRoundoffRadiusUlpsArc*unitRoundoff*r)
	}
	return worst
}

// holeExitsCircleFace tests the hole's true fragments against a face bounded by
// one circular carrier. The subtraction of centres precedes the radial
// calculation, so a distant origin cannot widen its round-off band. For an arc,
// the farthest point is an endpoint or the point directed away from the face
// centre; for a line it is an endpoint.
func (a *arranger) holeExitsCircleFace(h, f *cycle) bool {
	if len(f.frags) == 0 {
		return false
	}
	face := &a.sources[f.frags[0].src]
	if face.kind != srcCircle && face.kind != srcArc {
		return false
	}
	turn := 0.0
	for _, ff := range f.frags {
		a.budget.step(1)
		s := &a.sources[ff.src]
		if (s.kind != srcCircle && s.kind != srcArc) ||
			s.cx != face.cx || s.cy != face.cy || s.r != face.r {
			return false
		}
		sweep := s.sweep
		if s.kind == srcCircle {
			sweep = 2 * math.Pi
		}
		turn += sweep * (ff.pEnd - ff.pStart)
	}
	if math.Abs(math.Abs(turn)-2*math.Pi) > 64*unitRoundoff {
		return false
	}
	for _, hf := range h.frags {
		a.budget.step(1)
		s := &a.sources[hf.src]
		var reach float64
		var scale float64
		switch s.kind {
		case srcLine:
			dx, dy := s.bx-s.ax, s.by-s.ay
			for _, t := range [...]float64{hf.pStart, hf.pEnd} {
				a.budget.step(1)
				x := (s.ax - face.cx) + t*dx
				y := (s.ay - face.cy) + t*dy
				reach = math.Max(reach, math.Hypot(x, y))
			}
			scale = math.Max(math.Abs(s.ax-face.cx), math.Abs(s.ay-face.cy)) +
				math.Hypot(dx, dy)
		case srcCircle, srcArc:
			dx, dy := s.cx-face.cx, s.cy-face.cy
			centerDistance := math.Hypot(dx, dy)
			for _, t := range [...]float64{hf.pStart, hf.pEnd} {
				a.budget.step(1)
				ang := s.phi0 + t*s.sweep
				if s.kind == srcCircle {
					ang = 2 * math.Pi * t
				}
				reach = math.Max(reach, math.Hypot(dx+s.r*math.Cos(ang), dy+s.r*math.Sin(ang)))
			}
			if s.kind == srcCircle && math.Abs(hf.pEnd-hf.pStart) >= 1 ||
				a.angInFragment(s, hf, math.Atan2(dy, dx)) {
				reach = math.Max(reach, centerDistance+s.r)
			}
			scale = centerDistance + math.Abs(s.r)
		default:
			return false
		}
		// Source-to-face subtraction, parameter evaluation, hypot, and the
		// final radius subtraction cost fewer than 8 unit roundoffs for a line.
		// An arc's angle and trig evaluation cost fewer than 32 at this scale.
		// Double that bound to allow for the platform's trig implementation.
		if reach-face.r > 64*unitRoundoff*math.Max(face.r, scale) {
			return true
		}
	}
	return false
}

// holeLiesInFace checks analytic hole/face containment independently of the
// interiorPoint probe used to propose an assignment. A circular face first gets
// a radial reach check. The box check then rejects separated extents. Interior
// transverse intersections reject a boundary
// that leaves and re-enters a nonconvex face between tested points. Finally,
// every interval between contacts on each hole fragment contributes boundary
// points to the face's analytic ray test. Inside/outside status cannot change
// within such an interval, so this also covers a curved excursion or a narrow
// notch between fixed sample points. Contact points themselves are skipped at
// the two cycles' evaluation roundoff, allowing clean tangencies.
//
// The guard rejects only on POSITIVE evidence: a radial exit, a box separation past the two
// boxes' own round-off, an interior transverse crossing or overlap, or an even
// crossing parity at a witness the roundoff band did not swallow. A witness the
// band DID swallow is ignorance, not a counter-example, so it never rejects on
// its own: an interval whose witnesses all sit in the band simply contributes
// nothing. A ray through an end of a face fragment cannot be counted either (see
// rayMeetsFragEnd), so such a witness retries along the other rayDirs; an
// interval left with no countable ray answers (false, false). When NOTHING on the hole was classifiable — every witness sat in the
// face boundary's own round-off band, which is what a hole smaller than that
// band does — the answer is "nothing to check" (false, false) rather than a
// refusal, and the caller keeps the interior probe's verdict. Rejecting there
// drops a genuinely nested hole and marks the whole arrangement Degenerate
// whenever the hole fits inside the face boundary's round-off band. An ambiguous
// analytic contact is the same case and answers the same way.
//
// ok is therefore false when either cycle contains a fragment without
// line/circle/arc closed-form geometry, when a contact is ambiguous, when an
// interval has no countable ray, or when no witness anywhere was classifiable —
// the four "no analytic bound to check" answers.
//
// The only slack the comparison allows is the two boxes' OWN evaluation
// round-off, derived from the operations that computed them
// (cycleBoundsRoundoff) and summed because each box carries its own error. Any
// box separation larger than that is a real gap and is rejected: two
// independently computed expressions for the same geometric point (an
// internal-tangency contact reached via the hole's circle formula and via the
// face's, say) may differ by that much and no more, so a genuinely nested hole
// still cannot be rejected over round-off.
//
// Every box comparison is written as a POSITIVE DIFFERENCE against tol
// (flo[k]-hlo[k] > tol, hhi[k]-fhi[k] > tol), never as a coordinate with tol
// added to it. The two forms agree in exact arithmetic, but adding tol to a
// coordinate rounds the sum to that coordinate's ulp, so a tol below half an
// ulp of the coordinate is absorbed and the band silently widens or narrows by
// up to half an ulp in either direction. Against the difference the rounding
// error scales with the GAP instead, which is the same scale-correctness
// cycleBoundsRoundoff applies to tol itself. Near the decision boundary the two
// coordinates are within tol of each other, hence within a factor of two and
// same-signed, so the subtraction is exact by Sterbenz; away from it a relative
// error of one ulp cannot flip a verdict that is not close. No sign guard is
// needed: tol is a max of non-negative products, so a difference of the wrong
// sign is at most zero and can never exceed it.
func (a *arranger) holeLiesInFace(h, f *cycle) (bool, bool) {
	if a.holeExitsCircleFace(h, f) {
		return false, true
	}
	hlo, hhi, hok := a.cycleBounds(h)
	flo, fhi, fok := a.cycleBounds(f)
	if !hok || !fok {
		return false, false
	}
	tol := a.cycleBoundsRoundoff(h) + a.cycleBoundsRoundoff(f)
	if flo[0]-hlo[0] > tol || flo[1]-hlo[1] > tol ||
		hhi[0]-fhi[0] > tol || hhi[1]-fhi[1] > tol {
		return false, true
	}
	localScale := math.Max(fhi[0]-flo[0], fhi[1]-flo[1])
	localScale = math.Max(localScale, math.Max(hhi[0]-hlo[0], hhi[1]-hlo[1]))
	witnesses := 0
	uncounted := false
	for _, hf := range h.frags {
		a.budget.step(1)
		hs := &a.sources[hf.src]
		hfLo, hfHi, _ := a.exactFragBounds(hf)
		cuts := []float64{hf.pStart, hf.pEnd}
		for _, ff := range f.frags {
			a.budget.step(1)
			ffLo, ffHi, _ := a.exactFragBounds(ff)
			// Same positive-difference form as the cycle-box comparison above,
			// for the same reason.
			if ffLo[0]-hfHi[0] > tol || hfLo[0]-ffHi[0] > tol ||
				ffLo[1]-hfHi[1] > tol || hfLo[1]-ffHi[1] > tol {
				continue
			}
			if a.budget.snapshotOnly() != nil {
				a.budget.reserve(64)
				a.budget.reserveRecords(4)
				a.budget.reserveBytes(2048)
			}
			events, ambiguous, _ := analyticEvents(hs, &a.sources[ff.src], localScale)
			if ambiguous {
				return false, false
			}
			for _, e := range events {
				a.budget.step(1)
				if !eventWithinFrag(e.ti, hf) || !eventWithinFrag(e.tj, ff) {
					continue
				}
				if e.kind == evOverlap || (e.kind == evCross &&
					eventInsideFrag(e.ti, hf) && eventInsideFrag(e.tj, ff)) {
					return false, true
				}
				cuts = chargedAppend(a.budget, cuts, math.Max(math.Min(e.ti, math.Max(hf.pStart, hf.pEnd)),
					math.Min(hf.pStart, hf.pEnd)))
			}
		}
		a.budget.reserveSort(len(cuts))
		if a.budget == nil {
			sort.Float64s(cuts)
		} else {
			slices.SortFunc(cuts, func(x, y float64) int {
				a.budget.step(1)
				return cmp.Compare(x, y)
			})
		}
		for i := 1; i < len(cuts); i++ {
			a.budget.step(1)
			if cuts[i] <= cuts[i-1] {
				continue
			}
			blocked, counted := false, false
			for _, fraction := range [...]float64{0.25, 0.5, 0.75} {
				a.budget.step(1)
				q := hs.at(cuts[i-1] + fraction*(cuts[i]-cuts[i-1]))
				if a.pointOnCycle(q, f, tol) {
					continue
				}
				dir, ok := a.clearRay(q, f, tol)
				if !ok {
					blocked = true
					continue
				}
				counted = true
				witnesses++
				crossings := 0
				for _, ff := range f.frags {
					a.budget.step(1)
					crossings += a.rayFragCrossings(q, dir, ff)
				}
				if crossings%2 == 0 {
					return false, true
				}
			}
			if blocked && !counted {
				uncounted = true // a later interval may still reject
			}
		}
	}
	if uncounted {
		return false, false
	}
	if witnesses == 0 {
		return false, false
	}
	return true, true
}

func eventWithinFrag(t float64, f cycFrag) bool {
	lo, hi := math.Min(f.pStart, f.pEnd), math.Max(f.pStart, f.pEnd)
	const slack = 64 * unitRoundoff
	return t >= lo-slack && t <= hi+slack
}

func eventInsideFrag(t float64, f cycFrag) bool {
	lo, hi := math.Min(f.pStart, f.pEnd), math.Max(f.pStart, f.pEnd)
	const slack = 64 * unitRoundoff
	return t > lo+slack && t < hi-slack
}

// pointOnCycle makes a boundary contact inconclusive for the ray test. The
// distance band comes only from the two candidate cycles' evaluation roundoff.
func (a *arranger) pointOnCycle(q [2]float64, c *cycle, tol float64) bool {
	for _, f := range c.frags {
		a.budget.step(1)
		s := &a.sources[f.src]
		if s.kind == srcLine {
			p, end := s.at(f.pStart), s.at(f.pEnd)
			if distPointSeg(q[0], q[1], p[0], p[1], end[0], end[1]) <= tol {
				return true
			}
			continue
		}
		if math.Abs(math.Hypot(q[0]-s.cx, q[1]-s.cy)-s.r) > tol {
			continue
		}
		ang := math.Atan2(q[1]-s.cy, q[0]-s.cx)
		if a.angInFragment(s, f, ang) ||
			math.Hypot(q[0]-s.at(f.pStart)[0], q[1]-s.at(f.pStart)[1]) <= tol ||
			math.Hypot(q[0]-s.at(f.pEnd)[0], q[1]-s.at(f.pEnd)[1]) <= tol {
			return true
		}
	}
	return false
}

// rayDir is the unit direction (c, s) of a crossing-count ray.
type rayDir struct{ c, s float64 }

// rayDirs are the directions a containment ray is tried along. +x comes first and
// its rotation is the identity, so it counts on the unrotated coordinates.
var rayDirs = func() [8]rayDir {
	var dirs [8]rayDir
	for i := range dirs {
		dirs[i].s, dirs[i].c = math.Sincos(float64(i))
	}
	return dirs
}()

// local returns p in the frame whose +x axis is d.
func (d rayDir) local(p [2]float64) [2]float64 {
	return [2]float64{p[0]*d.c + p[1]*d.s, p[1]*d.c - p[0]*d.s}
}

// clearRay returns the first of rayDirs whose ray from q meets no end of a
// fragment of c, and false when every one does.
func (a *arranger) clearRay(q [2]float64, c *cycle, tol float64) (rayDir, bool) {
	for _, d := range rayDirs {
		if !a.rayMeetsFragEnd(q, d, c, tol) {
			return d, true
		}
	}
	return rayDir{}, false
}

// rayMeetsFragEnd reports whether the ray from q along d passes within tol of an
// end of a fragment of c. The crossing count is unreliable there: the two
// fragments that share the end evaluate it from different sources, so rounding
// can put it on one side of the ray for one and on the ray for the other, and the
// junction then counts twice or not at all. A whole circle has no end.
func (a *arranger) rayMeetsFragEnd(q [2]float64, d rayDir, c *cycle, tol float64) bool {
	lq := d.local(q)
	for _, f := range c.frags {
		a.budget.step(1)
		s := &a.sources[f.src]
		if s.kind == srcCircle && math.Abs(f.pEnd-f.pStart) >= 1-1e-9 {
			continue
		}
		for _, t := range [...]float64{f.pStart, f.pEnd} {
			p := d.local(s.at(t))
			if p[0] >= lq[0]-tol && math.Abs(p[1]-lq[1]) <= tol {
				return true
			}
		}
	}
	return false
}

// rayFragCrossings counts how many times the ray from q along d crosses the
// line/circle/arc fragment f. Endpoints use a half-open convention (the lower
// endpoint in d's frame counts, the upper one does not) so a ray through a shared
// vertex is counted once; a ray grazing a circle tangentially (zero
// discriminant) counts 0.
func (a *arranger) rayFragCrossings(q [2]float64, d rayDir, f cycFrag) int {
	s := &a.sources[f.src]
	lq := d.local(q)
	if s.kind == srcLine {
		return raySegCrossings(lq, d.local(s.at(f.pStart)), d.local(s.at(f.pEnd)))
	}
	// circle / arc: the ray's carrier line meets the circle at
	// x = cx ± sqrt(r² − (q.y−cy)²) in d's frame; keep roots ahead of q within
	// the sweep.
	centre := d.local([2]float64{s.cx, s.cy})
	dy := lq[1] - centre[1]
	disc := s.r*s.r - dy*dy
	if disc <= 0 {
		return 0 // miss or tangential graze (no net crossing)
	}
	sq := math.Sqrt(disc)
	count := 0
	for _, dx := range [2]float64{-sq, sq} {
		a.budget.step(1)
		if centre[0]+dx <= lq[0] {
			continue
		}
		ang := math.Atan2(dx*d.s+dy*d.c, dx*d.c-dy*d.s)
		if a.angInFragment(s, f, ang) {
			count++
		}
	}
	return count
}

// raySegCrossings is the standard half-open horizontal-ray vs segment test.
func raySegCrossings(q, A, B [2]float64) int {
	if (A[1] > q[1]) == (B[1] > q[1]) {
		return 0
	}
	x := A[0] + (q[1]-A[1])/(B[1]-A[1])*(B[0]-A[0])
	if x > q[0] {
		return 1
	}
	return 0
}

// angInFragment reports whether circle/arc angle ang lies on the fragment's swept
// natural-param range [pStart,pEnd] (in either direction). Uses a half-open
// convention at the param endpoints so a ray through a fragment boundary vertex is
// counted by exactly one of the two adjoining fragments.
func (a *arranger) angInFragment(s *source, f cycFrag, ang float64) bool {
	// natural param of this angle on the source, and the natural-param PERIOD of
	// one full physical turn (ang repeating by 2π). For a circle t is already a
	// fraction of a full turn, so that period is 1 — one unit of t IS one turn.
	// For an arc t is a fraction of the arc's OWN sweep instead (sweep ∈ (0,2π]),
	// so one physical turn is 2π/sweep units of t, not 1: wrapping by units of 1
	// wrapped by whole ARCS, not whole turns, and could fold in an angle that sits
	// off the fragment's own sweep — ang comes back from atan2 reduced to its
	// principal (-π,π] range, so the true angle can differ from it by exactly one
	// physical turn, and only a turn-sized correction is ever the right one.
	var t, period float64
	if s.kind == srcCircle {
		t = ang / (2 * math.Pi)
		period = 1
	} else { // srcArc
		if s.sweep == 0 {
			return false
		}
		t = (ang - s.phi0) / s.sweep
		period = 2 * math.Pi / math.Abs(s.sweep)
	}
	lo, hi := f.pStart, f.pEnd
	if hi < lo {
		lo, hi = hi, lo
	}
	// A whole, uncut circle (the fragment spans the full period) has no endpoint —
	// every angle is on it.
	if s.kind == srcCircle && hi-lo >= 1-1e-9 {
		return true
	}
	// bring t into [lo, lo+period) by whole physical turns, then test [lo,hi). The
	// caller perturbs the probe generically so a ray never crosses exactly at a
	// fragment endpoint (the seam), keeping this half-open test off the float boundary.
	t -= period * math.Floor((t-lo)/period)
	return t >= lo && t < hi
}

// chordArcCorrection returns the signed area between an arc's chord and the arc,
// for a fragment of signed subtended angle theta = frac·span on a circle of radius
// r, where frac is the fragment's share of the source's natural parameter and span
// the source's signed sweep. The sign follows the walk: a CCW fragment (theta>0)
// bulges to the left of its directed chord and adds positive area.
//
// theta and the result are rounded with explicit float64 conversions. The Go spec
// lets the compiler fuse a product into a following add or subtract (FMA), and
// arm64 does: theta−sin(theta) would then use the unrounded product while Sin saw
// the rounded one. For a thin fragment that difference cancels to ~1e-8 of theta,
// which magnifies the half-ulp mismatch into the region's area. The result's
// conversion likewise keeps the caller's bulge sum from fusing. Area tests pin
// these values bit-close, so every architecture must round alike.
func chordArcCorrection(r, frac, span float64) float64 {
	theta := float64(frac * span)
	return float64(0.5 * r * r * (theta - math.Sin(theta)))
}

// chordEllipseCorrection returns the exact signed area between an elliptical
// arc's chord and the arc, for a fragment spanning eccentric angle dphi on an
// ellipse with semi-axes rx, ry. In the ellipse's local frame the arc is
// (rx·cosφ, ry·sinφ): the radius sweeps sector area ½·rx·ry·dphi and the chord
// cuts off triangle ½·rx·ry·sin(dphi), so the segment is ½·rx·ry·(dphi −
// sin(dphi)) — the elliptical analog of [chordArcCorrection] (r² → rx·ry). It is
// independent of the ellipse's centre and rotation (area is invariant under
// translation and rotation), so it is exact, not sampled. The sign follows the
// walk via the signed dphi, exactly like the circular case. dphi is frac·span as
// in chordArcCorrection, and it and the result are rounded explicitly for the same
// reason: no FMA may fuse across them.
func chordEllipseCorrection(rx, ry, frac, span float64) float64 {
	dphi := float64(frac * span)
	return float64(0.5 * rx * ry * (dphi - math.Sin(dphi)))
}

// conicBulge returns the exact signed area between a conic (rational quadratic
// Bézier with control points start/apex/end and apex weight w = rho/(1−rho)) and
// its chord Start→End, over the whole curve t ∈ [0, 1] — the conic analog of
// chordArcCorrection / chordEllipseCorrection. With Start at the origin, a =
// Apex−Start, b = End−Start, the bulge is w·(a×b)·∫₀¹ t²/W(t)² dt with W = 2c·t²
// − 2c·t + 1, c = 1−w; the rational integral has a closed form. At w = 1 (the
// parabola) this is (a×b)/3, the known quadratic-Bézier result. Verified against
// fine numerical integration to ~1e-13 across the ellipse/parabola/hyperbola
// range. It is exact and sampling-independent.
func conicBulge(start, apex, end [2]float64, w float64) float64 {
	return conicBulgeSpan(start, apex, end, w, 0, 1)
}

// conicBulgeSpan returns the exact signed area between a conic FRAGMENT — the
// curve restricted to parameters [t0, t1] in walk order — and the straight chord
// closing it, the conic analog of the per-fragment arc/ellipse/spline bulge so a
// conic split by a crossing still contributes exact area. The whole-curve
// conicBulge is the [0, 1] case. With a = apex−start, b = end−start, the moment
// swept FROM start over the fragment is w·(a×b)·∫_{t0}^{t1} t²/W(t)² dt, W =
// 2c·t² − 2c·t + 1, c = 1−w, via the closed-form antiderivative of t²/W²
// (substitution u = t − ½, W = α·u² + k, α = 2c, k = (1+w)/2; the α→0 parabola
// branch uses the polynomial antiderivative, avoiding the 1/α singularity).
// That moment is the area between the arc and the two radii start→P(t0)→P(t1);
// subtracting the triangle (start, P(t0), P(t1)) leaves the area between the arc
// and ITS chord P(t0)→P(t1) — the correction makeCycle adds to
// signedPolyArea(chord). For the whole curve t0 = 0 ⇒ P(t0) = start ⇒ the
// triangle vanishes. Both terms are antisymmetric in (t0, t1), so a reversed
// fragment flips sign, exactly like the other curved cases.
func conicBulgeSpan(start, apex, end [2]float64, w, t0, t1 float64) float64 {
	ax, ay := apex[0]-start[0], apex[1]-start[1]
	bx, by := end[0]-start[0], end[1]-start[1]
	crossAB := ax*by - ay*bx
	c := 1 - w
	k := (1 + w) / 2
	alpha := 2 * c
	i := conicMomentIndef(t1-0.5, alpha, k) - conicMomentIndef(t0-0.5, alpha, k)
	moment := w * crossAB * i
	p0 := conicEvalRaw(start, apex, end, w, t0)
	p1 := conicEvalRaw(start, apex, end, w, t1)
	tri := ((p0[0]-start[0])*(p1[1]-start[1]) - (p1[0]-start[0])*(p0[1]-start[1])) / 2
	return moment - tri
}

// conicEvalRaw evaluates the rational quadratic Bézier (control points
// start/apex/end, apex weight w) at parameter t — the same map as
// source.conicPoint, on bare coordinates for the area helpers.
func conicEvalRaw(start, apex, end [2]float64, w, t float64) [2]float64 {
	u := 1 - t
	b0, b1, b2 := u*u, 2*u*t*w, t*t
	den := b0 + b1 + b2
	return [2]float64{
		(b0*start[0] + b1*apex[0] + b2*end[0]) / den,
		(b0*start[1] + b1*apex[1] + b2*end[1]) / den,
	}
}

// conicMomentIndef is the antiderivative, evaluated at u = t − ½, of
// (u² + u + ¼)/(α·u² + k)² — i.e. of t²/W(t)² in the shifted variable. It sums
// the three standard moment antiderivatives J2 + J1 + ¼·J0 of 1/(α·u²+k)². For
// |α| ≈ 0 (parabola) it returns the exact polynomial antiderivative
// (u³/3 + u²/2 + u/4)/k², the removable-singularity limit.
func conicMomentIndef(u, alpha, k float64) float64 {
	if math.Abs(alpha) < 1e-9 {
		return (u*u*u/3 + u*u/2 + u/4) / (k * k)
	}
	den := alpha*u*u + k
	f := conicF(u, alpha, k)             // ∫ du/(α·u²+k)
	j0 := u/(2*k*den) + f/(2*k)          // ∫ du/(α·u²+k)²
	j1 := -1 / (2 * alpha * den)         // ∫ u du/(α·u²+k)²
	j2 := -u/(2*alpha*den) + f/(2*alpha) // ∫ u² du/(α·u²+k)²
	return j2 + j1 + 0.25*j0
}

// conicF is the antiderivative ∫ du/(α·u² + k): atan for α > 0 (rho < ½, the
// ellipse arc), atanh for α < 0 (rho > ½, the hyperbola arc). k = (1+w)/2 > 0
// always, so the radicands are well-defined on their respective branches. The
// α ≈ 0 (parabola) case never reaches here — conicMomentIndef short-circuits it.
func conicF(u, alpha, k float64) float64 {
	if alpha > 0 {
		s := math.Sqrt(alpha * k)
		return math.Atan(u*math.Sqrt(alpha/k)) / s
	}
	s := math.Sqrt(-alpha * k)
	return math.Atanh(u*math.Sqrt(-alpha/k)) / s
}

// splineBulge returns the exact signed area between a spline fragment's true
// curve (natural parameters pStart→pEnd, in walk order) and the straight chord
// that closes it — the spline analog of [chordArcCorrection]/
// [chordEllipseCorrection]. (ax,ay) and (ex,ey) are the fragment's chord
// endpoints (the dense polyline's first and last vertex); the chord-closure term
// ½·(ex·ay − ax·ey) matches the implied closing edge of [signedPolyArea], so this
// reproduces signedPolyArea's decomposition with the sampled curve moment
// replaced by the exact integral. The walk direction (and thus the sign) is
// carried by the order of pStart,pEnd, exactly like the arc/ellipse cases.
func (s *source) splineBulge(pStart, pEnd, ax, ay, ex, ey float64) float64 {
	return s.curveMoment(pStart, pEnd) + chordClosure(ax, ay, ex, ey)
}

// curveMoment returns the exact ½∫(x·y′ − y·x′) dt of a spline source over the
// natural-parameter interval pStart→pEnd (signed by direction). A cubic spline is
// piecewise cubic, so the integrand is a degree-5 polynomial on each knot span
// and 3-point Gauss–Legendre integrates it exactly; the interval is split at
// every interior breakpoint so no panel straddles a span boundary (where the
// piecewise polynomial changes and the quadrature would no longer be exact).
func (s *source) curveMoment(pStart, pEnd float64) float64 {
	// Every interior knot strictly inside (lo,hi) must become a panel boundary, or
	// a panel would straddle a span boundary (where the piecewise polynomial
	// changes) and the per-span Gauss–Legendre would no longer be exact. A
	// breakpoint coinciding with lo/hi is the boundary already, and an extra split
	// that produces a tiny panel is harmless (the integrand is still a single
	// polynomial there), but dropping a real knot is not. splineBreaks returns the
	// knots in ascending order; momentOverBreaks splits strictly inside (lo,hi).
	return momentOverBreaks(pStart, pEnd, s.splineBreaks(), s.gaussMoment)
}

// gauss3 holds the 3-point Gauss–Legendre rule on [-1,1]; exact for polynomials
// up to degree 5 (the degree of a cubic spline's area integrand).
var gauss3 = gaussRule{
	nodes:   []float64{-0.7745966692414834, 0, 0.7745966692414834}, // ±√(3/5), 0
	weights: []float64{5.0 / 9, 8.0 / 9, 5.0 / 9},
}

// gaussMoment integrates ½(x·y′ − y·x′) over a single panel [t0,t1] that lies
// within one polynomial span, by 3-point Gauss–Legendre (exact there).
func (s *source) gaussMoment(t0, t1 float64) float64 {
	return gaussPanel(gauss3, t0, t1, func(t float64) float64 {
		p := s.at(t)
		d := s.derivAt(t)
		return 0.5 * (p[0]*d[1] - p[1]*d[0])
	})
}

// splineBreaks returns the source's interior knot parameters in (0,1) — the
// span boundaries [curveMoment] must split on. Only the spline kinds have any.
func (s *source) splineBreaks() []float64 {
	switch s.kind {
	case srcSpline: // clamped uniform cubic B-spline: interior knots j/(n-3)
		n := len(s.ctrl)
		spans := n - 3
		if spans < 2 {
			return nil
		}
		out := make([]float64, 0, spans-1)
		for j := 1; j < spans; j++ {
			out = append(out, float64(j)/float64(spans))
		}
		return out
	case srcClosedSpline: // periodic cubic B-spline: span boundaries i/n
		n := len(s.ctrl)
		out := make([]float64, 0, n-1)
		for i := 1; i < n; i++ {
			out = append(out, float64(i)/float64(n))
		}
		return out
	case srcFitSpline:
		return s.fitEval.interiorBreaks()
	}
	return nil
}

// derivAt returns the source's tangent dS/dt at natural parameter t, for the
// spline kinds (the only ones [gaussMoment] evaluates).
func (s *source) derivAt(t float64) [2]float64 {
	switch s.kind {
	case srcSpline:
		dx, dy, _ := EvalCubicBSplineDeriv(s.ctrl, t)
		return [2]float64{dx, dy}
	case srcClosedSpline:
		dx, dy, _ := EvalPeriodicCubicBSplineDeriv(s.ctrl, t)
		return [2]float64{dx, dy}
	case srcFitSpline:
		return s.fitEval.derivAt(t)
	}
	return [2]float64{}
}

func approx(a, b, eps float64) bool { return math.Abs(a-b) <= eps }

// --- vertex table -----------------------------------------------------------

type vertexTable struct {
	budget *arrangeBudget
	merge  float64
	cell   float64
	xs     []float64
	ys     []float64

	// The spatial grid: every grid cell that holds a vertex is one gridCell,
	// found through an open-addressing table of slots (index+1 into cells, 0
	// empty). A cell's vertices are a linked list in insertion order — head, then
	// nextID[id] — which is the order canon visits them in, so a weld picks the
	// same vertex a per-cell slice of ids would.
	slots  []int32
	cells  []gridCell
	nextID []int
}

// gridCell is one occupied cell of the vertex grid and the ends of its list.
type gridCell struct {
	cx, cy     int
	head, tail int
}

func newVertexTable(merge float64) vertexTable {
	return vertexTable{merge: merge, cell: math.Max(merge, 1e-300)}
}

func gridHash(cx, cy int) uint64 {
	h := uint64(cx)*0x9e3779b97f4a7c15 ^ (uint64(cy)+0x7f4a7c15)*0xc2b2ae3d27d4eb4f
	return h ^ h>>32
}

// reserveCells sizes the grid for about n more vertices, so building it does not
// repeatedly regrow and rehash. Welding makes the real count smaller, never
// larger.
func (t *vertexTable) reserveCells(n int) {
	if len(t.slots) > 0 || n <= 0 {
		return
	}
	size := 64
	for size < 2*n {
		size *= 2
	}
	if t.budget.snapshotOnly() != nil {
		t.budget.reserve(uint64(size + n/2 + 1))
		t.budget.reserveRecords(uint64(size + n/2 + 1))
		t.budget.reserveBytes(uint64(size)*4 + uint64(n/2+1)*64)
	}
	t.slots = make([]int32, size)
	t.cells = make([]gridCell, 0, n/2+1)
}

// cellAt returns the index of the grid cell (cx, cy), or -1 when it holds no
// vertex.
func (t *vertexTable) cellAt(cx, cy int) int {
	if len(t.slots) == 0 {
		return -1
	}
	mask := uint64(len(t.slots) - 1)
	for h := gridHash(cx, cy) & mask; ; h = (h + 1) & mask {
		t.budget.snapshotOnly().step(1)
		s := t.slots[h]
		if s == 0 {
			return -1
		}
		if c := &t.cells[s-1]; c.cx == cx && c.cy == cy {
			return int(s - 1)
		}
	}
}

// cellFor returns the index of the grid cell (cx, cy), creating it empty.
func (t *vertexTable) cellFor(cx, cy int) int {
	if ci := t.cellAt(cx, cy); ci >= 0 {
		return ci
	}
	if 2*(len(t.cells)+1) > len(t.slots) {
		if t.budget.snapshotOnly() != nil {
			t.budget.reserve(uint64(max(64, 2*len(t.slots))))
			t.budget.reserveRecords(uint64(max(64, 2*len(t.slots))))
			t.budget.reserveBytes(uint64(max(64, 2*len(t.slots))) * 4)
		}
		t.slots = make([]int32, max(64, 2*len(t.slots)))
		mask := uint64(len(t.slots) - 1)
		for i := range t.cells {
			t.budget.snapshotOnly().step(1)
			h := gridHash(t.cells[i].cx, t.cells[i].cy) & mask
			for t.slots[h] != 0 {
				t.budget.snapshotOnly().step(1)
				h = (h + 1) & mask
			}
			t.slots[h] = int32(i + 1)
		}
	}
	t.cells = chargedAppend(t.budget.snapshotOnly(), t.cells, gridCell{cx: cx, cy: cy, head: -1, tail: -1})
	mask := uint64(len(t.slots) - 1)
	h := gridHash(cx, cy) & mask
	for t.slots[h] != 0 {
		t.budget.snapshotOnly().step(1)
		h = (h + 1) & mask
	}
	t.slots[h] = int32(len(t.cells))
	return len(t.cells) - 1
}

// canon returns the id of the vertex at (x,y), merging with an existing vertex
// within the merge tolerance (checking the 3×3 neighborhood of grid cells).
//
// A new vertex keeps the coordinates of the point that created it, and every later
// point within the merge tolerance of those coordinates welds onto it — so the FIRST
// point of a near-coincident cluster to arrive is the cluster's representative, and
// the answer for every other member depends on which one that was. That invariant is
// what boundVertexAt and eventExplains rest on (each welded point lies within merge of
// its representative), and it is also why the CALLER owes canon an insertion order
// that is a property of the geometry AND TOTAL: splitFragments sorts every boundary
// point by canonPointCompare — lexicographically by value, then by raw bits — and
// canonicalizes in that order, so no pair of distinct points is left for the unstable
// sort to order at its own discretion. For a given boundary-point multiset the table
// that comes out is therefore the same however the curves were authored. The multiset
// itself is not order-independent — the cut set upstream still moves — so this does not
// make the arrangement as a whole order-independent.
func (t *vertexTable) canon(x, y float64) int {
	cx, cy := int(math.Floor(x/t.cell)), int(math.Floor(y/t.cell))
	for dx := -1; dx <= 1; dx++ {
		t.budget.step(1)
		for dy := -1; dy <= 1; dy++ {
			t.budget.step(1)
			ci := t.cellAt(cx+dx, cy+dy)
			if ci < 0 {
				continue
			}
			for id := t.cells[ci].head; id >= 0; id = t.nextID[id] {
				t.budget.step(1)
				if math.Hypot(t.xs[id]-x, t.ys[id]-y) <= t.merge {
					return id
				}
			}
		}
	}
	id := len(t.xs)
	t.xs = chargedAppend(t.budget, t.xs, x)
	t.ys = chargedAppend(t.budget, t.ys, y)
	t.budget.step(1)
	for len(t.nextID) < id {
		t.nextID = chargedAppend(t.budget.snapshotOnly(), t.nextID, -1)
	}
	t.nextID = chargedAppend(t.budget.snapshotOnly(), t.nextID, -1)
	c := &t.cells[t.cellFor(cx, cy)]
	if c.head < 0 {
		c.head = id
	} else {
		t.nextID[c.tail] = id
	}
	c.tail = id
	return id
}

func (t *vertexTable) coord(id int) (float64, float64) { return t.xs[id], t.ys[id] }

// --- union-find -------------------------------------------------------------

type unionFind struct {
	parent []int
	budget *arrangeBudget
}

func newUnionFind(n int) unionFind {
	p := make([]int, n)
	for i := range p {
		p[i] = i
	}
	return unionFind{parent: p}
}

func newBoundedUnionFind(n int, budget *arrangeBudget) unionFind {
	p := make([]int, budget.preflight(n))
	for i := range p {
		budget.step(1)
		p[i] = i
	}
	if budget.snapshotOnly() != nil {
		budget.preflight(1)
	}
	return unionFind{parent: p, budget: budget}
}

func (u *unionFind) find(i int) int {
	for u.parent[i] != i {
		u.budget.step(1)
		u.parent[i] = u.parent[u.parent[i]]
		i = u.parent[i]
	}
	return i
}

func (u *unionFind) union(i, j int) { u.parent[u.find(i)] = u.find(j) }
