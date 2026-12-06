package exactline

import "unsafe"

type membershipRow struct {
	bits [4]uint64
	seen bool
}

// Membership stores even-odd source membership for the face cycles of one
// connected subdivision. It is private until the full graph contract lands.
type Membership struct {
	owner  *Operation
	faces  *FaceWalks
	rows   []membershipRow
	bytes  uint64
	closed bool
}

func (m *Membership) valid() bool {
	return !m.closed && !m.faces.closed && !m.faces.graph.closed && !m.faces.graph.snapshot.closed
}

func (m *Membership) sourceOrdinal(id uint64) (int, error) {
	for i, s := range m.faces.graph.snapshot.scene.Sources {
		if err := m.owner.charge(1, 0); err != nil {
			return 0, err
		}
		if s.ID == id {
			return i, nil
		}
	}
	return 0, ErrInvalid
}

// Classify propagates source parity from the unique exterior cycle across
// every edge, rejecting inconsistent or unreachable membership.
func (f *FaceWalks) Classify() (*Membership, error) {
	if f == nil || f.owner == nil {
		return nil, ErrInvalid
	}
	o := f.owner
	if err := o.enter(true); err != nil {
		return nil, err
	}
	defer o.leave()
	if f.closed || f.graph.closed || f.graph.snapshot.closed {
		return nil, ErrClosed
	}
	n := uint64(unsafe.Sizeof(Membership{}))
	if err := o.charge(1, 1); err != nil {
		return nil, err
	}
	if err := o.reserve(n); err != nil {
		return nil, err
	}
	m := &Membership{owner: o, faces: f, bytes: n}
	ok := false
	defer func() {
		if !ok {
			o.usage.Bytes -= m.bytes
		}
	}()
	outer := -1
	for i, c := range f.faces {
		var err error
		m.rows, err = appendAccounted(o, &m.bytes, m.rows, membershipRow{})
		if err != nil {
			return nil, err
		}
		if c.exterior {
			if outer >= 0 {
				return nil, ErrUnsupportedTopology
			}
			outer = i
		}
	}
	if outer < 0 {
		return nil, ErrUnsupportedTopology
	}
	m.rows[outer].seen = true
	var queue []int
	var temp uint64
	defer func() { o.usage.Bytes -= temp }()
	var err error
	queue, err = appendAccounted(o, &temp, queue, outer)
	if err != nil {
		return nil, err
	}
	for at := 0; at < len(queue); at++ {
		current := queue[at]
		for edge := range f.graph.edges {
			if err := o.charge(1, 0); err != nil {
				return nil, err
			}
			left := f.cycles[f.halves[2*edge].cycle].face
			right := f.cycles[f.halves[2*edge+1].cycle].face
			if left != current && right != current {
				continue
			}
			other := left
			if left == current {
				other = right
			}
			if other < 0 || other >= len(m.rows) {
				return nil, ErrInvalid
			}
			bits := m.rows[current].bits
			for _, u := range f.graph.uses {
				if err := o.charge(1, 0); err != nil {
					return nil, err
				}
				if u.edge != edge {
					continue
				}
				if u.open {
					continue
				}
				ord, err := m.sourceOrdinal(u.source)
				if err != nil {
					return nil, err
				}
				bits[ord/64] ^= uint64(1) << uint(ord%64)
			}
			if m.rows[other].seen {
				if m.rows[other].bits != bits {
					return nil, ErrUnsupportedTopology
				}
				continue
			}
			m.rows[other] = membershipRow{bits: bits, seen: true}
			queue, err = appendAccounted(o, &temp, queue, other)
			if err != nil {
				return nil, err
			}
		}
	}
	for _, r := range m.rows {
		if err := o.charge(1, 0); err != nil {
			return nil, err
		}
		if !r.seen {
			return nil, ErrUnsupportedTopology
		}
	}
	if err := o.check(); err != nil {
		return nil, err
	}
	o.outstanding++
	ok = true
	return m, nil
}

// Inside reports whether one sealed source contains the face interior.
func (m *Membership) Inside(cycle int, sourceID uint64) (bool, error) {
	if m == nil || m.owner == nil {
		return false, ErrInvalid
	}
	o := m.owner
	if err := o.enter(true); err != nil {
		return false, err
	}
	defer o.leave()
	if !m.valid() {
		return false, ErrClosed
	}
	if cycle < 0 || cycle >= len(m.rows) {
		return false, ErrInvalid
	}
	ord, err := m.sourceOrdinal(sourceID)
	if err != nil {
		return false, err
	}
	return m.rows[cycle].bits[ord/64]&(uint64(1)<<uint(ord%64)) != 0, o.check()
}

// Close invalidates membership and releases its retained logical storage.
func (m *Membership) Close() error {
	if m == nil {
		return nil
	}
	o := m.owner
	if o == nil {
		return ErrInvalid
	}
	if err := o.enter(false); err != nil {
		if err == ErrClosed && m.closed {
			return nil
		}
		return err
	}
	defer o.leave()
	if !m.closed {
		m.rows = nil
		o.usage.Bytes -= m.bytes
		o.outstanding--
		m.closed = true
	}
	return nil
}

// Selection owns a face set selected by the union of an active source set.
type Selection struct {
	owner      *Operation
	membership *Membership
	selected   []bool
	bytes      uint64
	closed     bool
}

// SelectActive seals the bounded faces contained by at least one named source.
func (m *Membership) SelectActive(sourceIDs []uint64) (*Selection, error) {
	if m == nil || m.owner == nil {
		return nil, ErrInvalid
	}
	o := m.owner
	if err := o.enter(true); err != nil {
		return nil, err
	}
	defer o.leave()
	if !m.valid() {
		return nil, ErrClosed
	}
	var active [4]uint64
	for _, id := range sourceIDs {
		ord, err := m.sourceOrdinal(id)
		if err != nil {
			return nil, err
		}
		mask := uint64(1) << uint(ord%64)
		if active[ord/64]&mask != 0 {
			return nil, ErrInvalid
		}
		active[ord/64] |= mask
	}
	n := uint64(unsafe.Sizeof(Selection{}))
	if err := o.charge(1, 1); err != nil {
		return nil, err
	}
	if err := o.reserve(n); err != nil {
		return nil, err
	}
	sel := &Selection{owner: o, membership: m, bytes: n}
	ok := false
	defer func() {
		if !ok {
			o.usage.Bytes -= sel.bytes
		}
	}()
	for i, r := range m.rows {
		chosen := false
		if !m.faces.faces[i].exterior {
			for k := range active {
				chosen = chosen || r.bits[k]&active[k] != 0
			}
		}
		var err error
		sel.selected, err = appendAccounted(o, &sel.bytes, sel.selected, chosen)
		if err != nil {
			return nil, err
		}
	}
	if err := o.check(); err != nil {
		return nil, err
	}
	o.outstanding++
	ok = true
	return sel, nil
}

// Selected reports whether a bounded cycle belongs to the selection.
func (s *Selection) Selected(cycle int) (bool, error) {
	if s == nil || s.owner == nil {
		return false, ErrInvalid
	}
	o := s.owner
	if err := o.enter(true); err != nil {
		return false, err
	}
	defer o.leave()
	if s.closed || !s.membership.valid() {
		return false, ErrClosed
	}
	if cycle < 0 || cycle >= len(s.selected) || s.membership.faces.faces[cycle].exterior {
		return false, ErrInvalid
	}
	return s.selected[cycle], o.check()
}

// EventSelected reports whether a selected face closure contains the event.
func (s *Selection) EventSelected(index int) (bool, error) {
	if s == nil || s.owner == nil {
		return false, ErrInvalid
	}
	o := s.owner
	if err := o.enter(true); err != nil {
		return false, err
	}
	defer o.leave()
	if s.closed || !s.membership.valid() {
		return false, ErrClosed
	}
	faces, err := s.membership.faces.eventFacesLocked(index)
	if err != nil {
		return false, err
	}
	for _, face := range faces {
		if err := o.charge(1, 0); err != nil {
			return false, err
		}
		if s.selected[face] {
			return true, o.check()
		}
	}
	return false, o.check()
}

// Close invalidates the selection and releases its retained logical storage.
func (s *Selection) Close() error {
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
		s.selected = nil
		o.usage.Bytes -= s.bytes
		o.outstanding--
		s.closed = true
	}
	return nil
}
