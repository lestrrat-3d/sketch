package sketch

import (
	"math"
	"slices"
	"sync/atomic"
	"weak"

	"github.com/lestrrat-3d/sketch/geom"
)

// keptArrangement is the last arrangement an uncharged profile build made, with the
// exact input it was made from. Nobody writes either field once the value is stored
// in an [arrangementKeeper], so concurrent readers need no lock.
type keptArrangement struct {
	input       []uint64
	arrangement *geom.Arrangement
}

// arrangementKeeper holds the one kept arrangement of a sketch, weakly: the garbage
// collector may free it at any collection, and the next call then arranges again. A
// strong reference would keep the whole scene's samples alive for as long as anyone
// holds one [Profile] or [Entity], since each of them refers to its sketch. The reuse
// is for calls that follow each other closely, which rarely have a collection between.
//
// The sketch refers to it by pointer, so a Sketch value can still be copied; a copy
// shares the keeper, which is harmless because the kept value names no sketch and is
// matched on its whole input.
type arrangementKeeper struct {
	last atomic.Pointer[weak.Pointer[keptArrangement]]
	// scene is the input of the last build, held strongly: it has no samples, and the
	// profiles of repeated calls share it.
	scene atomic.Pointer[regionScene]
}

// load returns the kept arrangement, or nil when none was kept or it was collected.
func (k *arrangementKeeper) load() *keptArrangement {
	if ref := k.last.Load(); ref != nil {
		return ref.Value()
	}
	return nil
}

func (k *arrangementKeeper) store(kept *keptArrangement) {
	ref := weak.Make(kept)
	k.last.Store(&ref)
}

// arrange returns the arrangement of the given curves, reusing the kept one when the
// input is bit-identical to the input it was built from and the garbage collector has
// not freed it. The caller owns the result: it shares no writable memory with the kept
// arrangement or with any other result.
//
// The input is compared in full rather than through [Sketch.Revision], so no hash
// collision can return another drawing's regions. Every call that charges a budget
// bypasses this and arranges again. The second result is the kept arrangement with its
// input, which nobody may write to. It is nil when the sketch keeps nothing or the input
// holds a curve type [arrangementInput] does not know.
func (s *Sketch) arrange(curves []geom.Curve, closed []geom.ClosedCurve, faceGraph bool) (*geom.Arrangement, *keptArrangement) {
	var opts []geom.Option
	if faceGraph {
		opts = append(opts, geom.WithFaceGraph())
	}
	if s.kept == nil {
		return geom.Regions(curves, closed, opts...), nil
	}
	input, ok := arrangementInput(curves, closed, faceGraph)
	if ok {
		if kept := s.kept.load(); kept != nil && slices.Equal(kept.input, input) {
			return kept.arrangement.Clone(), kept
		}
	}
	arr := geom.Regions(curves, closed, opts...)
	if !ok {
		return arr, nil
	}
	kept := &keptArrangement{input: input, arrangement: arr.Clone()}
	s.kept.store(kept)
	return arr, kept
}

// arrangementInput writes everything [geom.Regions] reads from its input as one word
// list, so two inputs are the same exactly when their lists are equal. Coordinates
// and shape values are written as their float bits. Each point also carries its
// first-seen number, because curves that share a *geom.Point connect there and curves
// that only meet at equal coordinates do not. Counts precede every variable-length
// part, so no two different inputs write the same list.
//
// It reports false for a curve type it does not know, and that scene is never kept.
// A NEW CURVE TYPE NEEDS A CASE HERE to be reused.
func arrangementInput(curves []geom.Curve, closed []geom.ClosedCurve, faceGraph bool) ([]uint64, bool) {
	w := arrangementInputWriter{
		words: make([]uint64, 0, 8+8*(len(curves)+len(closed))),
		seen:  make(map[*geom.Point]uint64, len(curves)+len(closed)),
	}
	if faceGraph {
		w.word(1)
	} else {
		w.word(0)
	}
	w.word(uint64(len(curves)))
	w.word(uint64(len(closed)))
	for _, c := range curves {
		switch t := c.(type) {
		case *geom.Line:
			w.word(1)
			w.points(t.Start, t.End)
		case *geom.Arc:
			w.word(2)
			w.points(t.Center, t.Start, t.End)
		case *geom.EllipticalArc:
			w.word(3)
			w.points(t.Center, t.Start, t.End)
			w.floats(t.Rx, t.Ry, t.Rotation)
		case *geom.Conic:
			w.word(4)
			w.points(t.Start, t.Apex, t.End)
			w.floats(t.Rho)
		case *geom.Spline:
			w.word(5)
			w.points(t.Control...)
		case *geom.FitSpline:
			w.word(6)
			w.points(t.Fit...)
		case *geom.NURBS:
			w.word(7)
			w.word(uint64(t.Degree))
			w.points(t.Control...)
			w.floats(t.Knots...)
			w.floats(t.Weights...)
		default:
			return nil, false
		}
	}
	for _, c := range closed {
		switch t := c.(type) {
		case *geom.Circle:
			w.word(8)
			w.points(t.Center)
			w.floats(t.Radius)
		case *geom.Ellipse:
			w.word(9)
			w.points(t.Center)
			w.floats(t.Rx, t.Ry, t.Rotation)
		case *geom.ClosedSpline:
			w.word(10)
			w.points(t.Control...)
		default:
			return nil, false
		}
	}
	return w.words, true
}

type arrangementInputWriter struct {
	words []uint64
	seen  map[*geom.Point]uint64
}

func (w *arrangementInputWriter) word(u uint64) { w.words = append(w.words, u) }

func (w *arrangementInputWriter) floats(vs ...float64) {
	w.word(uint64(len(vs)))
	for _, v := range vs {
		w.word(math.Float64bits(v))
	}
}

func (w *arrangementInputWriter) points(ps ...*geom.Point) {
	w.word(uint64(len(ps)))
	for _, p := range ps {
		if p == nil {
			w.word(0)
			continue
		}
		n, ok := w.seen[p]
		if !ok {
			n = uint64(len(w.seen)) + 1
			w.seen[p] = n
		}
		w.word(n)
		w.word(math.Float64bits(p.X))
		w.word(math.Float64bits(p.Y))
	}
}
