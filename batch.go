package closuretable

import "context"

// AddNodes registers a batch in any order. A nil parent creates a root.
func (b *base[I]) AddNodes(ctx context.Context, nodes []Node[I]) error {
	return b.write(ctx, func(m *model[I]) error {
		return m.addNodes(nodes)
	})
}

func (m *model[I]) addNodes(nodes []Node[I]) error {
	for _, node := range nodes {
		if err := m.add(node.ID); err != nil {
			return err
		}
	}
	for _, node := range nodes {
		if node.Parent == nil {
			continue
		}
		p, err := m.require(*node.Parent)
		if err != nil {
			return err
		}
		if err := m.link(p, m.key(node.ID)); err != nil {
			return err
		}
	}
	return nil
}

// AddEdges links existing nodes atomically.
func (g *DAG[I]) AddEdges(ctx context.Context, edges []Edge[I]) error {
	return g.write(ctx, func(m *model[I]) error {
		return m.addEdges(edges)
	})
}

func (m *model[I]) addEdges(edges []Edge[I]) error {
	for _, edge := range edges {
		p, c, err := m.endpoints(edge.Parent, edge.Child)
		if err != nil {
			return err
		}
		if err := m.link(p, c); err != nil {
			return err
		}
	}
	return nil
}

// MoveNodes replaces each child's parent atomically, checking the resulting forest.
func (f *Forest[I]) MoveNodes(ctx context.Context, edges []Edge[I]) error {
	return f.write(ctx, func(m *model[I]) error {
		// Detach every moved branch first, so that intermediate cycles do not matter.
		for _, edge := range edges {
			c, err := m.require(edge.Child)
			if err != nil {
				return err
			}
			m.detachParent(c)
		}
		return m.addEdges(edges)
	})
}
