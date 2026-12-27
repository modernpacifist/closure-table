package closuretable_test

import (
	"context"
	"testing"

	ct "github.com/modernpacifist/closure-table"
	"github.com/modernpacifist/closure-table/sqlite"
	"github.com/stretchr/testify/require"
)

func TestDAG(t *testing.T) {
	ctx := context.Background()
	db := setupDB(t)
	g, err := ct.NewDAG[int](db, sqlite.Dialect{})
	require.NoError(t, err)
	require.NoError(t, g.CreateSchema(ctx))
	for id := 1; id <= 8; id++ {
		require.NoError(t, g.AddRoot(ctx, id))
	}
	count := func(a, b, depth int) int64 {
		t.Helper()
		var n int64
		require.NoError(t, db.QueryRow(`SELECT COALESCE(SUM(path_count),0) FROM closures
			WHERE ancestor_id=? AND descendant_id=? AND depth=?`, a, b, depth).Scan(&n))
		return n
	}
	// Join two diamonds with shortcuts to exercise equal total depths from different splits.
	for _, base := range []int{1, 5} {
		for _, edge := range [][2]int{{0, 1}, {0, 2}, {1, 3}, {2, 3}, {0, 3}} {
			require.NoError(t, g.AddEdge(ctx, base+edge[0], base+edge[1]))
		}
	}
	require.Equal(t, int64(1), count(1, 4, 1))
	require.Equal(t, int64(2), count(1, 4, 2))
	require.NoError(t, g.AddEdge(ctx, 4, 5))
	require.Equal(t, int64(1), count(1, 8, 3))
	require.Equal(t, int64(4), count(1, 8, 4))
	require.Equal(t, int64(4), count(1, 8, 5))
	require.ErrorIs(t, g.AddEdge(ctx, 4, 5), ct.ErrDuplicate)
	require.ErrorIs(t, g.AddEdge(ctx, 8, 1), ct.ErrCycle)
	require.ErrorIs(t, g.AddEdge(ctx, 1, 1), ct.ErrCycle)
	require.ErrorIs(t, g.AddEdge(ctx, 1, 9), ct.ErrNotFound)
	require.ErrorIs(t, g.RemoveEdge(ctx, 9, 1), ct.ErrNotFound)
	require.NoError(t, g.RemoveEdge(ctx, 2, 4))
	require.ErrorIs(t, g.RemoveEdge(ctx, 2, 4), ct.ErrEdgeNotFound)
	require.Equal(t, int64(1), count(1, 4, 2))
	require.Equal(t, int64(3), count(1, 8, 4))
	require.NoError(t, g.RemoveEdge(ctx, 4, 5))
	require.Zero(t, count(1, 8, 4))
	require.NoError(t, g.DetachNode(ctx, 4))
	require.Zero(t, count(1, 4, 1))
	require.Zero(t, count(1, 4, 2))
	report, err := g.Validate(ctx)
	require.NoError(t, err)
	require.True(t, report.Valid)

	for _, mode := range []string{"sum", "product"} {
		t.Run(mode, func(t *testing.T) {
			graph := dag(t)
			var nodes []ct.Node[int]
			for i := 0; i <= 190; i++ {
				nodes = append(nodes, ct.Node[int]{ID: i})
			}
			require.NoError(t, graph.AddNodes(ctx, nodes))
			var edges []ct.Edge[int]
			for i := 0; i < 63; i++ {
				start := 3 * i
				a, b, end := start+1, start+2, start+3
				if mode == "product" && i == 31 {
					start = 190 // A missing bridge separates 31 diamonds from the other 32.
				}
				edges = append(edges,
					ct.Edge[int]{Parent: start, Child: a}, ct.Edge[int]{Parent: start, Child: b},
					ct.Edge[int]{Parent: a, Child: end}, ct.Edge[int]{Parent: b, Child: end},
				)
			}
			missing := ct.Edge[int]{Parent: 93, Child: 190}
			if mode == "sum" {
				missing = edges[len(edges)-1]
				edges = edges[:len(edges)-1]
			}
			require.NoError(t, graph.AddEdges(ctx, edges))
			require.ErrorIs(t, graph.AddEdge(ctx, missing.Parent, missing.Child), ct.ErrOverflow)
			require.ErrorIs(t, graph.RemoveEdge(ctx, missing.Parent, missing.Child), ct.ErrEdgeNotFound)
			report, err := graph.Validate(ctx)
			require.NoError(t, err)
			require.True(t, report.Valid)
		})
	}
}
