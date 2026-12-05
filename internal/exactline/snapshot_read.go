package exactline

// LineInfo identifies a line and describes the rational bytes copied by ReadLine.
type LineInfo struct {
	SourceIndex, LoopIndex, LineIndex uint64
	SourceID, LoopID, LineID          uint64
	Negative                          [4]bool
	NumLen, DenLen                    [4]uint32
}

// LineCount returns the number of lines in source, loop and line order.
func (s *Snapshot) LineCount() (uint64, error) {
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
	var count uint64
	for i := range s.scene.Sources {
		for j := range s.scene.Sources[i].Loops {
			if err := o.charge(1, 0); err != nil {
				return 0, err
			}
			count += uint64(len(s.scene.Sources[i].Loops[j].Lines))
		}
	}
	return count, o.check()
}

// ReadLine copies canonical numerator and denominator magnitudes into dst, in
// start-X, start-Y, end-X, end-Y order. A short buffer is left unchanged and
// returns lengths in the LineInfo. The output never aliases snapshot storage.
func (s *Snapshot) ReadLine(index uint64, dst []byte) (LineInfo, error) {
	var info LineInfo
	if s == nil || s.owner == nil {
		return info, ErrInvalid
	}
	o := s.owner
	if err := o.enter(true); err != nil {
		return info, err
	}
	defer o.leave()
	if s.closed {
		return info, ErrClosed
	}
	var line *Line
	for i := range s.scene.Sources {
		source := &s.scene.Sources[i]
		for j := range source.Loops {
			if err := o.charge(1, 0); err != nil {
				return LineInfo{}, err
			}
			loop := &source.Loops[j]
			if index >= uint64(len(loop.Lines)) {
				index -= uint64(len(loop.Lines))
				continue
			}
			line = &loop.Lines[index]
			info = LineInfo{SourceIndex: uint64(i), LoopIndex: uint64(j), LineIndex: index,
				SourceID: source.ID, LoopID: loop.ID, LineID: line.ID}
			break
		}
		if line != nil {
			break
		}
	}
	if line == nil {
		return LineInfo{}, ErrInvalid
	}
	parts := rationals(line)
	total := 0
	for i, r := range parts {
		info.Negative[i] = r.Negative
		info.NumLen[i], info.DenLen[i] = uint32(len(r.Numerator)), uint32(len(r.Denominator))
		total += len(r.Numerator) + len(r.Denominator)
	}
	if len(dst) < total {
		return info, ErrShortBuffer
	}
	// Preserve the caller's original bytes so cancellation during the bounded
	// copy leaves no partial result in its output buffer.
	if err := o.reserve(uint64(total) * 2); err != nil {
		return LineInfo{}, err
	}
	defer func() { o.usage.Bytes -= uint64(total) * 2 }()
	before, err := o.copyMagnitude(dst[:total])
	if err != nil {
		return LineInfo{}, err
	}
	staged := make([]byte, total)
	position := 0
	for _, r := range parts {
		for _, src := range [][]byte{r.Numerator, r.Denominator} {
			for at := 0; at < len(src); {
				n := min(256, len(src)-at)
				if err := o.charge(uint64(n), 0); err != nil {
					return LineInfo{}, err
				}
				copy(staged[position:position+n], src[at:at+n])
				position, at = position+n, at+n
			}
		}
	}
	for at := 0; at < total; {
		n := min(256, total-at)
		if err := o.charge(uint64(n), 0); err != nil {
			copy(dst[:total], before)
			return LineInfo{}, err
		}
		copy(dst[at:at+n], staged[at:at+n])
		at += n
	}
	if err := o.check(); err != nil {
		copy(dst[:total], before)
		return LineInfo{}, err
	}
	return info, nil
}
