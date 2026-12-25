package closuretable

import (
	"bytes"
	"context"
	"database/sql"
)

// Structure holds every ID (including isolated roots) and all direct edges.
type Structure[I any] struct {
	IDs   []I
	Edges []Edge[I]
}

// Snapshot is a versioned export of a forest or DAG. Managed snapshots have
// one encoded value per ID, in the same order. Otherwise Values is nil.
type Snapshot[I any] struct {
	Structure[I]
	Version int
	Mode    string
	Values  [][]byte
	// Set IDCodec for Diff after deserializing IDs that use a custom codec.
	// Restore always uses the destination graph's codec.
	IDCodec IDCodec[I] `json:"-"`
}

// Changes describes the edits from one snapshot to another. ChangedValues
// lists IDs present in both snapshots with different encoded data.
type Changes[I any] struct {
	AddedIDs, RemovedIDs, ChangedValues []I
	AddedEdges, RemovedEdges            []Edge[I]
}

// Export returns only the structure, ordered by ID and then by edge endpoints.
func (b *base[I]) Export(ctx context.Context) (Structure[I], error) {
	s, err := b.snapshot(ctx, false)
	return s.Structure, err
}

// Snapshot reads the complete hierarchy in a single transaction.
func (b *base[I]) Snapshot(ctx context.Context) (Snapshot[I], error) {
	return b.snapshot(ctx, true)
}

func (b *base[I]) snapshot(ctx context.Context, values bool) (Snapshot[I], error) {
	s := Snapshot[I]{Version: 1, Mode: b.mode()}
	s.IDCodec, _ = b.cfg.codec.(IDCodec[I])
	err := b.run(ctx, false, func(tx *sql.Tx) error {
		// Registry readers may export managed structure, but a full snapshot
		// must never silently omit the managed values.
		if values && b.ownership() == "registry" {
			var owner string
			if err := tx.QueryRowContext(ctx, "SELECT ownership FROM "+b.table("metadata")+" WHERE id=1").Scan(&owner); err != nil {
				return err
			}
			if owner == "managed" {
				return ErrOwnership
			}
		}
		m, err := b.load(ctx, tx)
		if err != nil {
			return err
		}
		if values && b.cfg.managed {
			s.Values = make([][]byte, 0, len(m.ids))
		}
		for _, k := range m.keys() {
			s.IDs = append(s.IDs, m.ids[k])
			if s.Values != nil {
				s.Values = append(s.Values, m.payload[k])
			}
			for _, c := range m.sorted(m.out[k]) {
				s.Edges = append(s.Edges, Edge[I]{m.ids[k], m.ids[c]})
			}
		}
		return nil
	})
	if err != nil {
		return Snapshot[I]{}, err
	}
	return s, nil
}

// Import loads direct edges and nodes into an empty hierarchy.
func (b *base[I]) Import(ctx context.Context, s Structure[I]) error {
	return b.importSnapshot(ctx, Snapshot[I]{Version: 1, Mode: b.mode(), Structure: s})
}

func (b *base[I]) importSnapshot(ctx context.Context, s Snapshot[I]) error {
	return b.write(ctx, func(m *model[I]) error {
		if len(m.ids) != 0 {
			return ErrConflict
		}
		return b.loadSnapshot(m, s)
	})
}

// Restore replaces the hierarchy atomically. It requires explicit consent
// (replace=true) even when the destination is empty.
func (b *base[I]) Restore(ctx context.Context, s Snapshot[I], replace bool) error {
	if !replace {
		return ErrRestricted
	}
	return b.write(ctx, func(m *model[I]) error {
		*m = *b.empty()
		m.replace = true
		return b.loadSnapshot(m, s)
	})
}

func (b *base[I]) loadSnapshot(m *model[I], s Snapshot[I]) error {
	if s.Version != 1 || s.Mode != b.mode() {
		return ErrInvalid
	}
	if b.cfg.managed != (s.Values != nil) {
		return ErrOwnership
	}
	if s.Values != nil && len(s.Values) != len(s.IDs) {
		return ErrInvalid
	}
	for i, id := range s.IDs {
		if err := m.add(id); err != nil {
			return err
		}
		if s.Values != nil {
			if s.Values[i] == nil {
				return ErrInvalid
			}
			m.payload[m.key(id)] = s.Values[i]
		}
	}
	return m.addEdges(s.Edges)
}

// Diff validates both snapshots and compares direct edges, IDs and values,
// ignoring input order. The snapshots must use the same mode and ID encoding.
func Diff[I any](a, b Snapshot[I]) (Changes[I], error) {
	g := base[I]{dag: a.Mode == "dag"}
	g.cfg.managed = a.Values != nil
	var diff Changes[I]
	codec := a.IDCodec
	if codec == nil {
		codec = b.IDCodec
	}
	if codec != nil {
		if err := WithCodec(codec)(&g.cfg); err != nil {
			return diff, err
		}
	}
	before, after := g.empty(), g.empty()
	if err := g.loadSnapshot(before, a); err != nil {
		return diff, err
	}
	if err := g.loadSnapshot(after, b); err != nil {
		return diff, err
	}
	diff.AddedIDs, diff.AddedEdges = after.difference(before)
	diff.RemovedIDs, diff.RemovedEdges = before.difference(after)
	for _, k := range after.keys() {
		if before.out[k] != nil && !bytes.Equal(before.payload[k], after.payload[k]) {
			diff.ChangedValues = append(diff.ChangedValues, after.ids[k])
		}
	}
	return diff, nil
}

func (m *model[I]) difference(other *model[I]) ([]I, []Edge[I]) {
	var ids []I
	var edges []Edge[I]
	for _, k := range m.keys() {
		if other.out[k] == nil {
			ids = append(ids, m.ids[k])
		}
		for _, c := range m.sorted(m.out[k]) {
			if !other.out[k][c] {
				edges = append(edges, Edge[I]{m.ids[k], m.ids[c]})
			}
		}
	}
	return ids, edges
}
