package closuretable

import (
	"context"
	"maps"
	"math"
)

// AddEdge links existing nodes, rejecting duplicate edges and cycles.
func (g *DAG[I]) AddEdge(ctx context.Context, parent, child I) error {
	return g.write(ctx, func(m *model[I]) error {
		p, c, err := m.endpoints(parent, child)
		if err != nil {
			return err
		}
		return m.link(p, c)
	})
}

// RemoveEdge removes one direct link, preserving paths through other edges.
func (g *DAG[I]) RemoveEdge(ctx context.Context, parent, child I) error {
	return g.write(ctx, func(m *model[I]) error {
		p, c, err := m.endpoints(parent, child)
		if err != nil {
			return err
		}
		if !m.out[p][c] {
			return ErrEdgeNotFound
		}
		m.unlink(p, c)
		return nil
	})
}

func (m *model[I]) endpoints(parent, child I) (string, string, error) {
	p, err := m.require(parent)
	if err != nil {
		return "", "", err
	}
	c, err := m.require(child)
	return p, c, err
}

// dagDelta handles one edge change. Bulk edits require a fresh closure.
func dagDelta[I any](old, next *model[I], paths map[pathKey]int64) (map[pathKey]int64, error) {
	if len(old.ids) != len(next.ids) {
		return nil, nil
	}
	var parent, child string
	var changed, removing bool
	for p := range old.ids {
		if _, ok := next.ids[p]; !ok {
			return nil, nil
		}
		for _, graph := range []*model[I]{old, next} {
			for c := range graph.out[p] {
				if old.out[p][c] == next.out[p][c] {
					continue
				}
				if changed {
					return nil, nil
				}
				parent, child, changed, removing = p, c, true, graph == old
			}
		}
	}
	if !changed {
		return nil, nil
	}

	// A path can cross the edge only once. Its prefix and suffix are unchanged.
	var prefixes, suffixes []pathKey
	for k, n := range paths {
		if n <= 0 || k.depth < 0 || k.depth >= len(old.ids) {
			return nil, ErrIntegrity
		}
		if k.b == parent {
			prefixes = append(prefixes, k)
		}
		if k.a == child {
			suffixes = append(suffixes, k)
		}
	}
	if paths[pathKey{parent, parent, 0}] != 1 || paths[pathKey{child, child, 0}] != 1 {
		return nil, ErrIntegrity
	}
	result := maps.Clone(paths)
	for _, up := range prefixes {
		for _, down := range suffixes {
			a, b := paths[up], paths[down]
			if a > math.MaxInt64/b {
				return nil, ErrOverflow
			}
			n := a * b
			k := pathKey{up.a, down.b, up.depth + 1 + down.depth}
			if removing {
				if result[k] < n {
					return nil, ErrIntegrity
				}
				result[k] -= n
				if result[k] == 0 {
					delete(result, k)
				}
			} else {
				if result[k] > math.MaxInt64-n {
					return nil, ErrOverflow
				}
				result[k] += n
			}
		}
	}
	return result, nil
}
