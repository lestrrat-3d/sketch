package exactline

// refuseBridges checks that every atomic edge has another path between its
// endpoints. The extended graph cannot publish an edge with one face on both
// sides until its downstream consumer represents that case.
func (g *Subdivision) refuseBridges() error {
	o := g.owner
	var held uint64
	defer func() { o.usage.Bytes -= held }()
	var seen []bool
	var queue []int
	for range g.points {
		var err error
		seen, err = appendAccounted(o, &held, seen, false)
		if err != nil {
			return err
		}
		queue, err = appendAccounted(o, &held, queue, 0)
		if err != nil {
			return err
		}
	}
	for excluded, e := range g.edges {
		for i := range seen {
			if err := o.charge(1, 0); err != nil {
				return err
			}
			seen[i] = false
		}
		seen[e.a] = true
		queue[0] = e.a
		count := 1
		for at := 0; at < count && !seen[e.b]; at++ {
			v := queue[at]
			for i, candidate := range g.edges {
				if err := o.charge(1, 0); err != nil {
					return err
				}
				if i == excluded {
					continue
				}
				next := -1
				if candidate.a == v {
					next = candidate.b
				} else if candidate.b == v {
					next = candidate.a
				}
				if next >= 0 && !seen[next] {
					seen[next] = true
					queue[count] = next
					count++
				}
			}
		}
		if !seen[e.b] {
			return ErrUnsupportedTopology
		}
	}
	return o.check()
}
