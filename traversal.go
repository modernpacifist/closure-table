package closuretable

import (
	"context"
	"slices"
)

// BFS visits id and its descendants breadth first, expanding each node's
// direct children in ascending ID order.
func (b *base[I]) BFS(ctx context.Context, id I) ([]I, error) {
	return b.traverse(ctx, id, false)
}

// DFS visits id and its descendants in depth-first preorder, expanding each
// node's direct children in ascending ID order.
func (b *base[I]) DFS(ctx context.Context, id I) ([]I, error) {
	return b.traverse(ctx, id, true)
}

func (b *base[I]) traverse(ctx context.Context, id I, depthFirst bool) ([]I, error) {
	var result []I
	err := b.read(ctx, func(m *model[I]) error {
		start, err := m.require(id)
		if err != nil {
			return err
		}
		pending := []string{start}
		seen := map[string]bool{}
		for len(pending) > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			var k string
			if depthFirst {
				last := len(pending) - 1
				k, pending = pending[last], pending[:last]
			} else {
				k, pending = pending[0], pending[1:]
			}
			if seen[k] {
				continue
			}
			seen[k] = true
			result = append(result, m.ids[k])
			children := m.sorted(m.out[k])
			if depthFirst {
				slices.Reverse(children)
			}
			pending = append(pending, children...)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
