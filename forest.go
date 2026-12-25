package closuretable

import (
	"context"
	"maps"
)

// DetachNode removes all incoming edges, preserving the node and its descendants.
func (b *base[I]) DetachNode(ctx context.Context, id I) error {
	return b.write(ctx, func(m *model[I]) error {
		k, err := m.require(id)
		if err != nil {
			return err
		}
		for p := range m.in[k] {
			m.unlink(p, k)
		}
		return nil
	})
}

// MoveNode moves the entire subtree rooted at id under parent.
func (f *Forest[I]) MoveNode(ctx context.Context, id, parent I) error {
	return f.write(ctx, func(m *model[I]) error {
		k, err := m.require(id)
		if err != nil {
			return err
		}
		p, err := m.require(parent)
		if err != nil || m.in[k][p] {
			return err
		}
		for prev := range m.in[k] {
			m.unlink(prev, k)
		}
		return m.link(p, k)
	})
}

// forestDelta handles a single reparenting or leaf insertion. Other changes
// need a full calculation because their affected subtrees may overlap.
func forestDelta[I any](old, next *model[I], paths map[pathKey]int64) (map[pathKey]int64, error) {
	var root string
	var changed, added bool
	for k := range next.ids {
		_, exists := old.ids[k]
		if exists && maps.Equal(old.in[k], next.in[k]) {
			continue
		}
		if changed || !exists && len(next.out[k]) != 0 {
			return nil, nil
		}
		root, changed, added = k, true, !exists
	}
	if len(next.ids) < len(old.ids) || added && len(next.ids) == len(old.ids) {
		return nil, nil
	}
	if !changed {
		return paths, nil
	}

	result := maps.Clone(paths)
	if added {
		result[pathKey{root, root, 0}] = 1
	}
	// The subtree's internal paths and the paths ending at either parent
	// are unchanged. Only the paths crossing the replaced edge can differ.
	var below, before, after []pathKey
	for k := range result {
		if k.a == root {
			below = append(below, k)
		}
		if old.in[root][k.b] {
			before = append(before, k)
		}
		if next.in[root][k.b] {
			after = append(after, k)
		}
	}
	for _, sub := range below {
		for _, up := range before {
			delete(result, pathKey{up.a, sub.b, up.depth + 1 + sub.depth})
		}
		for _, up := range after {
			result[pathKey{up.a, sub.b, up.depth + 1 + sub.depth}] = 1
		}
	}
	return result, nil
}
