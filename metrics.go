package closuretable

import (
	"context"
	"database/sql"
	"errors"
)

// A registered node always contributes its depth-zero row, even when the
// requested count is zero.
func (b *base[I]) aggregate(ctx context.Context, id I, from, expr string) (int, error) {
	v, err := b.encode(id)
	if err != nil {
		return 0, err
	}
	stmt := "SELECT " + expr + " FROM " + b.table("closures") + " c WHERE c." + b.col(from) + " = " + b.d.Bind(1) + " HAVING COUNT(*) > 0"
	var result int
	err = b.run(ctx, false, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, stmt, v).Scan(&result)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return result, err
}

// Depth returns the fewest edges from a root to id.
func (b *base[I]) Depth(ctx context.Context, id I) (int, error) {
	depth := b.col("depth")
	root := "NOT EXISTS (SELECT 1 FROM " + b.table("closures") + " p WHERE p." + b.col("descendant_id") + " = c." + b.col("ancestor_id") + " AND p." + depth + " = 1)"
	return b.aggregate(ctx, id, "descendant_id", "MIN(CASE WHEN "+root+" THEN c."+depth+" END)")
}

// Height returns the most edges from id to a leaf.
func (b *base[I]) Height(ctx context.Context, id I) (int, error) {
	return b.aggregate(ctx, id, "ancestor_id", "MAX(c."+b.col("depth")+")")
}

// CountChildren counts direct children.
func (b *base[I]) CountChildren(ctx context.Context, id I) (int, error) {
	return b.aggregate(ctx, id, "ancestor_id", "COUNT(CASE WHEN c."+b.col("depth")+" = 1 THEN 1 END)")
}

// CountDescendants counts distinct strict descendants.
func (b *base[I]) CountDescendants(ctx context.Context, id I) (int, error) {
	return b.aggregate(ctx, id, "ancestor_id", "COUNT(DISTINCT c."+b.col("descendant_id")+") - 1")
}

// CountAncestors counts distinct strict ancestors.
func (b *base[I]) CountAncestors(ctx context.Context, id I) (int, error) {
	return b.aggregate(ctx, id, "descendant_id", "COUNT(DISTINCT c."+b.col("ancestor_id")+") - 1")
}

// CountLeaves counts distinct leaves, including id if it is a leaf.
func (b *base[I]) CountLeaves(ctx context.Context, id I) (int, error) {
	end := "c." + b.col("descendant_id")
	leaf := "NOT EXISTS (SELECT 1 FROM " + b.table("closures") + " p WHERE p." + b.col("ancestor_id") + " = " + end + " AND p." + b.col("depth") + " = 1)"
	return b.aggregate(ctx, id, "ancestor_id", "COUNT(DISTINCT CASE WHEN "+leaf+" THEN "+end+" END)")
}

// IsRoot reports whether id has no parents.
func (b *base[I]) IsRoot(ctx context.Context, id I) (bool, error) {
	n, err := b.aggregate(ctx, id, "descendant_id", "MAX(c."+b.col("depth")+")")
	return err == nil && n == 0, err
}

// IsLeaf reports whether id has no children.
func (b *base[I]) IsLeaf(ctx context.Context, id I) (bool, error) {
	has, err := b.HasChildren(ctx, id)
	return err == nil && !has, err
}

// HasChildren reports whether id has any children.
func (b *base[I]) HasChildren(ctx context.Context, id I) (bool, error) {
	n, err := b.CountChildren(ctx, id)
	return n > 0, err
}

// A missing endpoint produces no row, while an unreachable pair produces NULL.
func (b *base[I]) directedDistance(ctx context.Context, from, to I) (sql.NullInt64, error) {
	var distance sql.NullInt64
	a, err := b.encode(from)
	if err != nil {
		return distance, err
	}
	z, err := b.encode(to)
	if err != nil {
		return distance, err
	}
	nodes, key := b.table("nodes"), b.col("id")
	stmt := "SELECT (SELECT MIN(c." + b.col("depth") + ") FROM " + b.table("closures") +
		" c WHERE c." + b.col("ancestor_id") + " = x." + key + " AND c." + b.col("descendant_id") + " = y." + key +
		") FROM " + nodes + " x CROSS JOIN " + nodes + " y WHERE x." + key + " = " + b.d.Bind(1) + " AND y." + key + " = " + b.d.Bind(2)
	err = b.run(ctx, false, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, stmt, a, z).Scan(&distance)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return distance, err
}

// Distance returns the length of a shortest directed path from a to z.
func (g *DAG[I]) Distance(ctx context.Context, a, z I) (int, error) {
	d, err := g.directedDistance(ctx, a, z)
	if err == nil && !d.Valid {
		return 0, ErrNoPath
	}
	return int(d.Int64), err
}

// IsAncestor reports whether a is a strict ancestor of z.
func (b *base[I]) IsAncestor(ctx context.Context, a, z I) (bool, error) {
	d, err := b.directedDistance(ctx, a, z)
	return d.Int64 > 0, err
}

// IsDescendant reports whether a is a strict descendant of z.
func (b *base[I]) IsDescendant(ctx context.Context, a, z I) (bool, error) {
	return b.IsAncestor(ctx, z, a)
}

// IsParent reports whether parent has a direct edge to child.
func (b *base[I]) IsParent(ctx context.Context, parent, child I) (bool, error) {
	d, err := b.directedDistance(ctx, parent, child)
	return d.Int64 == 1, err
}

// WouldCreateCycle reports whether an edge from parent to child would close a cycle.
func (b *base[I]) WouldCreateCycle(ctx context.Context, parent, child I) (bool, error) {
	d, err := b.directedDistance(ctx, child, parent)
	return d.Valid, err
}

// IsSibling reports whether two distinct nodes share a parent or are both roots.
func (b *base[I]) IsSibling(ctx context.Context, a, z I) (bool, error) {
	var sibling bool
	err := b.read(ctx, func(m *model[I]) error {
		x, err := m.require(a)
		if err != nil {
			return err
		}
		y, err := m.require(z)
		if err != nil || x == y {
			return err
		}
		sibling = len(m.in[x]) == 0 && len(m.in[y]) == 0
		for p := range m.in[x] {
			if m.in[y][p] {
				sibling = true
				break
			}
		}
		return nil
	})
	return sibling, err
}
