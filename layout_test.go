package closuretable_test

import (
	"context"
	ct "github.com/modernpacifist/closure-table"
	"github.com/modernpacifist/closure-table/sqlite"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestLayoutOwnership(t *testing.T) {
	ctx := context.Background()
	db := setupDB(t)
	managed, err := ct.NewForest[int](db, sqlite.Dialect{}, ct.WithManaged())
	require.NoError(t, err)
	require.NoError(t, managed.CreateSchema(ctx))
	other, err := ct.NewForest[int](db, sqlite.Dialect{}, ct.WithTable("metadata", "aliasmeta"))
	require.NoError(t, err)
	require.ErrorIs(t, other.CreateSchema(ctx), ct.ErrOwnership)
	unrelated, err := ct.NewForest[int](db, sqlite.Dialect{}, ct.WithPrefix("unrelated_"))
	require.NoError(t, err)
	require.NoError(t, unrelated.CreateSchema(ctx))
	wrong, err := ct.NewForest[int](db, sqlite.Dialect{}, ct.WithTable("metadata", "unrelated_metadata"))
	require.NoError(t, err)
	require.ErrorIs(t, wrong.AddRoot(ctx, 5), ct.ErrOwnership)
}
