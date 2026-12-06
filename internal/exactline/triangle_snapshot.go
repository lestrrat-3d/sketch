package exactline

// Segment is one directed open cut and its caller-provided provenance label.
type Segment struct {
	ID, Label  uint64
	Start, End Point
}

// TriangleScene combines triangle outlines and open cuts. Point events are
// refused until their complete source-incidence contract is implemented.
type TriangleScene struct {
	Outlines Scene
	Segments []Segment
	Events   []PointEvent
}

func (o *Operation) captureSegments(in []Segment) ([]Segment, uint64, error) {
	if len(in) > 32768 {
		return nil, 0, o.limit()
	}
	var magnitude uint64
	for i := range in {
		if err := o.charge(1, 0); err != nil {
			return nil, 0, err
		}
		line := Line{Start: in[i].Start, End: in[i].End}
		for _, r := range rationals(&line) {
			if len(r.Numerator) > inputBits/8 || len(r.Denominator) > inputBits/8 {
				return nil, 0, o.limit()
			}
			magnitude += uint64(len(r.Numerator) + len(r.Denominator))
		}
	}
	amount := uint64(128+len(in)*192) + 2*magnitude + 16384
	if err := o.reserve(amount); err != nil {
		return nil, 0, err
	}
	ok := false
	defer func() {
		if !ok {
			o.usage.Bytes -= amount
		}
	}()
	if err := o.charge(uint64(len(in)), uint64(len(in))); err != nil {
		return nil, 0, err
	}
	out := make([]Segment, len(in))
	for i, input := range in {
		for j := 0; j < i; j++ {
			if err := o.charge(1, 0); err != nil {
				return nil, 0, err
			}
			if input.ID == in[j].ID {
				return nil, 0, ErrInvalid
			}
		}
		out[i].ID, out[i].Label = input.ID, input.Label
		from := Line{Start: input.Start, End: input.End}
		to := Line{}
		for k, r := range rationals(&from) {
			n, err := o.copyMagnitude(r.Numerator)
			if err != nil {
				return nil, 0, err
			}
			d, err := o.copyMagnitude(r.Denominator)
			if err != nil {
				return nil, 0, err
			}
			canonical, err := o.canonical(Rational{Negative: r.Negative, Numerator: n, Denominator: d})
			if err != nil {
				return nil, 0, err
			}
			*rationals(&to)[k] = canonical
		}
		out[i].Start, out[i].End = to.Start, to.End
		equal, err := o.samePoint(to.Start, to.End)
		if err != nil {
			return nil, 0, err
		}
		if equal {
			return nil, 0, ErrInvalid
		}
	}
	if err := o.check(); err != nil {
		return nil, 0, err
	}
	ok = true
	return out, amount, nil
}

// NewTriangleSnapshot copies an ordered triangle and open-segment scene.
// It refuses point events and does not publish an arrangement.
func (o *Operation) NewTriangleSnapshot(in TriangleScene) (*Snapshot, error) {
	if err := o.enter(true); err != nil {
		return nil, err
	}
	defer o.leave()
	scene, size, err := o.capture(in.Outlines)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			o.usage.Bytes -= size
		}
	}()
	for _, source := range scene.Sources {
		if len(source.Loops) != 1 || len(source.Loops[0].Lines) != 3 {
			return nil, ErrInvalid
		}
		lines := source.Loops[0].Lines
		sign, err := o.orientationPoints(lines[0].Start, lines[1].Start, lines[2].Start)
		if err != nil {
			return nil, err
		}
		if sign == 0 {
			return nil, ErrInvalid
		}
	}
	segments, n, err := o.captureSegments(in.Segments)
	if err != nil {
		return nil, err
	}
	events, eventBytes, err := o.captureEvents(in.Events, scene, segments)
	if err != nil {
		o.usage.Bytes -= n
		return nil, err
	}
	if err := o.check(); err != nil {
		o.usage.Bytes -= n
		o.usage.Bytes -= eventBytes
		return nil, err
	}
	o.outstanding++
	keep = true
	return &Snapshot{owner: o, scene: scene, segments: segments, events: events, extended: true, bytes: size + n + eventBytes}, nil
}

// AuthenticateTriangle compares every directed outline, segment and label.
func (s *Snapshot) AuthenticateTriangle(in TriangleScene) error {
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
	if !s.extended {
		return ErrInvalid
	}
	if err := s.authenticateLocked(in.Outlines); err != nil {
		return err
	}
	other, size, err := o.captureSegments(in.Segments)
	if err != nil {
		return err
	}
	defer func() { o.usage.Bytes -= size }()
	if len(other) != len(s.segments) {
		return ErrInvalid
	}
	for i, a := range other {
		b := s.segments[i]
		if a.ID != b.ID || a.Label != b.Label {
			return ErrInvalid
		}
		equal, err := o.samePoint(a.Start, b.Start)
		if err != nil {
			return err
		}
		if !equal {
			return ErrInvalid
		}
		equal, err = o.samePoint(a.End, b.End)
		if err != nil {
			return err
		}
		if !equal {
			return ErrInvalid
		}
	}
	return s.authenticateEvents(in.Events)
}

// SegmentCount returns the number of captured open segments.
func (s *Snapshot) SegmentCount() (int, error) {
	if s == nil || s.owner == nil {
		return 0, ErrInvalid
	}
	o := s.owner
	if err := o.enter(true); err != nil {
		return 0, err
	}
	defer o.leave()
	if s.closed {
		return 0, ErrClosed
	}
	if !s.extended {
		return 0, ErrInvalid
	}
	return len(s.segments), o.check()
}

// Segment returns copied exact coordinates and provenance for one open cut.
func (s *Snapshot) Segment(index int) (Segment, error) {
	if s == nil || s.owner == nil {
		return Segment{}, ErrInvalid
	}
	o := s.owner
	if err := o.enter(true); err != nil {
		return Segment{}, err
	}
	defer o.leave()
	if s.closed {
		return Segment{}, ErrClosed
	}
	if !s.extended || index < 0 || index >= len(s.segments) {
		return Segment{}, ErrInvalid
	}
	input := s.segments[index]
	n := pointBytes(input.Start) + pointBytes(input.End)
	if err := o.reserve(n); err != nil {
		return Segment{}, err
	}
	defer func() { o.usage.Bytes -= n }()
	from := Line{Start: input.Start, End: input.End}
	out := Line{}
	for i, r := range rationals(&from) {
		n, err := o.copyMagnitude(r.Numerator)
		if err != nil {
			return Segment{}, err
		}
		d, err := o.copyMagnitude(r.Denominator)
		if err != nil {
			return Segment{}, err
		}
		*rationals(&out)[i] = Rational{Negative: r.Negative, Numerator: n, Denominator: d}
	}
	if err := o.check(); err != nil {
		return Segment{}, err
	}
	return Segment{ID: input.ID, Label: input.Label, Start: out.Start, End: out.End}, nil
}
