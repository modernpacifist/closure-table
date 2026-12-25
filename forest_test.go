package closuretable_test

import (
	"context"
	"database/sql"
	"testing"

	ct "github.com/modernpacifist/closure-table"
	"github.com/modernpacifist/closure-table/sqlite"
	"github.com/stretchr/testify/require"
)

func TestForestIgnoresParentDefault(t *testing.T) {
	ctx := context.Background()
	db := setupDB(t)
	_, err := db.Exec("CREATE TABLE nodes (id INTEGER PRIMARY KEY, parent_id INTEGER DEFAULT 1 REFERENCES nodes(id))")
	require.NoError(t, err)
	f, err := ct.NewForest[int](db, sqlite.Dialect{})
	require.NoError(t, err)
	require.NoError(t, f.CreateSchema(ctx))
	require.NoError(t, f.AddNodes(ctx, []ct.Node[int]{{ID: 1}}))
	var parent sql.NullInt64
	require.NoError(t, db.QueryRow("SELECT parent_id FROM nodes WHERE id=1").Scan(&parent))
	require.False(t, parent.Valid)
	report, err := f.Validate(ctx)
	require.NoError(t, err)
	require.True(t, report.Valid, "%+v", report)
}

func TestForest(t *testing.T) {
	ctx := context.Background()
	db := setupDB(t)
	f, err := ct.NewForest[int](db, sqlite.Dialect{})
	require.NoError(t, err)
	require.NoError(t, f.CreateSchema(ctx))
	depth := func(a, b int) int {
		t.Helper()
		var d int
		err := db.QueryRowContext(ctx, "SELECT depth FROM closures WHERE ancestor_id=? AND descendant_id=?", a, b).Scan(&d)
		if err == sql.ErrNoRows {
			return -1
		}
		require.NoError(t, err)
		return d
	}
	check := func() {
		t.Helper()
		report, err := f.Validate(ctx)
		require.NoError(t, err)
		require.True(t, report.Valid, "%+v", report)
	}
	require.NoError(t, f.AddRoot(ctx, 1))
	require.NoError(t, f.AddNode(ctx, 2, 1))
	require.NoError(t, f.AddNode(ctx, 3, 2))
	require.NoError(t, f.AddRoot(ctx, 4))
	require.Equal(t, 2, depth(1, 3))
	require.ErrorIs(t, f.AddNode(ctx, 5, 99), ct.ErrNotFound)
	require.Equal(t, -1, depth(5, 5))
	require.ErrorIs(t, f.AddNode(ctx, 2, 4), ct.ErrDuplicate)
	require.ErrorIs(t, f.MoveNode(ctx, 2, 99), ct.ErrNotFound)
	require.ErrorIs(t, f.MoveNode(ctx, 99, 4), ct.ErrNotFound)
	require.ErrorIs(t, f.DetachNode(ctx, 99), ct.ErrNotFound)
	check()

	require.NoError(t, f.MoveNode(ctx, 2, 4))
	require.NoError(t, f.MoveNode(ctx, 2, 4))
	require.ErrorIs(t, f.MoveNode(ctx, 4, 3), ct.ErrCycle)
	require.ErrorIs(t, f.MoveNode(ctx, 2, 2), ct.ErrCycle)
	require.Equal(t, 2, depth(4, 3))
	require.Equal(t, -1, depth(1, 3))
	require.Equal(t, 1, depth(2, 3))
	check()

	// Moving within one tree changes the depth of an existing pair.
	require.NoError(t, f.MoveNode(ctx, 4, 1))
	require.Equal(t, 3, depth(1, 3))
	require.NoError(t, f.MoveNode(ctx, 2, 1))
	require.Equal(t, 2, depth(1, 3))
	require.Equal(t, -1, depth(4, 3))
	check()

	require.NoError(t, f.DetachNode(ctx, 2))
	require.NoError(t, f.DetachNode(ctx, 2))
	require.Equal(t, -1, depth(1, 3))
	require.Equal(t, 1, depth(2, 3))
	require.Equal(t, 0, depth(2, 2))
	check()
}
