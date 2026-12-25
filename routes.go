package closuretable

import (
	"context"
	"database/sql"
	"math"
	"slices"
	"sort"
)

// PathCount sums the multiplicities of all depths, including the zero-length
// path from a node to itself. An unreachable destination has count zero.
func (g *DAG[I]) PathCount(ctx context.Context, a, b I) (int64, error) {
	from, err := g.encode(a)
	if err != nil {
		return 0, err
	}
	to, err := g.encode(b)
	if err != nil {
		return 0, err
	}
	var total int64
	err = g.run(ctx, false, func(tx *sql.Tx) error {
		// The outer join distinguishes unreachable pairs from missing endpoints.
		nodes, id := g.table("nodes"), g.col("id")
		query := "SELECT c." + g.col("path_count") + " FROM " + nodes + " a CROSS JOIN " + nodes + " b LEFT JOIN " +
			g.table("closures") + " c ON c." + g.col("ancestor_id") + "=a." + id + " AND c." + g.col("descendant_id") + "=b." + id +
			" WHERE a." + id + "=" + g.d.Bind(1) + " AND b." + id + "=" + g.d.Bind(2)
		rows, err := tx.QueryContext(ctx, query, from, to)
		if err != nil {
			return err
		}
		defer rows.Close()
		found := false
		for rows.Next() {
			found = true
			var n sql.NullInt64
			if err := rows.Scan(&n); err != nil {
				return err
			}
			if n.Valid && n.Int64 <= 0 {
				return ErrIntegrity
			}
			if total > math.MaxInt64-n.Int64 {
				return ErrOverflow
			}
			total += n.Int64
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if !found {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}

// routeDepths computes only the ancestors that can reach target, including target.
func (m *model[I]) routeDepths(target string, longest bool) (map[string]int, error) {
	order, err := m.topo()
	if err != nil {
		return nil, err
	}
	depth := map[string]int{target: 0}
	for _, k := range slices.Backward(order) {
		d, ok := depth[k]
		if !ok {
			continue
		}
		for p := range m.in[k] {
			old, seen := depth[p]
			if !seen || (longest && d+1 > old) || (!longest && d+1 < old) {
				depth[p] = d + 1
			}
		}
	}
	return depth, nil
}

// AllPaths returns at most limit paths in lexicographic ID order and reports
// whether another path exists. The limit must be positive.
func (g *DAG[I]) AllPaths(ctx context.Context, a, b I, limit int) ([][]I, bool, error) {
	if limit <= 0 {
		return nil, false, ErrInvalid
	}
	paths := [][]I{}
	truncated := false
	err := g.read(ctx, func(m *model[I]) error {
		start, end, err := m.endpoints(a, b)
		if err != nil {
			return err
		}
		depth, err := m.routeDepths(end, false)
		if err != nil {
			return err
		}
		// Prune dead ends before enumeration, even when they have many paths.
		children := map[string][]string{}
		for k := range depth {
			for _, child := range m.sorted(m.out[k]) {
				if _, ok := depth[child]; ok {
					children[k] = append(children[k], child)
				}
			}
		}
		stack := [][]string{{start}}
		var path []I
		for len(stack) > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			i := len(stack) - 1
			if len(stack[i]) == 0 {
				stack = stack[:i]
				continue
			}
			k := stack[i][0]
			stack[i] = stack[i][1:]
			path = append(path[:i], m.ids[k])
			if k == end {
				if len(paths) == limit {
					truncated = true
					break
				}
				paths = append(paths, slices.Clone(path))
			} else {
				stack = append(stack, children[k])
			}
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return paths, truncated, nil
}

// ShortestPath returns the lexicographically first shortest directed path.
func (g *DAG[I]) ShortestPath(ctx context.Context, a, b I) ([]I, error) {
	return g.route(ctx, a, b, false)
}

// LongestPath returns the lexicographically first longest directed path.
func (g *DAG[I]) LongestPath(ctx context.Context, a, b I) ([]I, error) {
	return g.route(ctx, a, b, true)
}

func (g *DAG[I]) route(ctx context.Context, a, b I, longest bool) ([]I, error) {
	var path []I
	err := g.read(ctx, func(m *model[I]) error {
		k, end, err := m.endpoints(a, b)
		if err != nil {
			return err
		}
		depth, err := m.routeDepths(end, longest)
		if err != nil {
			return err
		}
		if _, ok := depth[k]; !ok {
			return ErrNoPath
		}
		path = append(path, m.ids[k])
		for k != end {
			for _, child := range m.sorted(m.out[k]) {
				if d, ok := depth[child]; ok && d+1 == depth[k] {
					k = child
					path = append(path, m.ids[k])
					break
				}
			}
		}
		return nil
	})
	return path, err
}

// CommonAncestors lists strict ancestors of both nodes by the larger of the
// two shortest distances, then by ID.
func (g *DAG[I]) CommonAncestors(ctx context.Context, a, b I) ([]I, error) {
	result := []I{}
	err := g.read(ctx, func(m *model[I]) error {
		x, y, err := m.endpoints(a, b)
		if err != nil {
			return err
		}
		left, err := m.routeDepths(x, false)
		if err != nil {
			return err
		}
		right, err := m.routeDepths(y, false)
		if err != nil {
			return err
		}
		var keys []string
		for k, d := range left {
			if d > 0 && right[k] > 0 {
				keys = append(keys, k)
			}
		}
		sort.Slice(keys, func(i, j int) bool {
			p, q := keys[i], keys[j]
			dp, dq := max(left[p], right[p]), max(left[q], right[q])
			return dp < dq || dp == dq && m.less(m.ids[p], m.ids[q])
		})
		for _, k := range keys {
			result = append(result, m.ids[k])
		}
		return nil
	})
	return result, err
}

// TopologicalSort returns each node after all its parents.
func (g *DAG[I]) TopologicalSort(ctx context.Context) ([]I, error) {
	result := []I{}
	err := g.read(ctx, func(m *model[I]) error {
		keys, err := m.topo()
		if err != nil {
			return err
		}
		for _, k := range keys {
			result = append(result, m.ids[k])
		}
		return nil
	})
	return result, err
}

// ConnectedComponents returns weakly connected components ordered by their
// smallest IDs. IDs within each component are sorted.
func (g *DAG[I]) ConnectedComponents(ctx context.Context) ([][]I, error) {
	result := [][]I{}
	err := g.read(ctx, func(m *model[I]) error {
		seen := map[string]bool{}
		for _, start := range m.keys() {
			if seen[start] {
				continue
			}
			queue := []string{start}
			seen[start] = true
			var part []I
			for i := 0; i < len(queue); i++ {
				k := queue[i]
				part = append(part, m.ids[k])
				for _, neighbors := range []map[string]bool{m.in[k], m.out[k]} {
					for v := range neighbors {
						if !seen[v] {
							seen[v] = true
							queue = append(queue, v)
						}
					}
				}
			}
			sort.Slice(part, func(i, j int) bool { return m.less(part[i], part[j]) })
			result = append(result, part)
		}
		return nil
	})
	return result, err
}
