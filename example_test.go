package closuretable_test

import (
	"context"
	"database/sql"
	"fmt"

	_ "github.com/mattn/go-sqlite3"
	ct "github.com/modernpacifist/closure-table"
	"github.com/modernpacifist/closure-table/sqlite"
)

func exampleDB() *sql.DB {
	db, err := sql.Open("sqlite3", ":memory:?_foreign_keys=on")
	if err != nil {
		panic(err)
	}
	db.SetMaxOpenConns(1)
	return db
}

func ExampleNewForest() {
	ctx := context.Background()
	db := exampleDB()
	defer db.Close()

	tree, err := ct.NewForest[int64](db, sqlite.Dialect{}, ct.WithPrefix("catalog_"))
	if err != nil {
		panic(err)
	}
	if err := tree.CreateSchema(ctx); err != nil {
		panic(err)
	}
	err = tree.Transaction(ctx, func(tx *ct.Forest[int64]) error {
		if err := tx.AddRoot(ctx, 0); err != nil {
			return err
		}
		return tx.AddNode(ctx, 42, 0)
	})
	if err != nil {
		panic(err)
	}
	path, err := tree.Path(ctx, 42)
	if err != nil {
		panic(err)
	}
	fmt.Println(path)
	// Output: [0 42]
}

func ExampleNewDAG() {
	ctx := context.Background()
	db := exampleDB()
	defer db.Close()

	graph, err := ct.NewDAG[string](db, sqlite.Dialect{})
	if err != nil {
		panic(err)
	}
	if err := graph.CreateSchema(ctx); err != nil {
		panic(err)
	}
	err = graph.Import(ctx, ct.Structure[string]{
		IDs: []string{"app", "api", "db"},
		Edges: []ct.Edge[string]{
			{Parent: "app", Child: "api"},
			{Parent: "api", Child: "db"},
			{Parent: "app", Child: "db"},
		},
	})
	if err != nil {
		panic(err)
	}
	count, err := graph.PathCount(ctx, "app", "db")
	if err != nil {
		panic(err)
	}
	fmt.Println(count)
	// Output: 2
}

func ExampleNewStore() {
	ctx := context.Background()
	db := exampleDB()
	defer db.Close()

	type Folder struct{ Name string }
	tree, err := ct.NewForest[int](db, sqlite.Dialect{})
	if err != nil {
		panic(err)
	}
	store, err := ct.NewStore[int, Folder](tree, nil)
	if err != nil {
		panic(err)
	}
	if err := store.CreateSchema(ctx); err != nil {
		panic(err)
	}
	if err := store.Create(ctx, 1, nil, Folder{Name: "Inbox"}); err != nil {
		panic(err)
	}
	folder, err := store.Get(ctx, 1)
	if err != nil {
		panic(err)
	}
	fmt.Println(folder.Name)
	// Output: Inbox
}
