package sketch

import "errors"

// ErrStaleProfileSet reports that the sketch changed after the [ProfileSet] was
// built, so its regions no longer describe the sketch.
var ErrStaleProfileSet = errors.New("sketch: the sketch changed after this profile set was built")

// ProfileSet holds the regions of one [Sketch.Profiles] result, so a caller can
// inspect them and join some of them without arranging the sketch twice. It keeps
// its regions private and hands out copies: nothing a caller does to a returned
// [Profile] changes what [ProfileSet.Union] joins. Its methods only read the set
// and the sketch, so they may run concurrently while the sketch does not change.
//
// Use [ProfileSnapshot] instead when the work needs a budget or cancellation. That
// type takes only lines, arcs and circles without declared loops; ProfileSet takes
// every sketch that Profiles takes.
type ProfileSet struct {
	sketch   *Sketch
	revision uint64
	regions  []*Profile
}

// ProfileSet arranges the sketch once and holds the resulting regions.
func (s *Sketch) ProfileSet() *ProfileSet {
	return &ProfileSet{sketch: s, regions: s.Profiles(), revision: s.Revision()}
}

// IsStale reports whether the sketch has changed since the set was built. It
// compares [Sketch.Revision], as [Profile.IsStale] does.
func (p *ProfileSet) IsStale() bool {
	return p.sketch.Revision() != p.revision
}

// Profiles returns copies of the regions, in the order [Sketch.Profiles] reported
// them. It does not check whether the set is stale; each returned Profile answers
// that through [Profile.IsStale].
func (p *ProfileSet) Profiles() []*Profile {
	out := make([]*Profile, len(p.regions))
	for i, region := range p.regions {
		out[i] = cloneProfile(region)
	}
	return out
}

// Union joins the regions at the given positions in [ProfileSet.Profiles]. It
// returns the profile, or the refusal, that [Sketch.UnionProfiles] gives for the
// same indices. It returns [ErrStaleProfileSet] when the sketch has changed since
// the set was built.
func (p *ProfileSet) Union(indices ...int) (*Profile, error) {
	if p.IsStale() {
		return nil, ErrStaleProfileSet
	}
	out, err := p.sketch.unionProfileCells(p.regions, indices...)
	if err != nil {
		return nil, err
	}
	// A joined edge shares its samples with the region it came from.
	detach := func(edges []BoundaryEdge) {
		for i := range edges {
			edges[i].Polyline = cloneSnapshotSlice(edges[i].Polyline)
		}
	}
	detach(out.Outer)
	for _, hole := range out.Holes {
		detach(hole)
	}
	return out, nil
}
