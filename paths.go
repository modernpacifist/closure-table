package closuretable

import (
	"context"
	"database/sql"
	"slices"
)

// Path returns all nodes from the root to id, including both endpoints.
func (f *Forest[I]) Path(ctx context.Context, id I) ([]I, error) {
	return f.Ancestors(ctx, id, Query{IncludeSelf: true, Descending: true})
}

// branches returns each path starting at the lowest common ancestor.
func (f *Forest[I]) branches(ctx context.Context, a, b I) ([]I, []I, error) {
	var left, right []I
	err := f.run(ctx, false, func(tx *sql.Tx) error {
		tree := f.WithTx(tx)
		tree.internal = true
		var err error
		left, err = tree.Path(ctx, a)
		if err != nil {
			return err
		}
		right, err = tree.Path(ctx, b)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	n := 0
	for n < len(left) && n < len(right) && f.key(left[n]) == f.key(right[n]) {
		n++
	}
	if n == 0 {
		return nil, nil, ErrNoPath
	}
	return left[n-1:], right[n-1:], nil
}

// LowestCommonAncestor returns the deepest shared ancestor, possibly a or b.
func (f *Forest[I]) LowestCommonAncestor(ctx context.Context, a, b I) (I, error) {
	left, _, err := f.branches(ctx, a, b)
	if err != nil {
		var zero I
		return zero, err
	}
	return left[0], nil
}

// PathBetween returns the path from a to b via their lowest common ancestor.
func (f *Forest[I]) PathBetween(ctx context.Context, a, b I) ([]I, error) {
	left, right, err := f.branches(ctx, a, b)
	if err != nil {
		return nil, err
	}
	slices.Reverse(left)
	return append(left, right[1:]...), nil
}

// Distance returns the number of edges between two nodes in the same tree.
func (f *Forest[I]) Distance(ctx context.Context, a, b I) (int, error) {
	left, right, err := f.branches(ctx, a, b)
	if err != nil {
		return 0, err
	}
	return len(left) + len(right) - 2, nil
}
