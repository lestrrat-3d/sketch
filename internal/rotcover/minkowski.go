package rotcover

import "github.com/lestrrat-3d/sketch/internal/coverarith"

// Minkowski sums two convex polygons by merging their edge directions. The
// first input must be a strictly convex counterclockwise polygon with 3 to
// 8192 vertices; the second must be a strictly convex counterclockwise polygon
// with 3 to 512 vertices, or a single point. Neither polygon repeats its
// first point. Convexity and ordering are caller preconditions.
//
// Scratch and output must each hold len(a)+len(b) points and must not overlap
// each other or either input. The caller reserves their storage in w. Scratch
// may change on error; output changes only on success and inputs never change.
// Values belong to w. On error, records created by this call are rewound.
func Minkowski(w *coverarith.Workspace, a, b, scratch, output []Point) (int, error) {
	if w == nil || len(a) < 3 || len(a) > maxHullCandidates ||
		(len(b) != 1 && (len(b) < 3 || len(b) > maxDiskNormals)) ||
		len(scratch) < len(a)+len(b) || len(output) < len(a)+len(b) {
		return 0, coverarith.ErrInvalid
	}
	mark := w.Mark()
	n, err := minkowski(w, a, b, scratch, output)
	if err != nil {
		_ = w.Rewind(mark)
		return 0, err
	}
	return n, nil
}

func minkowski(w *coverarith.Workspace, a, b, scratch, output []Point) (int, error) {
	first, err := lowestPoint(w, a)
	if err != nil {
		return 0, err
	}
	second, err := lowestPoint(w, b)
	if err != nil {
		return 0, err
	}
	c := &diskCalc{w: w}
	zero := c.integer(0)
	i, j, count := 0, 0, 0
	for i < len(a) || (len(b) > 1 && j < len(b)) {
		if err := w.Charge(1); err != nil {
			return 0, err
		}
		p, q := a[(first+i)%len(a)], b[(second+j)%len(b)]
		x, y := c.add(p.X, q.X), c.add(p.Y, q.Y)
		if c.err != nil {
			return 0, c.err
		}
		scratch[count] = Point{X: x, Y: y}
		count++
		if len(b) == 1 || j == len(b) {
			i++
			continue
		}
		if i == len(a) {
			j++
			continue
		}
		pnext, qnext := a[(first+i+1)%len(a)], b[(second+j+1)%len(b)]
		mark := w.Mark()
		dx1, dy1 := c.sub(pnext.X, p.X), c.sub(pnext.Y, p.Y)
		dx2, dy2 := c.sub(qnext.X, q.X), c.sub(qnext.Y, q.Y)
		half1, half2 := directionHalf(c, dx1, dy1, zero), directionHalf(c, dx2, dy2, zero)
		sign := 0
		if half1 < half2 {
			sign = 1
		} else if half1 > half2 {
			sign = -1
		} else {
			cross := c.sub(c.mul(dx1, dy2), c.mul(dy1, dx2))
			sign = c.compare(cross, zero)
		}
		if c.err != nil {
			return 0, c.err
		}
		if err := w.Rewind(mark); err != nil {
			return 0, err
		}
		if sign >= 0 {
			i++
		}
		if sign <= 0 {
			j++
		}
	}
	return publishHull(w, scratch[:count], output)
}

func directionHalf(c *diskCalc, x, y, zero coverarith.Value) int {
	ySign := c.compare(y, zero)
	if ySign > 0 || (ySign == 0 && c.compare(x, zero) >= 0) {
		return 0
	}
	return 1
}

func lowestPoint(w *coverarith.Workspace, points []Point) (int, error) {
	best := 0
	for i, p := range points {
		if err := w.Charge(1); err != nil {
			return 0, err
		}
		if _, err := w.Compare(p.X, p.X); err != nil {
			return 0, err
		}
		y, err := w.Compare(p.Y, points[best].Y)
		if err != nil {
			return 0, err
		}
		if y < 0 {
			best = i
		} else if y == 0 {
			x, err := w.Compare(p.X, points[best].X)
			if err != nil {
				return 0, err
			}
			if x < 0 {
				best = i
			}
		}
	}
	return best, nil
}
