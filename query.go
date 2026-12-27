package closuretable

import (
	"context"
	"database/sql"
	"errors"
	"math"
)

// Direction selects the endpoint returned by Stream and Explain.
type Direction uint8

const (
	Down Direction = iota // descendants
	Up                    // ancestors
)

// Order selects the primary ordering of a query.
type Order uint8

const (
	ByDepth Order = iota // nearest first, with ties broken by ascending ID
	ByID
)

// Query describes a page of distinct IDs. Zero MaxDepth and Limit mean
// unrestricted. In a DAG, depth is the minimum over all paths to each ID.
// Named methods fix their own direction. IncludeSelf applies to Ancestors,
// Descendants and Stream. Subtree and Leaves always consider the start.
type Query struct {
	Direction     Direction
	IncludeSelf   bool
	MaxDepth      int
	Order         Order
	Descending    bool // reverse the primary order
	Limit, Offset int
}

type selection uint8

const (
	walkQuery selection = iota
	descendantQuery
	ancestorQuery
	subtreeQuery
	leafQuery
	childQuery
	parentQuery
	rootQuery
	siblingQuery
)

// Explain returns the parameterized SELECT used by Stream without executing SQL.
func (b *base[I]) Explain(ctx context.Context, id I, q Query) (string, []any, error) {
	return b.selectSQL(ctx, id, walkQuery, q)
}

func (b *base[I]) selectSQL(ctx context.Context, id I, kind selection, q Query) (string, []any, error) {
	if ctx == nil {
		return "", nil, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	if q.Direction > Up || q.Order > ByID || q.MaxDepth < 0 || q.Limit < 0 || q.Offset < 0 {
		return "", nil, ErrInvalid
	}
	var args []any
	bind := func(v any) string {
		args = append(args, v)
		return b.d.Bind(len(args))
	}
	var start string
	if kind != rootQuery {
		v, err := b.encode(id)
		if err != nil {
			return "", nil, err
		}
		start = bind(v)
	}
	nodes, key, parent := b.table("nodes"), b.col("id"), b.col("parent_id")
	column := "n." + key
	var stmt, depth string
	switch kind {
	case rootQuery:
		stmt = "SELECT " + column + " FROM " + nodes + " n WHERE "
		if b.dag {
			stmt += "NOT EXISTS (SELECT 1 FROM " + b.table("edges") + " e WHERE e." + b.col("child_id") + " = " + column + ")"
		} else {
			stmt += "n." + parent + " IS NULL"
		}
	case siblingQuery:
		source, sibling := nodes+" s", nodes+" n"
		left, right := "s."+parent, "n."+parent
		if b.dag {
			edges, child := b.table("edges"), b.col("child_id")
			source += " LEFT JOIN " + edges + " a ON a." + child + " = s." + key
			sibling += " LEFT JOIN " + edges + " b ON b." + child + " = " + column
			left, right = "a."+parent, "b."+parent
		}
		stmt = "SELECT DISTINCT " + column + " FROM " + source + " CROSS JOIN " + sibling +
			" WHERE s." + key + " = " + start + " AND " + column + " <> s." + key +
			" AND (" + left + " = " + right + " OR (" + left + " IS NULL AND " + right + " IS NULL))"
	default:
		from, to := "c."+b.col("ancestor_id"), "c."+b.col("descendant_id")
		if kind == ancestorQuery || kind == parentQuery || (kind == walkQuery && q.Direction == Up) {
			from, to = to, from
		}
		column, depth = to, "c."+b.col("depth")
		stmt = "SELECT " + to + " FROM " + b.table("closures") + " c WHERE " + from + " = " + start
		if kind == childQuery || kind == parentQuery {
			stmt += " AND " + depth + " = 1"
		} else {
			if !q.IncludeSelf && kind != subtreeQuery && kind != leafQuery {
				stmt += " AND " + depth + " > 0"
			}
			if q.MaxDepth > 0 {
				stmt += " AND " + depth + " <= " + bind(q.MaxDepth)
			}
			if kind == leafQuery {
				links := nodes
				if b.dag {
					links = b.table("edges")
				}
				stmt += " AND NOT EXISTS (SELECT 1 FROM " + links + " e WHERE e." + parent + " = " + to + ")"
			}
			if b.dag {
				stmt += " GROUP BY " + to
				depth = "MIN(" + depth + ")"
			}
		}
	}
	reverse := ""
	if q.Descending {
		reverse = " DESC"
	}
	if q.Order == ByDepth && depth != "" {
		stmt += " ORDER BY " + depth + reverse + ", " + column
	} else {
		stmt += " ORDER BY " + column + reverse
	}
	if q.Limit > 0 || q.Offset > 0 {
		limit := int64(q.Limit)
		if limit == 0 {
			limit = math.MaxInt64
		}
		stmt += " LIMIT " + bind(limit)
		if q.Offset > 0 {
			stmt += " OFFSET " + bind(q.Offset)
		}
	}
	return stmt, args, nil
}

// Stream visits each matching ID once, in query order. Returning an error from
// yield closes the cursor and stops iteration. Do not reuse the open transaction
// inside yield.
func (b *base[I]) Stream(ctx context.Context, id I, q Query, yield func(I) error) error {
	return b.stream(ctx, id, walkQuery, q, yield)
}

func (b *base[I]) stream(ctx context.Context, id I, kind selection, q Query, yield func(I) error) error {
	if yield == nil {
		return ErrInvalid
	}
	stmt, args, err := b.selectSQL(ctx, id, kind, q)
	if err != nil {
		return err
	}
	return b.run(ctx, false, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, stmt, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		found := false
		for rows.Next() {
			if err := ctx.Err(); err != nil {
				return err
			}
			var raw any
			if err := rows.Scan(&raw); err != nil {
				return err
			}
			item, err := b.decode(raw)
			if err != nil {
				return err
			}
			found = true
			if err := yield(item); err != nil {
				return err
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// An empty page can also mean the starting node does not exist.
		if !found && kind != rootQuery {
			var one int
			find := "SELECT 1 FROM " + b.table("nodes") + " WHERE " + b.col("id") + " = " + b.d.Bind(1)
			err := tx.QueryRowContext(ctx, find, args[0]).Scan(&one)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		return nil
	})
}

func (b *base[I]) collect(ctx context.Context, id I, kind selection, opts []Query) ([]I, error) {
	var q Query
	if len(opts) > 1 {
		return nil, ErrInvalid
	}
	if len(opts) == 1 {
		q = opts[0]
	}
	result := []I{}
	err := b.stream(ctx, id, kind, q, func(v I) error {
		result = append(result, v)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// Roots returns nodes with no parents.
func (b *base[I]) Roots(ctx context.Context, q ...Query) ([]I, error) {
	var zero I
	return b.collect(ctx, zero, rootQuery, q)
}

// Children returns the direct children of id.
func (b *base[I]) Children(ctx context.Context, id I, q ...Query) ([]I, error) {
	return b.collect(ctx, id, childQuery, q)
}

// Parents returns the direct parents of id.
func (d *DAG[I]) Parents(ctx context.Context, id I, q ...Query) ([]I, error) {
	return d.collect(ctx, id, parentQuery, q)
}

// Parent returns the direct parent, or a zero value and false for a root.
func (f *Forest[I]) Parent(ctx context.Context, id I) (I, bool, error) {
	parents, err := f.collect(ctx, id, parentQuery, nil)
	if len(parents) == 1 {
		return parents[0], true, nil
	}
	var zero I
	if len(parents) > 1 {
		return zero, false, ErrIntegrity
	}
	return zero, false, err
}

// Siblings returns other nodes with a common parent, or other roots for a root.
func (b *base[I]) Siblings(ctx context.Context, id I, q ...Query) ([]I, error) {
	return b.collect(ctx, id, siblingQuery, q)
}

// Ancestors returns strict ancestors unless IncludeSelf is set.
func (b *base[I]) Ancestors(ctx context.Context, id I, q ...Query) ([]I, error) {
	return b.collect(ctx, id, ancestorQuery, q)
}

// Descendants returns strict descendants unless IncludeSelf is set.
func (b *base[I]) Descendants(ctx context.Context, id I, q ...Query) ([]I, error) {
	return b.collect(ctx, id, descendantQuery, q)
}

// Subtree returns id and its descendants.
func (b *base[I]) Subtree(ctx context.Context, id I, q ...Query) ([]I, error) {
	return b.collect(ctx, id, subtreeQuery, q)
}

// Leaves returns the leaves of the subtree, including id if it has no children.
func (b *base[I]) Leaves(ctx context.Context, id I, q ...Query) ([]I, error) {
	return b.collect(ctx, id, leafQuery, q)
}
