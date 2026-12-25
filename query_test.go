package closuretable_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"

	_ "github.com/mattn/go-sqlite3"
	ct "github.com/modernpacifist/closure-table"
	"github.com/modernpacifist/closure-table/sqlite"
)

func TestQuery(t *testing.T) {
	ctx := context.Background()
	check := func(want ...int) func([]int, error) {
		return func(got []int, err error) {
			t.Helper()
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("want %v, got %v, err %v", want, got, err)
			}
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	g := dag(t)
	must(g.AddRoot(ctx, 1))
	must(g.AddNode(ctx, 3, 1))
	must(g.AddNode(ctx, 2, 1))
	must(g.AddNode(ctx, 4, 3))
	must(g.AddEdge(ctx, 2, 4))
	check(2, 3, 4)(g.Descendants(ctx, 1))
	check(1, 2, 3, 4)(g.BFS(ctx, 1))
	check(1, 2, 4, 3)(g.DFS(ctx, 1))
	check(2, 3)(g.Parents(ctx, 4))
	check(3)(g.Siblings(ctx, 2))
	check(2, 3)(g.Descendants(ctx, 1, ct.Query{MaxDepth: 1}))
	check(4)(g.Leaves(ctx, 1))
	check(4)(g.Leaves(ctx, 4))
	check()(g.Descendants(ctx, 4))
	must(g.AddEdge(ctx, 1, 4))
	must(g.AddNode(ctx, 0, 4))
	must(g.AddRoot(ctx, 5))
	check(1, 5)(g.Roots(ctx))
	check(5)(g.Siblings(ctx, 1))
	check(2, 3)(g.Siblings(ctx, 4))
	check(4, 0)(g.Descendants(ctx, 1, ct.Query{Offset: 2, Limit: 2}))
	check(0)(g.Descendants(ctx, 1, ct.Query{Offset: 3}))
	check(0, 2, 3, 4)(g.Descendants(ctx, 1, ct.Query{Order: ct.ByID}))
	check(4, 3)(g.Descendants(ctx, 1, ct.Query{Order: ct.ByID, Descending: true, Limit: 2}))
	check(4, 1, 2, 3)(g.Ancestors(ctx, 0))
	check(4, 0)(g.Subtree(ctx, 4))
	check(1, 2, 3, 4)(g.Ancestors(ctx, 4, ct.Query{IncludeSelf: true, Order: ct.ByID}))

	stop := errors.New("stop")
	seen := []int{}
	err := g.Stream(ctx, 4, ct.Query{Direction: ct.Up}, func(id int) error {
		seen = append(seen, id)
		return stop
	})
	if !errors.Is(err, stop) || !slices.Equal(seen, []int{1}) {
		t.Fatalf("early stop: %v %v", seen, err)
	}
	check(2, 3, 4)(g.Children(ctx, 1))
	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	err = g.Stream(cancelCtx, 1, ct.Query{}, func(int) error { cancel(); return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled stream: %v", err)
	}
	if _, err := g.Children(ctx, 99); !errors.Is(err, ct.ErrNotFound) {
		t.Fatalf("missing node: %v", err)
	}
	for _, q := range []ct.Query{{Offset: -1}, {MaxDepth: -1}, {Limit: -1}, {Direction: 99}, {Order: 99}} {
		if _, err := g.Descendants(ctx, 1, q); !errors.Is(err, ct.ErrInvalid) {
			t.Fatalf("accepted invalid query %+v: %v", q, err)
		}
	}
	f := forest(t)
	must(f.AddRoot(ctx, 0))
	must(f.AddRoot(ctx, 7))
	must(f.AddNode(ctx, 2, 0))
	must(f.AddNode(ctx, 1, 0))
	check(1)(f.Siblings(ctx, 2))
	check(7)(f.Siblings(ctx, 0))
	if p, ok, err := f.Parent(ctx, 1); err != nil || !ok || p != 0 {
		t.Fatalf("zero parent %d, %t, %v", p, ok, err)
	}
	if _, ok, err := f.Parent(ctx, 0); err != nil || ok {
		t.Fatalf("root parent %t, %v", ok, err)
	}
}

func TestQueryCursor(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	f, err := ct.NewForest[string](db, sqlite.Dialect{}, ct.WithTable("closures", "paths"), ct.WithColumn("depth", "distance"))
	if err != nil {
		t.Fatal(err)
	}
	const id = "unbound ' id"
	stmt, args, err := f.Explain(ctx, id, ct.Query{Direction: ct.Up, MaxDepth: 2, Limit: 3, Offset: 1})
	if err != nil || len(args) != 4 || args[0] != id || strings.Contains(stmt, id) || strings.Count(stmt, "?") != len(args) || !strings.Contains(stmt, "distance") {
		t.Fatalf("plan %s, args %v, err %v", stmt, args, err)
	}
	if err := f.CreateSchema(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.AddRoot(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := f.AddNode(ctx, "child", id); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	stop := errors.New("stop")
	err = f.WithTx(tx).Stream(ctx, id, ct.Query{IncludeSelf: true}, func(string) error { return stop })
	if !errors.Is(err, stop) {
		t.Fatalf("stop: %v", err)
	}
	// SQLite refuses this DDL while the SELECT still has an open cursor.
	if _, err := tx.ExecContext(ctx, "DROP TABLE paths"); err != nil {
		t.Fatal(err)
	}
}
