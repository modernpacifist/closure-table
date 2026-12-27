package closuretable

import "context"

// InsertBetween replaces the direct parent-child edge with a path through a new node.
func (b *base[I]) InsertBetween(ctx context.Context, parent, child, id I) error {
	return b.write(ctx, func(m *model[I]) error {
		return m.insertBetween(parent, child, id)
	})
}

func (m *model[I]) insertBetween(parent, child, id I) error {
	p, c, err := m.endpoints(parent, child)
	if err != nil {
		return err
	}
	if !m.out[p][c] {
		return ErrEdgeNotFound
	}
	if err := m.add(id); err != nil {
		return err
	}
	m.unlink(p, c)
	k := m.key(id)
	if err := m.link(p, k); err != nil {
		return err
	}
	return m.link(k, c)
}

// detachParent removes and returns a forest node's only incoming edge, if present.
func (m *model[I]) detachParent(child string) (string, bool) {
	for p := range m.in[child] {
		m.unlink(p, child)
		return p, true
	}
	return "", false
}

func (m *model[I]) independent(a, b I) (string, string, error) {
	x, y, err := m.endpoints(a, b)
	if err != nil {
		return "", "", err
	}
	if m.reachable(x, y) || m.reachable(y, x) {
		return "", "", ErrCycle
	}
	return x, y, nil
}

// SwapNodes exchanges two disjoint branches, keeping their descendants in place under them.
func (f *Forest[I]) SwapNodes(ctx context.Context, a, b I) error {
	return f.write(ctx, func(m *model[I]) error {
		x, y, err := m.independent(a, b)
		if err != nil {
			return err
		}
		p, hasP := m.detachParent(x)
		q, hasQ := m.detachParent(y)
		if hasP {
			if err := m.link(p, y); err != nil {
				return err
			}
		}
		if hasQ {
			return m.link(q, x)
		}
		return nil
	})
}

// Reroot reverses the path from id to its old root, leaving other branches intact.
func (f *Forest[I]) Reroot(ctx context.Context, id I) error {
	return f.write(ctx, func(m *model[I]) error {
		k, err := m.require(id)
		if err != nil {
			return err
		}
		var reversed []Edge[I]
		for p, ok := m.detachParent(k); ok; p, ok = m.detachParent(k) {
			reversed = append(reversed, Edge[I]{Parent: m.ids[k], Child: m.ids[p]})
			k = p
		}
		return m.addEdges(reversed)
	})
}

// MergeSubtrees moves source's children to a disjoint target and removes source.
func (f *Forest[I]) MergeSubtrees(ctx context.Context, source, target I) error {
	return f.write(ctx, func(m *model[I]) error {
		return m.mergeSubtrees(source, target)
	})
}

func (m *model[I]) mergeSubtrees(source, target I) error {
	s, t, err := m.independent(source, target)
	if err != nil {
		return err
	}
	for c := range m.out[s] {
		m.unlink(s, c)
		if err := m.link(t, c); err != nil {
			return err
		}
	}
	m.drop(s)
	return nil
}

// TransitiveReduction removes every direct edge that has a longer alternative path.
func (g *DAG[I]) TransitiveReduction(ctx context.Context) error {
	return g.write(ctx, func(m *model[I]) error {
		paths, err := m.closure()
		if err != nil {
			return err
		}
		for path := range paths {
			if path.depth > 1 && m.out[path.a][path.b] {
				m.unlink(path.a, path.b)
			}
		}
		return nil
	})
}
