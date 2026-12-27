package closuretable_test

import (
	"context"
	"testing"

	ct "github.com/modernpacifist/closure-table"
	"github.com/stretchr/testify/require"
)

func TestRoutes(t *testing.T) {
	ctx := context.Background()
	g := dag(t)
	for _, id := range []int{1, 2, 10, 4, 5, 6, 7} {
		require.NoError(t, g.AddRoot(ctx, id))
	}
	edges := [][2]int{{1, 10}, {1, 2}, {10, 4}, {2, 4}, {5, 4}, {6, 1}}
	for _, edge := range edges {
		require.NoError(t, g.AddEdge(ctx, edge[0], edge[1]))
	}
	for _, path := range []func(context.Context, int, int) ([]int, error){g.ShortestPath, g.LongestPath} {
		got, err := path(ctx, 1, 4)
		require.NoError(t, err)
		require.Equal(t, []int{1, 2, 4}, got)
		got, err = path(ctx, 1, 1)
		require.NoError(t, err)
		require.Equal(t, []int{1}, got)
		_, err = path(ctx, 4, 1)
		require.ErrorIs(t, err, ct.ErrNoPath)
		_, err = path(ctx, 1, 99)
		require.ErrorIs(t, err, ct.ErrNotFound)
	}
	require.NoError(t, g.AddEdge(ctx, 1, 4))
	short, err := g.ShortestPath(ctx, 1, 4)
	require.NoError(t, err)
	require.Equal(t, []int{1, 4}, short)
	long, err := g.LongestPath(ctx, 1, 4)
	require.NoError(t, err)
	require.Equal(t, []int{1, 2, 4}, long)

	for _, test := range []struct {
		a, b  int
		paths [][]int
	}{
		{1, 4, [][]int{{1, 2, 4}, {1, 4}, {1, 10, 4}}},
		{1, 1, [][]int{{1}}},
		{4, 1, [][]int{}},
	} {
		count, err := g.PathCount(ctx, test.a, test.b)
		require.NoError(t, err)
		require.Equal(t, int64(len(test.paths)), count)
		for limit := 1; limit <= 4; limit++ {
			paths, truncated, err := g.AllPaths(ctx, test.a, test.b, limit)
			require.NoError(t, err)
			require.Equal(t, test.paths[:min(limit, len(test.paths))], paths)
			require.Equal(t, len(test.paths) > limit, truncated)
		}
	}
	_, _, err = g.AllPaths(ctx, 1, 4, 0)
	require.ErrorIs(t, err, ct.ErrInvalid)
	_, _, err = g.AllPaths(ctx, 99, 4, 1)
	require.ErrorIs(t, err, ct.ErrNotFound)
	_, err = g.PathCount(ctx, 1, 99)
	require.ErrorIs(t, err, ct.ErrNotFound)
	common, err := g.CommonAncestors(ctx, 1, 4)
	require.NoError(t, err)
	require.Equal(t, []int{6}, common)
	common, err = g.CommonAncestors(ctx, 2, 10)
	require.NoError(t, err)
	require.Equal(t, []int{1, 6}, common)
	components, err := g.ConnectedComponents(ctx)
	require.NoError(t, err)
	require.Equal(t, [][]int{{1, 2, 4, 5, 6, 10}, {7}}, components)
	order, err := g.TopologicalSort(ctx)
	require.NoError(t, err)
	require.ElementsMatch(t, []int{1, 2, 4, 5, 6, 7, 10}, order)
	index := map[int]int{}
	for i, id := range order {
		index[id] = i
	}
	for _, edge := range append(edges, [2]int{1, 4}) {
		require.Less(t, index[edge[0]], index[edge[1]])
	}
}

// A complete ordered DAG on 65 vertices has 2^63 paths between its extremes.
// Each individual depth still fits in int64.
func TestRoutesOverflow(t *testing.T) {
	ctx := context.Background()
	g := dag(t)
	var nodes []ct.Node[int]
	var edges []ct.Edge[int]
	for i := 0; i <= 64; i++ {
		nodes = append(nodes, ct.Node[int]{ID: i})
		for j := 0; j < i; j++ {
			edges = append(edges, ct.Edge[int]{Parent: j, Child: i})
		}
	}
	require.NoError(t, g.AddNodes(ctx, nodes))
	require.NoError(t, g.AddEdges(ctx, edges))
	count, err := g.PathCount(ctx, 0, 63)
	require.NoError(t, err)
	require.Equal(t, int64(1)<<62, count)
	_, err = g.PathCount(ctx, 0, 64)
	require.ErrorIs(t, err, ct.ErrOverflow)
	paths, truncated, err := g.AllPaths(ctx, 0, 64, 1)
	require.NoError(t, err)
	require.True(t, truncated)
	require.Len(t, paths, 1)
	require.Len(t, paths[0], 65)
}
