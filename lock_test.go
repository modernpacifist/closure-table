package closuretable_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	ct "github.com/modernpacifist/closure-table"
	"github.com/modernpacifist/closure-table/sqlite"
	"github.com/stretchr/testify/require"
)

func TestBindingRequiresCallerTransaction(t *testing.T) {
	ctx := context.Background()
	create := func(context.Context, *sql.Tx, []int) error {
		t.Fatal("application callback executed without caller-owned transaction")
		return nil
	}
	f, err := ct.NewForest[int](setupDB(t), sqlite.Dialect{}, ct.WithBinding(create, nil))
	require.NoError(t, err)
	require.NoError(t, f.CreateSchema(ctx))
	err = f.Transaction(ctx, func(g *ct.Forest[int]) error { return g.AddRoot(ctx, 5) })
	require.ErrorIs(t, err, ct.ErrOwnership)
}

func TestLockDeadline(t *testing.T) {
	db, err := sql.Open("sqlite3", t.TempDir()+"/lock.db?_busy_timeout=100")
	require.NoError(t, err)
	defer db.Close()
	f, err := ct.NewForest[int](db, sqlite.Dialect{})
	require.NoError(t, err)
	require.NoError(t, f.CreateSchema(context.Background()))
	tx, err := db.Begin()
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.Exec("UPDATE metadata SET id=id")
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, f.AddRoot(ctx, 1), context.DeadlineExceeded)
}
