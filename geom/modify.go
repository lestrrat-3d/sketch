package geom

import "math"

// Modification helpers operate on generic (template) geometry, producing fresh
// templates rather than mutating a sketch. They are the math layer under
// sketcher tools like trim, extend, break, fillet and chamfer: build the
// replacement templates here, then the sketch-level tools commit them with the
// Add… methods and retire the originals with RemoveEntity (adding shape-holding
// constraints as needed). They never touch a sketch.

// SplitLineAt splits l at p — assumed to lie on l — returning the two
// segments (l.Start→p and p→l.End) sharing p. l itself is not modified.
func SplitLineAt(l *Line, p *Point) (*Line, *Line) {
	return NewLine(l.Start, p), NewLine(p, l.End)
}

// SplitArcAt splits arc a at p — assumed to lie within its sweep — returning
// the two arcs (Start→p and p→End) sharing the center and p. a is not modified.
func SplitArcAt(a *Arc, p *Point) (*Arc, *Arc) {
	return NewArc(a.Center, a.Start, p), NewArc(a.Center, p, a.End)
}

// SplitCircleAt splits circle c at the two points p and q — assumed to lie on
// c — into the two complementary arcs that together cover the full circle
// (p→q and q→p, both counter-clockwise). c is not modified.
func SplitCircleAt(c *Circle, p, q *Point) (*Arc, *Arc) {
	return NewArc(c.Center, p, q), NewArc(c.Center, q, p)
}

// ExtendLineTo returns a fresh line that keeps whichever endpoint of l is not
// end and moves end to target, preserving l's start/end orientation. end must
// be l.Start or l.End; passing any other point extends from l.End.
func ExtendLineTo(l *Line, end, target *Point) *Line {
	if end == l.Start {
		return NewLine(target, l.End)
	}
	return NewLine(l.Start, target)
}

// sharedCorner identifies the endpoint pointer shared by both lines and the
// far endpoints of each. Lines must share the *Point itself, not merely have
// coincident coordinates.
func sharedCorner(l1, l2 *Line) (*Point, *Point, *Point, bool) {
	switch {
	case l1.Start == l2.Start:
		return l1.Start, l1.End, l2.End, true
	case l1.Start == l2.End:
		return l1.Start, l1.End, l2.Start, true
	case l1.End == l2.Start:
		return l1.End, l1.Start, l2.End, true
	case l1.End == l2.End:
		return l1.End, l1.Start, l2.Start, true
	}
	return nil, nil, nil, false
}

// replaceEndpoint swaps whichever endpoint of l is old for new.
func replaceEndpoint(l *Line, old, niu *Point) {
	if l.Start == old {
		l.Start = niu
		return
	}
	l.End = niu
}

// cornerInfo is the contact geometry shared by Fillet and Chamfer: the corner
// point, unit directions from the corner toward each far endpoint, the
// available leg lengths, and the cosine and sine of the corner angle (the sine
// is non-negative).
type cornerInfo struct {
	c          *Point
	u1x, u1y   float64
	u2x, u2y   float64
	len1, len2 float64
	cos, sin   float64
}

// corner analyzes the corner shared by l1 and l2. ok is false when the lines
// do not share an endpoint pointer, a leg is degenerate, or the lines are
// collinear.
func corner(l1, l2 *Line) (cornerInfo, bool) {
	c, a, b, ok := sharedCorner(l1, l2)
	if !ok {
		return cornerInfo{}, false
	}
	len1 := math.Hypot(a.X-c.X, a.Y-c.Y)
	len2 := math.Hypot(b.X-c.X, b.Y-c.Y)
	if len1 == 0 || len2 == 0 {
		return cornerInfo{}, false
	}
	ci := cornerInfo{
		c:    c,
		u1x:  (a.X - c.X) / len1,
		u1y:  (a.Y - c.Y) / len1,
		u2x:  (b.X - c.X) / len2,
		u2y:  (b.Y - c.Y) / len2,
		len1: len1,
		len2: len2,
	}
	// The explicit float64 conversions forbid fused multiply-add (arm64 fuses
	// x*y+z, amd64 does not), so the result is the same on every platform.
	cross := math.Abs(float64(ci.u1x*ci.u2y) - float64(ci.u1y*ci.u2x))
	if cross <= epsIntersect { // collinear corner: nothing to round
		return cornerInfo{}, false
	}
	ci.cos = float64(ci.u1x*ci.u2x) + float64(ci.u1y*ci.u2y)
	ci.sin = cross
	return ci, true
}

// Fillet rounds the corner where l1 and l2 share an endpoint with a tangent
// arc of radius r. Each line's shared endpoint is replaced by a fresh point
// at the arc's contact location (the original corner point is left dangling
// and the lines no longer touch); the returned arc connects the two contact
// points, sweeping counter-clockwise across the corner. ok is false when the
// lines do not share an endpoint pointer, are collinear, r is not positive,
// or r is too large for either leg.
func Fillet(l1, l2 *Line, r float64) (*Arc, bool) {
	if r <= 0 {
		return nil, false
	}
	ci, ok := corner(l1, l2)
	if !ok {
		return nil, false
	}
	// Contact distance from the corner along each leg is r/tan(θ/2). That is
	// r(1+cosθ)/sinθ, which needs no trigonometric call: math.Tan is pure Go
	// and returns 0.9999999999999998 for π/4 on arm64 but 1 on amd64, so a
	// right-angle fillet would put its contacts one ulp off the legs there.
	t := r * (1 + ci.cos) / ci.sin
	if t > ci.len1 || t > ci.len2 {
		return nil, false
	}
	// The center sits on the angle bisector, r/sin(θ/2) from the corner:
	// that is (u1+u2) scaled by r/sinθ. Exact for axis-aligned legs.
	k := r / ci.sin
	ox := ci.c.X + float64(k*(ci.u1x+ci.u2x))
	oy := ci.c.Y + float64(k*(ci.u1y+ci.u2y))

	t1 := NewPoint(ci.c.X+float64(t*ci.u1x), ci.c.Y+float64(t*ci.u1y))
	t2 := NewPoint(ci.c.X+float64(t*ci.u2x), ci.c.Y+float64(t*ci.u2y))
	replaceEndpoint(l1, ci.c, t1)
	replaceEndpoint(l2, ci.c, t2)

	center := NewPoint(ox, oy)
	arc := NewArc(center, t1, t2)
	if arc.Sweep() > math.Pi { // take the minor arc across the corner
		arc = NewArc(center, t2, t1)
	}
	return arc, true
}

// Chamfer cuts the corner where l1 and l2 share an endpoint with a straight
// line whose contact points sit d along each leg from the corner. Each line's
// shared endpoint is replaced by a fresh contact point (the original corner
// point is left dangling); the returned line connects the contacts. ok is
// false when the lines do not share an endpoint pointer, are collinear, d is
// not positive, or d exceeds either leg.
func Chamfer(l1, l2 *Line, d float64) (*Line, bool) {
	if d <= 0 {
		return nil, false
	}
	ci, ok := corner(l1, l2)
	if !ok {
		return nil, false
	}
	if d > ci.len1 || d > ci.len2 {
		return nil, false
	}
	t1 := NewPoint(ci.c.X+float64(d*ci.u1x), ci.c.Y+float64(d*ci.u1y))
	t2 := NewPoint(ci.c.X+float64(d*ci.u2x), ci.c.Y+float64(d*ci.u2y))
	replaceEndpoint(l1, ci.c, t1)
	replaceEndpoint(l2, ci.c, t2)
	return NewLine(t1, t2), true
}

// ArcThroughPoints returns the arc through start, mid and end, swept
// counter-clockwise. Its Center is a new point at the circumcenter of the three
// points. When mid lies on the counter-clockwise path from start to end, the
// returned arc's Start and End are the start and end pointers passed in;
// otherwise they are swapped (Start is end, End is start), so the arc still
// passes through mid. ok is false when a point is nil or has a non-finite
// coordinate, when two of the points coincide, or when the three points are
// collinear.
func ArcThroughPoints(start, mid, end *Point) (*Arc, bool) {
	for _, p := range []*Point{start, mid, end} {
		if p == nil || math.IsNaN(p.X) || math.IsNaN(p.Y) || math.IsInf(p.X, 0) || math.IsInf(p.Y, 0) {
			return nil, false
		}
	}
	bx, by := end.X-start.X, end.Y-start.Y
	mx, my := mid.X-start.X, mid.Y-start.Y
	lb, lm := math.Hypot(bx, by), math.Hypot(mx, my)
	cross := bx*my - by*mx
	// Coincident points make lb or lm zero (or, for mid == end, cross zero), so
	// this one test also refuses them.
	if lb == 0 || lm == 0 || math.Abs(cross) <= 1e-9*lb*lm {
		return nil, false
	}
	bb, mm := bx*bx+by*by, mx*mx+my*my
	d := 2 * cross
	center := NewPoint(start.X+(my*bb-by*mm)/d, start.Y+(bx*mm-mx*bb)/d)
	if cross < 0 { // start → mid → end runs counter-clockwise
		return NewArc(center, start, end), true
	}
	return NewArc(center, end, start), true
}
