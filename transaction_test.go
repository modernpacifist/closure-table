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

func TestTransaction(t *testing.T) {
	ctx := context.Background()
	db := setupDB(t)
	f, err := ct.NewForest[int](db, sqlite.Dialect{})
	require.NoError(t, err)
	require.NoError(t, f.CreateSchema(ctx))

	assertAbsent := func(id int) {
		t.Helper()
		found, err := f.Exists(ctx, id)
		require.NoError(t, err)
		require.False(t, found)
	}

	stop := errors.New("stop transaction")
	require.ErrorIs(t, f.Transaction(ctx, func(tree *ct.Forest[int]) error {
		require.NoError(t, tree.AddRoot(ctx, 1))
		err := tree.Transaction(ctx, func(*ct.Forest[int]) error {
			t.Fatal("nested callback ran")
			return nil
		})
		require.ErrorIs(t, err, ct.ErrNested)
		return stop
	}), stop)
	assertAbsent(1)

	require.PanicsWithValue(t, stop, func() {
		_ = f.Transaction(ctx, func(tree *ct.Forest[int]) error {
			require.NoError(t, tree.AddRoot(ctx, 2))
			panic(stop)
		})
	})
	assertAbsent(2)

	external, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, f.WithTx(external).AddRoot(ctx, 3))
	require.NoError(t, external.Rollback())
	assertAbsent(3)
	require.ErrorIs(t, f.WithTx(external).AddRoot(ctx, 4), sql.ErrTxDone)
	require.ErrorIs(t, f.WithTx(nil).AddRoot(ctx, 4), ct.ErrInvalid)

	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	require.ErrorIs(t, f.AddRoot(cancelCtx, 4), context.Canceled)
	cancelCtx, cancel = context.WithCancel(ctx)
	defer cancel()
	err = f.Transaction(cancelCtx, func(tree *ct.Forest[int]) error {
		require.NoError(t, tree.AddRoot(cancelCtx, 4))
		cancel()
		return nil
	})
	require.ErrorIs(t, err, context.Canceled)

	// A deferred foreign key fails only when database/sql calls Commit.
	_, err = db.ExecContext(ctx, `CREATE TABLE tx_targets (id INTEGER PRIMARY KEY);
		CREATE TABLE tx_check (id INTEGER REFERENCES tx_targets DEFERRABLE INITIALLY DEFERRED);
		CREATE TRIGGER tx_check_node AFTER INSERT ON nodes BEGIN
			INSERT INTO tx_check VALUES (NEW.id);
		END`)
	require.NoError(t, err)
	err = f.Transaction(ctx, func(tree *ct.Forest[int]) error {
		return tree.AddRoot(ctx, 5)
	})
	require.Error(t, err)
	assertAbsent(5)
}
