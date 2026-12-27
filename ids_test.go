package closuretable_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	_ "github.com/mattn/go-sqlite3"
	ct "github.com/modernpacifist/closure-table"
	"github.com/modernpacifist/closure-table/sqlite"
)

func idForest[I any](t *testing.T, opts ...ct.Option) *ct.Forest[I] {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:?_foreign_keys=on")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	g, err := ct.NewForest[I](db, sqlite.Dialect{}, opts...)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.CreateSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	return g
}

type idsFolded struct{ Value string }
type idsFoldCodec struct{}

func (idsFoldCodec) Encode(id idsFolded) (driver.Value, error) { return strings.ToLower(id.Value), nil }
func (idsFoldCodec) Decode(v any) (idsFolded, error)           { return idsFolded{v.(string)}, nil }
func (idsFoldCodec) Key(id idsFolded) string                   { return strings.ToLower(id.Value) }

func TestIDs(t *testing.T) {
	ctx := context.Background()
	type number int64
	ints := idForest[number](t)
	if err := ints.AddRoot(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if ok, err := ints.Exists(ctx, 0); err != nil || !ok {
		t.Fatalf("zero ID: %v, %v", ok, err)
	}

	uuids := idForest[uuid.UUID](t)
	id := uuid.MustParse("16ee64d3-68e9-4ad8-b940-b1a3018b81e5")
	if err := uuids.AddRoot(ctx, id); err != nil {
		t.Fatal(err)
	}
	roots, err := uuids.Roots(ctx)
	if err != nil || len(roots) != 1 || roots[0] != id {
		t.Fatalf("uuid round trip: %v, %v", roots, err)
	}

	strs := idForest[string](t)
	for _, id := range []string{"x", "X", ""} {
		if err := strs.AddRoot(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := strs.AddRoot(ctx, "x"); !errors.Is(err, ct.ErrDuplicate) {
		t.Fatalf("duplicate string: %v", err)
	}

	uints := idForest[uint64](t)
	if err := uints.AddRoot(ctx, 1<<63); !errors.Is(err, ct.ErrInvalid) {
		t.Fatalf("uint overflow: %v", err)
	}
	blobs := idForest[[]byte](t)
	if err := blobs.AddRoot(ctx, nil); !errors.Is(err, ct.ErrInvalid) {
		t.Fatalf("null ID: %v", err)
	}
	if err := blobs.AddRoot(ctx, []byte{}); err != nil {
		t.Fatalf("empty binary ID: %v", err)
	}
	if ok, err := blobs.Exists(ctx, []byte{}); err != nil || !ok {
		t.Fatalf("empty ID round trip: %v, %v", ok, err)
	}

	fold := idForest[idsFolded](t, ct.WithIDType(ct.Text), ct.WithCodec[idsFolded](idsFoldCodec{}))
	if err := fold.AddRoot(ctx, idsFolded{"A"}); err != nil {
		t.Fatal(err)
	}
	if err := fold.AddRoot(ctx, idsFolded{"a"}); !errors.Is(err, ct.ErrDuplicate) {
		t.Fatalf("codec equality: %v", err)
	}
}
