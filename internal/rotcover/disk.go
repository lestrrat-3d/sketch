package rotcover

import "github.com/lestrrat-3d/sketch/internal/coverarith"

const maxDiskNormals = 512

// TangentDisk constructs an outer polygon for a disk centered at the origin.
// Every vertex is proved to lie within radius+excess of the origin. Scratch
// must contain 1024 points and output must contain 512 points. They must not
// overlap and their storage must be reserved in w before allocation. Output
// changes only on success; scratch may change on error. All resulting values
// and their intermediate records belong to w.
func TangentDisk(w *coverarith.Workspace, radius, excess coverarith.Value, scratch, output []Point) (int, error) {
	if w == nil || len(scratch) < 2*maxDiskNormals || len(output) < maxDiskNormals {
		return 0, coverarith.ErrInvalid
	}
	mark := w.Mark()
	n, err := tangentDisk(w, radius, excess, scratch, output)
	if err != nil {
		_ = w.Rewind(mark)
		return 0, err
	}
	return n, nil
}

type diskCalc struct {
	w   *coverarith.Workspace
	err error
}

func (c *diskCalc) integer(x int64) coverarith.Value {
	if c.err != nil {
		return coverarith.Value{}
	}
	v, err := c.w.Int(x)
	c.err = err
	return v
}
func (c *diskCalc) add(a, b coverarith.Value) coverarith.Value {
	if c.err != nil {
		return coverarith.Value{}
	}
	v, err := c.w.Add(a, b)
	c.err = err
	return v
}
func (c *diskCalc) sub(a, b coverarith.Value) coverarith.Value {
	if c.err != nil {
		return coverarith.Value{}
	}
	v, err := c.w.Sub(a, b)
	c.err = err
	return v
}
func (c *diskCalc) mul(a, b coverarith.Value) coverarith.Value {
	if c.err != nil {
		return coverarith.Value{}
	}
	v, err := c.w.Mul(a, b)
	c.err = err
	return v
}
func (c *diskCalc) quo(a, b coverarith.Value) coverarith.Value {
	if c.err != nil {
		return coverarith.Value{}
	}
	v, err := c.w.Quo(a, b)
	c.err = err
	return v
}
func (c *diskCalc) compare(a, b coverarith.Value) int {
	if c.err != nil {
		return 0
	}
	v, err := c.w.Compare(a, b)
	c.err = err
	return v
}

func tangentDisk(w *coverarith.Workspace, radius, excess coverarith.Value, scratch, output []Point) (int, error) {
	c := &diskCalc{w: w}
	zero, one, two := c.integer(0), c.integer(1), c.integer(2)
	radiusSign, excessSign := c.compare(radius, zero), c.compare(excess, zero)
	if c.err != nil {
		return 0, c.err
	}
	if radiusSign < 0 || excessSign <= 0 {
		return 0, coverarith.ErrInvalid
	}
	if radiusSign == 0 {
		if err := w.Charge(1); err != nil {
			return 0, err
		}
		scratch[0] = Point{X: zero, Y: zero}
		return publishHull(w, scratch[:1], output)
	}
	bound := c.add(radius, excess)
	bound = c.mul(bound, bound)
	if c.err != nil {
		return 0, c.err
	}
	normals, vertices := scratch[:maxDiskNormals], scratch[maxDiskNormals:]
	for m := 1; m <= maxDiskNormals/4; m *= 2 {
		trial := w.Mark()
		denominator := c.integer(int64(m))
		count := 0
		for quadrant := 0; quadrant < 4; quadrant++ {
			for j := 0; j < m; j++ {
				t := c.quo(c.integer(int64(j)), denominator)
				t2 := c.mul(t, t)
				den := c.add(one, t2)
				u, v := c.quo(c.sub(one, t2), den), c.quo(c.mul(two, t), den)
				switch quadrant {
				case 1:
					u, v = c.sub(zero, v), u
				case 2:
					u, v = c.sub(zero, u), c.sub(zero, v)
				case 3:
					u, v = v, c.sub(zero, u)
				}
				if c.err != nil {
					return 0, c.err
				}
				if err := w.Charge(1); err != nil {
					return 0, err
				}
				normals[count] = Point{X: u, Y: v}
				count++
			}
		}
		within := true
		for i := 0; i < count; i++ {
			a, b := normals[i], normals[(i+1)%count]
			det := c.sub(c.mul(a.X, b.Y), c.mul(a.Y, b.X))
			x := c.quo(c.mul(radius, c.sub(b.Y, a.Y)), det)
			y := c.quo(c.mul(radius, c.sub(a.X, b.X)), det)
			norm := c.add(c.mul(x, x), c.mul(y, y))
			if c.compare(norm, bound) > 0 {
				within = false
			}
			if c.err != nil {
				return 0, c.err
			}
			if err := w.Charge(1); err != nil {
				return 0, err
			}
			vertices[i] = Point{X: x, Y: y}
			if !within {
				break
			}
		}
		if within {
			return publishHull(w, vertices[:count], output)
		}
		if err := w.Rewind(trial); err != nil {
			return 0, err
		}
	}
	return 0, coverarith.ErrLimit
}
