package exactline

import "bytes"

// Point is an exact rational point.
type Point struct{ X, Y Rational }

// Line is a directed source line.
type Line struct {
	ID         uint64
	Start, End Point
}

// Loop contains an ordered closed walk of directed lines.
type Loop struct {
	ID    uint64
	Lines []Line
}

// Source contains the loops of one even-odd source.
type Source struct {
	ID    uint64
	Loops []Loop
}

// Scene is borrowed during a snapshot or authentication call. Its slices
// must not be changed until the call returns, including from context methods.
type Scene struct{ Sources []Source }

// Snapshot owns a canonical private copy of a scene. Do not copy a Snapshot.
type Snapshot struct {
	owner    *Operation
	scene    Scene
	segments []Segment
	events   []PointEvent
	extended bool
	bytes    uint64
	closed   bool
}

type sceneSize struct {
	sources, loops, lines, magnitude uint64
}

func (s sceneSize) reservation() uint64 {
	return 128 + 32*s.sources + 32*s.loops + 192*s.lines + s.magnitude
}

func rationals(l *Line) [4]*Rational {
	return [4]*Rational{&l.Start.X, &l.Start.Y, &l.End.X, &l.End.Y}
}

func (o *Operation) preflight(in Scene) (sceneSize, error) {
	var size sceneSize
	if len(in.Sources) == 0 {
		return size, ErrInvalid
	}
	if len(in.Sources) > 256 {
		return size, o.limit()
	}
	size.sources = uint64(len(in.Sources))
	for i := range in.Sources {
		if err := o.charge(1, 0); err != nil {
			return sceneSize{}, err
		}
		src := &in.Sources[i]
		if len(src.Loops) == 0 {
			return sceneSize{}, ErrInvalid
		}
		if uint64(len(src.Loops)) > 8192-size.loops {
			return sceneSize{}, o.limit()
		}
		size.loops += uint64(len(src.Loops))
		for j := range src.Loops {
			if err := o.charge(1, 0); err != nil {
				return sceneSize{}, err
			}
			loop := &src.Loops[j]
			if len(loop.Lines) < 3 {
				return sceneSize{}, ErrInvalid
			}
			if uint64(len(loop.Lines)) > 32768-size.lines {
				return sceneSize{}, o.limit()
			}
			size.lines += uint64(len(loop.Lines))
			for k := range loop.Lines {
				if err := o.charge(1, 0); err != nil {
					return sceneSize{}, err
				}
				for _, r := range rationals(&loop.Lines[k]) {
					if len(r.Numerator) > inputBits/8 || len(r.Denominator) > inputBits/8 {
						return sceneSize{}, o.limit()
					}
					size.magnitude += uint64(len(r.Numerator) + len(r.Denominator))
				}
			}
		}
	}
	return size, nil
}

func (o *Operation) copyMagnitude(src []byte) ([]byte, error) {
	dst := make([]byte, len(src))
	for at := 0; at < len(src); {
		n := min(256, len(src)-at)
		if err := o.charge(uint64(n), 0); err != nil {
			return nil, err
		}
		copy(dst[at:at+n], src[at:at+n])
		at += n
	}
	return dst, nil
}

func (o *Operation) copyScene(in Scene, size sceneSize) (Scene, error) {
	count := size.sources + size.loops + size.lines
	if err := o.charge(count, count); err != nil {
		return Scene{}, err
	}
	out := Scene{Sources: make([]Source, len(in.Sources))}
	for i := range in.Sources {
		inSource := &in.Sources[i]
		outSource := &out.Sources[i]
		outSource.ID = inSource.ID
		outSource.Loops = make([]Loop, len(inSource.Loops))
		for j := range inSource.Loops {
			inLoop := &inSource.Loops[j]
			outLoop := &outSource.Loops[j]
			outLoop.ID = inLoop.ID
			outLoop.Lines = make([]Line, len(inLoop.Lines))
			for k := range inLoop.Lines {
				if err := o.charge(1, 0); err != nil {
					return Scene{}, err
				}
				inLine := &inLoop.Lines[k]
				outLine := &outLoop.Lines[k]
				outLine.ID = inLine.ID
				from, to := rationals(inLine), rationals(outLine)
				for n := range from {
					to[n].Negative = from[n].Negative
					var err error
					to[n].Numerator, err = o.copyMagnitude(from[n].Numerator)
					if err != nil {
						return Scene{}, err
					}
					to[n].Denominator, err = o.copyMagnitude(from[n].Denominator)
					if err != nil {
						return Scene{}, err
					}
				}
			}
		}
	}
	return out, nil
}

func (o *Operation) equalBytes(a, b []byte) (bool, error) {
	if len(a) != len(b) {
		return false, nil
	}
	for at := 0; at < len(a); {
		n := min(256, len(a)-at)
		if err := o.charge(uint64(n), 0); err != nil {
			return false, err
		}
		if !bytes.Equal(a[at:at+n], b[at:at+n]) {
			return false, nil
		}
		at += n
	}
	return true, nil
}

func (o *Operation) sameRational(a, b Rational) (bool, error) {
	if a.Negative != b.Negative {
		return false, nil
	}
	equal, err := o.equalBytes(a.Numerator, b.Numerator)
	if err != nil || !equal {
		return equal, err
	}
	return o.equalBytes(a.Denominator, b.Denominator)
}

func (o *Operation) samePoint(a, b Point) (bool, error) {
	equal, err := o.sameRational(a.X, b.X)
	if err != nil || !equal {
		return equal, err
	}
	return o.sameRational(a.Y, b.Y)
}

func (o *Operation) normalize(in Scene) error {
	for i := range in.Sources {
		if err := o.charge(1, 0); err != nil {
			return err
		}
		src := &in.Sources[i]
		for previous := 0; previous < i; previous++ {
			if err := o.charge(1, 0); err != nil {
				return err
			}
			if in.Sources[previous].ID == src.ID {
				return ErrInvalid
			}
		}
		for j := range src.Loops {
			if err := o.charge(1, 0); err != nil {
				return err
			}
			loop := &src.Loops[j]
			for previous := 0; previous < j; previous++ {
				if err := o.charge(1, 0); err != nil {
					return err
				}
				if src.Loops[previous].ID == loop.ID {
					return ErrInvalid
				}
			}
			for k := range loop.Lines {
				line := &loop.Lines[k]
				if err := o.charge(1, 0); err != nil {
					return err
				}
				for previousLoop := 0; previousLoop <= j; previousLoop++ {
					end := len(src.Loops[previousLoop].Lines)
					if previousLoop == j {
						end = k
					}
					for previousLine := 0; previousLine < end; previousLine++ {
						if err := o.charge(1, 0); err != nil {
							return err
						}
						if src.Loops[previousLoop].Lines[previousLine].ID == line.ID {
							return ErrInvalid
						}
					}
				}
				for _, r := range rationals(line) {
					c, err := o.canonical(*r)
					if err != nil {
						return err
					}
					*r = c
				}
			}
			for k := range loop.Lines {
				if err := o.charge(1, 0); err != nil {
					return err
				}
				line, next := loop.Lines[k], loop.Lines[(k+1)%len(loop.Lines)]
				zero, err := o.samePoint(line.Start, line.End)
				if err != nil {
					return err
				}
				closed, err := o.samePoint(line.End, next.Start)
				if err != nil {
					return err
				}
				if zero || !closed {
					return ErrInvalid
				}
			}
		}
	}
	return nil
}

func (o *Operation) capture(in Scene) (Scene, uint64, error) {
	size, err := o.preflight(in)
	if err != nil {
		return Scene{}, 0, err
	}
	raw := size.reservation()
	// The second reservation covers canonical magnitude copies and arithmetic scratch.
	extra := size.magnitude + 16384
	if err := o.reserve(raw); err != nil {
		return Scene{}, 0, err
	}
	if err := o.reserve(extra); err != nil {
		o.usage.Bytes -= raw
		return Scene{}, 0, err
	}
	captured, err := o.copyScene(in, size)
	if err == nil {
		err = o.normalize(captured)
	}
	o.usage.Bytes -= extra
	if err != nil {
		o.usage.Bytes -= raw
		return Scene{}, 0, err
	}
	return captured, raw, nil
}

// NewSnapshot captures and seals the supplied exact scene.
func (o *Operation) NewSnapshot(in Scene) (*Snapshot, error) {
	if err := o.enter(true); err != nil {
		return nil, err
	}
	defer o.leave()
	scene, size, err := o.capture(in)
	if err != nil {
		return nil, err
	}
	if err := o.check(); err != nil {
		o.usage.Bytes -= size
		return nil, err
	}
	o.outstanding++
	return &Snapshot{owner: o, scene: scene, bytes: size}, nil
}

// Authenticate compares every canonical source, loop, line and endpoint.
func (s *Snapshot) Authenticate(in Scene) error {
	if s == nil || s.owner == nil {
		return ErrInvalid
	}
	o := s.owner
	if err := o.enter(true); err != nil {
		return err
	}
	defer o.leave()
	if s.closed {
		return ErrClosed
	}
	if s.extended {
		return ErrInvalid
	}
	return s.authenticateLocked(in)
}

func (s *Snapshot) authenticateLocked(in Scene) error {
	o := s.owner
	other, size, err := o.capture(in)
	if err != nil {
		return err
	}
	defer func() { o.usage.Bytes -= size }()
	if len(other.Sources) != len(s.scene.Sources) {
		return ErrInvalid
	}
	for i := range other.Sources {
		a, b := &other.Sources[i], &s.scene.Sources[i]
		if a.ID != b.ID || len(a.Loops) != len(b.Loops) {
			return ErrInvalid
		}
		for j := range a.Loops {
			x, y := &a.Loops[j], &b.Loops[j]
			if x.ID != y.ID || len(x.Lines) != len(y.Lines) {
				return ErrInvalid
			}
			for k := range x.Lines {
				if err := o.charge(1, 0); err != nil {
					return err
				}
				u, v := x.Lines[k], y.Lines[k]
				if u.ID != v.ID {
					return ErrInvalid
				}
				start, err := o.samePoint(u.Start, v.Start)
				if err != nil {
					return err
				}
				end, err := o.samePoint(u.End, v.End)
				if err != nil {
					return err
				}
				if !start || !end {
					return ErrInvalid
				}
			}
		}
	}
	return o.check()
}

// Close invalidates the snapshot and releases its logical storage reservation.
func (s *Snapshot) Close() error {
	if s == nil {
		return nil
	}
	o := s.owner
	if o == nil {
		return ErrInvalid
	}
	if err := o.enter(false); err != nil {
		if err == ErrClosed && s.closed {
			return nil
		}
		return err
	}
	defer o.leave()
	if !s.closed {
		s.scene = Scene{}
		s.segments = nil
		s.events = nil
		o.usage.Bytes -= s.bytes
		o.outstanding--
		s.closed = true
	}
	return nil
}
