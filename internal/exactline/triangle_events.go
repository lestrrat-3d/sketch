package exactline

// EventRefKind identifies a local triangle, edge or open segment incidence.
type EventRefKind uint8

const (
	EventTriangle EventRefKind = iota + 1
	EventEdge
	EventSegment
)

// EventRef identifies a captured local source. Segment references use LineID;
// triangle references use SourceID; edge references use both fields.
type EventRef struct {
	Kind             EventRefKind
	SourceID, LineID uint64
}

// EventProvenance is an opaque external source-pair occurrence supplied by the caller.
type EventProvenance struct{ First, Second, Occurrence uint64 }

// PointEvent is one exact contact and its ordered local and external incidences.
type PointEvent struct {
	ID         uint64
	Point      Point
	References []EventRef
	Provenance []EventProvenance
}

func (o *Operation) pointOnLine(a, b, p Point) (bool, error) {
	sign, err := o.orientationPoints(a, b, p)
	if err != nil {
		return false, err
	}
	if sign != 0 {
		return false, nil
	}
	for _, triple := range [][3]Rational{{a.X, b.X, p.X}, {a.Y, b.Y, p.Y}} {
		x, err := o.compareAnyRational(triple[0], triple[2])
		if err != nil {
			return false, err
		}
		y, err := o.compareAnyRational(triple[2], triple[1])
		if err != nil {
			return false, err
		}
		if x*y < 0 {
			return false, nil
		}
	}
	return true, nil
}

func (o *Operation) eventReference(scene Scene, segments []Segment, point Point, ref EventRef) error {
	if ref.Kind == EventSegment {
		if ref.SourceID != 0 {
			return ErrInvalid
		}
		for _, s := range segments {
			if err := o.charge(1, 0); err != nil {
				return err
			}
			if s.ID == ref.LineID {
				ok, err := o.pointOnLine(s.Start, s.End, point)
				if err != nil {
					return err
				}
				if !ok {
					return ErrInvalid
				}
				return nil
			}
		}
		return ErrInvalid
	}
	if ref.Kind != EventTriangle && ref.Kind != EventEdge {
		return ErrInvalid
	}
	for _, src := range scene.Sources {
		if err := o.charge(1, 0); err != nil {
			return err
		}
		if src.ID != ref.SourceID {
			continue
		}
		lines := src.Loops[0].Lines
		if ref.Kind == EventEdge {
			for _, line := range lines {
				if line.ID == ref.LineID {
					ok, err := o.pointOnLine(line.Start, line.End, point)
					if err != nil {
						return err
					}
					if !ok {
						return ErrInvalid
					}
					return nil
				}
			}
			return ErrInvalid
		}
		if ref.LineID != 0 {
			return ErrInvalid
		}
		orient, err := o.orientationPoints(lines[0].Start, lines[1].Start, lines[2].Start)
		if err != nil {
			return err
		}
		for _, line := range lines {
			sign, err := o.orientationPoints(line.Start, line.End, point)
			if err != nil {
				return err
			}
			if sign != 0 && sign != orient {
				return ErrInvalid
			}
		}
		return nil
	}
	return ErrInvalid
}

func (o *Operation) captureEvents(in []PointEvent, scene Scene, segments []Segment) ([]PointEvent, uint64, error) {
	if len(in) > 32768 {
		return nil, 0, o.limit()
	}
	var total, magnitude uint64
	for _, event := range in {
		if err := o.charge(1, 0); err != nil {
			return nil, 0, err
		}
		if len(event.References) == 0 || len(event.Provenance) == 0 {
			return nil, 0, ErrInvalid
		}
		if len(event.References) > 32768 || len(event.Provenance) > 32768 {
			return nil, 0, o.limit()
		}
		total += uint64(len(event.References) + len(event.Provenance))
		if total > 32768 {
			return nil, 0, o.limit()
		}
		for _, r := range []Rational{event.Point.X, event.Point.Y} {
			if len(r.Numerator) > inputBits/8 || len(r.Denominator) > inputBits/8 {
				return nil, 0, o.limit()
			}
			magnitude += uint64(len(r.Numerator) + len(r.Denominator))
		}
	}
	amount := uint64(128+len(in)*192) + total*32 + 2*magnitude + 16384
	if err := o.reserve(amount); err != nil {
		return nil, 0, err
	}
	ok := false
	defer func() {
		if !ok {
			o.usage.Bytes -= amount
		}
	}()
	if err := o.charge(uint64(len(in))+total, uint64(len(in))+total); err != nil {
		return nil, 0, err
	}
	out := make([]PointEvent, len(in))
	for i, input := range in {
		for j := 0; j < i; j++ {
			if err := o.charge(1, 0); err != nil {
				return nil, 0, err
			}
			if in[j].ID == input.ID {
				return nil, 0, ErrInvalid
			}
		}
		out[i].ID = input.ID
		for k, r := range []Rational{input.Point.X, input.Point.Y} {
			n, err := o.copyMagnitude(r.Numerator)
			if err != nil {
				return nil, 0, err
			}
			d, err := o.copyMagnitude(r.Denominator)
			if err != nil {
				return nil, 0, err
			}
			v, err := o.canonical(Rational{Negative: r.Negative, Numerator: n, Denominator: d})
			if err != nil {
				return nil, 0, err
			}
			if k == 0 {
				out[i].Point.X = v
			} else {
				out[i].Point.Y = v
			}
		}
		out[i].References = make([]EventRef, len(input.References))
		for k, ref := range input.References {
			if err := o.charge(1, 0); err != nil {
				return nil, 0, err
			}
			if err := o.eventReference(scene, segments, out[i].Point, ref); err != nil {
				return nil, 0, err
			}
			out[i].References[k] = ref
		}
		out[i].Provenance = make([]EventProvenance, len(input.Provenance))
		for k, p := range input.Provenance {
			if err := o.charge(1, 0); err != nil {
				return nil, 0, err
			}
			out[i].Provenance[k] = p
		}
	}
	if err := o.check(); err != nil {
		return nil, 0, err
	}
	ok = true
	return out, amount, nil
}

func (s *Snapshot) authenticateEvents(in []PointEvent) error {
	o := s.owner
	other, n, err := o.captureEvents(in, s.scene, s.segments)
	if err != nil {
		return err
	}
	defer func() { o.usage.Bytes -= n }()
	if len(other) != len(s.events) {
		return ErrInvalid
	}
	for i, a := range other {
		b := s.events[i]
		if a.ID != b.ID || len(a.References) != len(b.References) || len(a.Provenance) != len(b.Provenance) {
			return ErrInvalid
		}
		equal, err := o.samePoint(a.Point, b.Point)
		if err != nil {
			return err
		}
		if !equal {
			return ErrInvalid
		}
		for k, r := range a.References {
			if err := o.charge(1, 0); err != nil {
				return err
			}
			if r != b.References[k] {
				return ErrInvalid
			}
		}
		for k, p := range a.Provenance {
			if err := o.charge(1, 0); err != nil {
				return err
			}
			if p != b.Provenance[k] {
				return ErrInvalid
			}
		}
	}
	return o.check()
}

// EventCount returns the number of captured point events.
func (s *Snapshot) EventCount() (int, error) {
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
	return len(s.events), o.check()
}

// Event returns a copied event, including its ordered incidence records.
func (s *Snapshot) Event(index int) (PointEvent, error) {
	if s == nil || s.owner == nil {
		return PointEvent{}, ErrInvalid
	}
	o := s.owner
	if err := o.enter(true); err != nil {
		return PointEvent{}, err
	}
	defer o.leave()
	if s.closed {
		return PointEvent{}, ErrClosed
	}
	if !s.extended || index < 0 || index >= len(s.events) {
		return PointEvent{}, ErrInvalid
	}
	in := s.events[index]
	n := pointBytes(in.Point) + uint64(len(in.References)+len(in.Provenance))*32
	if err := o.reserve(n); err != nil {
		return PointEvent{}, err
	}
	defer func() { o.usage.Bytes -= n }()
	out := PointEvent{ID: in.ID, References: make([]EventRef, len(in.References)), Provenance: make([]EventProvenance, len(in.Provenance))}
	for i, r := range []Rational{in.Point.X, in.Point.Y} {
		num, err := o.copyMagnitude(r.Numerator)
		if err != nil {
			return PointEvent{}, err
		}
		den, err := o.copyMagnitude(r.Denominator)
		if err != nil {
			return PointEvent{}, err
		}
		v := Rational{Negative: r.Negative, Numerator: num, Denominator: den}
		if i == 0 {
			out.Point.X = v
		} else {
			out.Point.Y = v
		}
	}
	for i, ref := range in.References {
		if err := o.charge(1, 0); err != nil {
			return PointEvent{}, err
		}
		out.References[i] = ref
	}
	for i, p := range in.Provenance {
		if err := o.charge(1, 0); err != nil {
			return PointEvent{}, err
		}
		out.Provenance[i] = p
	}
	if err := o.check(); err != nil {
		return PointEvent{}, err
	}
	return out, nil
}
