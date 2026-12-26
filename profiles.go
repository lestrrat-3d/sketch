package sketch

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/lestrrat-3d/sketch/geom"
)

// ProfileBudget receives conservative work, record, and estimated byte charges
// before the named bounded construction or arrangement work. The charges do not
// count every runtime allocation or establish a process-memory limit.
// Implementations may share the budget with other operations and MUST be safe
// for concurrent calls.
type ProfileBudget interface {
	Charge(work, records, bytes uint64) error
}

// ProfileLimiter is an optional interface of a [ProfileBudget] that states the
// total work, records and bytes one [Sketch.ProfilesContext] call may charge, in
// place of the default 2^22 work, 2^16 records and 2^26 bytes. ProfilesContext
// reads the limits once, before its first charge; zero allows nothing. Every
// charge still goes to Charge, which may refuse earlier. The limits do not
// change which regions a successful call returns.
type ProfileLimiter interface {
	ProfileLimits() (work, records, bytes uint64)
}

// ProfileBatcher is an optional interface of a [ProfileBudget] that lets
// [Sketch.ProfilesContext] combine work charges, so that it calls Charge less often.
// BatchProfileCharges should return true only for a budget that enforces plain
// totals: Charge adds up what it is given and refuses once a total would pass its
// limit, whatever the size or order of the charges. ProfilesContext reads it once.
//
// Without it, no work charge of the arrangement covers more than 256 units, and
// entries that are scanned one at a time are charged one at a time. With it, a charge
// may cover any amount of work, and the totals of a successful call stay the same.
// When more than one limit is too low, it may change which of them is reported.
// See [geom.WithBatchedCharges].
type ProfileBatcher interface {
	BatchProfileCharges() bool
}

type profileLimits struct{ work, records, bytes uint64 }

// ErrProfileBudgetExceeded reports that profile arrangement exceeded its
// finite work, record, or memory allowance.
var ErrProfileBudgetExceeded = errors.New("sketch: profile arrangement budget exceeded")

const (
	maxBoundedSketchWork    = 1 << 22
	maxBoundedSketchRecords = 1 << 16
	maxBoundedSketchBytes   = 1 << 26
)

type junctionPublication struct{ count int }

// Profile is a closed planar region detected in a sketch. Its outer boundary is
// an ordered loop of edges; each edge is a whole sketch entity or a fragment of
// one (a curve split where it crosses another). A region may enclose holes. A
// single closed primitive (circle or ellipse) is a region on its own.
//
// Profiles are what downstream operations (eventually extrude/revolve) consume,
// so an [Entity]'s shape, closure, area and validity are observable here.
type Profile struct {
	// Entities is the de-duplicated set of distinct sketch entities on the
	// OUTER boundary, in first-seen walk order. For a boundary with no bare
	// crossings this is the historical contract unchanged (a rectangle is four
	// lines, a circle is one circle); a curve split at a crossing appears once.
	Entities []Entity
	// Outer is the ordered outer-boundary edge loop, counter-clockwise. Each
	// edge is a whole entity or a fragment of one.
	Outer []BoundaryEdge
	// Holes are inner boundary loops (each clockwise), nil when the region is
	// simply connected. A hole is a void in this region — a separate region may
	// also occupy it.
	Holes [][]BoundaryEdge
	// Area is the net region area (outer minus holes) in base units (mm²),
	// >= 0 for a clean region, 0 for a degenerate one.
	Area float64
	// Valid is false when the region cannot be trusted as an extrudable profile:
	// a self-intersecting boundary, or an unresolvable (degenerate) arrangement
	// condition that REACHES this region — one involving a curve its own boundary
	// is built from, or one no curve could be blamed for at all.
	//
	// An ATTRIBUTABLE condition, on curves this region's boundary does not use,
	// leaves this region valid, so a sketch can hold both valid and invalid
	// profiles. An unattributable one has no such reach limit and invalidates every
	// region detected. Whether the sketch as a whole is verifiable is a different
	// question, answered by [VerificationReport.ProfilesValid], which also covers a
	// condition that produced no region to report.
	Valid bool
	// SelfIntersecting marks the specific invalidity that the boundary the
	// region derives from crosses or touches itself.
	SelfIntersecting bool

	// sketch is the sketch this profile was built from, and revision that
	// sketch's [Sketch.Revision] at build time. Together they let a consumer ask
	// whether the profile still describes its sketch — see [Profile.IsStale].
	sketch               *Sketch
	revision             uint64
	containment          map[*Loop]Containment
	unionRegionIndices   []int
	junctionPublication  *junctionPublication
	junctionProfileIndex int
	// scene is what an uncharged build read the regions from, and built the private
	// copy of this region that [Profile.AsBuilt] answers from.
	scene *regionScene
	built *Profile
	// kept is the region in the kept arrangement, until keepBuilt has read it.
	kept *geom.Region
}

// UnionRegionIndices returns the positions in Sketch.Profiles used to build
// this composite profile. It returns nil for an ordinary atomic profile.
func (p *Profile) UnionRegionIndices() []int {
	return append([]int(nil), p.unionRegionIndices...)
}

// Sketch returns the sketch this profile was built from.
//
// A [Profile] is a snapshot, freshly allocated by every [Sketch.Profiles] call,
// so pointer identity can never establish provenance; this can.
func (p *Profile) Sketch() *Sketch { return p.sketch }

// Revision is the value of [Sketch.Revision] at the moment this profile was
// built. Compare it against the sketch's current revision to detect staleness —
// or just call [Profile.IsStale].
func (p *Profile) Revision() uint64 { return p.revision }

// IsStale reports whether the sketch has changed since this profile was built,
// so the profile no longer describes it.
//
// A profile is a snapshot of geometry at one instant. Solving the sketch, editing
// a driving parameter, or adding/removing geometry moves that geometry — but the
// profile still holds the OLD boundary, and its entities still belong to the
// sketch, so nothing about the handle looks wrong:
//
//	prof := s.Profiles()[0]
//	s.Params().SetValue("height", units.Millimeters(60))
//	s.Solve(ctx)          // geometry moves; prof now describes the old shape
//	prof.IsStale()        // true — rebuild with s.Profiles() before using it
//
// A consumer that turns a profile into a solid (extrude, revolve) or records it
// must check this first: extruding a stale profile silently builds the wrong
// part, with no error anywhere to catch it.
func (p *Profile) IsStale() bool {
	if p.sketch == nil {
		return false // a zero-value Profile was never built from a sketch
	}
	return p.sketch.Revision() != p.revision
}

// BoundaryEdge is one directed edge of a region boundary: a whole sketch entity,
// or a fragment of one produced by splitting at a bare crossing.
type BoundaryEdge struct {
	sketch                 *Sketch
	revision               uint64
	sourceIndex            int
	sourceEntity           Entity
	junctionWalk           *junctionWalk
	junctionIndex          int
	crossStart, crossEnd   *geom.LineLineCrossing
	circleStart, circleEnd *geom.LineCircleCrossing
	arcStart, arcEnd       *geom.LineArcCrossing
	snapshot               *boundaryEdgeSnapshot
	// Entity is the source sketch entity this edge lies on (*Line/*Arc/*Circle/
	// *Ellipse).
	//
	// Where two entities on the same carrier share one span and [Sketch.Profiles]
	// resolves them, that span names ONE of them: the earlier of two arcs or two lines
	// in [Sketch.Entities], or the arc of an arc and a circle. Input order decides which,
	// and everything the report says about that span follows from the naming — so read
	// the span's entity off this field rather than looking for an entity you expect.
	// Treat the whole report for such a scene as order-dependent, not just this field.
	// A same-carrier overlap [Sketch.Profiles] refuses instead leaves the regions it
	// reaches reported invalid and neither entity loses a span to the other, though the
	// returned boundary need not name either of them; [Sketch.Profiles] lists the cases.
	Entity Entity
	// Partial is true when this edge covers only a sub-range of Entity; false when
	// it spans the whole entity.
	//
	// It is decided by each bound's provenance — the edge is whole exactly when BOTH
	// of its bounds are the entity's own domain ends (an open curve's endpoint, or a
	// closed curve's seam) rather than a crossing — and never by asking whether
	// [TStart, TEnd] comes numerically close to [0,1], which cannot distinguish a
	// bound that IS the entity's end from a crossing that landed 1e-10 from it. So an
	// entity whose only crossing bounds nothing (the partner dangles and is pruned) is
	// covered whole and reads Partial = false, while an entity grazed by a crossing a
	// hair from its seam reads Partial = true — it is a fragment, however little of it
	// is missing. See [geom.BoundaryEdge.Whole].
	Partial bool
	// Reversed is true when the boundary walks Entity against its natural
	// Start→End (or counter-clockwise, for a closed entity) direction.
	Reversed bool
	// Polyline is the densified sample of this edge in walk order — the first
	// point its start, the last its end. A whole line is two points; an arc or
	// fragment is more.
	Polyline [][2]float64
	// TStart and TEnd are this edge's parameter range on Entity, in the entity's
	// NATURAL parameter direction — so TStart < TEnd always, and Reversed (not
	// their order) says the walk runs backwards. A whole edge spans the entity's
	// full domain; the range never wraps. Partial alone cannot tell you WHICH
	// sub-range an edge covers — this is what can.
	//
	// The parameter is normalized t in [0,1], not the entity's own angle/knot
	// parameter; see [geom.BoundaryEdge] for the per-type mapping (an *Arc's t
	// is the fraction of its sweep, a *Circle's is the angle from +x over 2π, a
	// *NURBS's maps linearly onto its knot domain, and so on).
	TStart, TEnd float64
	// TExact reports whether TStart/TEnd are the TRUE parameters on Entity rather
	// than sampling-accurate approximations. Its precise, checkable meaning is:
	// evaluating Entity at the reported parameter reproduces this edge's Polyline
	// endpoint to machine precision, at BOTH bounds.
	//
	// "To machine precision" is measured against the entity's own size, so the verdict
	// is a property of that entity and the contacts on it. Drawing unrelated geometry
	// elsewhere in the sketch cannot turn a bound this reports as inexact into an exact
	// one — though it can still withhold exactness, by the whole-sketch gate below.
	//
	// FIRST, a WHOLE-SKETCH gate: exact bounds are published when every entity is
	// a *Line, *Circle or *Arc, or when the bounded fit-spline/circle certificate
	// covers the sketch. Other free-form scenes make every BoundaryEdge report
	// TExact = false, including analytic edges beside the free-form source.
	//
	// The reason is that a free-form entity reaches the profile pass only as chords, and
	// it bows away from them: it can cross another entity entirely between two samples.
	// That crossing is then missing from the map, the regions it separates are fused, and
	// the sketch's line/circle/arc pairs — cut in closed form — would publish the fused
	// profile set with every bound exact. The profile pass does prove a per-entity-kind
	// upper bound on that departure and reports [Profile.Valid] = false where a hidden
	// crossing cannot be ruled out, but a flag is a warning, not a certificate: where that
	// guard stays silent it has certified nothing about the profile set. So exactness is
	// gated on the entity kinds or a proof for a whole bounded gear arrangement.
	// That proof covers pairs of *FitSpline flanks, one tip *Arc per pair and one
	// root *Circle. Each flank increases in radius and crosses the root circle
	// once. Different teeth have no contacts outside that circle. Portions of
	// flanks below the root circle remain inexact because neighbouring teeth may
	// meet there. Other scenes retain the kind gate.
	//
	// Within an all line/circle/arc sketch, a CUT bound is exact only when the
	// closed-form kernel placed it, which it does for any pair of those three.
	//
	// A crossing between two CURVED entities (*Circle/*Arc against *Circle/*Arc) is a
	// further case: both sides are sampled as chords there, so it is exact only when
	// the arrangement can certify that placing the exact crossing points leaves the
	// sampled topology unchanged. Whatever fails that check falls back to the sampled
	// path and reports TExact = false: a sampling too coarse to resolve the crossing; a
	// contact at an arc's own endpoint, which no density certifies; and a contact that
	// falls inside the sampling's parameter window of a sample vertex without sitting at
	// it, whose bound would then be that vertex's plain sample fraction. A contact that
	// DOES sit at a sample vertex, to within round-off, stays exact — the vertex is the
	// crossing point.
	//
	// Below the density at which the sampled path resolves such a crossing ITSELF, the
	// crossing is missing from the map and the regions it separates are fused. Exactness
	// is then withdrawn from every edge of the affected connected component, the edges of
	// certified pairs included, so an all-exact profile set is also saying no crossing is
	// missing from it. The crossing a free-form entity can hide is covered by the
	// whole-sketch gate above instead. The region set itself is what the sampled path
	// produced, as it was before any crossing could be certified.
	//
	// A WHOLE edge (Partial = false) is bounded by Entity's own domain ends, which are
	// the entity's exact t=0/t=1 evaluation — so in an all line/circle/arc sketch a whole
	// edge reports TExact = true and its [0,1] reconstructs the curve exactly. A whole
	// edge in any other free-form sketch reports TExact = false, by the gate above;
	// a whole *EllipticalArc edge would anyway, since it pins its ends to
	// sketch Start/End points that lie on the parametric ellipse only within solver
	// tolerance (eval(0)/eval(1) miss the emitted Polyline ends by that tolerance).
	//
	// A consumer that needs an exact trim can often avoid needing one: a whole edge has
	// no trim to certify at all, whatever TExact says. Authoring the contact as a SHARED
	// *Point rather than letting the curves cross leaves both edges whole — the supported
	// general way to place a free-form curve against another entity when a
	// downstream consumer requires exactness. See Example_sketch_freeformSharedPoint
	// in examples/.
	//
	// The topology is still correct when this is false; only the parameter (and the
	// Polyline, equally) converges with sampling — or was pinned — rather than being
	// exact. A consumer that records the profile structurally or emits CAD code from it
	// must check this and reject, not round-trip an approximate range as if it were the
	// real one.
	TExact bool
}

// Profiles detects the closed planar regions formed by the sketch's
// non-construction geometry. Lines, arcs, circles and ellipses are arranged
// together and split at their bare crossings (curves that intersect without
// sharing a point), so overlapping shapes subdivide into regions and a shape
// inside another becomes a hole. Open chains and dangling spurs contribute
// nothing. Reference geometry participates like ordinary geometry; construction
// geometry is excluded. Splines participate too — sampled to a polyline like
// arcs/ellipses, with a sampled fragment area and self-crossing detection.
//
// Each region reports its outer boundary, holes, net area, and whether it is a
// valid (non-self-intersecting, non-degenerate) extrudable profile. A region
// touched by an unresolvable (degenerate) condition — coincident edges or an
// ill-conditioned near-tangent crossing on one of its own boundary curves — is
// reported invalid, while regions built from unrelated geometry stay valid.
//
// Two entities on the SAME carrier (same centre and radius — an arc lying on a
// circle, or on another arc) that share exactly ONE span of it report that span
// under ONE entity. The other emits no edge over the span, and the rest of it is
// arranged as usual. The named entity is the earlier of two arcs in
// [Sketch.Entities], or the arc of an arc and a circle, since circles are arranged
// after every open entity. Two LINES on one carrier line that overlap in a span of
// positive length — the shared wall of two outlines drawn edge to edge — are
// resolved the same way, naming the earlier line in [Sketch.Entities], when each
// line lies on a closed loop of entities joined end to end at shared points and the
// two are not edges of one simple loop. A line dangling from such a loop, an open run
// that doubles back over itself, and a single loop that doubles back over its own
// edge stay unresolved. Every other same-carrier overlap is one of the unresolvable
// conditions above, so the regions it reaches are reported invalid and neither entity
// loses a span to the other, though the returned boundary need not name either of
// them: two entities sharing more than one span of the carrier, two that each sweep
// the full turn, carriers equal only to within the near-tangency band (for lines, the
// vertex-merge band), and a span the arrangement cannot cut cleanly at both ends.
//
// Input order decides which of the two is named, and everything this report says
// about that span follows from the naming. Among the outputs that move are the entity
// itself, [BoundaryEdge.TStart]/[BoundaryEdge.TEnd], [BoundaryEdge.Partial],
// [BoundaryEdge.Polyline], how the boundary is cut into edges, which entities appear
// on the boundary at all, and the number and area of the regions detected; that is a
// set of examples, not an inventory.
// Treat the whole report for such a scene as order-dependent, and read the
// span's entity off [BoundaryEdge.Entity] rather than looking for an entity you
// expect.
//
// That validity scoping needs a curve to blame. A condition no curve can be
// attributed to — an unusable input dropped before it reached the arrangement, such
// as a zero-radius circle — invalidates EVERY region detected, since what it would
// have subdivided is unknown.
//
// Every call returns new profiles that share no memory with an earlier result, so a
// caller may change what it receives. The sketch keeps the last arrangement it built
// until the next garbage collection, and a call on unchanged geometry reads its
// regions from that instead of arranging the curves again; the result is the same
// either way. Calls may run at the same time as each other, but not while the sketch
// is being changed.
func (s *Sketch) Profiles() []*Profile {
	profiles := s.buildProfiles().profiles
	for _, p := range profiles {
		p.keepBuilt()
	}
	return profiles
}

// ProfilesContext builds profiles with cancellation and shared accounting.
// The sketch, context, and budget MUST NOT be nil. A refusal or cancellation
// returns no profiles.
//
// A successful call returns the regions [Sketch.Profiles] returns, in the same
// order and with the same parameters. The default limits suit small scenes; a
// budget that implements [ProfileLimiter] states its own, and its refusals by
// those limits match [ErrProfileBudgetExceeded]. A budget that implements
// [ProfileBatcher] may ask for fewer, larger charges.
func (s *Sketch) ProfilesContext(ctx context.Context, budget ProfileBudget) ([]*Profile, error) {
	if s == nil || ctx == nil || budget == nil {
		return nil, ErrProfileBudgetExceeded
	}
	limits := profileLimits{maxBoundedSketchWork, maxBoundedSketchRecords, maxBoundedSketchBytes}
	var custom *profileLimits
	if l, ok := budget.(ProfileLimiter); ok {
		limits.work, limits.records, limits.bytes = l.ProfileLimits()
		custom = &limits
	}
	batched := false
	if b, ok := budget.(ProfileBatcher); ok {
		batched = b.BatchProfileCharges()
	}
	usedWork, usedRecords, usedBytes := uint64(0), uint64(0), uint64(0)
	charge := func(work, records, bytes uint64) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if work > limits.work-usedWork || records > limits.records-usedRecords ||
			bytes > limits.bytes-usedBytes {
			return ErrProfileBudgetExceeded
		}
		if err := budget.Charge(work, records, bytes); err != nil {
			return err
		}
		usedWork += work
		usedRecords += records
		usedBytes += bytes
		return nil
	}
	inputRecords := uint64(len(s.ents) + len(s.points) + 1)
	inputBytes := inputRecords * 256
	for _, ent := range s.ents {
		if err := charge(1, 0, 0); err != nil {
			return nil, err
		}
		var extra uint64
		switch curve := ent.(type) {
		case *Spline:
			extra = uint64(len(curve.Control))
		case *FitSpline:
			extra = uint64(len(curve.Fit))
		case *NURBS:
			extra = uint64(len(curve.Control) + len(curve.knots) + len(curve.weights))
		case *ClosedSpline:
			extra = uint64(len(curve.Control))
		case *Arc, *Circle, *Conic, *Ellipse, *EllipticalArc, *Line:
			// These entities reference fixed-size geometry and own no input slices.
		}
		inputRecords += extra
		inputBytes += extra * 64
	}
	if err := charge(0, inputRecords, inputBytes); err != nil {
		return nil, err
	}
	result, err := s.buildProfilesAccountedSnapshot(ctx, charge, nil, false, custom, batched)
	if err != nil {
		if custom != nil && errors.Is(err, geom.ErrArrangementLimit) {
			return nil, fmt.Errorf("%w: %w", ErrProfileBudgetExceeded, err)
		}
		return nil, err
	}
	return result.profiles, nil
}

// ProfilesLinesBounded builds profiles for a scene of at most 64 live lines.
// charge authorizes work before it starts and may return a caller-owned budget
// error. Cancellation and a refused charge return no profiles. Unsupported
// input returns geom.ErrUnsupportedLineScene. The sketch is not safe to mutate
// concurrently with this call.
func (s *Sketch) ProfilesLinesBounded(ctx context.Context, charge func(uint64) error) ([]*Profile, error) {
	if s == nil || ctx == nil || charge == nil {
		return nil, geom.ErrUnsupportedLineScene
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(s.ents) > 64 || len(s.points) > 128 || len(s.vars) > 258 ||
		len(s.fixed) != len(s.vars) || len(s.cons) != 0 || len(s.refSeals) != 0 ||
		s.origin == nil {
		return nil, geom.ErrUnsupportedLineScene
	}
	checkPoint := func(p *Point) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := charge(1); err != nil {
			return err
		}
		if !s.owns(p) || p.xi < 0 || p.yi < 0 || p.xi >= len(s.vars) || p.yi >= len(s.vars) ||
			math.IsNaN(p.x()) || math.IsInf(p.x(), 0) || math.IsNaN(p.y()) || math.IsInf(p.y(), 0) {
			return geom.ErrUnsupportedLineScene
		}
		return nil
	}
	if err := checkPoint(s.origin); err != nil {
		return nil, err
	}
	for _, p := range s.points {
		if err := checkPoint(p); err != nil {
			return nil, err
		}
	}
	for _, ent := range s.ents {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := charge(1); err != nil {
			return nil, err
		}
		line, ok := ent.(*Line)
		if !ok || line == nil || !s.ownsEntity(line) || line.IsConstruction() || line.source != "" ||
			!s.owns(line.Start) || !s.owns(line.End) {
			return nil, geom.ErrUnsupportedLineScene
		}
	}
	result, err := s.buildProfilesWith(ctx, charge)
	if err != nil {
		return nil, err
	}
	return result.profiles, nil
}

// sketchArrangement is what one arrangement pass publishes: the two edge
// publications — the closed regions and the open chains, read off the same edge
// set and never both reporting one edge — plus the arrangement-level degeneracy
// signal (collinear-overlap / near-tangent conditions that make the region set
// unverifiable even when, or especially when, no region is produced) and the
// representative points of those conditions.
type sketchArrangement struct {
	profiles     []*Profile
	chains       []*Chain
	degenerate   bool
	degeneracies [][2]float64
}

// buildProfiles runs the arrangement once and publishes everything read off it.
// Verify consumes the degeneracy signal; Profiles exposes only the regions and
// Chains only the chains.
func (s *Sketch) buildProfiles() sketchArrangement {
	result, _ := s.buildProfilesWith(context.Background(), nil)
	return result
}

func (s *Sketch) buildProfilesWith(ctx context.Context, charge func(uint64) error) (sketchArrangement, error) {
	if charge == nil {
		return s.buildProfilesAccounted(ctx, nil)
	}
	return s.buildProfilesAccounted(ctx, func(work, _, _ uint64) error { return charge(work) })
}

func (s *Sketch) buildProfilesAccounted(ctx context.Context,
	charge func(work, records, bytes uint64) error) (sketchArrangement, error) {
	return s.buildProfilesAccountedSnapshot(ctx, charge, nil, false, nil, false)
}

// regionInput converts the sketch's non-construction entities to the input of [geom.Regions]. The k-th curve comes from
// openEnts[k] and the k-th closed curve from closedEnts[k].
func (s *Sketch) regionInput(take func(uint64) error) (curves []geom.Curve, closed []geom.ClosedCurve,
	openEnts, closedEnts []Entity, err error) {
	// Share one geom.Point per sketch point so entities meeting at a shared
	// point connect in the arrangement (the natural state of shared-point
	// geometry); coincident-but-unshared points stay distinct.
	gpt := map[*Point]*geom.Point{}
	pt := func(p *Point) *geom.Point {
		if g, ok := gpt[p]; ok {
			return g
		}
		g := p.Geometry()
		gpt[p] = g
		return g
	}

	for _, e := range s.ents {
		if err := take(3); err != nil {
			return nil, nil, nil, nil, err
		}
		if e.IsConstruction() {
			continue
		}
		switch t := e.(type) {
		case *Line:
			curves = append(curves, geom.NewLine(pt(t.Start), pt(t.End)))
			openEnts = append(openEnts, t)
		case *Arc:
			curves = append(curves, geom.NewArc(pt(t.Center), pt(t.Start), pt(t.End)))
			openEnts = append(openEnts, t)
		case *EllipticalArc:
			curves = append(curves, geom.NewEllipticalArc(pt(t.Center), pt(t.Start), pt(t.End), t.rx(), t.ry(), t.rot()))
			openEnts = append(openEnts, t)
		case *Conic:
			// A conic is an open curve (like an arc), built over the shared
			// geom.Point map so its endpoints join adjacent geometry by identity.
			curves = append(curves, geom.NewConic(pt(t.Start), pt(t.Apex), pt(t.End), t.rho()))
			openEnts = append(openEnts, t)
		case *Spline:
			// Build over the shared geom.Point map so the spline's first/last
			// control points (the curve's endpoints) join adjacent lines/arcs by
			// pointer identity, exactly like a line's endpoints.
			ctrl := make([]*geom.Point, len(t.Control))
			for i, cp := range t.Control {
				if cp != nil { // CreateSpline rejects nil; stay panic-safe regardless
					ctrl[i] = pt(cp)
				}
			}
			curves = append(curves, &geom.Spline{Control: ctrl})
			openEnts = append(openEnts, t)
		case *FitSpline:
			// An interpolating spline passes through its fit points (its endpoints
			// are the first/last fit point), so it is an open Curve; build over the
			// shared geom.Point map so those join adjacent geometry by identity.
			fit := make([]*geom.Point, len(t.Fit))
			for i, fp := range t.Fit {
				if fp != nil {
					fit[i] = pt(fp)
				}
			}
			curves = append(curves, &geom.FitSpline{Fit: fit})
			openEnts = append(openEnts, t)
		case *NURBS:
			// An open curve like the spline; build over the shared geom.Point map so
			// its first/last control points (the endpoints) join adjacent geometry by
			// identity. Degree/knots/weights are the entity's stored structural data.
			ctrl := make([]*geom.Point, len(t.Control))
			for i, cp := range t.Control {
				if cp != nil { // CreateNURBS rejects nil; stay panic-safe regardless
					ctrl[i] = pt(cp)
				}
			}
			curves = append(curves, &geom.NURBS{
				Degree:  t.degree,
				Control: ctrl,
				Knots:   append([]float64(nil), t.knots...),
				Weights: append([]float64(nil), t.weights...),
			})
			openEnts = append(openEnts, t)
		case *Circle:
			closed = append(closed, t.Geometry())
			closedEnts = append(closedEnts, t)
		case *Ellipse:
			closed = append(closed, t.Geometry())
			closedEnts = append(closedEnts, t)
		case *ClosedSpline:
			// A closed spline bounds a region on its own, so it is a ClosedCurve.
			// Build over the shared geom.Point map for consistency (its control
			// points may be shared with other geometry).
			ctrl := make([]*geom.Point, len(t.Control))
			for i, cp := range t.Control {
				if cp != nil {
					ctrl[i] = pt(cp)
				}
			}
			closed = append(closed, &geom.ClosedSpline{Control: ctrl})
			closedEnts = append(closedEnts, t)
		}
	}
	return curves, closed, openEnts, closedEnts, nil
}

func (s *Sketch) buildProfilesAccountedSnapshot(ctx context.Context,
	charge, captureCharge func(work, records, bytes uint64) error, snapshot bool,
	limits *profileLimits, batched bool) (sketchArrangement, error) {
	var used uint64
	takeLimit := uint64(1 << 16)
	if limits != nil {
		takeLimit = limits.work
	}
	take := func(n uint64) error {
		if charge == nil {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if n > takeLimit-used {
			return geom.ErrUnsupportedLineScene
		}
		for n > 0 {
			part := min(n, 256)
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := charge(part, 0, 0); err != nil {
				return err
			}
			used += part
			n -= part
		}
		return nil
	}
	curves, closed, openEnts, closedEnts, err := s.regionInput(take)
	if err != nil {
		return sketchArrangement{}, err
	}

	entityFor := func(srcIndex int) Entity {
		if srcIndex < len(openEnts) {
			return openEnts[srcIndex]
		}
		return closedEnts[srcIndex-len(openEnts)]
	}

	var arr *geom.Arrangement
	var kept *keptArrangement
	var scene *regionScene
	if charge == nil {
		arr, kept = s.arrange(curves, closed, len(s.loops) > 0)
		if kept != nil {
			scene = s.kept.sceneOf(kept.input, openEnts, closedEnts, s.loops)
		}
	} else {
		var opts []geom.Option
		if len(s.loops) > 0 {
			opts = append(opts, geom.WithFaceGraph())
		}
		if limits != nil {
			opts = append(opts, geom.WithBoundedLimits(limits.work, limits.records, limits.bytes))
		}
		if batched {
			opts = append(opts, geom.WithBatchedCharges())
		}
		var err error
		if snapshot {
			first := true
			arr, err = geom.RegionsBoundedSnapshot(ctx, curves, closed, func(work, records, bytes uint64) error {
				if first {
					first = false
					return captureCharge(work, records, bytes)
				}
				return charge(work, records, bytes)
			})
		} else {
			arr, err = geom.RegionsBounded(ctx, curves, closed, charge, opts...)
		}
		if err != nil {
			return sketchArrangement{}, err
		}
	}
	// Stamp every profile with the state it was built from, so a later mutation
	// makes it detectably stale (Profile.IsStale) instead of silently wrong.
	var rev uint64
	if charge == nil {
		rev = s.Revision()
	} else {
		var err error
		rev, err = s.revisionWithCharge(take)
		if err != nil {
			return sketchArrangement{}, err
		}
	}
	if err := take(uint64(len(arr.Regions))); err != nil {
		return sketchArrangement{}, err
	}
	if snapshot {
		records := uint64(len(arr.Regions) + 1)
		if err := charge(records, records, records*256); err != nil {
			return sketchArrangement{}, err
		}
	}
	profiles := make([]*Profile, 0, len(arr.Regions))
	publication := &junctionPublication{count: len(arr.Regions)}
	for _, r := range arr.Regions {
		if err := take(1); err != nil {
			return sketchArrangement{}, err
		}
		if charge != nil {
			records := uint64(1)
			if snapshot {
				records++
			}
			if err := charge(0, records, records*256); err != nil {
				return sketchArrangement{}, err
			}
		}
		p := &Profile{
			Area:                 r.Area,
			SelfIntersecting:     r.SelfIntersecting,
			sketch:               s,
			revision:             rev,
			junctionPublication:  publication,
			junctionProfileIndex: len(profiles),
			scene:                scene,
		}
		if kept != nil {
			p.kept = kept.arrangement.Regions[len(profiles)]
		}
		var seen map[Entity]struct{}
		if snapshot {
			// Reserve both outer slices, the entity set, hole headers and the
			// outer junction walk before allocating their backing storage.
			records := uint64(3*len(r.Outer) + len(r.Holes) + 1)
			if err := charge(records, records, records*256); err != nil {
				return sketchArrangement{}, err
			}
			if len(r.Outer) != 0 {
				p.Outer = make([]BoundaryEdge, 0, len(r.Outer))
				p.Entities = make([]Entity, 0, len(r.Outer))
			}
			if len(r.Holes) != 0 {
				p.Holes = make([][]BoundaryEdge, 0, len(r.Holes))
			}
			seen = make(map[Entity]struct{}, len(r.Outer))
		}
		if charge == nil && len(r.Outer) > 0 {
			p.Outer = make([]BoundaryEdge, 0, len(r.Outer))
		}
		if seen == nil {
			seen = map[Entity]struct{}{}
		}
		for _, ge := range r.Outer {
			if err := take(1 + uint64(len(ge.Polyline))); err != nil {
				return sketchArrangement{}, err
			}
			if charge != nil {
				records, bytes := 1+uint64(len(ge.Polyline)), 128+uint64(len(ge.Polyline))*16
				if snapshot {
					bytes = 256 + uint64(len(ge.Polyline))*16
				}
				if err := charge(0, records, bytes); err != nil {
					return sketchArrangement{}, err
				}
			}
			be := mapBoundaryEdge(ge, entityFor, s, rev)
			p.Outer = append(p.Outer, be)
			if _, ok := seen[be.Entity]; !ok {
				seen[be.Entity] = struct{}{}
				p.Entities = append(p.Entities, be.Entity)
			}
		}
		if err := take(uint64(len(p.Outer))); err != nil {
			return sketchArrangement{}, err
		}
		stampJunctionWalk(p.Outer, true)
		if len(p.Outer) != 0 {
			p.Outer[0].junctionWalk.owner = p
			p.Outer[0].junctionWalk.loop = -1
		}
		for _, hole := range r.Holes {
			if err := take(1); err != nil {
				return sketchArrangement{}, err
			}
			var he []BoundaryEdge
			if snapshot {
				records := uint64(len(hole) + 1)
				if err := charge(records, records, records*256); err != nil {
					return sketchArrangement{}, err
				}
				if len(hole) != 0 {
					he = make([]BoundaryEdge, 0, len(hole))
				}
			}
			for _, ge := range hole {
				if err := take(1 + uint64(len(ge.Polyline))); err != nil {
					return sketchArrangement{}, err
				}
				if charge != nil {
					records, bytes := 1+uint64(len(ge.Polyline)), 128+uint64(len(ge.Polyline))*16
					if snapshot {
						bytes = 256 + uint64(len(ge.Polyline))*16
					}
					if err := charge(0, records, bytes); err != nil {
						return sketchArrangement{}, err
					}
				}
				he = append(he, mapBoundaryEdge(ge, entityFor, s, rev))
			}
			if err := take(uint64(len(he))); err != nil {
				return sketchArrangement{}, err
			}
			stampJunctionWalk(he, true)
			if len(he) != 0 {
				he[0].junctionWalk.owner = p
				he[0].junctionWalk.loop = len(p.Holes)
			}
			p.Holes = append(p.Holes, he)
		}
		// Degeneracy is per REGION, not arrangement-wide: a region is invalid when an
		// unresolvable condition reaches its own boundary curves (or could not be
		// attributed to any curve at all), so trouble in one corner of a sketch no
		// longer invalidates an unrelated region elsewhere. Verify still reports the
		// arrangement-wide signal through ProfilesValid.
		//
		// No area floor is applied here: geom's own arrangement (extract, in
		// geom/arrange.go) screens each face cycle and each hole cycle against a
		// SCALE-RELATIVE floor (scale²·1e-12) before a region is built from them, so
		// a second, absolute floor on top of it would make Valid depend on the
		// physical size of the drawing rather than its shape. That screen is per
		// CYCLE: a region's net area (outer minus holes) is not re-screened after
		// hole subtraction, so a published region with two or more holes can carry
		// a net Area below the floor and still read Valid.
		p.Valid = !r.SelfIntersecting && !r.Degenerate
		profiles = append(profiles, p)
	}
	if len(s.loops) > 0 {
		srcOf := make(map[Entity]int, len(openEnts)+len(closedEnts))
		for i, e := range openEnts {
			srcOf[e] = i
		}
		for i, e := range closedEnts {
			srcOf[e] = len(openEnts) + i
		}
		// Only stated limits are charged, so that a budget without them sees the
		// same charges with and without loops.
		var gate func(work, records, bytes uint64) error
		switch {
		case limits != nil:
			gate = charge
		case charge != nil:
			gate = func(uint64, uint64, uint64) error { return ctx.Err() }
		}
		if err := s.containmentFor(arr, profiles, srcOf, gate); err != nil {
			return sketchArrangement{}, err
		}
	}
	if charge != nil {
		if err := ctx.Err(); err != nil {
			return sketchArrangement{}, err
		}
		return sketchArrangement{
			profiles:     profiles,
			degenerate:   arr.Degenerate,
			degeneracies: arr.Degeneracies,
		}, nil
	}

	// The open chains are the same arrangement's other publication: every edge no
	// region boundary used. They are stamped with the same sketch and revision, so
	// Chain.IsStale answers exactly as Profile.IsStale does.
	if err := take(uint64(len(arr.Chains))); err != nil {
		return sketchArrangement{}, err
	}
	chains := make([]*Chain, 0, len(arr.Chains))
	for _, gc := range arr.Chains {
		if err := take(1); err != nil {
			return sketchArrangement{}, err
		}
		c := &Chain{
			Length:           gc.Length,
			SelfIntersecting: gc.SelfIntersecting,
			sketch:           s,
			revision:         rev,
		}
		seen := map[Entity]struct{}{}
		for _, ge := range gc.Edges {
			if err := take(1); err != nil {
				return sketchArrangement{}, err
			}
			be := mapBoundaryEdge(ge, entityFor, s, rev)
			c.Edges = append(c.Edges, be)
			if _, ok := seen[be.Entity]; !ok {
				seen[be.Entity] = struct{}{}
				c.Entities = append(c.Entities, be.Entity)
			}
		}
		stampJunctionWalk(c.Edges, false)
		// Scoped exactly as a profile's validity is: a condition on curves this
		// chain does not use leaves it valid, an unattributable one does not.
		c.Valid = !gc.SelfIntersecting && !gc.Degenerate && gc.Length > 0
		chains = append(chains, c)
	}
	if len(chains) == 0 {
		chains = nil
	}
	orderChains(chains)
	return sketchArrangement{
		profiles:     profiles,
		chains:       chains,
		degenerate:   arr.Degenerate,
		degeneracies: arr.Degeneracies,
	}, nil
}

func mapBoundaryEdge(ge geom.BoundaryEdge, entityFor func(int) Entity, s *Sketch, rev uint64) BoundaryEdge {
	be := BoundaryEdge{
		sketch:       s,
		revision:     rev,
		sourceIndex:  ge.SourceIndex,
		sourceEntity: entityFor(ge.SourceIndex),
		crossStart:   ge.LineLineCrossingAtStart(),
		crossEnd:     ge.LineLineCrossingAtEnd(),
		circleStart:  ge.LineCircleCrossingAtStart(),
		circleEnd:    ge.LineCircleCrossingAtEnd(),
		arcStart:     ge.LineArcCrossingAtStart(),
		arcEnd:       ge.LineArcCrossingAtEnd(),
		Entity:       entityFor(ge.SourceIndex),
		Partial:      !ge.Whole,
		Reversed:     ge.Reversed,
		Polyline:     ge.Polyline,
		TStart:       ge.TStart,
		TEnd:         ge.TEnd,
		TExact:       ge.TExact,
	}
	if be.crossStart != nil || be.crossEnd != nil ||
		be.circleStart != nil || be.circleEnd != nil ||
		be.arcStart != nil || be.arcEnd != nil {
		be.snapshot = &boundaryEdgeSnapshot{
			entity: be.Entity, partial: be.Partial, reversed: be.Reversed,
			tStart: be.TStart, tEnd: be.TEnd, tExact: be.TExact,
			polyline: append([][2]float64(nil), be.Polyline...),
		}
	}
	return be
}

type junctionWalk struct {
	length int
	closed bool
	owner  *Profile
	loop   int
}

func stampJunctionWalk(edges []BoundaryEdge, closed bool) {
	if len(edges) == 0 {
		return
	}
	walk := &junctionWalk{length: len(edges), closed: closed}
	for i := range edges {
		edges[i].junctionWalk = walk
		edges[i].junctionIndex = i
	}
}
