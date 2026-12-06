package geom

import (
	"context"

	"github.com/lestrrat-3d/sketch/internal/exactline"
)

// ExactLimits and ExactUsage describe the rational arrangement operation's
// logical work, record and live-byte accounting.
type ExactLimits = exactline.Limits
type ExactUsage = exactline.Usage

// Rational input records borrow their slices only during a call.
type Rational = exactline.Rational
type RationalPoint = exactline.Point
type RationalLine = exactline.Line
type RationalLoop = exactline.Loop
type RationalSource = exactline.Source
type RationalScene = exactline.Scene
type RationalSegment = exactline.Segment
type RationalTriangleScene = exactline.TriangleScene
type RationalEvent = exactline.PointEvent
type RationalEventRef = exactline.EventRef
type RationalEventRefKind = exactline.EventRefKind
type RationalEventProvenance = exactline.EventProvenance
type RationalLineInfo = exactline.LineInfo
type RationalEdgeUse = exactline.EdgeUse
type RationalCycleInfo = exactline.CycleInfo
type RationalBoundaryInfo = exactline.BoundaryInfo

const (
	RationalEventTriangle = exactline.EventTriangle
	RationalEventEdge     = exactline.EventEdge
	RationalEventSegment  = exactline.EventSegment
)

var (
	ErrExactInvalid             = exactline.ErrInvalid
	ErrExactLimit               = exactline.ErrLimit
	ErrExactBusy                = exactline.ErrBusy
	ErrExactClosed              = exactline.ErrClosed
	ErrExactOutstanding         = exactline.ErrOutstanding
	ErrExactForeign             = exactline.ErrForeign
	ErrExactShortBuffer         = exactline.ErrShortBuffer
	ErrExactUnsupportedTopology = exactline.ErrUnsupportedTopology
)

// ExactOperation owns a single rational arrangement operation.
type ExactOperation struct{ inner *exactline.Operation }

// NewExactOperation creates a single-use operation.
func NewExactOperation(ctx context.Context, limits ExactLimits) (*ExactOperation, error) {
	o, err := exactline.NewOperation(ctx, limits)
	if err != nil {
		return nil, err
	}
	return &ExactOperation{inner: o}, nil
}

// Charge accounts for caller-owned work and records.
func (o *ExactOperation) Charge(work, records uint64) error {
	if o == nil || o.inner == nil {
		return ErrExactInvalid
	}
	return o.inner.Charge(work, records)
}

// ExactReservation holds the operation's logical byte reservation.
type ExactReservation struct{ inner *exactline.Reservation }

// Reserve acquires a caller-owned logical byte reservation.
func (o *ExactOperation) Reserve(bytes uint64) (*ExactReservation, error) {
	if o == nil || o.inner == nil {
		return nil, ErrExactInvalid
	}
	r, err := o.inner.Reserve(bytes)
	if err != nil {
		return nil, err
	}
	return &ExactReservation{inner: r}, nil
}

// Close releases a reservation.
func (r *ExactReservation) Close() error {
	if r == nil {
		return nil
	}
	return r.inner.Close()
}

// Usage reads the operation's current logical accounting.
func (o *ExactOperation) Usage() (ExactUsage, error) {
	if o == nil || o.inner == nil {
		return ExactUsage{}, ErrExactInvalid
	}
	return o.inner.Usage()
}

// Close closes the operation after all descendants have closed.
func (o *ExactOperation) Close() error {
	if o == nil {
		return nil
	}
	return o.inner.Close()
}

// RationalSnapshot owns copied exact source records.
type RationalSnapshot struct{ inner *exactline.Snapshot }

// NewRationalSnapshot captures closed rational sources.
func (o *ExactOperation) NewRationalSnapshot(in RationalScene) (*RationalSnapshot, error) {
	if o == nil || o.inner == nil {
		return nil, ErrExactInvalid
	}
	s, err := o.inner.NewSnapshot(in)
	if err != nil {
		return nil, err
	}
	return &RationalSnapshot{inner: s}, nil
}

// NewTriangleSnapshot captures triangle outlines, open cuts and point events.
func (o *ExactOperation) NewTriangleSnapshot(in RationalTriangleScene) (*RationalSnapshot, error) {
	if o == nil || o.inner == nil {
		return nil, ErrExactInvalid
	}
	s, err := o.inner.NewTriangleSnapshot(in)
	if err != nil {
		return nil, err
	}
	return &RationalSnapshot{inner: s}, nil
}

// Authenticate compares the ordered closed sources to a fresh derivation.
func (s *RationalSnapshot) Authenticate(in RationalScene) error {
	if s == nil || s.inner == nil {
		return ErrExactInvalid
	}
	return s.inner.Authenticate(in)
}

// AuthenticateTriangle compares all triangle-scene records to a fresh derivation.
func (s *RationalSnapshot) AuthenticateTriangle(in RationalTriangleScene) error {
	if s == nil || s.inner == nil {
		return ErrExactInvalid
	}
	return s.inner.AuthenticateTriangle(in)
}

// LineCount counts the captured outline lines.
func (s *RationalSnapshot) LineCount() (uint64, error) {
	if s == nil || s.inner == nil {
		return 0, ErrExactInvalid
	}
	return s.inner.LineCount()
}

// ReadLine copies one outline's exact coordinates to dst.
func (s *RationalSnapshot) ReadLine(i uint64, dst []byte) (RationalLineInfo, error) {
	if s == nil || s.inner == nil {
		return RationalLineInfo{}, ErrExactInvalid
	}
	return s.inner.ReadLine(i, dst)
}

// SegmentCount counts the captured open segments.
func (s *RationalSnapshot) SegmentCount() (int, error) {
	if s == nil || s.inner == nil {
		return 0, ErrExactInvalid
	}
	return s.inner.SegmentCount()
}

// Segment returns one copied open segment.
func (s *RationalSnapshot) Segment(i int) (RationalSegment, error) {
	if s == nil || s.inner == nil {
		return RationalSegment{}, ErrExactInvalid
	}
	return s.inner.Segment(i)
}

// EventCount counts the captured point events.
func (s *RationalSnapshot) EventCount() (int, error) {
	if s == nil || s.inner == nil {
		return 0, ErrExactInvalid
	}
	return s.inner.EventCount()
}

// Event returns one copied point event and its incidences.
func (s *RationalSnapshot) Event(i int) (RationalEvent, error) {
	if s == nil || s.inner == nil {
		return RationalEvent{}, ErrExactInvalid
	}
	return s.inner.Event(i)
}

// Close invalidates this snapshot's descendants.
func (s *RationalSnapshot) Close() error {
	if s == nil {
		return nil
	}
	return s.inner.Close()
}

// RationalSubdivision owns the exact atomic edge graph.
type RationalSubdivision struct{ inner *exactline.Subdivision }

// RationalPointID is an opaque graph-local point handle.
type RationalPointID struct {
	owner *RationalSubdivision
	inner exactline.PointID
}

// RationalEdge describes one atomic edge and its directed incidence count.
type RationalEdge struct {
	Start, End RationalPointID
	Uses       int
}

// Subdivide builds the exact atomic edge graph.
func (s *RationalSnapshot) Subdivide() (*RationalSubdivision, error) {
	if s == nil || s.inner == nil {
		return nil, ErrExactInvalid
	}
	g, err := s.inner.Subdivide()
	if err != nil {
		return nil, err
	}
	return &RationalSubdivision{inner: g}, nil
}

// Counts returns the point, edge and incidence counts.
func (g *RationalSubdivision) Counts() (int, int, int, error) {
	if g == nil || g.inner == nil {
		return 0, 0, 0, ErrExactInvalid
	}
	return g.inner.Counts()
}

// Edge returns one atomic edge's graph-local handles.
func (g *RationalSubdivision) Edge(i int) (RationalEdge, error) {
	if g == nil || g.inner == nil {
		return RationalEdge{}, ErrExactInvalid
	}
	e, err := g.inner.Edge(i)
	if err != nil {
		return RationalEdge{}, err
	}
	return RationalEdge{Start: RationalPointID{g, e.Start}, End: RationalPointID{g, e.End}, Uses: e.Uses}, nil
}

// Use returns one ordered directed edge incidence.
func (g *RationalSubdivision) Use(edge, index int) (RationalEdgeUse, error) {
	if g == nil || g.inner == nil {
		return RationalEdgeUse{}, ErrExactInvalid
	}
	return g.inner.Use(edge, index)
}

// Parameters returns an incidence's directed source interval.
func (g *RationalSubdivision) Parameters(edge, index int) (Rational, Rational, error) {
	if g == nil || g.inner == nil {
		return Rational{}, Rational{}, ErrExactInvalid
	}
	return g.inner.Parameters(edge, index)
}

// Point returns copied exact coordinates for a graph-local handle.
func (g *RationalSubdivision) Point(id RationalPointID) (RationalPoint, error) {
	if g == nil || g.inner == nil {
		return RationalPoint{}, ErrExactInvalid
	}
	if id.owner != g {
		return RationalPoint{}, ErrExactForeign
	}
	return g.inner.Point(id.inner)
}

// EventPoint returns the graph point associated with a captured event.
func (g *RationalSubdivision) EventPoint(i int) (RationalPointID, error) {
	if g == nil || g.inner == nil {
		return RationalPointID{}, ErrExactInvalid
	}
	p, err := g.inner.EventPoint(i)
	if err != nil {
		return RationalPointID{}, err
	}
	return RationalPointID{g, p}, nil
}

// Close invalidates this graph and its descendants.
func (g *RationalSubdivision) Close() error {
	if g == nil {
		return nil
	}
	return g.inner.Close()
}

// RationalFaces owns the graph's oriented face walks.
type RationalFaces struct {
	inner *exactline.FaceWalks
	graph *RationalSubdivision
}

// RationalFaceID is an opaque face handle scoped to one face graph.
type RationalFaceID struct {
	owner *RationalFaces
	index int
}

// WalkFaces constructs the supported face walks.
func (g *RationalSubdivision) WalkFaces() (*RationalFaces, error) {
	if g == nil || g.inner == nil {
		return nil, ErrExactInvalid
	}
	f, err := g.inner.WalkFaces()
	if err != nil {
		return nil, err
	}
	return &RationalFaces{inner: f, graph: g}, nil
}

// Count returns the number of face walks.
func (f *RationalFaces) Count() (int, error) {
	if f == nil || f.inner == nil {
		return 0, ErrExactInvalid
	}
	return f.inner.Count()
}

// EdgeFaces returns the faces on the left and right of an atomic edge.
func (f *RationalFaces) EdgeFaces(edge int) (RationalFaceID, RationalFaceID, error) {
	if f == nil || f.inner == nil {
		return RationalFaceID{}, RationalFaceID{}, ErrExactInvalid
	}
	a, b, err := f.inner.EdgeFaces(edge)
	if err != nil {
		return RationalFaceID{}, RationalFaceID{}, err
	}
	return RationalFaceID{f, a}, RationalFaceID{f, b}, nil
}

// Face returns a graph-bound handle and its copied cycle reading.
func (f *RationalFaces) Face(index int) (RationalFaceID, RationalCycleInfo, error) {
	if f == nil || f.inner == nil {
		return RationalFaceID{}, RationalCycleInfo{}, ErrExactInvalid
	}
	c, err := f.inner.Cycle(index)
	if err != nil {
		return RationalFaceID{}, RationalCycleInfo{}, err
	}
	return RationalFaceID{f, index}, c, nil
}

// Edge returns one directed boundary edge on a graph-bound face.
func (f *RationalFaces) Edge(id RationalFaceID, index int) (RationalPointID, RationalPointID, error) {
	if f == nil || f.inner == nil {
		return RationalPointID{}, RationalPointID{}, ErrExactInvalid
	}
	if id.owner != f {
		return RationalPointID{}, RationalPointID{}, ErrExactForeign
	}
	a, b, err := f.inner.CycleEdge(id.index, index)
	if err != nil {
		return RationalPointID{}, RationalPointID{}, err
	}
	return RationalPointID{f.graph, a}, RationalPointID{f.graph, b}, nil
}

// Boundary returns one of the face's directed boundary cycles.
func (f *RationalFaces) Boundary(id RationalFaceID, cycle int) (RationalBoundaryInfo, error) {
	if f == nil || f.inner == nil {
		return RationalBoundaryInfo{}, ErrExactInvalid
	}
	if id.owner != f {
		return RationalBoundaryInfo{}, ErrExactForeign
	}
	return f.inner.Boundary(id.index, cycle)
}

// BoundaryEdge returns graph-local endpoints of one directed cycle edge.
func (f *RationalFaces) BoundaryEdge(id RationalFaceID, cycle, index int) (RationalPointID, RationalPointID, error) {
	if f == nil || f.inner == nil {
		return RationalPointID{}, RationalPointID{}, ErrExactInvalid
	}
	if id.owner != f {
		return RationalPointID{}, RationalPointID{}, ErrExactForeign
	}
	a, b, err := f.inner.BoundaryEdge(id.index, cycle, index)
	if err != nil {
		return RationalPointID{}, RationalPointID{}, err
	}
	return RationalPointID{f.graph, a}, RationalPointID{f.graph, b}, nil
}

// EventFaces returns the event's incident or containing graph-bound faces.
func (f *RationalFaces) EventFaces(index int) ([]RationalFaceID, error) {
	if f == nil || f.inner == nil {
		return nil, ErrExactInvalid
	}
	ids, err := f.inner.EventFaces(index)
	if err != nil {
		return nil, err
	}
	out := make([]RationalFaceID, len(ids))
	for i, id := range ids {
		out[i] = RationalFaceID{f, id}
	}
	return out, nil
}

// Close invalidates the face graph and its descendants.
func (f *RationalFaces) Close() error {
	if f == nil {
		return nil
	}
	return f.inner.Close()
}

// RationalMembership owns source membership for the face graph.
type RationalMembership struct {
	inner *exactline.Membership
	faces *RationalFaces
}

// Classify propagates the source membership of the supported faces.
func (f *RationalFaces) Classify() (*RationalMembership, error) {
	if f == nil || f.inner == nil {
		return nil, ErrExactInvalid
	}
	m, err := f.inner.Classify()
	if err != nil {
		return nil, err
	}
	return &RationalMembership{inner: m, faces: f}, nil
}

// Inside reports one source's membership on a graph-bound face.
func (m *RationalMembership) Inside(id RationalFaceID, source uint64) (bool, error) {
	if m == nil || m.inner == nil {
		return false, ErrExactInvalid
	}
	if id.owner != m.faces {
		return false, ErrExactForeign
	}
	return m.inner.Inside(id.index, source)
}

// Close invalidates the membership and its descendants.
func (m *RationalMembership) Close() error {
	if m == nil {
		return nil
	}
	return m.inner.Close()
}

// RationalSelection owns a selected set of bounded faces.
type RationalSelection struct {
	inner      *exactline.Selection
	membership *RationalMembership
}

// SelectActive selects faces inside at least one named source.
func (m *RationalMembership) SelectActive(ids []uint64) (*RationalSelection, error) {
	if m == nil || m.inner == nil {
		return nil, ErrExactInvalid
	}
	s, err := m.inner.SelectActive(ids)
	if err != nil {
		return nil, err
	}
	return &RationalSelection{inner: s, membership: m}, nil
}

// Selected reports whether a graph-bound bounded face is selected.
func (s *RationalSelection) Selected(id RationalFaceID) (bool, error) {
	if s == nil || s.inner == nil {
		return false, ErrExactInvalid
	}
	if id.owner != s.membership.faces {
		return false, ErrExactForeign
	}
	return s.inner.Selected(id.index)
}

// EventSelected reports whether the selected face closure contains an event.
func (s *RationalSelection) EventSelected(index int) (bool, error) {
	if s == nil || s.inner == nil {
		return false, ErrExactInvalid
	}
	return s.inner.EventSelected(index)
}

// Close invalidates this selection.
func (s *RationalSelection) Close() error {
	if s == nil {
		return nil
	}
	return s.inner.Close()
}
