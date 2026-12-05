package geom

import "math"

const (
	boundedSnapshotMaxCurves = 64
	// Scene, two copies of each input slot, three point-map entries and point
	// objects per curve, and one copied curve object.
	boundedSnapshotCaptureRecords = 1 + 9*boundedSnapshotMaxCurves
)

type frozenBoundedScene struct {
	open, originalOpen     []Curve
	closed, originalClosed []ClosedCurve
	points                 map[*Point]*Point
}

// freezeBoundedScene copies the admitted geometry and preserves point sharing.
// The caller reserves this bounded copy before any input member is read.
func freezeBoundedScene(curves []Curve, closed []ClosedCurve) (*frozenBoundedScene, error) {
	out := &frozenBoundedScene{open: make([]Curve, len(curves)), closed: make([]ClosedCurve, len(closed)),
		originalOpen: make([]Curve, len(curves)), originalClosed: make([]ClosedCurve, len(closed)),
		points: make(map[*Point]*Point, 3*len(curves)+len(closed))}
	copy(out.originalOpen, curves)
	copy(out.originalClosed, closed)
	point := func(p *Point) *Point {
		if p == nil {
			return nil
		}
		if q, ok := out.points[p]; ok {
			return q
		}
		q := &Point{X: p.X, Y: p.Y}
		out.points[p] = q
		return q
	}
	for i, curve := range curves {
		switch c := curve.(type) {
		case *Line:
			if c == nil {
				return nil, ErrArrangementLimit
			}
			out.open[i] = &Line{Start: point(c.Start), End: point(c.End)}
		case *Arc:
			if c == nil {
				return nil, ErrArrangementLimit
			}
			out.open[i] = &Arc{Center: point(c.Center), Start: point(c.Start), End: point(c.End)}
		default:
			return nil, ErrArrangementLimit
		}
	}
	for i, curve := range closed {
		circle, ok := curve.(*Circle)
		if !ok || circle == nil {
			return nil, ErrArrangementLimit
		}
		out.closed[i] = &Circle{Center: point(circle.Center), Radius: circle.Radius}
	}
	return out, nil
}

func (f *frozenBoundedScene) matches(curves []Curve, closed []ClosedCurve) bool {
	if len(curves) != len(f.open) || len(closed) != len(f.closed) {
		return false
	}
	point := func(original, copy *Point) bool {
		return original != nil && copy != nil && f.points[original] == copy &&
			math.Float64bits(original.X) == math.Float64bits(copy.X) &&
			math.Float64bits(original.Y) == math.Float64bits(copy.Y)
	}
	for i, original := range f.originalOpen {
		switch old := original.(type) {
		case *Line:
			current, ok := curves[i].(*Line)
			copy, copyOK := f.open[i].(*Line)
			if !ok || !copyOK || copy == nil || current != old || !point(current.Start, copy.Start) || !point(current.End, copy.End) {
				return false
			}
		case *Arc:
			current, ok := curves[i].(*Arc)
			copy, copyOK := f.open[i].(*Arc)
			if !ok || !copyOK || copy == nil || current != old || !point(current.Center, copy.Center) || !point(current.Start, copy.Start) || !point(current.End, copy.End) {
				return false
			}
		default:
			return false
		}
	}
	for i, original := range f.originalClosed {
		old, oldOK := original.(*Circle)
		current, ok := closed[i].(*Circle)
		copy, copyOK := f.closed[i].(*Circle)
		if !oldOK || old == nil || !ok || !copyOK || copy == nil || current != old || !point(current.Center, copy.Center) ||
			math.Float64bits(current.Radius) != math.Float64bits(copy.Radius) {
			return false
		}
	}
	return true
}
