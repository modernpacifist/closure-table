package integration_test

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"

	_ "github.com/mattn/go-sqlite3"
	ct "github.com/modernpacifist/closure-table"
	"github.com/modernpacifist/closure-table/sqlite"
)

// Keep the original JSON bytes, including whitespace and large numbers.
type legacyJSON struct{}

func (legacyJSON) Encode(data []byte) ([]byte, error) {
	if !json.Valid(data) {
		return nil, errors.New("invalid legacy JSON")
	}
	return data, nil
}

func (c legacyJSON) Decode(data []byte) ([]byte, error) { return c.Encode(data) }

func readLegacy(t *testing.T, db *sql.DB) (ct.Structure[int64], [][]byte) {
	t.Helper()
	rows, err := db.Query("SELECT id, parent_id, data FROM nodes ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	var graph ct.Structure[int64]
	values := make([][]byte, 0)
	for rows.Next() {
		var id int64
		var parent sql.NullInt64
		var data []byte
		if err := rows.Scan(&id, &parent, &data); err != nil {
			t.Fatal(err)
		}
		graph.IDs = append(graph.IDs, id)
		values = append(values, data)
		if parent.Valid {
			graph.Edges = append(graph.Edges, ct.Edge[int64]{Parent: parent.Int64, Child: id})
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	// Export orders edges by parent, then child. Rows are already sorted by child.
	slices.SortStableFunc(graph.Edges, func(a, b ct.Edge[int64]) int { return cmp.Compare(a.Parent, b.Parent) })
	return graph, values
}

func TestConsumer(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	db, err := sql.Open("sqlite3", ":memory:?_foreign_keys=on")
	must(err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE nodes (id INTEGER PRIMARY KEY, parent_id INTEGER NULL, data TEXT NOT NULL);
		CREATE TABLE closures (ancestor_id INTEGER NOT NULL, descendant_id INTEGER NOT NULL,
			depth INTEGER NOT NULL, PRIMARY KEY (ancestor_id, descendant_id));
		INSERT INTO nodes VALUES (0,NULL,'{"name": "root"}'), (7,0,'{"n":9007199254740993}'),
			(42,7,'{"name":"leaf"}'), (99,NULL,'{}');
		INSERT INTO closures VALUES (0,0,0),(7,7,0),(42,42,0),(99,99,0),(0,7,1),(7,42,1),(0,42,2)`)
	must(err)

	if _, err := ct.NewForest[int64](nil, sqlite.Dialect{}); !errors.Is(err, ct.ErrInvalid) {
		t.Fatalf("nil database returned %v", err)
	}
	for _, name := range []string{"nodes", "closures"} {
		if _, err := ct.NewForest[int64](db, sqlite.Dialect{}, ct.WithTable(name, "")); !errors.Is(err, ct.ErrInvalid) {
			t.Fatalf("empty table name for %s returned %v", name, err)
		}
	}

	original, data := readLegacy(t, db)
	tree, err := ct.NewForest[int64](db, sqlite.Dialect{}, ct.WithPrefix("new_"))
	must(err)
	store, err := ct.NewStore[int64, []byte](tree, legacyJSON{})
	must(err)
	must(store.CreateSchema(ctx))
	must(store.Transaction(ctx, func(tx *ct.Store[int64, []byte]) error {
		if err := tx.Import(ctx, original, data); err != nil {
			return err
		}
		report, err := tx.Validate(ctx)
		if err != nil {
			return err
		}
		if !report.Valid {
			return ct.ErrIntegrity
		}
		snapshot, err := tx.Snapshot(ctx)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(original, snapshot.Structure) || !reflect.DeepEqual(data, snapshot.Values) {
			return errors.New("migration changed IDs, direct edges or JSON bytes")
		}
		return nil
	}))

	// Exercise the old move/update/cascade workflow on the migrated store.
	must(store.MoveNode(ctx, 7, 99))
	ancestors, err := tree.Ancestors(ctx, 42)
	must(err)
	if !slices.Equal(ancestors, []int64{7, 99}) {
		t.Fatalf("unexpected ancestors %v", ancestors)
	}
	updated := []byte(`{"name":"changed"}`)
	must(store.Update(ctx, 99, updated))
	must(store.DeleteSubtree(ctx, 7))
	for _, id := range []int64{7, 42} {
		if _, err := store.Get(ctx, id); !errors.Is(err, ct.ErrNotFound) {
			t.Fatalf("deleted node %d returned %v", id, err)
		}
	}
	if err := store.Update(ctx, 42, updated); !errors.Is(err, ct.ErrNotFound) {
		t.Fatalf("update after deletion returned %v", err)
	}
	got, err := store.Get(ctx, 99)
	must(err)
	if !bytes.Equal(got, updated) {
		t.Fatalf("lost update %s", got)
	}
	for id := int64(100); id < 150; id++ {
		must(store.AddNode(ctx, id, 99, updated))
	}
	children, err := tree.Children(ctx, 99)
	must(err)
	if len(children) != 50 {
		t.Fatalf("expected 50 children, got %d", len(children))
	}
	after, values := readLegacy(t, db)
	if !reflect.DeepEqual(original, after) || !reflect.DeepEqual(data, values) {
		t.Fatal("legacy nodes changed")
	}
	var paths string
	must(db.QueryRow(`SELECT group_concat(ancestor_id || '-' || descendant_id || '-' || depth)
		FROM (SELECT * FROM closures ORDER BY ancestor_id, descendant_id)`).Scan(&paths))
	if paths != "0-0-0,0-7-1,0-42-2,7-7-0,7-42-1,42-42-0,99-99-0" {
		t.Fatalf("legacy closure changed to %s", paths)
	}
}
