package closuretable_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"

	ct "github.com/modernpacifist/closure-table"
	"github.com/modernpacifist/closure-table/sqlite"
	"github.com/stretchr/testify/require"
)

func TestSnapshot(t *testing.T) {
	ctx := context.Background()
	g := dag(t)
	s := ct.Structure[int]{IDs: []int{0, 1, 2, 3, 4}, Edges: []ct.Edge[int]{{0, 3}, {1, 2}, {1, 3}, {2, 4}, {3, 4}}}
	require.NoError(t, g.Import(ctx, s))
	require.ErrorIs(t, g.Import(ctx, s), ct.ErrConflict)
	exported, err := g.Export(ctx)
	require.NoError(t, err)
	require.Equal(t, s, exported)
	before, err := g.Snapshot(ctx)
	require.NoError(t, err)
	raw, err := json.Marshal(before)
	require.NoError(t, err)
	var saved ct.Snapshot[int]
	require.NoError(t, json.Unmarshal(raw, &saved))
	parent := 0
	calls := map[int]int{}
	require.NoError(t, g.CopySubtree(ctx, 1, &parent, func(i int) (int, error) {
		calls[i]++
		return i + 10, nil
	}))
	require.Equal(t, map[int]int{1: 1, 2: 1, 3: 1, 4: 1}, calls)
	copied, err := g.Snapshot(ctx)
	require.NoError(t, err)
	diff, err := ct.Diff(before, copied)
	require.NoError(t, err)
	require.Equal(t, ct.Changes[int]{AddedIDs: []int{11, 12, 13, 14}, AddedEdges: []ct.Edge[int]{{0, 11}, {11, 12}, {11, 13}, {12, 14}, {13, 14}}}, diff)

	require.ErrorIs(t, g.CopySubtree(ctx, 1, nil, func(int) (int, error) { return 21, nil }), ct.ErrDuplicate)
	require.ErrorIs(t, g.Restore(ctx, saved, false), ct.ErrRestricted)
	bad := saved
	bad.Version++
	require.ErrorIs(t, g.Restore(ctx, bad, true), ct.ErrInvalid)
	bad = saved
	bad.Edges = []ct.Edge[int]{{0, 5}}
	require.ErrorIs(t, g.Restore(ctx, bad, true), ct.ErrNotFound)
	bad.Edges = []ct.Edge[int]{{1, 2}, {2, 1}}
	require.ErrorIs(t, g.Restore(ctx, bad, true), ct.ErrCycle)
	unchanged, err := g.Snapshot(ctx)
	require.NoError(t, err)
	require.Equal(t, copied, unchanged)

	require.NoError(t, g.Restore(ctx, saved, true))
	after, err := g.Snapshot(ctx)
	require.NoError(t, err)
	diff, err = ct.Diff(before, after)
	require.NoError(t, err)
	require.Empty(t, diff)
}

func TestSnapshotClone(t *testing.T) {
	ctx := context.Background()
	db := setupDB(t)
	src, err := ct.NewForest[int](db, sqlite.Dialect{}, ct.WithPrefix("src_"))
	require.NoError(t, err)
	dst, err := ct.NewForest[int](db, sqlite.Dialect{}, ct.WithPrefix("dst_"))
	require.NoError(t, err)
	require.NoError(t, src.CreateSchema(ctx))
	require.NoError(t, dst.CreateSchema(ctx))
	require.NoError(t, src.Import(ctx, ct.Structure[int]{IDs: []int{1, 0, 2}, Edges: []ct.Edge[int]{{1, 0}}}))
	fail := errors.New("mapping")
	require.ErrorIs(t, src.Clone(ctx, dst, func(i int) (int, error) {
		if i == 2 {
			return 0, fail
		}
		return i, nil
	}), fail)
	remap := func(i int) (int, error) { return i + 10, nil }
	require.ErrorIs(t, src.Clone(ctx, forest(t), remap), ct.ErrInvalid)
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	require.NoError(t, src.WithTx(tx).Clone(ctx, dst, remap))
	require.NoError(t, tx.Rollback())
	require.NoError(t, src.Clone(ctx, dst, remap))
	require.ErrorIs(t, src.Clone(ctx, dst, remap), ct.ErrConflict)
	got, err := dst.Export(ctx)
	require.NoError(t, err)
	require.Equal(t, ct.Structure[int]{IDs: []int{10, 11, 12}, Edges: []ct.Edge[int]{{11, 10}}}, got)
}

func TestSnapshotDiffValues(t *testing.T) {
	a := ct.Snapshot[[]byte]{
		Version: 1, Mode: "forest",
		Structure: ct.Structure[[]byte]{IDs: [][]byte{{1}, {2}, {3}}, Edges: []ct.Edge[[]byte]{{Parent: []byte{2}, Child: []byte{1}}}},
		Values:    [][]byte{{1}, {2}, {3}},
	}
	b := ct.Snapshot[[]byte]{
		Version: 1, Mode: "forest",
		Structure: ct.Structure[[]byte]{IDs: [][]byte{{3}, {1}, {4}}},
		Values:    [][]byte{{3}, {9}, {4}},
	}
	diff, err := ct.Diff(a, b)
	require.NoError(t, err)
	require.Equal(t, ct.Changes[[]byte]{RemovedIDs: [][]byte{{2}}, AddedIDs: [][]byte{{4}}, RemovedEdges: a.Edges, ChangedValues: [][]byte{{1}}}, diff)
	b.Values = b.Values[:2]
	_, err = ct.Diff(a, b)
	require.ErrorIs(t, err, ct.ErrInvalid)
	b.Values = nil
	_, err = ct.Diff(a, b)
	require.ErrorIs(t, err, ct.ErrOwnership)
}

func TestSnapshotManaged(t *testing.T) {
	ctx := context.Background()
	db := setupDB(t)
	managed, err := ct.NewForest[int](db, sqlite.Dialect{}, ct.WithManaged())
	require.NoError(t, err)
	require.NoError(t, managed.CreateSchema(ctx))
	s, err := managed.Snapshot(ctx)
	require.NoError(t, err)
	require.NotNil(t, s.Values)
	bare, err := ct.NewForest[int](db, sqlite.Dialect{})
	require.NoError(t, err)
	_, err = bare.Snapshot(ctx)
	require.ErrorIs(t, err, ct.ErrOwnership)
	_, err = bare.Export(ctx)
	require.NoError(t, err)
}

func TestSnapshotBindingClone(t *testing.T) {
	ctx := context.Background()
	db := setupDB(t)
	src, err := ct.NewForest[int](db, sqlite.Dialect{})
	require.NoError(t, err)
	require.NoError(t, src.CreateSchema(ctx))
	require.NoError(t, src.AddRoot(ctx, 1))
	_, err = db.Exec("CREATE TABLE app_nodes(id INTEGER PRIMARY KEY,parent_id INTEGER REFERENCES app_nodes(id))")
	require.NoError(t, err)
	var called bool
	create := func(ctx context.Context, tx *sql.Tx, ids []int) error {
		called = true
		require.Equal(t, []int{2}, ids)
		_, err := tx.ExecContext(ctx, "INSERT INTO app_nodes(id) VALUES(?)", ids[0])
		return err
	}
	dst, err := ct.NewForest[int](db, sqlite.Dialect{}, ct.WithPrefix("app_"), ct.WithBinding(create, nil))
	require.NoError(t, err)
	require.NoError(t, dst.CreateSchema(ctx))
	clone := func(source *ct.Forest[int]) error {
		return source.Clone(ctx, dst, func(i int) (int, error) { return i + 1, nil })
	}
	require.ErrorIs(t, src.Transaction(ctx, clone), ct.ErrOwnership)
	require.False(t, called)
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	require.NoError(t, clone(src.WithTx(tx)))
	require.True(t, called)
	require.NoError(t, tx.Rollback())
}

func TestSnapshotMutableID(t *testing.T) {
	ctx := context.Background()
	f, err := ct.NewForest[[]byte](setupDB(t), sqlite.Dialect{})
	require.NoError(t, err)
	require.NoError(t, f.CreateSchema(ctx))
	id := []byte{1}
	require.NoError(t, f.AddRoot(ctx, id))
	err = f.CopySubtree(ctx, id, &id, func(v []byte) ([]byte, error) {
		v[0]++
		return v, nil
	})
	require.NoError(t, err)
	s, err := f.Export(ctx)
	require.NoError(t, err)
	require.Equal(t, ct.Structure[[]byte]{IDs: [][]byte{{1}, {2}}, Edges: []ct.Edge[[]byte]{{Parent: []byte{1}, Child: []byte{2}}}}, s)
	buf := []byte{0}
	require.NoError(t, f.CopySubtree(ctx, id, nil, func(v []byte) ([]byte, error) {
		buf[0] = v[0] + 2
		return buf, nil
	}))
	s, err = f.Export(ctx)
	require.NoError(t, err)
	require.Equal(t, [][]byte{{1}, {2}, {3}, {4}}, s.IDs)
	require.Equal(t, ct.Edge[[]byte]{Parent: []byte{3}, Child: []byte{4}}, s.Edges[1])
	report, err := f.Validate(ctx)
	require.NoError(t, err)
	require.True(t, report.Valid)
}

func TestSnapshotRestoreClosure(t *testing.T) {
	ctx := context.Background()
	db := setupDB(t)
	f, err := ct.NewForest[int](db, sqlite.Dialect{})
	require.NoError(t, err)
	require.NoError(t, f.CreateSchema(ctx))
	require.NoError(t, f.AddRoot(ctx, 1))
	require.NoError(t, f.AddNode(ctx, 2, 1))
	s, err := f.Snapshot(ctx)
	require.NoError(t, err)
	_, err = db.Exec("DELETE FROM closures")
	require.NoError(t, err)
	require.NoError(t, f.Restore(ctx, s, true))
	report, err := f.Validate(ctx)
	require.NoError(t, err)
	require.True(t, report.Valid)
}
