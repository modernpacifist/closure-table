package closuretable

import (
	"bytes"
	"context"
	"database/sql"
)

// CopySubtree duplicates id and all its descendants once, retaining only
// internal edges. A nil parent makes the new copy a root.
func (b *base[I]) CopySubtree(ctx context.Context, id I, parent *I, mapID func(I) (I, error)) error {
	if mapID == nil {
		return ErrInvalid
	}
	return b.write(ctx, func(m *model[I]) error {
		root, err := m.require(id)
		if err != nil {
			return err
		}
		var p string
		if parent != nil {
			p, err = m.require(*parent)
			if err != nil {
				return err
			}
		}
		keys := []string{root}
		seen := map[string]bool{root: true}
		for i := 0; i < len(keys); i++ {
			for _, c := range m.sorted(m.out[keys[i]]) {
				if !seen[c] {
					seen[c] = true
					keys = append(keys, c)
				}
			}
		}
		mapped, err := m.copyNodes(ctx, m, keys, b.mapper(b, mapID), nil)
		if err != nil || parent == nil {
			return err
		}
		return m.link(p, mapped[root])
	})
}

// Clone copies the forest into an empty hierarchy on the same *sql.DB.
// If either hierarchy is bound to a transaction, both use that transaction.
func (f *Forest[I]) Clone(ctx context.Context, target *Forest[I], mapID func(I) (I, error)) error {
	if target == nil {
		return ErrInvalid
	}
	return f.clone(ctx, target.base, mapID, nil)
}

// Clone copies the DAG into an empty hierarchy on the same *sql.DB.
func (g *DAG[I]) Clone(ctx context.Context, target *DAG[I], mapID func(I) (I, error)) error {
	if target == nil {
		return ErrInvalid
	}
	return g.clone(ctx, target.base, mapID, nil)
}

func (b *base[I]) clone(ctx context.Context, target *base[I], mapID func(I) (I, error), convert func([]byte) ([]byte, error)) error {
	if target == nil || mapID == nil || b.db != target.db || b.dag != target.dag || b.tx != nil && target.tx != nil && b.tx != target.tx {
		return ErrInvalid
	}
	if b.cfg.managed != target.cfg.managed {
		return ErrOwnership
	}
	if b.table("metadata") == target.table("metadata") {
		return ErrConflict
	}
	if b.tx != nil {
		target = target.bound(b.tx)
		target.internal = target.internal || b.internal
	} else if target.tx != nil {
		b = b.bound(target.tx)
		b.internal = target.internal
	}

	// Lock both before reading either. Opposite copies acquire the locks in
	// the same order, independent of which hierarchy is the destination.
	first, second := b, target
	if first.table("metadata") > second.table("metadata") {
		first, second = second, first
	}
	return first.run(ctx, true, func(tx *sql.Tx) error {
		bound := second.bound(tx)
		bound.internal = bound.internal || first.tx == nil
		return bound.run(ctx, true, func(tx *sql.Tx) error {
			old, err := target.load(ctx, tx)
			if err != nil {
				return err
			}
			if len(old.ids) != 0 {
				return ErrConflict
			}
			source, err := b.load(ctx, tx)
			if err != nil {
				return err
			}
			next := target.empty()
			if _, err = source.copyNodes(ctx, next, source.keys(), b.mapper(target, mapID), convert); err != nil {
				return err
			}
			return target.persist(ctx, tx, old, next)
		})
	})
}

// Isolate mutable IDs on both sides of the callback. A mapper can edit its
// input in place or return a buffer reused on the next call.
func (b *base[I]) mapper(target *base[I], mapID func(I) (I, error)) func(I) (I, error) {
	return func(id I) (I, error) {
		id, err := b.copyID(id)
		if err != nil {
			return id, err
		}
		mapped, err := mapID(id)
		if err != nil {
			return mapped, err
		}
		return target.copyID(mapped)
	}
}

func (b *base[I]) copyID(id I) (I, error) {
	v, err := b.encode(id)
	if err != nil {
		return id, err
	}
	if data, ok := v.([]byte); ok {
		v = bytes.Clone(data)
	}
	return b.decode(v)
}

func (m *model[I]) copyNodes(ctx context.Context, target *model[I], keys []string, mapID func(I) (I, error), convert func([]byte) ([]byte, error)) (map[string]string, error) {
	mapped := make(map[string]string, len(keys))
	for _, k := range keys {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		id, err := mapID(m.ids[k])
		if err != nil {
			return nil, err
		}
		if err = target.add(id); err != nil {
			return nil, err
		}
		mapped[k] = target.key(id)
		if data, ok := m.payload[k]; ok {
			if convert != nil {
				data, err = convert(data)
				if err != nil {
					return nil, err
				}
			}
			target.payload[mapped[k]] = data
		}
	}
	for _, k := range keys {
		for c := range m.out[k] {
			if err := target.link(mapped[k], mapped[c]); err != nil {
				return nil, err
			}
		}
	}
	return mapped, nil
}
