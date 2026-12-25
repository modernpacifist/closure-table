package closuretable

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"maps"
	"strings"
)

func (m *model[I]) copyModel() *model[I] {
	c := *m
	c.ids = maps.Clone(m.ids)
	c.out = maps.Clone(m.out)
	c.in = maps.Clone(m.in)
	c.payload = maps.Clone(m.payload)
	for k := range m.ids {
		c.in[k] = maps.Clone(m.in[k])
		c.out[k] = maps.Clone(m.out[k])
	}
	return &c
}

func (b *base[I]) write(ctx context.Context, fn func(*model[I]) error) error {
	return b.run(ctx, true, func(tx *sql.Tx) error {
		old, e := b.load(ctx, tx)
		if e != nil {
			return e
		}
		next := old.copyModel()
		if e = fn(next); e != nil {
			return e
		}
		return b.persist(ctx, tx, old, next)
	})
}

func (b *base[I]) scanRows(ctx context.Context, tx *sql.Tx, table string, cols []string, fn func(*sql.Rows) error) error {
	names := make([]string, len(cols))
	for i, c := range cols {
		names[i] = b.col(c)
	}
	rows, e := tx.QueryContext(ctx, "SELECT "+strings.Join(names, ",")+" FROM "+b.table(table))
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		if e = fn(rows); e != nil {
			return e
		}
	}
	return rows.Err()
}

func (b *base[I]) load(ctx context.Context, tx *sql.Tx) (*model[I], error) {
	m := b.empty()
	cols := []string{"id"}
	if !b.dag {
		cols = append(cols, "parent_id")
	}
	var links [][2]string
	e := b.scanRows(ctx, tx, "nodes", cols, func(r *sql.Rows) error {
		var v, p any
		args := []any{&v, &p}
		if e := r.Scan(args[:len(cols)]...); e != nil {
			return e
		}
		id, e := b.decode(v)
		if e != nil {
			return e
		}
		if e = m.add(id); e != nil {
			return fmt.Errorf("%w: %w", ErrIntegrity, e)
		}
		if p != nil {
			parent, e := b.decode(p)
			if e != nil {
				return e
			}
			links = append(links, [2]string{m.key(parent), m.key(id)})
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	if b.dag {
		e = b.scanRows(ctx, tx, "edges", []string{"parent_id", "child_id"}, func(r *sql.Rows) error {
			var p, c any
			if e := r.Scan(&p, &c); e != nil {
				return e
			}
			a, e := b.decode(p)
			if e != nil {
				return e
			}
			d, e := b.decode(c)
			if e != nil {
				return e
			}
			links = append(links, [2]string{m.key(a), m.key(d)})
			return nil
		})
		if e != nil {
			return nil, e
		}
	}
	for _, l := range links {
		p, c := l[0], l[1]
		if m.out[p] == nil || m.in[c] == nil || m.out[p][c] {
			return nil, ErrIntegrity
		}
		m.out[p][c] = true
		m.in[c][p] = true
	}
	if _, e = m.topo(); e != nil {
		return nil, fmt.Errorf("%w: %w", ErrIntegrity, e)
	}
	if b.cfg.managed {
		e = b.scanRows(ctx, tx, "payloads", []string{"id", "data"}, func(r *sql.Rows) error {
			var v any
			var data []byte
			if e := r.Scan(&v, &data); e != nil {
				return e
			}
			id, e := b.decode(v)
			if e != nil {
				return e
			}
			k, e := m.require(id)
			if e != nil {
				return ErrIntegrity
			}
			m.payload[k] = data
			return nil
		})
		if e != nil {
			return nil, e
		}
		if len(m.payload) != len(m.ids) {
			return nil, ErrIntegrity
		}
	}
	return m, nil
}

func (b *base[I]) paths(ctx context.Context, tx *sql.Tx) (map[pathKey]int64, error) {
	cols := []string{"ancestor_id", "descendant_id", "depth"}
	if b.dag {
		cols = append(cols, "path_count")
	}
	paths := map[pathKey]int64{}
	e := b.scanRows(ctx, tx, "closures", cols, func(r *sql.Rows) error {
		var a, c any
		var depth int
		n := int64(1)
		args := []any{&a, &c, &depth, &n}
		if e := r.Scan(args[:len(cols)]...); e != nil {
			return e
		}
		p, e := b.decode(a)
		if e != nil {
			return e
		}
		d, e := b.decode(c)
		if e != nil {
			return e
		}
		paths[pathKey{b.key(p), b.key(d), depth}] = n
		return nil
	})
	return paths, e
}

func (b *base[I]) insertSQL(table string, columns ...string) string {
	marks := make([]string, len(columns))
	for i, c := range columns {
		columns[i] = b.col(c)
		marks[i] = b.d.Bind(i + 1)
	}
	return "INSERT INTO " + b.table(table) + " (" + strings.Join(columns, ",") + ") VALUES (" + strings.Join(marks, ",") + ")"
}

func (b *base[I]) pathChanges(ctx context.Context, tx *sql.Tx, m *model[I], old, next map[pathKey]int64, removeOnly bool) error {
	c, d := b.col, b.d.Bind
	del := "DELETE FROM " + b.table("closures") + " WHERE " + c("ancestor_id") + "=" + d(1) + " AND " + c("descendant_id") + "=" + d(2) + " AND " + c("depth") + "=" + d(3)
	cols := []string{"ancestor_id", "descendant_id", "depth"}
	if b.dag {
		cols = append(cols, "path_count")
	}
	ins := b.insertSQL("closures", cols...)
	source, target, query := old, next, del
	if !removeOnly {
		source, target, query = next, old, ins
	}
	var stmt *sql.Stmt
	for p, n := range source {
		if v, ok := target[p]; ok && n == v {
			continue
		}
		if stmt == nil {
			var e error
			stmt, e = tx.PrepareContext(ctx, query)
			if e != nil {
				return e
			}
			defer stmt.Close()
		}
		if m.out[p.a] == nil || m.out[p.b] == nil {
			return ErrIntegrity
		}
		a, e := b.encode(m.ids[p.a])
		if e != nil {
			return e
		}
		z, e := b.encode(m.ids[p.b])
		if e != nil {
			return e
		}
		args := []any{a, z, p.depth}
		if !removeOnly && b.dag {
			args = append(args, n)
		}
		if _, e = stmt.ExecContext(ctx, args...); e != nil {
			return e
		}
	}
	return nil
}

type callbacks[I any] struct {
	create, remove func(context.Context, *sql.Tx, []I) error
}

// WithBinding delegates changes to the application's node table to callbacks.
// Use WithTx and roll back the transaction on any error.
func WithBinding[I any](create, remove func(context.Context, *sql.Tx, []I) error) Option {
	return func(c *config) error {
		c.binding = true
		c.callbacks = callbacks[I]{create, remove}
		return nil
	}
}

// Apply the graph delta in foreign-key order. Remove old paths and edges
// before deleting nodes, then connect the surviving and newly created IDs.
func (b *base[I]) persist(ctx context.Context, tx *sql.Tx, old, next *model[I]) error {
	if _, e := next.topo(); e != nil {
		return e
	}
	var before, after map[pathKey]int64
	var e error
	if !next.replace {
		before, e = b.paths(ctx, tx)
		if e != nil {
			return e
		}
		if b.dag {
			after, e = dagDelta(old, next, before)
		} else {
			after, e = forestDelta(old, next, before)
		}
		if e != nil {
			return e
		}
	}
	if after == nil {
		after, e = next.closure()
		if e != nil {
			return e
		}
	}
	var added, removed []I
	values := map[string]any{}
	for _, m := range []*model[I]{old, next} {
		for k, id := range m.ids {
			if b.key(id) != k {
				return ErrInvalid
			}
			v, e := b.encode(id)
			if e != nil {
				return e
			}
			values[k] = v
		}
	}
	for _, k := range next.keys() {
		if old.out[k] == nil {
			added = append(added, next.ids[k])
		}
	}
	for _, k := range old.keys() {
		if next.out[k] == nil {
			removed = append(removed, old.ids[k])
		}
	}
	cb, _ := b.cfg.callbacks.(callbacks[I])
	if b.cfg.binding && (len(added) > 0 || len(removed) > 0) {
		if b.tx == nil || b.internal || len(added) > 0 && cb.create == nil || len(removed) > 0 && cb.remove == nil {
			return ErrOwnership
		}
		if len(added) > 0 {
			if e = cb.create(ctx, tx, added); e != nil {
				return e
			}
		}
	}
	c, t, d := b.col, b.table, b.d.Bind
	exec := func(q string, args ...any) error { _, e := tx.ExecContext(ctx, q, args...); return e }
	where := " WHERE " + c("id") + "=" + d(1)
	if !b.cfg.binding {
		for _, id := range added {
			v := values[b.key(id)]
			if b.dag {
				e = exec(b.insertSQL("nodes", "id"), v)
			} else {
				e = exec(b.insertSQL("nodes", "id", "parent_id"), v, nil)
			}
			if e != nil {
				return e
			}
		}
	}
	if next.replace {
		_, e = tx.ExecContext(ctx, "DELETE FROM "+t("closures"))
	} else {
		e = b.pathChanges(ctx, tx, old, before, after, true)
	}
	if e != nil {
		return e
	}
	for p, children := range old.out {
		for k := range children {
			if !next.out[p][k] {
				if b.dag {
					e = exec("DELETE FROM "+t("edges")+" WHERE "+c("parent_id")+"="+d(1)+" AND "+c("child_id")+"="+d(2), values[p], values[k])
				} else {
					e = exec("UPDATE "+t("nodes")+" SET "+c("parent_id")+"=NULL"+where, values[k])
				}
				if e != nil {
					return e
				}
			}
		}
	}
	if b.cfg.binding && len(removed) > 0 {
		if e = cb.remove(ctx, tx, removed); e != nil {
			return e
		}
	} else {
		for _, id := range removed {
			v := values[b.key(id)]
			if b.cfg.managed {
				if e = exec("DELETE FROM "+t("payloads")+where, v); e != nil {
					return e
				}
			}
			if e = exec("DELETE FROM "+t("nodes")+where, v); e != nil {
				return e
			}
		}
	}
	for p, children := range next.out {
		for k := range children {
			if !old.out[p][k] {
				if b.dag {
					e = exec(b.insertSQL("edges", "parent_id", "child_id"), values[p], values[k])
				} else {
					e = exec("UPDATE "+t("nodes")+" SET "+c("parent_id")+"="+d(1)+" WHERE "+c("id")+"="+d(2), values[p], values[k])
				}
				if e != nil {
					return e
				}
			}
		}
	}
	if b.cfg.managed {
		if len(next.payload) != len(next.ids) {
			return ErrOwnership
		}
		for k, data := range next.payload {
			v, ok := old.payload[k]
			if !ok {
				e = exec(b.insertSQL("payloads", "id", "data"), values[k], data)
			} else if !bytes.Equal(v, data) {
				e = exec("UPDATE "+t("payloads")+" SET "+c("data")+"="+d(1)+" WHERE "+c("id")+"="+d(2), data, values[k])
			}
			if e != nil {
				return e
			}
		}
	}
	if b.cfg.binding {
		actual, e := b.load(ctx, tx)
		if e != nil {
			return e
		}
		if !maps.EqualFunc(actual.out, next.out, maps.Equal[map[string]bool, map[string]bool]) {
			return ErrIntegrity
		}
	}
	return b.pathChanges(ctx, tx, next, before, after, false)
}
