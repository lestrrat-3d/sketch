package sketch

import "math"

// Frozen copy: sketch, variable slices, point/entity slices, point map and
// objects, three entity maps, entity objects, and three seal slots per entity.
const snapshotFrozenRecords = 1 + 2*snapshotMaxVariables + snapshotMaxPoints + snapshotMaxEntities +
	2*(snapshotMaxPoints+1) + 7*snapshotMaxEntities

// frozenSketch owns every field the arrangement reads. The caller's budget
// may mutate the original sketch while this copy is being used.
func (scene *snapshotScene) frozenSketch(m *profileSnapshotMeter) (*Sketch, map[Entity]Entity, error) {
	if err := m.charge(2048, snapshotFrozenRecords, 1<<20); err != nil {
		return nil, nil, err
	}
	frozen := &Sketch{
		vars: make([]float64, len(scene.variables)), fixed: make([]bool, len(scene.fixed)),
		points: make([]*Point, 0, len(scene.points)-1), ents: make([]Entity, 0, len(scene.entities)),
		entUIDs: make(map[Entity]uint64, len(scene.entities)), refSeals: make(map[Entity][]*Point, len(scene.entities)),
	}
	copy(frozen.fixed, scene.fixed)
	for i, value := range scene.variables {
		if err := m.contextErr(); err != nil {
			return nil, nil, err
		}
		frozen.vars[i] = math.Float64frombits(value)
	}
	points := make(map[*Point]*Point, len(scene.points))
	for i, p := range scene.points {
		if err := m.contextErr(); err != nil {
			return nil, nil, err
		}
		q := &Point{s: frozen, xi: p.xi, yi: p.yi, id: p.id, construction: p.construction, refState: p.ref}
		points[p.point] = q
		if i == 0 {
			frozen.origin = q
		} else {
			frozen.points = append(frozen.points, q)
		}
	}
	original := make(map[Entity]Entity, len(scene.entities))
	for _, e := range scene.entities {
		if err := m.contextErr(); err != nil {
			return nil, nil, err
		}
		var entity Entity
		switch e.kind {
		case 1:
			entity = &Line{s: frozen, Start: points[e.points[0]], End: points[e.points[1]], id: e.id,
				construction: e.construction, refState: e.ref}
		case 2:
			entity = &Arc{s: frozen, Center: points[e.points[0]], Start: points[e.points[1]], End: points[e.points[2]], id: e.id,
				construction: e.construction, refState: e.ref}
		case 3:
			entity = &Circle{s: frozen, Center: points[e.points[0]], ri: e.radius, id: e.id,
				construction: e.construction, refState: e.ref}
		default:
			return nil, nil, ErrSnapshotScene
		}
		frozen.ents = append(frozen.ents, entity)
		frozen.entUIDs[entity] = e.uid
		original[entity] = e.entity
		if e.ref.reference {
			seal := make([]*Point, e.sealLen)
			for i := range seal {
				seal[i] = points[e.seal[i]]
			}
			frozen.refSeals[entity] = seal
		}
	}
	return frozen, original, nil
}

// publishFrozenProfile restores original entity handles without reading live
// geometry. Its private junction witnesses still refer to the frozen result.
func (scene *snapshotScene) publishFrozenProfile(m *profileSnapshotMeter, profile *Profile,
	original map[Entity]Entity) (*Profile, error) {
	out, err := cloneSnapshotProfile(m, profile)
	if err != nil {
		return nil, err
	}
	var witnesses uint64
	countWitnesses := func(edges []BoundaryEdge) error {
		for i, edge := range edges {
			if i%256 == 0 {
				if err := m.contextErr(); err != nil {
					return err
				}
			}
			if edge.snapshot != nil {
				witnesses++
			}
		}
		return nil
	}
	if err := countWitnesses(out.Outer); err != nil {
		return nil, err
	}
	for _, hole := range out.Holes {
		if err := countWitnesses(hole); err != nil {
			return nil, err
		}
	}
	if err := m.charge(witnesses, witnesses, witnesses*256); err != nil {
		return nil, err
	}
	out.sketch = scene.owner
	for i, entity := range out.Entities {
		mapped, ok := original[entity]
		if !ok {
			return nil, ErrSnapshotScene
		}
		out.Entities[i] = mapped
	}
	mapEdges := func(edges []BoundaryEdge) error {
		for i := range edges {
			if err := m.contextErr(); err != nil {
				return err
			}
			edge := &edges[i]
			mapped, ok := original[edge.Entity]
			if !ok {
				return ErrSnapshotScene
			}
			edge.Entity, edge.sketch = mapped, scene.owner
			if edge.sourceEntity != nil {
				mapped, ok = original[edge.sourceEntity]
				if !ok {
					return ErrSnapshotScene
				}
				edge.sourceEntity = mapped
			}
			if edge.snapshot != nil {
				snapshot := *edge.snapshot
				mapped, ok = original[snapshot.entity]
				if !ok {
					return ErrSnapshotScene
				}
				snapshot.entity = mapped
				edge.snapshot = &snapshot
			}
		}
		return nil
	}
	if err := mapEdges(out.Outer); err != nil {
		return nil, err
	}
	for _, hole := range out.Holes {
		if err := mapEdges(hole); err != nil {
			return nil, err
		}
	}
	return out, nil
}
