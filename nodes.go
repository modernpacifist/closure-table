package closuretable

import (
	"context"
	"database/sql"
	"strings"
)

// AddRoot registers an isolated node with its depth-zero closure.
func (b *base[I]) AddRoot(ctx context.Context, id I) error { return b.addOne(ctx, id, nil) }

// AddNode registers id as a new child of parent.
func (b *base[I]) AddNode(ctx context.Context, id, parent I) error { return b.addOne(ctx, id, &parent) }

func (b *base[I]) addOne(ctx context.Context, id I, parent *I) error {
	if b.cfg.binding || b.cfg.managed {
		return b.write(ctx, func(m *model[I]) error {
			if err := m.add(id); err != nil || parent == nil {
				return err
			}
			k, err := m.require(*parent)
			if err != nil {
				return err
			}
			return m.link(k, m.key(id))
		})
	}
	v, err := b.encode(id)
	if err != nil {
		return err
	}
	return b.run(ctx, true, func(tx *sql.Tx) error {
		c, t, d := b.col, b.table, b.d.Bind
		var p any
		if parent != nil {
			p, err = b.encode(*parent)
			if err != nil {
				return err
			}
			if b.key(*parent) == b.key(id) {
				return ErrCycle
			}
			ok, e := b.hasID(ctx, tx, p)
			if e != nil {
				return e
			}
			if !ok {
				return ErrNotFound
			}
			var n int
			e = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+t("closures")+" WHERE "+c("ancestor_id")+"="+d(1)+" AND "+c("descendant_id")+"="+d(2)+" AND "+c("depth")+"=0", p, p).Scan(&n)
			if e != nil {
				return e
			}
			if n != 1 {
				return ErrIntegrity
			}
		}
		if b.dag {
			_, err = tx.ExecContext(ctx, b.insertSQL("nodes", "id"), v)
			if err == nil && parent != nil {
				_, err = tx.ExecContext(ctx, b.insertSQL("edges", "parent_id", "child_id"), p, v)
			}
		} else {
			_, err = tx.ExecContext(ctx, b.insertSQL("nodes", "id", "parent_id"), v, p)
		}
		if err != nil {
			return err
		}
		cols := []string{c("ancestor_id"), c("descendant_id"), c("depth")}
		self := d(1) + "," + d(2) + ",0"
		inherited := c("ancestor_id") + "," + d(1) + "," + c("depth") + "+1"
		if b.dag {
			cols = append(cols, c("path_count"))
			self += ",1"
			inherited += "," + c("path_count")
		}
		prefix := "INSERT INTO " + t("closures") + " (" + strings.Join(cols, ",") + ") "
		if _, err = tx.ExecContext(ctx, prefix+"VALUES ("+self+")", v, v); err != nil || parent == nil {
			return err
		}
		_, err = tx.ExecContext(ctx, prefix+"SELECT "+inherited+" FROM "+t("closures")+" WHERE "+c("descendant_id")+"="+d(2), v, p)
		return err
	})
}

func (b *base[I]) hasID(ctx context.Context, tx *sql.Tx, v any) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+b.table("nodes")+" WHERE "+b.col("id")+"="+b.d.Bind(1), v).Scan(&n)
	return n != 0, err
}

// Exists reports whether the application ID is registered.
func (b *base[I]) Exists(ctx context.Context, id I) (bool, error) {
	v, err := b.encode(id)
	if err != nil {
		return false, err
	}
	var ok bool
	err = b.run(ctx, false, func(tx *sql.Tx) error { var e error; ok, e = b.hasID(ctx, tx, v); return e })
	return ok, err
}
