package sketch

import (
	"slices"

	"github.com/lestrrat-3d/sketch/geom"
)

// regionScene is everything a sketch's regions are read from: the input of
// [geom.Regions] as [arrangementInput] writes it, the entity behind each curve and the
// declared loops their containment is answered for.
// It is never written after it is stored.
type regionScene struct {
	input    []uint64
	entities []Entity
	loops    []*Loop
}

func (c *regionScene) equal(o *regionScene) bool {
	return slices.Equal(c.input, o.input) && slices.Equal(c.entities, o.entities) &&
		slices.Equal(c.loops, o.loops)
}

// sceneOf returns the scene of one build, shared with the build before it when both
// are equal.
func (k *arrangementKeeper) sceneOf(input []uint64, open, closed []Entity, loops []*Loop) *regionScene {
	scene := &regionScene{input: input, entities: slices.Concat(open, closed), loops: slices.Clone(loops)}
	if last := k.scene.Load(); last != nil && last.equal(scene) {
		return last
	}
	k.scene.Store(scene)
	return scene
}

// keepBuilt stores the private copy [Profile.AsBuilt] answers from. A region of the
// kept arrangement lends it the samples: nobody writes to them, and each edge owns its
// own, so the copy keeps nothing of another region alive. A union copies its samples.
func (p *Profile) keepBuilt() {
	if p.scene == nil {
		return
	}
	kept := p.kept
	p.kept = nil
	own := *p
	own.Entities = cloneSnapshotSlice(p.Entities)
	copyEdges := func(edges []BoundaryEdge, kept []geom.BoundaryEdge) []BoundaryEdge {
		out := cloneSnapshotSlice(edges)
		for i := range out {
			if kept != nil {
				out[i].Polyline = kept[i].Polyline
			} else {
				out[i].Polyline = cloneSnapshotSlice(edges[i].Polyline)
			}
		}
		return out
	}
	if kept == nil {
		kept = &geom.Region{Holes: make([][]geom.BoundaryEdge, len(p.Holes))}
	}
	own.Outer = copyEdges(p.Outer, kept.Outer)
	if p.Holes != nil {
		own.Holes = make([][]BoundaryEdge, len(p.Holes))
		for i, hole := range p.Holes {
			own.Holes[i] = copyEdges(hole, kept.Holes[i])
		}
	}
	p.built = &own
}

// AsBuilt returns a new copy of the region as [Sketch.Profiles], [Sketch.UnionProfiles],
// [ProfileSet] or [Sketch.Verify] built it, whatever the caller did to p's exported
// fields since. The copy is what a new [Sketch.Profiles] call would report for this
// region, without arranging the sketch again: AsBuilt first compares everything the
// regions were read from with the sketch as it is now.
//
// It reports false when the sketch has changed, and for a profile that has no such copy:
// a zero Profile, or one from a call that charges a budget. False says nothing about the
// region; call [Sketch.Profiles] again.
//
// A consumer that must not trust a caller's fields compares p with the copy and then
// reads the copy.
func (p *Profile) AsBuilt() (*Profile, bool) {
	if p == nil || p.sketch == nil || p.built == nil {
		return nil, false
	}
	built, s := p.built, p.sketch
	if built.revision != s.Revision() {
		return nil, false
	}
	curves, closed, open, closedEnts, err := s.regionInput(func(uint64) error { return nil })
	if err != nil {
		return nil, false
	}
	input, ok := arrangementInput(curves, closed, len(s.loops) > 0)
	if !ok || !built.scene.equal(&regionScene{input: input, entities: slices.Concat(open, closedEnts), loops: s.loops}) {
		return nil, false
	}
	out := cloneProfile(built)
	if len(built.unionRegionIndices) != 0 {
		copyWalks(out, built)
	}
	out.built = built
	return out, true
}

// copyWalks gives the edges of dst, a copy of the union src, the walks of src's edges.
// A union keeps the walk of the region each edge came from, so that a junction of two
// regions is not taken for one of a single boundary. Edges of one walk in src share one
// in dst, and no walk is shared between the two.
func copyWalks(dst, src *Profile) {
	walks := map[*junctionWalk]*junctionWalk{nil: nil}
	copyLoop := func(dst, src []BoundaryEdge) {
		for i, edge := range src {
			walk, ok := walks[edge.junctionWalk]
			if !ok {
				own := *edge.junctionWalk
				walk = &own
				walks[edge.junctionWalk] = walk
			}
			dst[i].junctionWalk, dst[i].junctionIndex = walk, edge.junctionIndex
		}
	}
	copyLoop(dst.Outer, src.Outer)
	for i, hole := range src.Holes {
		copyLoop(dst.Holes[i], hole)
	}
}
