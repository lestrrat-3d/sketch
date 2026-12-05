package rotcover

import "github.com/lestrrat-3d/sketch/internal/coverarith"

const maxHullCandidates = 8192

// Point is an exact rational point in a single workspace.
type Point struct {
	X, Y coverarith.Value
}

// Hull writes the counterclockwise exact convex hull of points to output and
// returns its length. Collinear points along edges are omitted. Scratch must
// have room for four times the input length; output must fit the entire input.
// The three slices must not overlap. The caller must reserve their storage in
// w before allocating it. Scratch may change on error; output changes only on
// success. Inputs and their rational records are never changed.
func Hull(w *coverarith.Workspace, points, scratch, output []Point) (int, error) {
	if w == nil {
		return 0, coverarith.ErrInvalid
	}
	if len(points) > maxHullCandidates {
		return 0, coverarith.ErrLimit
	}
	if len(scratch) < 4*len(points) || len(output) < len(points) {
		return 0, coverarith.ErrInvalid
	}
	if err := w.Reserve(0); err != nil {
		return 0, err
	}
	n := len(points)
	if n == 0 {
		return 0, nil
	}
	a, b, stack := scratch[:n], scratch[n:2*n], scratch[2*n:4*n]
	for i := range points {
		if err := w.Charge(1); err != nil {
			return 0, err
		}
		if _, err := w.Compare(points[i].X, points[i].X); err != nil {
			return 0, err
		}
		if _, err := w.Compare(points[i].Y, points[i].Y); err != nil {
			return 0, err
		}
		a[i] = points[i]
	}
	for width := 1; width < n; width *= 2 {
		for first := 0; first < n; first += 2 * width {
			middle, end := min(first+width, n), min(first+2*width, n)
			i, j := first, middle
			for k := first; k < end; k++ {
				if err := w.Charge(1); err != nil {
					return 0, err
				}
				left := i < middle
				if left && j < end {
					cmp, err := comparePoint(w, a[i], a[j])
					if err != nil {
						return 0, err
					}
					left = cmp <= 0
				}
				if left {
					b[k] = a[i]
					i++
				} else {
					b[k] = a[j]
					j++
				}
			}
		}
		a, b = b, a
	}
	// Deduplicate in the inactive half of the sort buffer.
	unique := 0
	for i := range a {
		if unique > 0 {
			cmp, err := comparePoint(w, b[unique-1], a[i])
			if err != nil {
				return 0, err
			}
			if cmp == 0 {
				continue
			}
		}
		if err := w.Charge(1); err != nil {
			return 0, err
		}
		b[unique] = a[i]
		unique++
	}
	if unique == 1 {
		if err := w.Charge(1); err != nil {
			return 0, err
		}
		stack[0] = b[0]
		return publishHull(w, stack[:1], output)
	}
	zero, err := w.Int(0)
	if err != nil {
		return 0, err
	}
	zeroMark := w.Mark() - 1
	defer func() { _ = w.Rewind(zeroMark) }()
	count := 0
	for i := 0; i < unique; i++ {
		for count >= 2 {
			turn, err := orientation(w, stack[count-2], stack[count-1], b[i], zero)
			if err != nil {
				return 0, err
			}
			if turn > 0 {
				break
			}
			count--
		}
		if err := w.Charge(1); err != nil {
			return 0, err
		}
		stack[count] = b[i]
		count++
	}
	lower := count
	for i := unique - 2; i >= 0; i-- {
		for count > lower {
			turn, err := orientation(w, stack[count-2], stack[count-1], b[i], zero)
			if err != nil {
				return 0, err
			}
			if turn > 0 {
				break
			}
			count--
		}
		if err := w.Charge(1); err != nil {
			return 0, err
		}
		stack[count] = b[i]
		count++
	}
	return publishHull(w, stack[:count-1], output)
}

func publishHull(w *coverarith.Workspace, hull, output []Point) (int, error) {
	// Reserve every copy operation, then check cancellation before publishing.
	for remaining := len(hull); remaining > 0; {
		chunk := min(remaining, 256)
		if err := w.Charge(uint64(chunk)); err != nil {
			return 0, err
		}
		remaining -= chunk
	}
	if err := w.Reserve(0); err != nil {
		return 0, err
	}
	copy(output, hull)
	return len(hull), nil
}

func comparePoint(w *coverarith.Workspace, a, b Point) (int, error) {
	c, err := w.Compare(a.X, b.X)
	if err != nil || c != 0 {
		return c, err
	}
	return w.Compare(a.Y, b.Y)
}

func orientation(w *coverarith.Workspace, a, b, c Point, zero coverarith.Value) (int, error) {
	mark := w.Mark()
	defer func() { _ = w.Rewind(mark) }()
	ax, err := w.Sub(b.X, a.X)
	if err != nil {
		return 0, err
	}
	ay, err := w.Sub(b.Y, a.Y)
	if err != nil {
		return 0, err
	}
	bx, err := w.Sub(c.X, a.X)
	if err != nil {
		return 0, err
	}
	by, err := w.Sub(c.Y, a.Y)
	if err != nil {
		return 0, err
	}
	p, err := w.Mul(ax, by)
	if err != nil {
		return 0, err
	}
	q, err := w.Mul(ay, bx)
	if err != nil {
		return 0, err
	}
	det, err := w.Sub(p, q)
	if err != nil {
		return 0, err
	}
	return w.Compare(det, zero)
}
