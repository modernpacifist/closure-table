package closuretable_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	ct "github.com/modernpacifist/closure-table"
	"github.com/modernpacifist/closure-table/sqlite"
	"github.com/stretchr/testify/require"
)

var errValue = errors.New("rejected value")

type plainCodec struct{}

func (plainCodec) Encode(v string) ([]byte, error) {
	if v == "invalid" {
		return nil, errValue
	}
	return []byte(v), nil
}
func (plainCodec) Decode(data []byte) (string, error) {
	if string(data) == "invalid" {
		return "", errValue
	}
	return string(data), nil
}

func TestOwnership(t *testing.T) {
	ctx := context.Background()
	db := setupDB(t)
	f, err := ct.NewForest[int](db, sqlite.Dialect{})
	require.NoError(t, err)
	s, err := ct.NewStore[int, string](f, plainCodec{})
	require.NoError(t, err)
	require.NoError(t, s.CreateSchema(ctx))
	require.ErrorIs(t, f.AddRoot(ctx, 0), ct.ErrOwnership)
	require.ErrorIs(t, f.CreateSchema(ctx), ct.ErrOwnership)
	root := 0
	nodes := []ct.Node[int]{{ID: 1, Parent: &root}, {ID: 0}}
	require.ErrorIs(t, s.AddNodes(ctx, nodes, []string{"ok", "invalid"}), errValue)
	var n int
	require.NoError(t, db.QueryRow("SELECT (SELECT COUNT(*) FROM nodes)+(SELECT COUNT(*) FROM payloads)+(SELECT COUNT(*) FROM closures)").Scan(&n))
	require.Zero(t, n)
	require.NoError(t, s.Create(ctx, 0, nil, "zero"))
	require.NoError(t, s.Create(ctx, 1, &root, "one"))
	found, err := f.Exists(ctx, 1)
	require.NoError(t, err)
	require.True(t, found)
	require.ErrorIs(t, f.Delete(ctx, 1), ct.ErrOwnership)
	require.ErrorIs(t, s.Update(ctx, 1, "invalid"), errValue)
	require.NoError(t, s.Update(ctx, 0, "new"))
	values, err := s.GetMany(ctx, []int{1, 0, 1})
	require.NoError(t, err)
	require.Equal(t, []string{"one", "new", "one"}, values)
	_, err = s.GetMany(ctx, []int{1, 9})
	require.ErrorIs(t, err, ct.ErrNotFound)
	require.ErrorIs(t, s.Transaction(ctx, func(tx *ct.Store[int, string]) error {
		require.NoError(t, tx.Update(ctx, 0, "uncommitted"))
		return tx.Transaction(ctx, func(*ct.Store[int, string]) error { return nil })
	}), ct.ErrNested)
	require.NoError(t, s.InsertBetween(ctx, 0, 1, 2, "two"))
	require.NoError(t, s.CopySubtree(ctx, 0, nil, func(id int) (int, error) { return id + 10, nil }))
	snapshot, err := s.Snapshot(ctx)
	require.NoError(t, err)
	require.ErrorIs(t, s.MergeSubtrees(ctx, 0, 10, nil), ct.ErrInvalid)
	require.ErrorIs(t, s.MergeSubtrees(ctx, 0, 10, func(a, b string) (string, error) { return "", errValue }), errValue)
	require.NoError(t, s.Update(ctx, 10, "ten"))
	require.NoError(t, s.MergeSubtrees(ctx, 0, 10, func(a, b string) (string, error) { return a + "+" + b, nil }))
	got, err := s.Get(ctx, 10)
	require.NoError(t, err)
	require.Equal(t, "new+ten", got)
	require.NoError(t, s.Delete(ctx, 10, ct.Cascade))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM payloads").Scan(&n))
	require.Zero(t, n)
	require.NoError(t, s.Restore(ctx, snapshot, true))
	snapshot.Values[0] = []byte("invalid")
	require.ErrorIs(t, s.Restore(ctx, snapshot, true), errValue)
	values, err = s.GetMany(ctx, []int{0, 2, 11})
	require.NoError(t, err)
	require.Equal(t, []string{"new", "two", "one"}, values)

	dest, err := ct.NewForest[int](db, sqlite.Dialect{}, ct.WithPrefix("target_"), ct.WithManaged())
	require.NoError(t, err)
	require.NoError(t, dest.CreateSchema(ctx))
	require.ErrorIs(t, dest.AddRoot(ctx, 42), ct.ErrOwnership)
	clone, err := ct.NewStore[int, string](dest, nil)
	require.NoError(t, err)
	require.NoError(t, s.Clone(ctx, clone, func(i int) (int, error) { return i, nil }))
	values, err = clone.GetMany(ctx, []int{0, 2, 11})
	require.NoError(t, err)
	require.Equal(t, []string{"new", "two", "one"}, values)
}

func TestDAGStore(t *testing.T) {
	ctx := context.Background()
	g, err := ct.NewDAG[int](setupDB(t), sqlite.Dialect{})
	require.NoError(t, err)
	s, err := ct.NewStore[int, int](g, nil)
	require.NoError(t, err)
	require.NoError(t, s.CreateSchema(ctx))
	st := ct.Structure[int]{IDs: []int{1, 2, 3}, Edges: []ct.Edge[int]{{Parent: 1, Child: 3}}}
	require.NoError(t, s.Import(ctx, st, []int{10, 20, 30}))
	require.ErrorIs(t, s.Import(ctx, st, []int{10, 20, 30}), ct.ErrConflict)
	require.NoError(t, s.AddEdge(ctx, 2, 3))
	require.ErrorIs(t, s.MoveNode(ctx, 3, 2), ct.ErrInvalid)
	require.NoError(t, s.Delete(ctx, 1, ct.PreserveShared))
	value, err := s.Get(ctx, 3)
	require.NoError(t, err)
	require.Equal(t, 30, value)
	_, err = s.Get(ctx, 1)
	require.ErrorIs(t, err, ct.ErrNotFound)
}

func TestBinding(t *testing.T) {
	ctx := context.Background()
	db := setupDB(t)
	root := 1
	_, err := db.Exec("CREATE TABLE nodes (id INTEGER PRIMARY KEY,parent_id INTEGER REFERENCES nodes(id), name TEXT NOT NULL)")
	require.NoError(t, err)
	var added, removed []int
	create := func(ctx context.Context, tx *sql.Tx, ids []int) error {
		added = ids
		for _, id := range ids {
			if _, err := tx.ExecContext(ctx, "INSERT INTO nodes(id,name) VALUES (?,?)", id, "owned"); err != nil {
				return err
			}
		}
		return nil
	}
	reject := true
	remove := func(ctx context.Context, tx *sql.Tx, ids []int) error {
		removed = ids
		var n int
		require.NoError(t, tx.QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM nodes WHERE parent_id IS NOT NULL)+(SELECT COUNT(*) FROM closures)").Scan(&n))
		require.Zero(t, n)
		if _, err := tx.ExecContext(ctx, "DELETE FROM nodes"); err != nil {
			return err
		}
		if reject {
			return errValue
		}
		return nil
	}
	f, err := ct.NewForest[int](db, sqlite.Dialect{}, ct.WithBinding(create, remove))
	require.NoError(t, err)
	_, err = ct.NewStore[int, string](f, nil)
	require.ErrorIs(t, err, ct.ErrOwnership)
	require.NoError(t, f.CreateSchema(ctx))
	require.ErrorIs(t, f.AddRoot(ctx, 1), ct.ErrOwnership)
	require.Nil(t, added)
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	require.NoError(t, f.WithTx(tx).AddNodes(ctx, []ct.Node[int]{{ID: 2, Parent: &root}, {ID: 1}}))
	require.Equal(t, []int{1, 2}, added)
	require.NoError(t, tx.Commit())
	cascade := func(tree *ct.Forest[int]) error { return tree.DeleteSubtree(ctx, 1) }
	require.ErrorIs(t, f.Transaction(ctx, cascade), ct.ErrOwnership)
	tx, err = db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	require.ErrorIs(t, cascade(f.WithTx(tx)), errValue)
	require.NoError(t, tx.Rollback())
	children, err := f.Children(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, []int{2}, children)
	reject = false
	tx, err = db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	require.NoError(t, cascade(f.WithTx(tx)))
	require.NoError(t, tx.Commit())
	require.Equal(t, []int{1, 2}, removed)
	noCallback, err := ct.NewForest[int](db, sqlite.Dialect{}, ct.WithBinding[int](nil, nil))
	require.NoError(t, err)
	tx, err = db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	require.ErrorIs(t, noCallback.WithTx(tx).AddRoot(ctx, 1), ct.ErrOwnership)
}

type storeDialect struct {
	sqlite.Dialect
	binds []int
}

func (d *storeDialect) Limit() int { return 3 }
func (d *storeDialect) Bind(i int) string {
	d.binds = append(d.binds, i)
	return d.Dialect.Bind(i)
}

func TestStoreBatches(t *testing.T) {
	ctx := context.Background()
	db := setupDB(t)
	dialect := &storeDialect{}
	g, err := ct.NewForest[int](db, dialect, ct.WithColumn("id", "node_id"), ct.WithColumn("data", "value"))
	require.NoError(t, err)
	s, err := ct.NewStore[int, string](g, plainCodec{})
	require.NoError(t, err)
	require.NoError(t, s.CreateSchema(ctx))
	require.NoError(t, s.AddNodes(ctx, []ct.Node[int]{{ID: 1}, {ID: 2}, {ID: 3}, {ID: 4}}, []string{"a", "b", "c", ""}))
	dialect.binds = nil
	values, err := s.GetMany(ctx, []int{4, 2, 2, 1, 3, 4, 1})
	require.NoError(t, err)
	require.Equal(t, []string{"", "b", "b", "a", "c", "", "a"}, values)
	require.Equal(t, []int{1, 2, 3, 1, 2, 3, 1}, dialect.binds)
	_, err = db.Exec("CREATE TRIGGER forbid_delete BEFORE DELETE ON payloads BEGIN SELECT RAISE(FAIL,'delete'); END")
	require.NoError(t, err)
	require.NoError(t, s.Update(ctx, 1, "a"))
	require.NoError(t, s.Update(ctx, 1, "new"))
	require.ErrorIs(t, s.Update(ctx, 5, "absent"), ct.ErrNotFound)
	got, err := s.Get(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, "new", got)
	_, err = db.Exec("DROP TRIGGER forbid_delete; DELETE FROM payloads WHERE node_id=3")
	require.NoError(t, err)
	require.ErrorIs(t, s.Update(ctx, 3, "corrupt"), ct.ErrIntegrity)
	_, err = s.Get(ctx, 3)
	require.ErrorIs(t, err, ct.ErrIntegrity)
}

func TestRetainedPayloadReferences(t *testing.T) {
	ctx := context.Background()
	db := setupDB(t)
	f, err := ct.NewForest[int](db, sqlite.Dialect{})
	require.NoError(t, err)
	s, err := ct.NewStore[int, int](f, nil)
	require.NoError(t, err)
	require.NoError(t, s.CreateSchema(ctx))
	require.NoError(t, s.AddRoot(ctx, 1, 1))
	require.NoError(t, s.AddRoot(ctx, 2, 2))
	snap, err := s.Snapshot(ctx)
	require.NoError(t, err)
	_, err = db.Exec("CREATE TABLE business(pid INTEGER REFERENCES payloads(id) ON DELETE CASCADE); INSERT INTO business VALUES (2)")
	require.NoError(t, err)
	require.NoError(t, s.MergeSubtrees(ctx, 1, 2, func(a, b int) (int, error) { return a + b, nil }))
	require.NoError(t, s.Restore(ctx, snap, true))
	var n int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM business WHERE pid=2").Scan(&n))
	require.Equal(t, 1, n)
}
