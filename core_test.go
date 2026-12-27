package closuretable_test

import (
	"context"
	"database/sql"
	"testing"

	_ "github.com/mattn/go-sqlite3"
	ct "github.com/modernpacifist/closure-table"
	"github.com/modernpacifist/closure-table/sqlite"
)

func setupDB(t *testing.T) *sql.DB {
	t.Helper()
	db, e := sql.Open("sqlite3", t.TempDir()+"/test.db?_foreign_keys=on&_busy_timeout=5000")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func forest(t *testing.T) *ct.Forest[int] {
	t.Helper()
	f, e := ct.NewForest[int](setupDB(t), sqlite.Dialect{})
	if e != nil {
		t.Fatal(e)
	}
	if e = f.CreateSchema(context.Background()); e != nil {
		t.Fatal(e)
	}
	return f
}

func dag(t *testing.T) *ct.DAG[int] {
	t.Helper()
	f, e := ct.NewDAG[int](setupDB(t), sqlite.Dialect{})
	if e != nil {
		t.Fatal(e)
	}
	if e = f.CreateSchema(context.Background()); e != nil {
		t.Fatal(e)
	}
	return f
}

func TestInsertIntegrity(t *testing.T) {
	ctx := context.Background()
	db := setupDB(t)
	f, err := ct.NewForest[int](db, sqlite.Dialect{})
	if err != nil {
		t.Fatal(err)
	}
	if err = f.CreateSchema(ctx); err != nil {
		t.Fatal(err)
	}
	if err = f.AddRoot(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("DELETE FROM closures"); err != nil {
		t.Fatal(err)
	}
	if err = f.AddNode(ctx, 2, 1); err != ct.ErrIntegrity {
		t.Fatalf("expected broken parent closure to prevent insert, got %v", err)
	}
	if ok, err := f.Exists(ctx, 2); ok || err != nil {
		t.Fatalf("unexpected insert: %v %v", ok, err)
	}
}
