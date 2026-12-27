package closuretable

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
)

// Graph is the common API of *Forest[I] and *DAG[I].
type Graph[I any] interface {
	CreateSchema(ctx context.Context) error
	AddRoot(ctx context.Context, id I) error
	AddNode(ctx context.Context, id, parent I) error
	Exists(ctx context.Context, id I) (bool, error)
	AddNodes(ctx context.Context, nodes []Node[I]) error
	DetachNode(ctx context.Context, id I) error
	InsertBetween(ctx context.Context, parent, child, id I) error
	Delete(ctx context.Context, id I, s ...Strategy) error
	DeleteNode(ctx context.Context, id I) error
	DeleteSubtree(ctx context.Context, id I) error
	DeleteNodes(ctx context.Context, ids []I, s ...Strategy) error
	Explain(ctx context.Context, id I, q Query) (string, []any, error)
	Stream(ctx context.Context, id I, q Query, yield func(I) error) error
	Roots(ctx context.Context, q ...Query) ([]I, error)
	Children(ctx context.Context, id I, q ...Query) ([]I, error)
	Siblings(ctx context.Context, id I, q ...Query) ([]I, error)
	Ancestors(ctx context.Context, id I, q ...Query) ([]I, error)
	Descendants(ctx context.Context, id I, q ...Query) ([]I, error)
	Subtree(ctx context.Context, id I, q ...Query) ([]I, error)
	Leaves(ctx context.Context, id I, q ...Query) ([]I, error)
	BFS(ctx context.Context, id I) ([]I, error)
	DFS(ctx context.Context, id I) ([]I, error)
	Depth(ctx context.Context, id I) (int, error)
	Height(ctx context.Context, id I) (int, error)
	CountChildren(ctx context.Context, id I) (int, error)
	CountDescendants(ctx context.Context, id I) (int, error)
	CountAncestors(ctx context.Context, id I) (int, error)
	CountLeaves(ctx context.Context, id I) (int, error)
	IsRoot(ctx context.Context, id I) (bool, error)
	IsLeaf(ctx context.Context, id I) (bool, error)
	HasChildren(ctx context.Context, id I) (bool, error)
	IsAncestor(ctx context.Context, a, z I) (bool, error)
	IsDescendant(ctx context.Context, a, z I) (bool, error)
	IsParent(ctx context.Context, parent, child I) (bool, error)
	WouldCreateCycle(ctx context.Context, parent, child I) (bool, error)
	IsSibling(ctx context.Context, a, z I) (bool, error)
	Validate(ctx context.Context) (Report, error)
	Rebuild(ctx context.Context) error
	Repair(ctx context.Context) error
	Export(ctx context.Context) (Structure[I], error)
	Snapshot(ctx context.Context) (Snapshot[I], error)
	Import(ctx context.Context, s Structure[I]) error
	Restore(ctx context.Context, s Snapshot[I], replace bool) error
	CopySubtree(ctx context.Context, id I, parent *I, mapID func(I) (I, error)) error
	Distance(ctx context.Context, a, b I) (int, error)
}

// Codec serializes values for storage. Encode must return non-nil bytes.
// Implementations must be safe for concurrent calls and leave input bytes intact.
type Codec[T any] interface {
	Encode(T) ([]byte, error)
	Decode([]byte) (T, error)
}

type jsonCodec[T any] struct{}

func (jsonCodec[T]) Encode(v T) ([]byte, error) { return json.Marshal(v) }
func (jsonCodec[T]) Decode(data []byte) (T, error) {
	var v T
	err := json.Unmarshal(data, &v)
	return v, err
}

// Store maintains one typed value per node. Forest-only and DAG-only methods
// return ErrInvalid when called on the other kind of hierarchy.
type Store[I, T any] struct {
	*base[I]
	codec Codec[T]
}

// NewStore configures managed storage on a copy of g, using JSON if codec is nil.
// Call CreateSchema on the store before use. The original graph can still read
// the structure but only the store can modify it.
func NewStore[I, T any](g Graph[I], codec Codec[T]) (*Store[I, T], error) {
	var b *base[I]
	switch graph := g.(type) {
	case *Forest[I]:
		if graph != nil {
			b = graph.base
		}
	case *DAG[I]:
		if graph != nil {
			b = graph.base
		}
	}
	if b == nil {
		return nil, ErrInvalid
	}
	if b.cfg.binding {
		return nil, ErrOwnership
	}
	if codec == nil {
		codec = jsonCodec[T]{}
	} else if isNilID(reflect.ValueOf(codec)) {
		return nil, ErrInvalid
	}
	managed := *b
	managed.cfg.managed, managed.trusted = true, true
	return &Store[I, T]{base: &managed, codec: codec}, nil
}

// WithTx binds all store operations to a caller-owned transaction.
func (s *Store[I, T]) WithTx(tx *sql.Tx) *Store[I, T] {
	return &Store[I, T]{base: s.bound(tx), codec: s.codec}
}

// Transaction executes fn atomically and rolls back on error or panic.
func (s *Store[I, T]) Transaction(ctx context.Context, fn func(*Store[I, T]) error) error {
	if fn == nil {
		return ErrInvalid
	}
	return s.transaction(ctx, func(tx *sql.Tx) error {
		child := s.WithTx(tx)
		child.internal = true
		return fn(child)
	})
}

func (s *Store[I, T]) encodeValue(v T) ([]byte, error) {
	data, err := s.codec.Encode(v)
	if err == nil && data == nil {
		return nil, ErrInvalid
	}
	return data, err
}

// Create inserts a node and its value. A nil parent creates a root.
func (s *Store[I, T]) Create(ctx context.Context, id I, parent *I, v T) error {
	return s.AddNodes(ctx, []Node[I]{{ID: id, Parent: parent}}, []T{v})
}

// AddRoot inserts a root with its value.
func (s *Store[I, T]) AddRoot(ctx context.Context, id I, v T) error {
	return s.Create(ctx, id, nil, v)
}

// AddNode inserts a child with its value.
func (s *Store[I, T]) AddNode(ctx context.Context, id, parent I, v T) error {
	return s.Create(ctx, id, &parent, v)
}

// AddNodes atomically inserts nodes and their corresponding values in input order.
func (s *Store[I, T]) AddNodes(ctx context.Context, nodes []Node[I], values []T) error {
	if len(nodes) != len(values) {
		return ErrInvalid
	}
	return s.write(ctx, func(m *model[I]) error {
		if err := m.addNodes(nodes); err != nil {
			return err
		}
		for i, node := range nodes {
			data, err := s.encodeValue(values[i])
			if err != nil {
				return err
			}
			m.payload[m.key(node.ID)] = data
		}
		return nil
	})
}

// Get returns the value of id or ErrNotFound for a missing node.
func (s *Store[I, T]) Get(ctx context.Context, id I) (T, error) {
	values, err := s.GetMany(ctx, []I{id})
	if err != nil {
		var zero T
		return zero, err
	}
	return values[0], nil
}

// GetMany returns values from one snapshot in input order, including duplicates.
func (s *Store[I, T]) GetMany(ctx context.Context, ids []I) ([]T, error) {
	values := make([]T, 0, len(ids))
	err := s.run(ctx, false, func(tx *sql.Tx) error {
		for batch := range slices.Chunk(ids, s.d.Limit()) {
			data, err := s.readPayloads(ctx, tx, batch)
			if err != nil {
				return err
			}
			for _, raw := range data {
				value, err := s.codec.Decode(raw)
				if err != nil {
					return err
				}
				values = append(values, value)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return values, nil
}

// readPayloads reads one non-empty batch. The outer join distinguishes a
// missing node from an existing node whose payload has been lost.
func (s *Store[I, T]) readPayloads(ctx context.Context, tx *sql.Tx, ids []I) ([][]byte, error) {
	args := make([]any, len(ids))
	marks := make([]string, len(ids))
	for i, id := range ids {
		value, err := s.encode(id)
		if err != nil {
			return nil, err
		}
		args[i], marks[i] = value, s.d.Bind(i+1)
	}
	idCol := s.col("id")
	stmt := "SELECT n." + idCol + ", p." + s.col("data") + " FROM " + s.table("nodes") + " n LEFT JOIN " +
		s.table("payloads") + " p ON n." + idCol + " = p." + idCol + " WHERE n." + idCol + " IN (" + strings.Join(marks, ",") + ")"
	rows, err := tx.QueryContext(ctx, stmt, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := make(map[string][]byte, len(ids))
	for rows.Next() {
		var raw any
		var data []byte
		if err = rows.Scan(&raw, &data); err != nil {
			return nil, err
		}
		id, err := s.decode(raw)
		if err != nil {
			return nil, err
		}
		k := s.key(id)
		if data == nil || found[k] != nil {
			return nil, ErrIntegrity
		}
		found[k] = data
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	ordered := make([][]byte, len(ids))
	for i, id := range ids {
		ordered[i] = found[s.key(id)]
		if ordered[i] == nil {
			return nil, ErrNotFound
		}
	}
	return ordered, nil
}

// Update replaces the value of an existing node.
func (s *Store[I, T]) Update(ctx context.Context, id I, v T) error {
	return s.run(ctx, true, func(tx *sql.Tx) error {
		current, err := s.readPayloads(ctx, tx, []I{id})
		if err != nil {
			return err
		}
		data, err := s.encodeValue(v)
		if err != nil || bytes.Equal(data, current[0]) {
			return err
		}
		key, err := s.encode(id)
		if err != nil {
			return err
		}
		stmt := "UPDATE " + s.table("payloads") + " SET " + s.col("data") + " = " + s.d.Bind(1) + " WHERE " + s.col("id") + " = " + s.d.Bind(2)
		result, err := tx.ExecContext(ctx, stmt, data, key)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err == nil && n != 1 {
			return ErrIntegrity
		}
		return err
	})
}

// InsertBetween replaces the edge through a new node with its own value.
func (s *Store[I, T]) InsertBetween(ctx context.Context, parent, child, id I, v T) error {
	return s.write(ctx, func(m *model[I]) error {
		if err := m.insertBetween(parent, child, id); err != nil {
			return err
		}
		data, err := s.encodeValue(v)
		m.payload[m.key(id)] = data
		return err
	})
}

// MergeSubtrees moves source's children to target in a forest, drops source,
// and stores resolve(sourceValue, targetValue) at target.
func (s *Store[I, T]) MergeSubtrees(ctx context.Context, source, target I, resolve func(T, T) (T, error)) error {
	if s.dag || resolve == nil {
		return ErrInvalid
	}
	return s.write(ctx, func(m *model[I]) error {
		from, to, err := m.endpoints(source, target)
		if err != nil {
			return err
		}
		data := m.payload[from]
		if err = m.mergeSubtrees(source, target); err != nil {
			return err
		}
		a, err := s.codec.Decode(data)
		if err != nil {
			return err
		}
		b, err := s.codec.Decode(m.payload[to])
		if err != nil {
			return err
		}
		merged, err := resolve(a, b)
		if err != nil {
			return err
		}
		m.payload[to], err = s.encodeValue(merged)
		return err
	})
}

// Import loads an empty store with one value per ID in structure.IDs order.
func (s *Store[I, T]) Import(ctx context.Context, structure Structure[I], values []T) error {
	if len(values) != len(structure.IDs) {
		return ErrInvalid
	}
	data := make([][]byte, len(values))
	for i, v := range values {
		var err error
		data[i], err = s.encodeValue(v)
		if err != nil {
			return err
		}
	}
	return s.importSnapshot(ctx, Snapshot[I]{Version: 1, Mode: s.mode(), Structure: structure, Values: data})
}

// Restore checks all encoded values before replacing the hierarchy.
func (s *Store[I, T]) Restore(ctx context.Context, snap Snapshot[I], replace bool) error {
	if !replace {
		return ErrRestricted
	}
	for _, data := range snap.Values {
		if _, err := s.codec.Decode(data); err != nil {
			return err
		}
	}
	return s.base.Restore(ctx, snap, replace)
}

// Clone copies the whole hierarchy to an empty store, using the target codec.
func (s *Store[I, T]) Clone(ctx context.Context, target *Store[I, T], mapID func(I) (I, error)) error {
	if target == nil {
		return ErrInvalid
	}
	return s.clone(ctx, target.base, mapID, func(data []byte) ([]byte, error) {
		v, err := s.codec.Decode(data)
		if err != nil {
			return nil, err
		}
		return target.encodeValue(v)
	})
}

// Distance uses the unique forest path or the shortest directed DAG path.
func (s *Store[I, T]) Distance(ctx context.Context, a, b I) (int, error) {
	if s.dag {
		return (&DAG[I]{s.base}).Distance(ctx, a, b)
	}
	return (&Forest[I]{s.base}).Distance(ctx, a, b)
}

// MoveNode delegates to [Forest.MoveNode] for managed hierarchies.
func (s *Store[I, T]) MoveNode(ctx context.Context, id, parent I) error {
	if s.dag {
		return ErrInvalid
	}
	return (&Forest[I]{s.base}).MoveNode(ctx, id, parent)
}

// AddEdges delegates to [DAG.AddEdges] for managed hierarchies.
func (s *Store[I, T]) AddEdges(ctx context.Context, edges []Edge[I]) error {
	if !s.dag {
		return ErrInvalid
	}
	return (&DAG[I]{s.base}).AddEdges(ctx, edges)
}

// MoveNodes delegates to [Forest.MoveNodes] for managed hierarchies.
func (s *Store[I, T]) MoveNodes(ctx context.Context, edges []Edge[I]) error {
	if s.dag {
		return ErrInvalid
	}
	return (&Forest[I]{s.base}).MoveNodes(ctx, edges)
}

// SwapNodes delegates to [Forest.SwapNodes] for managed hierarchies.
func (s *Store[I, T]) SwapNodes(ctx context.Context, a, b I) error {
	if s.dag {
		return ErrInvalid
	}
	return (&Forest[I]{s.base}).SwapNodes(ctx, a, b)
}

// Reroot delegates to [Forest.Reroot] for managed hierarchies.
func (s *Store[I, T]) Reroot(ctx context.Context, id I) error {
	if s.dag {
		return ErrInvalid
	}
	return (&Forest[I]{s.base}).Reroot(ctx, id)
}

// TransitiveReduction delegates to [DAG.TransitiveReduction] for managed hierarchies.
func (s *Store[I, T]) TransitiveReduction(ctx context.Context) error {
	if !s.dag {
		return ErrInvalid
	}
	return (&DAG[I]{s.base}).TransitiveReduction(ctx)
}

// Parents delegates to [DAG.Parents] for managed hierarchies.
func (s *Store[I, T]) Parents(ctx context.Context, id I, q ...Query) ([]I, error) {
	if !s.dag {
		return nil, ErrInvalid
	}
	return (&DAG[I]{s.base}).Parents(ctx, id, q...)
}

// Parent delegates to [Forest.Parent] for managed hierarchies.
func (s *Store[I, T]) Parent(ctx context.Context, id I) (I, bool, error) {
	if s.dag {
		var zero I
		return zero, false, ErrInvalid
	}
	return (&Forest[I]{s.base}).Parent(ctx, id)
}

// Path delegates to [Forest.Path] for managed hierarchies.
func (s *Store[I, T]) Path(ctx context.Context, id I) ([]I, error) {
	if s.dag {
		return nil, ErrInvalid
	}
	return (&Forest[I]{s.base}).Path(ctx, id)
}

// LowestCommonAncestor delegates to [Forest.LowestCommonAncestor] for managed hierarchies.
func (s *Store[I, T]) LowestCommonAncestor(ctx context.Context, a, b I) (I, error) {
	if s.dag {
		var zero I
		return zero, ErrInvalid
	}
	return (&Forest[I]{s.base}).LowestCommonAncestor(ctx, a, b)
}

// PathBetween delegates to [Forest.PathBetween] for managed hierarchies.
func (s *Store[I, T]) PathBetween(ctx context.Context, a, b I) ([]I, error) {
	if s.dag {
		return nil, ErrInvalid
	}
	return (&Forest[I]{s.base}).PathBetween(ctx, a, b)
}

// AddEdge delegates to [DAG.AddEdge] for managed hierarchies.
func (s *Store[I, T]) AddEdge(ctx context.Context, parent, child I) error {
	if !s.dag {
		return ErrInvalid
	}
	return (&DAG[I]{s.base}).AddEdge(ctx, parent, child)
}

// RemoveEdge delegates to [DAG.RemoveEdge] for managed hierarchies.
func (s *Store[I, T]) RemoveEdge(ctx context.Context, parent, child I) error {
	if !s.dag {
		return ErrInvalid
	}
	return (&DAG[I]{s.base}).RemoveEdge(ctx, parent, child)
}

// PathCount delegates to [DAG.PathCount] for managed hierarchies.
func (s *Store[I, T]) PathCount(ctx context.Context, a, b I) (int64, error) {
	if !s.dag {
		return 0, ErrInvalid
	}
	return (&DAG[I]{s.base}).PathCount(ctx, a, b)
}

// AllPaths delegates to [DAG.AllPaths] for managed hierarchies.
func (s *Store[I, T]) AllPaths(ctx context.Context, a, b I, limit int) ([][]I, bool, error) {
	if !s.dag {
		return nil, false, ErrInvalid
	}
	return (&DAG[I]{s.base}).AllPaths(ctx, a, b, limit)
}

// ShortestPath delegates to [DAG.ShortestPath] for managed hierarchies.
func (s *Store[I, T]) ShortestPath(ctx context.Context, a, b I) ([]I, error) {
	if !s.dag {
		return nil, ErrInvalid
	}
	return (&DAG[I]{s.base}).ShortestPath(ctx, a, b)
}

// LongestPath delegates to [DAG.LongestPath] for managed hierarchies.
func (s *Store[I, T]) LongestPath(ctx context.Context, a, b I) ([]I, error) {
	if !s.dag {
		return nil, ErrInvalid
	}
	return (&DAG[I]{s.base}).LongestPath(ctx, a, b)
}

// CommonAncestors delegates to [DAG.CommonAncestors] for managed hierarchies.
func (s *Store[I, T]) CommonAncestors(ctx context.Context, a, b I) ([]I, error) {
	if !s.dag {
		return nil, ErrInvalid
	}
	return (&DAG[I]{s.base}).CommonAncestors(ctx, a, b)
}

// TopologicalSort delegates to [DAG.TopologicalSort] for managed hierarchies.
func (s *Store[I, T]) TopologicalSort(ctx context.Context) ([]I, error) {
	if !s.dag {
		return nil, ErrInvalid
	}
	return (&DAG[I]{s.base}).TopologicalSort(ctx)
}

// ConnectedComponents delegates to [DAG.ConnectedComponents] for managed hierarchies.
func (s *Store[I, T]) ConnectedComponents(ctx context.Context) ([][]I, error) {
	if !s.dag {
		return nil, ErrInvalid
	}
	return (&DAG[I]{s.base}).ConnectedComponents(ctx)
}
