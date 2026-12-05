package sketch

import (
	"errors"
	"math"
	"slices"

	"github.com/lestrrat-3d/r3"
)

var (
	// ErrSnapshotScene reports a scene outside the bounded snapshot class.
	ErrSnapshotScene = errors.New("sketch: unsupported profile snapshot scene")
	// ErrSnapshotStale reports a changed source scene.
	ErrSnapshotStale = errors.New("sketch: profile snapshot source changed")
	// ErrSnapshotProfile reports a profile not published by this snapshot or altered by its caller.
	ErrSnapshotProfile = errors.New("sketch: invalid profile snapshot candidate")
)

type profileSnapshotMeter struct {
	contextErr           func() error
	budget               ProfileBudget
	work, records, bytes uint64
	callbackErr          error
}

// reserveCapture invokes the budget once so capture starts after that callback.
func (m *profileSnapshotMeter) reserveCapture(work, records, bytes uint64) error {
	if err := m.contextErr(); err != nil {
		return err
	}
	if work > 1<<25-m.work || records > 1<<18-m.records || bytes > 1<<26-m.bytes {
		return ErrProfileBudgetExceeded
	}
	if err := m.budget.Charge(work, records, bytes); err != nil {
		m.callbackErr = err
		return err
	}
	m.work += work
	m.records += records
	m.bytes += bytes
	return m.contextErr()
}

func (m *profileSnapshotMeter) charge(work, records, bytes uint64) error {
	if err := m.contextErr(); err != nil {
		return err
	}
	if work > 1<<25-m.work || records > 1<<18-m.records || bytes > 1<<26-m.bytes {
		return ErrProfileBudgetExceeded
	}
	for work > 0 || records > 0 || bytes > 0 {
		part := min(work, 256)
		if err := m.budget.Charge(part, records, bytes); err != nil {
			m.callbackErr = err
			return err
		}
		m.work += part
		m.records += records
		m.bytes += bytes
		work -= part
		records, bytes = 0, 0
		if err := m.contextErr(); err != nil {
			return err
		}
	}
	return m.contextErr()
}

type snapshotPoint struct {
	point        *Point
	xi, yi, id   int
	construction bool
	ref          refState
}

type snapshotEntity struct {
	entity       Entity
	kind         uint8
	uid          uint64
	id, radius   int
	construction bool
	ref          refState
	points       [3]*Point
	seal         [3]*Point
	sealLen      int
}

type snapshotScene struct {
	owner      *Sketch
	plane      *Plane
	frame      r3.Frame
	generation uint64
	variables  []uint64
	fixed      []bool
	points     []snapshotPoint
	entities   []snapshotEntity
}

const (
	snapshotMaxEntities  = 64
	snapshotMaxPoints    = 128
	snapshotMaxVariables = 258
	// Each capture owns a scene and four exactly sized slices.
	snapshotSceneCaptureRecords = 2 * (1 + 2*snapshotMaxVariables + snapshotMaxPoints + 1 + snapshotMaxEntities)
)

func (s *Sketch) snapshotScene(m *profileSnapshotMeter) (*snapshotScene, error) {
	// Reserve two complete scans and their storage before reading any scene
	// member. Charge source string comparisons after the first capture, then
	// compare with a second capture made without invoking the caller.
	if err := m.reserveCapture(8192, snapshotSceneCaptureRecords, 1<<20); err != nil {
		return nil, err
	}
	first, sourceBytes, err := s.captureSnapshotScene()
	if err != nil {
		return nil, err
	}
	if err := m.charge(sourceBytes, 0, 0); err != nil {
		return nil, err
	}
	second, _, err := s.captureSnapshotScene()
	if err != nil {
		return nil, err
	}
	if !first.matches(second) {
		return nil, ErrSnapshotStale
	}
	return second, nil
}

func (s *Sketch) captureSnapshotScene() (*snapshotScene, uint64, error) {
	if len(s.ents) > snapshotMaxEntities || len(s.points) > snapshotMaxPoints || len(s.vars) > snapshotMaxVariables ||
		len(s.fixed) != len(s.vars) || len(s.loops) != 0 || s.origin == nil ||
		s.snapshotGeneration == ^uint64(0) || s.pl == nil || s.world == nil || !s.world.owns(s.pl) {
		return nil, 0, ErrSnapshotScene
	}
	// Plane expressions can execute unbounded parameter evaluation. This class
	// accepts fixed datum and explicit frames only.
	if s.pl.def.kind != planeXY && s.pl.def.kind != planeXZ && s.pl.def.kind != planeYZ && s.pl.def.kind != planeFrame {
		return nil, 0, ErrSnapshotScene
	}
	var sourceBytes uint64
	for _, p := range s.points {
		if p == nil {
			return nil, 0, ErrSnapshotScene
		}
		if uint64(len(p.source)) > 1<<25-sourceBytes {
			return nil, 0, ErrProfileBudgetExceeded
		}
		sourceBytes += uint64(len(p.source))
	}
	for _, ent := range s.ents {
		if isNilEntity(ent) {
			return nil, 0, ErrSnapshotScene
		}
		if uint64(len(ent.Source())) > 1<<25-sourceBytes {
			return nil, 0, ErrProfileBudgetExceeded
		}
		sourceBytes += uint64(len(ent.Source()))
	}
	frame, err := s.pl.Frame()
	if err != nil {
		return nil, 0, err
	}
	out := &snapshotScene{owner: s, plane: s.pl, frame: frame, generation: s.snapshotGeneration,
		variables: make([]uint64, len(s.vars)), fixed: make([]bool, len(s.fixed)),
		points: make([]snapshotPoint, 0, len(s.points)+1), entities: make([]snapshotEntity, 0, len(s.ents))}
	copy(out.fixed, s.fixed)
	for i, v := range s.vars {
		out.variables[i] = math.Float64bits(v)
	}
	point := func(p *Point) error {
		if !s.owns(p) || p.xi < 0 || p.yi < 0 || p.xi >= len(s.vars) || p.yi >= len(s.vars) ||
			math.IsNaN(p.x()) || math.IsInf(p.x(), 0) || math.IsNaN(p.y()) || math.IsInf(p.y(), 0) {
			return ErrSnapshotScene
		}
		if p.reference && (!s.fixed[p.xi] || !s.fixed[p.yi] || p.stale) {
			return ErrSnapshotScene
		}
		out.points = append(out.points, snapshotPoint{point: p, xi: p.xi, yi: p.yi, id: p.id, construction: p.construction, ref: p.refState})
		return nil
	}
	if err := point(s.origin); err != nil {
		return nil, 0, err
	}
	for _, p := range s.points {
		if err := point(p); err != nil {
			return nil, 0, err
		}
	}
	sealCount := 0
	for _, ent := range s.ents {
		if isNilEntity(ent) || !s.ownsEntity(ent) {
			return nil, 0, ErrSnapshotScene
		}
		e := snapshotEntity{entity: ent, uid: s.entUIDs[ent], id: ent.entID(), construction: ent.IsConstruction(), radius: -1}
		switch v := ent.(type) {
		case *Line:
			if v.s != s {
				return nil, 0, ErrSnapshotScene
			}
			e.ref = v.refState
			e.kind = 1
			e.points = [3]*Point{v.Start, v.End}
		case *Arc:
			if v.s != s {
				return nil, 0, ErrSnapshotScene
			}
			e.ref = v.refState
			e.kind = 2
			e.points = [3]*Point{v.Center, v.Start, v.End}
		case *Circle:
			if v.s != s || v.ri < 0 || v.ri >= len(s.vars) || math.IsNaN(v.r()) || math.IsInf(v.r(), 0) {
				return nil, 0, ErrSnapshotScene
			}
			e.ref = v.refState
			e.kind = 3
			e.points[0] = v.Center
			e.radius = v.ri
			if v.reference && !s.fixed[v.ri] {
				return nil, 0, ErrSnapshotScene
			}
		case *ClosedSpline, *Conic, *Ellipse, *EllipticalArc, *FitSpline, *NURBS, *Spline:
			// The bounded snapshot class admits only lines, arcs and circles.
			return nil, 0, ErrSnapshotScene
		default:
			return nil, 0, ErrSnapshotScene
		}
		for _, p := range e.points {
			if p != nil && !s.owns(p) {
				return nil, 0, ErrSnapshotScene
			}
		}
		if e.points[0] == nil || (e.points[1] == nil && e.radius < 0) {
			return nil, 0, ErrSnapshotScene
		}
		if _, ok := ent.(*Arc); ok && e.points[2] == nil {
			return nil, 0, ErrSnapshotScene
		}
		if e.ref.reference {
			if e.ref.stale {
				return nil, 0, ErrSnapshotScene
			}
			seal := s.refSeals[ent]
			sealCount++
			want := 1
			if e.radius < 0 {
				want = 2
			}
			if _, ok := ent.(*Arc); ok {
				want = 3
			}
			if len(seal) != want || e.construction {
				return nil, 0, ErrSnapshotScene
			}
			if s.referenceBroken(ent, e.points[:want]) {
				return nil, 0, ErrSnapshotScene
			}
			if arc, ok := ent.(*Arc); ok {
				r1 := math.Hypot(arc.Start.x()-arc.Center.x(), arc.Start.y()-arc.Center.y())
				r2 := math.Hypot(arc.End.x()-arc.Center.x(), arc.End.y()-arc.Center.y())
				if math.IsInf(r1, 0) || math.IsInf(r2, 0) {
					return nil, 0, ErrSnapshotScene
				}
			}
			e.sealLen = len(seal)
			copy(e.seal[:], seal)
			for i, p := range e.points {
				if p != nil && (i >= len(seal) || seal[i] != p || !p.reference || p.stale) {
					return nil, 0, ErrSnapshotScene
				}
			}
		}
		out.entities = append(out.entities, e)
	}
	if sealCount != len(s.refSeals) {
		return nil, 0, ErrSnapshotScene
	}
	return out, sourceBytes, nil
}

func (s *snapshotScene) matches(other *snapshotScene) bool {
	return other != nil && s.owner == other.owner && s.plane == other.plane && sameSnapshotFrame(s.frame, other.frame) &&
		s.generation == other.generation && slices.Equal(s.variables, other.variables) && slices.Equal(s.fixed, other.fixed) &&
		slices.Equal(s.points, other.points) && slices.Equal(s.entities, other.entities)
}

func sameSnapshotFrame(a, b r3.Frame) bool {
	av := [...]r3.Vec{a.Origin(), a.U(), a.V()}
	bv := [...]r3.Vec{b.Origin(), b.U(), b.V()}
	for i := range av {
		if math.Float64bits(av[i].X) != math.Float64bits(bv[i].X) ||
			math.Float64bits(av[i].Y) != math.Float64bits(bv[i].Y) ||
			math.Float64bits(av[i].Z) != math.Float64bits(bv[i].Z) {
			return false
		}
	}
	return true
}
