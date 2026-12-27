package closuretable_test

import (
	"context"
	"testing"

	ct "github.com/modernpacifist/closure-table"
	"github.com/stretchr/testify/require"
)

func TestBatch(t *testing.T) {
	ctx := context.Background()
	zero, one, two := 0, 1, 2
	nodes := []ct.Node[int]{{ID: 2, Parent: &one}, {ID: 1, Parent: &zero}, {ID: 0}, {ID: 3}}
	f := forest(t)
	require.NoError(t, f.AddNodes(ctx, nodes))
	ancestors, err := f.Ancestors(ctx, 2)
	require.NoError(t, err)
	require.Equal(t, []int{1, 0}, ancestors)
	require.ErrorIs(t, f.AddNodes(ctx, []ct.Node[int]{{ID: 4, Parent: &two}, {ID: 1}}), ct.ErrDuplicate)
	found, err := f.Exists(ctx, 4)
	require.NoError(t, err)
	require.False(t, found)

	// 0 -> 1 -> 2 becomes 0 -> 2 -> 1. Applying the first change alone would cycle.
	require.NoError(t, f.MoveNodes(ctx, []ct.Edge[int]{{Parent: 2, Child: 1}, {Parent: 0, Child: 2}}))
	require.ErrorIs(t, f.MoveNodes(ctx, []ct.Edge[int]{{Parent: 1, Child: 3}, {Parent: 3, Child: 2}}), ct.ErrCycle)
	ancestors, err = f.Ancestors(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, []int{2, 0}, ancestors)
	require.ErrorIs(t, f.SwapNodes(ctx, 0, 1), ct.ErrCycle)
	require.ErrorIs(t, f.MergeSubtrees(ctx, 2, 0), ct.ErrCycle)
	require.NoError(t, f.SwapNodes(ctx, 2, 3))
	require.NoError(t, f.InsertBetween(ctx, 0, 3, 4))
	require.NoError(t, f.Reroot(ctx, 3))
	require.NoError(t, f.Reroot(ctx, 3))
	require.NoError(t, f.MergeSubtrees(ctx, 2, 0))
	found, err = f.Exists(ctx, 2)
	require.NoError(t, err)
	require.False(t, found)
	ancestors, err = f.Ancestors(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, []int{0, 4, 3}, ancestors)
	report, err := f.Validate(ctx)
	require.NoError(t, err)
	require.True(t, report.Valid)

	g := dag(t)
	require.NoError(t, g.AddNodes(ctx, nodes))
	require.ErrorIs(t, g.AddEdges(ctx, []ct.Edge[int]{{Parent: 2, Child: 3}, {Parent: 3, Child: 0}}), ct.ErrCycle)
	require.NoError(t, g.AddEdges(ctx, []ct.Edge[int]{{Parent: 2, Child: 3}, {Parent: 1, Child: 3}}))
	require.ErrorIs(t, g.AddEdges(ctx, []ct.Edge[int]{{Parent: 1, Child: 3}}), ct.ErrDuplicate)

	require.ErrorIs(t, g.InsertBetween(ctx, 0, 3, 4), ct.ErrEdgeNotFound)
	require.ErrorIs(t, g.InsertBetween(ctx, 1, 2, 3), ct.ErrDuplicate)
	require.NoError(t, g.InsertBetween(ctx, 1, 2, 4))
	require.NoError(t, g.AddEdges(ctx, []ct.Edge[int]{{Parent: 0, Child: 3}, {Parent: 0, Child: 2}}))
	count, err := g.PathCount(ctx, 0, 3)
	require.NoError(t, err)
	require.Equal(t, int64(4), count)
	before, err := g.Descendants(ctx, 0)
	require.NoError(t, err)
	require.NoError(t, g.TransitiveReduction(ctx))
	require.NoError(t, g.TransitiveReduction(ctx))
	after, err := g.Descendants(ctx, 0)
	require.NoError(t, err)
	require.ElementsMatch(t, before, after)
	require.Equal(t, []int{1, 4, 2, 3}, after)
	count, err = g.PathCount(ctx, 0, 3)
	require.NoError(t, err)
	require.Equal(t, int64(1), count)
	parents, err := g.Parents(ctx, 3)
	require.NoError(t, err)
	require.Equal(t, []int{2}, parents)
	report, err = g.Validate(ctx)
	require.NoError(t, err)
	require.True(t, report.Valid)
}
