package rotcover

import "github.com/lestrrat-3d/sketch/internal/coverarith"

const maxSweepIntervals = 1024

// SweepPlan contains exact inputs and bounds for evenly spaced sweep samples.
// Its values belong to the workspace that produced it.
type SweepPlan struct {
	Start, End, Step, Delta, Radius coverarith.Value
	Intervals                       int
	Clockwise                       bool
	owner                           *coverarith.Workspace
}

// PlanSweep validates an ordered strictly convex polygon and bounds its sweep.
// The polygon has 3 through 64 vertices, the angles lie in [-8, 8], their span
// is at most 6, and excess is positive. A zero sweep has zero intervals and one
// sample. Clockwise input is marked for reversal by the caller. The caller must
// reserve its own point and fixed stack storage in w. On error the returned
// plan is empty and every record created by this call is discarded.
func PlanSweep(w *coverarith.Workspace, vertices []Point, center Point, start, end, excess coverarith.Value) (SweepPlan, error) {
	if w == nil || len(vertices) < 3 || len(vertices) > 64 {
		return SweepPlan{}, coverarith.ErrInvalid
	}
	mark := w.Mark()
	plan, err := planSweep(w, vertices, center, start, end, excess)
	if err != nil {
		_ = w.Rewind(mark)
		return SweepPlan{}, err
	}
	return plan, nil
}

func planSweep(w *coverarith.Workspace, vertices []Point, center Point, start, end, excess coverarith.Value) (SweepPlan, error) {
	c := &diskCalc{w: w}
	zero, one, four := c.integer(0), c.integer(1), c.integer(4)
	eight, minusEight, six := c.integer(8), c.integer(-8), c.integer(6)
	if c.compare(excess, zero) <= 0 || c.compare(start, minusEight) < 0 || c.compare(start, eight) > 0 ||
		c.compare(end, minusEight) < 0 || c.compare(end, eight) > 0 {
		if c.err != nil {
			return SweepPlan{}, c.err
		}
		return SweepPlan{}, coverarith.ErrInvalid
	}
	if c.err != nil {
		return SweepPlan{}, c.err
	}
	if c.compare(start, end) > 0 {
		start, end = end, start
	}
	span := c.sub(end, start)
	if c.compare(span, six) > 0 {
		return SweepPlan{}, coverarith.ErrInvalid
	}
	if c.err != nil {
		return SweepPlan{}, c.err
	}
	if _, err := w.Compare(center.X, center.X); err != nil {
		return SweepPlan{}, err
	}
	if _, err := w.Compare(center.Y, center.Y); err != nil {
		return SweepPlan{}, err
	}
	for _, p := range vertices {
		if _, err := w.Compare(p.X, p.X); err != nil {
			return SweepPlan{}, err
		}
		if _, err := w.Compare(p.Y, p.Y); err != nil {
			return SweepPlan{}, err
		}
	}
	// Every other vertex must lie strictly on the same side of every edge.
	// This also rejects repeated vertices, self-intersections, and star orderings.
	side := 0
	for i := range vertices {
		j := (i + 1) % len(vertices)
		for k := range vertices {
			if err := w.Charge(1); err != nil {
				return SweepPlan{}, err
			}
			if k == i || k == j {
				continue
			}
			turn, err := orientation(w, vertices[i], vertices[j], vertices[k], zero)
			if err != nil {
				return SweepPlan{}, err
			}
			if turn == 0 || (side != 0 && turn != side) {
				return SweepPlan{}, coverarith.ErrInvalid
			}
			side = turn
		}
	}
	radius := zero
	for _, p := range vertices {
		dx, dy := c.sub(p.X, center.X), c.sub(p.Y, center.Y)
		if c.compare(dx, zero) < 0 {
			dx = c.sub(zero, dx)
		}
		if c.compare(dy, zero) < 0 {
			dy = c.sub(zero, dy)
		}
		r := c.add(dx, dy)
		if c.compare(r, radius) > 0 {
			radius = r
		}
		if c.err != nil {
			return SweepPlan{}, c.err
		}
	}
	plan := SweepPlan{Start: start, End: end, Radius: radius, Clockwise: side < 0, owner: w}
	if c.compare(span, zero) == 0 {
		if c.err != nil {
			return SweepPlan{}, c.err
		}
		plan.Step, plan.Delta = zero, zero
		return plan, nil
	}
	limit := c.quo(excess, four)
	if c.err != nil {
		return SweepPlan{}, c.err
	}
	for intervals := 1; intervals <= maxSweepIntervals; intervals *= 2 {
		trial := w.Mark()
		step := c.quo(span, c.integer(int64(intervals)))
		delta := c.quo(c.mul(radius, c.mul(step, step)), eight)
		within := c.compare(step, one) <= 0 && c.compare(delta, limit) <= 0
		if c.err != nil {
			return SweepPlan{}, c.err
		}
		if within {
			plan.Step, plan.Delta, plan.Intervals = step, delta, intervals
			if _, err := w.Compare(zero, zero); err != nil {
				return SweepPlan{}, err
			}
			return plan, nil
		}
		if err := w.Rewind(trial); err != nil {
			return SweepPlan{}, err
		}
	}
	return SweepPlan{}, coverarith.ErrLimit
}

// SampleAngle returns sample i, including both interval endpoints exactly.
func SampleAngle(w *coverarith.Workspace, plan SweepPlan, i int) (coverarith.Value, error) {
	if w == nil || w != plan.owner || i < 0 || i > plan.Intervals {
		return coverarith.Value{}, coverarith.ErrInvalid
	}
	if i == 0 {
		if _, err := w.Compare(plan.Start, plan.Start); err != nil {
			return coverarith.Value{}, err
		}
		return plan.Start, nil
	}
	if i == plan.Intervals {
		if _, err := w.Compare(plan.End, plan.End); err != nil {
			return coverarith.Value{}, err
		}
		return plan.End, nil
	}
	mark := w.Mark()
	k, err := w.Int(int64(i))
	if err != nil {
		return coverarith.Value{}, err
	}
	offset, err := w.Mul(plan.Step, k)
	if err != nil {
		_ = w.Rewind(mark)
		return coverarith.Value{}, err
	}
	angle, err := w.Add(plan.Start, offset)
	if err != nil {
		_ = w.Rewind(mark)
		return coverarith.Value{}, err
	}
	return angle, nil
}
