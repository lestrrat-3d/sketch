package sketch

import (
	"context"
	"math"
	"slices"
)

// ProfileSnapshot owns a bounded publication and its source scene seal.
// The source Sketch must not be mutated concurrently with its methods.
type ProfileSnapshot struct {
	scene          *snapshotScene
	profiles       []*Profile
	frozen         *Sketch
	frozenProfiles []*Profile
	original       map[Entity]Entity
}

// ProfileSnapshotContext publishes regions for a bounded line, arc and circle
// scene. The receiver, context and budget must not be nil. Declared loops and
// derived planes are outside this class. The first budget reservation precedes
// scene capture; later callbacks cannot change the captured arrangement input.
// Input limits bound the admitted scene. Budget charges are estimates, not a
// count of every runtime allocation or a process-memory limit.
func (s *Sketch) ProfileSnapshotContext(ctx context.Context, budget ProfileBudget) (*ProfileSnapshot, error) {
	if s == nil || ctx == nil || budget == nil {
		return nil, ErrSnapshotScene
	}
	m := &profileSnapshotMeter{contextErr: ctx.Err, budget: budget}
	before, err := s.snapshotScene(m)
	if err != nil {
		return nil, err
	}
	frozen, original, err := before.frozenSketch(m)
	if err != nil {
		return nil, err
	}
	geometryRecords := uint64(8*len(before.entities) + 4*len(before.points) + 8)
	if err := m.charge(geometryRecords, geometryRecords, geometryRecords*256); err != nil {
		return nil, err
	}
	result, err := frozen.buildProfilesAccountedSnapshot(ctx, m.charge, m.reserveCapture, true, nil, false)
	if err != nil {
		return nil, err
	}
	if err := m.charge(uint64(len(result.profiles)+1), uint64(len(result.profiles)+1), 256+uint64(len(result.profiles))*16); err != nil {
		return nil, err
	}
	profiles := make([]*Profile, len(result.profiles))
	for i, profile := range result.profiles {
		profiles[i], err = before.publishFrozenProfile(m, profile, original)
		if err != nil {
			return nil, err
		}
	}
	after, err := s.snapshotScene(m)
	if err != nil {
		return nil, err
	}
	if !before.matches(after) {
		return nil, ErrSnapshotStale
	}
	p := &ProfileSnapshot{scene: before, profiles: profiles, frozen: frozen, frozenProfiles: result.profiles, original: original}
	return p, nil
}

func (p *ProfileSnapshot) validate(m *profileSnapshotMeter) error {
	if p == nil || p.scene == nil || p.scene.owner == nil {
		return ErrSnapshotScene
	}
	current, err := p.scene.owner.snapshotScene(m)
	if err != nil {
		if m.callbackErr != nil {
			return m.callbackErr
		}
		if err == ErrSnapshotScene {
			return ErrSnapshotStale
		}
		return err
	}
	if !p.scene.matches(current) {
		return ErrSnapshotStale
	}
	return nil
}

// Profiles returns independent copies in this publication's order.
func (p *ProfileSnapshot) Profiles(ctx context.Context, budget ProfileBudget) ([]*Profile, error) {
	if ctx == nil || budget == nil {
		return nil, ErrSnapshotScene
	}
	m := &profileSnapshotMeter{contextErr: ctx.Err, budget: budget}
	if err := p.validate(m); err != nil {
		return nil, err
	}
	if err := m.charge(uint64(len(p.profiles)), uint64(len(p.profiles)), uint64(len(p.profiles))*16); err != nil {
		return nil, err
	}
	out := make([]*Profile, len(p.profiles))
	for i, profile := range p.profiles {
		clone, err := cloneSnapshotProfile(m, profile)
		if err != nil {
			return nil, err
		}
		out[i] = clone
	}
	if err := p.validate(m); err != nil {
		return nil, err
	}
	return out, nil
}

// Union joins distinct indices in this exact snapshot, returning one connected profile.
// It captures indices after the first successful budget reservation. Later budget
// callbacks cannot change the selection used by the operation.
func (p *ProfileSnapshot) Union(ctx context.Context, budget ProfileBudget, indices ...int) (*Profile, error) {
	if ctx == nil || budget == nil {
		return nil, ErrSnapshotScene
	}
	m := &profileSnapshotMeter{contextErr: ctx.Err, budget: budget}
	if len(indices) < 2 || len(indices) > 1024 {
		return nil, ErrSnapshotProfile
	}
	if err := m.reserveCapture(uint64(len(indices)), uint64(len(indices)), uint64(len(indices))*16); err != nil {
		return nil, err
	}
	remaining := len(indices)
	selected, err := captureSnapshotSlice(m.contextErr, indices, &remaining)
	if err != nil {
		return nil, err
	}
	if err := p.validate(m); err != nil {
		return nil, err
	}
	out, err := p.union(m, selected)
	if err != nil {
		return nil, err
	}
	if err := p.validate(m); err != nil {
		return nil, err
	}
	return out, nil
}

func (p *ProfileSnapshot) union(m *profileSnapshotMeter, indices []int) (*Profile, error) {
	if len(indices) < 2 || len(indices) > len(p.profiles) || len(indices) > 1024 {
		return nil, ErrSnapshotProfile
	}
	if err := m.charge(uint64(len(indices)*len(indices)), uint64(len(indices))*2, uint64(len(indices))*128); err != nil {
		return nil, err
	}
	selected := slices.Clone(indices)
	seen := make(map[int]struct{}, len(selected))
	var edges uint64
	for _, index := range selected {
		if err := m.contextErr(); err != nil {
			return nil, err
		}
		if index < 0 || index >= len(p.profiles) {
			return nil, ErrSnapshotProfile
		}
		if _, duplicate := seen[index]; duplicate {
			return nil, ErrSnapshotProfile
		}
		seen[index] = struct{}{}
		q := p.profiles[index]
		edges += uint64(len(q.Outer))
		for _, hole := range q.Holes {
			edges += uint64(len(hole))
		}
		if edges > 1024 {
			return nil, ErrProfileBudgetExceeded
		}
	}
	// Each source contributes at most two breakpoints. Reserve quadratic
	// interval scans and sorting, the temporary lists and maps, and up to two
	// sampled circle fragments per source edge, each with at most 129 points.
	if err := m.charge(16*edges*edges+2048*edges, 384*edges+64, 65536*edges+1024); err != nil {
		return nil, err
	}
	out, err := unionCellsWithContext(m.contextErr, p.frozen, p.frozenProfiles, selected)
	if err != nil {
		return nil, err
	}
	if err := m.contextErr(); err != nil {
		return nil, err
	}
	out, err = p.scene.publishFrozenProfile(m, out, p.original)
	if err != nil {
		return nil, err
	}
	// The publication token is private to this snapshot. The negative index
	// distinguishes a union from every atomic cell in that publication.
	out.junctionPublication, out.junctionProfileIndex = p.profiles[0].junctionPublication, -1
	return out, nil
}

type snapshotUnionAbort struct{ err error }

func unionCellsWithContext(contextErr func() error, s *Sketch, cells []*Profile, indices []int) (out *Profile, err error) {
	defer func() {
		if value := recover(); value != nil {
			if abort, ok := value.(snapshotUnionAbort); ok {
				out, err = nil, abort.err
				return
			}
			panic(value)
		}
	}()
	return s.unionProfileCellsChecked(cells, func() {
		if err := contextErr(); err != nil {
			panic(snapshotUnionAbort{err})
		}
	}, indices...)
}

// Authenticate validates the full candidate and returns an independent trusted copy.
// It captures the candidate after the first successful budget reservation. Success
// means that captured candidate matched; later callbacks cannot change that input.
// The initial reservation charges 262144 work units, 16385 records and 8 MiB. The
// captured candidate may contain at most 16384 slice elements in total.
func (p *ProfileSnapshot) Authenticate(ctx context.Context, budget ProfileBudget, candidate *Profile) (*Profile, error) {
	if ctx == nil || budget == nil {
		return nil, ErrSnapshotScene
	}
	m := &profileSnapshotMeter{contextErr: ctx.Err, budget: budget}
	if candidate == nil {
		return nil, ErrSnapshotProfile
	}
	// Reserve the entire bounded capture and comparison in one callback. No
	// caller callback runs while the nested candidate slices are copied.
	if err := m.reserveCapture(16*snapshotCandidateLimit, snapshotCandidateLimit+1,
		512*snapshotCandidateLimit); err != nil {
		return nil, err
	}
	candidate, err := captureSnapshotCandidate(m.contextErr, candidate)
	if err != nil {
		return nil, err
	}
	if err := p.validate(m); err != nil {
		return nil, err
	}
	if candidate == nil || len(p.profiles) == 0 || candidate.junctionPublication == nil ||
		candidate.junctionPublication != p.profiles[0].junctionPublication || candidate.sketch != p.scene.owner {
		return nil, ErrSnapshotProfile
	}
	var canonical *Profile
	index := candidate.junctionProfileIndex
	if index == -1 {
		var err error
		canonical, err = p.union(m, candidate.unionRegionIndices)
		if err != nil {
			return nil, err
		}
	} else {
		if index < 0 || index >= len(p.profiles) || candidate.unionRegionIndices != nil {
			return nil, ErrSnapshotProfile
		}
		canonical = p.profiles[index]
	}
	equal, err := sameSnapshotProfile(m.contextErr, canonical, candidate)
	if err != nil {
		return nil, err
	}
	if !equal {
		return nil, ErrSnapshotProfile
	}
	out, err := cloneSnapshotProfile(m, canonical)
	if err != nil {
		return nil, err
	}
	if err := p.validate(m); err != nil {
		return nil, err
	}
	return out, nil
}

// The aggregate limit covers all slice elements, including empty hole headers.
const snapshotCandidateLimit = 1 << 14

func captureSnapshotSlice[T any](contextErr func() error, src []T, remaining *int) ([]T, error) {
	if len(src) > *remaining {
		return nil, ErrProfileBudgetExceeded
	}
	*remaining -= len(src)
	if src == nil {
		return nil, nil
	}
	dst := make([]T, len(src))
	for i := 0; i < len(src); i += 256 {
		if err := contextErr(); err != nil {
			return nil, err
		}
		end := min(i+256, len(src))
		copy(dst[i:end], src[i:end])
	}
	return dst, nil
}

func captureSnapshotCandidate(contextErr func() error, candidate *Profile) (*Profile, error) {
	out := *candidate
	remaining := snapshotCandidateLimit
	var err error
	out.Entities, err = captureSnapshotSlice(contextErr, out.Entities, &remaining)
	if err != nil {
		return nil, err
	}
	out.unionRegionIndices, err = captureSnapshotSlice(contextErr, out.unionRegionIndices, &remaining)
	if err != nil {
		return nil, err
	}
	captureEdges := func(edges []BoundaryEdge) ([]BoundaryEdge, error) {
		copied, err := captureSnapshotSlice(contextErr, edges, &remaining)
		if err != nil {
			return nil, err
		}
		for i := range copied {
			if err := contextErr(); err != nil {
				return nil, err
			}
			copied[i].Polyline, err = captureSnapshotSlice(contextErr, copied[i].Polyline, &remaining)
			if err != nil {
				return nil, err
			}
		}
		return copied, nil
	}
	out.Outer, err = captureEdges(out.Outer)
	if err != nil {
		return nil, err
	}
	out.Holes, err = captureSnapshotSlice(contextErr, out.Holes, &remaining)
	if err != nil {
		return nil, err
	}
	for i := range out.Holes {
		if err := contextErr(); err != nil {
			return nil, err
		}
		out.Holes[i], err = captureEdges(out.Holes[i])
		if err != nil {
			return nil, err
		}
	}
	return &out, nil
}

func chargeSnapshotProfile(m *profileSnapshotMeter, p *Profile) error {
	if p == nil || len(p.Holes) > 1<<18 || len(p.Outer) > 1<<18 || len(p.Entities) > 1<<18 ||
		len(p.unionRegionIndices) > 1024 {
		return ErrSnapshotProfile
	}
	if err := m.charge(uint64(len(p.Holes)+1), uint64(len(p.Holes)+1), uint64(len(p.Holes)+1)*64); err != nil {
		return err
	}
	count := uint64(len(p.Entities) + len(p.Outer) + len(p.unionRegionIndices) + 1)
	if count > 1<<18 {
		return ErrProfileBudgetExceeded
	}
	for _, h := range p.Holes {
		if uint64(len(h)) > 1<<18-count {
			return ErrProfileBudgetExceeded
		}
		count += uint64(len(h))
	}
	if count > 1<<18 {
		return ErrProfileBudgetExceeded
	}
	if err := m.charge(4*count, count, count*512); err != nil {
		return err
	}
	check := func(edges []BoundaryEdge) error {
		for _, e := range edges {
			if uint64(len(e.Polyline)) > 1<<18 {
				return ErrProfileBudgetExceeded
			}
			if err := m.charge(4*uint64(len(e.Polyline)), uint64(len(e.Polyline)), uint64(len(e.Polyline))*32); err != nil {
				return err
			}
		}
		return nil
	}
	if err := check(p.Outer); err != nil {
		return err
	}
	for _, h := range p.Holes {
		if err := check(h); err != nil {
			return err
		}
	}
	return nil
}

func cloneSnapshotProfile(m *profileSnapshotMeter, p *Profile) (*Profile, error) {
	if err := chargeSnapshotProfile(m, p); err != nil {
		return nil, err
	}
	return cloneProfile(p), nil
}

// cloneProfile copies p and every slice a caller can reach through it, keeping nil
// slices nil. The copy's edges name the copy as the owner of their walks.
func cloneProfile(p *Profile) *Profile {
	out := *p
	out.Entities = cloneSnapshotSlice(p.Entities)
	out.unionRegionIndices = cloneSnapshotSlice(p.unionRegionIndices)
	cloneEdges := func(edges []BoundaryEdge, loop int) []BoundaryEdge {
		copyEdges := cloneSnapshotSlice(edges)
		for i := range copyEdges {
			copyEdges[i].Polyline = cloneSnapshotSlice(edges[i].Polyline)
		}
		stampJunctionWalk(copyEdges, true)
		if len(copyEdges) > 0 {
			copyEdges[0].junctionWalk.owner = &out
			copyEdges[0].junctionWalk.loop = loop
		}
		return copyEdges
	}
	out.Outer = cloneEdges(p.Outer, -1)
	if p.Holes != nil {
		out.Holes = make([][]BoundaryEdge, len(p.Holes))
		for i, h := range p.Holes {
			out.Holes[i] = cloneEdges(h, i)
		}
	}
	return &out
}

// cloneSnapshotSlice preserves nil slices and allocates exactly the charged slots.
func cloneSnapshotSlice[T any](src []T) []T {
	if src == nil {
		return nil
	}
	dst := make([]T, len(src))
	copy(dst, src)
	return dst
}

func sameSnapshotProfile(contextErr func() error, a, b *Profile) (bool, error) {
	if a == nil || b == nil || a.sketch != b.sketch || a.revision != b.revision ||
		math.Float64bits(a.Area) != math.Float64bits(b.Area) || a.Valid != b.Valid || a.SelfIntersecting != b.SelfIntersecting ||
		(a.Entities == nil) != (b.Entities == nil) || len(a.Entities) != len(b.Entities) ||
		(a.Holes == nil) != (b.Holes == nil) || len(a.Holes) != len(b.Holes) ||
		(a.unionRegionIndices == nil) != (b.unionRegionIndices == nil) || len(a.unionRegionIndices) != len(b.unionRegionIndices) {
		return false, nil
	}
	for i := range a.Entities {
		if i%256 == 0 {
			if err := contextErr(); err != nil {
				return false, err
			}
		}
		if a.Entities[i] != b.Entities[i] {
			return false, nil
		}
	}
	for i := range a.unionRegionIndices {
		if i%256 == 0 {
			if err := contextErr(); err != nil {
				return false, err
			}
		}
		if a.unionRegionIndices[i] != b.unionRegionIndices[i] {
			return false, nil
		}
	}
	edgesEqual := func(x, y []BoundaryEdge) (bool, error) {
		if (x == nil) != (y == nil) || len(x) != len(y) {
			return false, nil
		}
		for i := range x {
			if err := contextErr(); err != nil {
				return false, err
			}
			a, b := x[i], y[i]
			if isNilEntity(b.Entity) || a.Entity != b.Entity || a.Partial != b.Partial || a.Reversed != b.Reversed || a.TExact != b.TExact ||
				math.Float64bits(a.TStart) != math.Float64bits(b.TStart) || math.Float64bits(a.TEnd) != math.Float64bits(b.TEnd) ||
				(a.Polyline == nil) != (b.Polyline == nil) || len(a.Polyline) != len(b.Polyline) {
				return false, nil
			}
			for j := range a.Polyline {
				if j%256 == 0 {
					if err := contextErr(); err != nil {
						return false, err
					}
				}
				for k := range a.Polyline[j] {
					if math.Float64bits(a.Polyline[j][k]) != math.Float64bits(b.Polyline[j][k]) {
						return false, nil
					}
				}
			}
		}
		return true, nil
	}
	equal, err := edgesEqual(a.Outer, b.Outer)
	if err != nil || !equal {
		return false, err
	}
	for i := range a.Holes {
		if err := contextErr(); err != nil {
			return false, err
		}
		equal, err = edgesEqual(a.Holes[i], b.Holes[i])
		if err != nil || !equal {
			return false, err
		}
	}
	return true, nil
}
