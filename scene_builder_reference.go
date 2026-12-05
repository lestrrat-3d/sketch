package sketch

// CreateReferencePoint adds a locked reference point to the pending sketch.
func (b *SketchSceneBuilder) CreateReferencePoint(x, y float64, source string) (*Point, error) {
	if err := b.usable(); err != nil {
		return nil, err
	}
	if err := b.charge(1, 5, 256+uint64(len(source))); err != nil {
		return nil, err
	}
	if err := b.reserveBuilderSlices(2, 1, 0, 0); err != nil {
		return nil, err
	}
	return b.sketch.CreateReferencePoint(x, y, source), nil
}

// CreateReferenceLine adds a locked line whose endpoints are reference points.
func (b *SketchSceneBuilder) CreateReferenceLine(start, end *Point, source string) (*Line, error) {
	if err := b.usable(); err != nil {
		return nil, err
	}
	if err := b.sketch.requireRefPoints(start, end); err != nil {
		b.close(err)
		return nil, err
	}
	if err := b.charge(3, 5, 768+uint64(len(source))); err != nil {
		return nil, err
	}
	if err := b.reserveBuilderSlices(0, 0, 1, 0); err != nil {
		return nil, err
	}
	if err := b.sketch.requireRefPoints(start, end); err != nil {
		b.close(err)
		return nil, err
	}
	line, err := b.sketch.CreateReferenceLine(start, end, source)
	if err != nil {
		b.close(err)
	}
	return line, err
}

// CreateReferenceArc adds a locked arc on reference points.
func (b *SketchSceneBuilder) CreateReferenceArc(center, start, end *Point, source string) (*Arc, error) {
	if err := b.usable(); err != nil {
		return nil, err
	}
	if err := b.sketch.requireRefPoints(center, start, end); err != nil {
		b.close(err)
		return nil, err
	}
	if err := b.charge(4, 6, 1024+uint64(len(source))); err != nil {
		return nil, err
	}
	if err := b.reserveBuilderSlices(0, 0, 1, 0); err != nil {
		return nil, err
	}
	if err := b.sketch.requireRefPoints(center, start, end); err != nil {
		b.close(err)
		return nil, err
	}
	arc, err := b.sketch.CreateReferenceArc(center, start, end, source)
	if err != nil {
		b.close(err)
	}
	return arc, err
}

// CreateReferenceCircle adds a locked circle centered on a reference point.
func (b *SketchSceneBuilder) CreateReferenceCircle(center *Point, radius float64, source string) (*Circle, error) {
	if err := b.usable(); err != nil {
		return nil, err
	}
	if err := b.sketch.requireRefPoints(center); err != nil {
		b.close(err)
		return nil, err
	}
	if err := b.charge(3, 6, 896+uint64(len(source))); err != nil {
		return nil, err
	}
	if err := b.reserveBuilderSlices(1, 0, 1, 0); err != nil {
		return nil, err
	}
	if err := b.sketch.requireRefPoints(center); err != nil {
		b.close(err)
		return nil, err
	}
	circle, err := b.sketch.CreateReferenceCircle(center, radius, source)
	if err != nil {
		b.close(err)
	}
	return circle, err
}
