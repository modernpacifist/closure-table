package closuretable_test

import (
	"context"
	"testing"

	ct "github.com/modernpacifist/closure-table"
	"github.com/modernpacifist/closure-table/sqlite"
	"github.com/stretchr/testify/require"
)

func TestRebuild(t *testing.T) {
	ctx := context.Background()
	db := setupDB(t)
	g, err := ct.NewForest[int](db, sqlite.Dialect{})
	require.NoError(t, err)
	require.NoError(t, g.CreateSchema(ctx))
	require.NoError(t, g.AddRoot(ctx, 1))
	require.NoError(t, g.AddNode(ctx, 2, 1))
	require.NoError(t, g.AddNode(ctx, 3, 2))

	_, err = db.Exec(`DELETE FROM closures WHERE ancestor_id=2 AND descendant_id=2;
		UPDATE closures SET depth=7 WHERE ancestor_id=1 AND descendant_id=3;
		INSERT INTO closures (ancestor_id,descendant_id,depth) VALUES (3,1,1)`)
	require.NoError(t, err)
	report, err := g.Validate(ctx)
	require.NoError(t, err)
	require.False(t, report.Valid)
	require.Equal(t, 2, report.Missing)
	require.Equal(t, 2, report.Extra)

	require.NoError(t, g.Repair(ctx))
	report, err = g.Validate(ctx)
	require.NoError(t, err)
	require.True(t, report.Valid)
	require.NoError(t, g.Rebuild(ctx))

	_, err = db.Exec(`UPDATE nodes SET parent_id=3 WHERE id=1; DELETE FROM closures`)
	require.NoError(t, err)
	_, err = g.Validate(ctx)
	require.ErrorIs(t, err, ct.ErrCycle)
	require.ErrorIs(t, g.Repair(ctx), ct.ErrCycle)
	require.ErrorIs(t, g.Rebuild(ctx), ct.ErrCycle)
	var n int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM closures").Scan(&n))
	require.Zero(t, n)
}

func TestRebuildDAG(t *testing.T) {
	ctx := context.Background()
	db := setupDB(t)
	g, err := ct.NewDAG[int](db, sqlite.Dialect{})
	require.NoError(t, err)
	require.NoError(t, g.CreateSchema(ctx))
	_, err = db.Exec(`INSERT INTO nodes (id) VALUES (1),(2),(3),(4);
		INSERT INTO edges (parent_id,child_id) VALUES (1,2),(1,3),(2,4),(3,4),(1,4)`)
	require.NoError(t, err)
	require.NoError(t, g.Rebuild(ctx))
	_, err = db.Exec(`UPDATE closures SET path_count=99 WHERE depth=2`)
	require.NoError(t, err)
	report, err := g.Validate(ctx)
	require.NoError(t, err)
	require.False(t, report.Valid)
	require.Equal(t, 1, report.Mismatched)
	require.NoError(t, g.Repair(ctx))
	for depth, want := range map[int]int{1: 1, 2: 2} {
		var got int
		require.NoError(t, db.QueryRow(`SELECT path_count FROM closures
			WHERE ancestor_id=1 AND descendant_id=4 AND depth=?`, depth).Scan(&got))
		require.Equal(t, want, got)
	}
}

func TestRebuildChain(t *testing.T) {
	ctx := context.Background()
	db := setupDB(t)
	g, err := ct.NewForest[int](db, sqlite.Dialect{})
	require.NoError(t, err)
	require.NoError(t, g.CreateSchema(ctx))
	const size = 200
	_, err = db.Exec(`WITH RECURSIVE chain(id) AS (
		SELECT 1 UNION ALL SELECT id+1 FROM chain WHERE id<?)
		INSERT INTO nodes (id,parent_id) SELECT id,NULLIF(id-1,0) FROM chain`, size)
	require.NoError(t, err)
	require.NoError(t, g.Rebuild(ctx))
	var count, maxDepth int
	require.NoError(t, db.QueryRow("SELECT count(*),max(depth) FROM closures").Scan(&count, &maxDepth))
	require.Equal(t, size*(size+1)/2, count)
	require.Equal(t, size-1, maxDepth)
}

func TestRepairMalformedDepth(t *testing.T) {
	db := setupDB(t)
	ctx := context.Background()
	f, err := ct.NewForest[int](db, sqlite.Dialect{})
	require.NoError(t, err)
	require.NoError(t, f.CreateSchema(ctx))
	require.NoError(t, f.AddRoot(ctx, 5))
	_, err = db.Exec("UPDATE closures SET depth='bad'")
	require.NoError(t, err)
	require.NoError(t, f.Repair(ctx))
	r, err := f.Validate(ctx)
	require.NoError(t, err)
	require.True(t, r.Valid)
}
