package closuretable_test

import (
	"context"
	"testing"

	ct "github.com/modernpacifist/closure-table"
	"github.com/stretchr/testify/require"
)

func TestDelete(t *testing.T) {
	ctx := context.Background()
	f := forest(t)
	require.NoError(t, f.AddRoot(ctx, 0))
	require.NoError(t, f.AddRoot(ctx, 1))
	require.NoError(t, f.AddNode(ctx, 2, 1))
	require.NoError(t, f.AddNode(ctx, 3, 2))
	require.ErrorIs(t, f.Delete(ctx, 1), ct.ErrRestricted)
	require.ErrorIs(t, f.DeleteNodes(ctx, []int{3, 2}, ct.Restrict), ct.ErrRestricted)
	require.ErrorIs(t, f.Delete(ctx, 2, ct.PreserveShared), ct.ErrInvalid)
	require.ErrorIs(t, f.Delete(ctx, 2, ct.Cascade, ct.Restrict), ct.ErrInvalid)
	require.ErrorIs(t, f.Delete(ctx, 2, ct.Reparent("0")), ct.ErrInvalid)
	require.ErrorIs(t, f.Delete(ctx, 2, ct.Reparent(99)), ct.ErrNotFound)
	require.ErrorIs(t, f.Delete(ctx, 2, ct.Reparent(2)), ct.ErrInvalid)
	require.ErrorIs(t, f.Delete(ctx, 1, ct.Reparent(3)), ct.ErrCycle)
	require.ErrorIs(t, f.DeleteNodes(ctx, []int{1, 99}, ct.Cascade), ct.ErrNotFound)
	desc, err := f.Descendants(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, []int{2, 3}, desc)
	require.NoError(t, f.Delete(ctx, 1, ct.Reparent(0)))
	require.NoError(t, f.DeleteNode(ctx, 2))
	p, ok, err := f.Parent(ctx, 3)
	require.NoError(t, err)
	require.True(t, ok)
	require.Zero(t, p)
	require.NoError(t, f.DeleteSubtree(ctx, 0))
	roots, err := f.Roots(ctx)
	require.NoError(t, err)
	require.Empty(t, roots)
	report, err := f.Validate(ctx)
	require.NoError(t, err)
	require.True(t, report.Valid)

	d := dag(t)
	require.NoError(t, d.AddRoot(ctx, 1))
	require.NoError(t, d.AddRoot(ctx, 9))
	require.NoError(t, d.AddNode(ctx, 2, 1))
	require.NoError(t, d.AddEdge(ctx, 9, 2))
	require.NoError(t, d.AddNode(ctx, 3, 2))
	require.NoError(t, d.AddNode(ctx, 4, 3))
	require.NoError(t, d.AddEdge(ctx, 9, 4))
	require.NoError(t, d.DeleteNodes(ctx, []int{2, 3}, ct.PromoteChildren))
	parents, err := d.Parents(ctx, 4)
	require.NoError(t, err)
	require.Equal(t, []int{1, 9}, parents)
	require.NoError(t, d.DeleteNodes(ctx, []int{1, 9}, ct.PreserveShared))
	roots, err = d.Roots(ctx)
	require.NoError(t, err)
	require.Empty(t, roots)

	for _, tc := range []struct {
		name     string
		strategy ct.Strategy
		parents  []int
	}{
		{"cascade", ct.Cascade, nil},
		{"preserve", ct.PreserveShared, []int{9}},
		{"detach", ct.DetachChildren, []int{9}},
		{"promote", ct.PromoteChildren, []int{1, 9}},
		{"reparent", ct.Reparent(0), []int{0, 9}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := dag(t)
			for _, id := range []int{0, 1, 9} {
				require.NoError(t, d.AddRoot(ctx, id))
			}
			for id := 2; id <= 5; id++ {
				require.NoError(t, d.AddNode(ctx, id, id-1))
			}
			require.NoError(t, d.AddEdge(ctx, 9, 4))
			require.NoError(t, d.AddEdge(ctx, 2, 4))
			require.NoError(t, d.DeleteNodes(ctx, []int{3, 2, 3}, tc.strategy))
			for id := 2; id <= 5; id++ {
				ok, err := d.Exists(ctx, id)
				require.NoError(t, err)
				require.Equal(t, id >= 4 && tc.parents != nil, ok, "id %d", id)
			}
			if tc.parents != nil {
				got, err := d.Parents(ctx, 4)
				require.NoError(t, err)
				require.Equal(t, tc.parents, got)
				require.NoError(t, d.Delete(ctx, 9, ct.PreserveShared))
				ok, err := d.Exists(ctx, 5)
				require.NoError(t, err)
				require.Equal(t, len(tc.parents) > 1, ok)
			}
			report, err := d.Validate(ctx)
			require.NoError(t, err)
			require.True(t, report.Valid)
		})
	}
}
