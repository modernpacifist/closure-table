package closuretable_test

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	_ "github.com/mattn/go-sqlite3"
	ct "github.com/modernpacifist/closure-table"
	"github.com/modernpacifist/closure-table/sqlite"
	"github.com/stretchr/testify/require"
)

func TestSchema(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite3", ":memory:?_foreign_keys=on")
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, opt := range []ct.Option{
		ct.WithTable("nodes", "foo; --"), ct.WithTable("nodes", "db..nodes"), ct.WithTable("other", "ok"), ct.WithTable("nodes", "closures"),
		ct.WithColumn("id", "foo.bar"), ct.WithColumn("parent_id", "id"), ct.WithIDType("INT; DROP TABLE edges"),
	} {
		_, err := ct.NewForest[int](db, sqlite.Dialect{}, opt)
		require.ErrorIs(t, err, ct.ErrInvalid)
	}
	opts := []ct.Option{ct.WithPrefix("main.test_"), ct.WithColumn("id", "key"), ct.WithColumn("parent_id", "select")}
	graph, err := ct.NewForest[int](db, sqlite.Dialect{}, opts...)
	require.NoError(t, err)
	var count int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM sqlite_master").Scan(&count))
	require.Zero(t, count)
	require.NoError(t, graph.CreateSchema(ctx))
	require.NoError(t, graph.CreateSchema(ctx))
	require.NoError(t, db.QueryRow("SELECT revision FROM test_metadata WHERE id=1").Scan(&count))
	require.Zero(t, count)
	_, err = db.Exec(`INSERT INTO test_nodes("key","select") VALUES(2,1)`)
	require.Error(t, err)
	_, err = db.Exec(`INSERT INTO test_nodes("key","select") VALUES(1,NULL)`)
	require.NoError(t, err)
	wrong, err := ct.NewDAG[int](db, sqlite.Dialect{}, opts...)
	require.NoError(t, err)
	require.Error(t, wrong.CreateSchema(ctx))
	typed, err := ct.NewForest[int](db, sqlite.Dialect{}, append(opts, ct.WithManaged())...)
	require.NoError(t, err)
	require.ErrorIs(t, typed.CreateSchema(ctx), ct.ErrOwnership)
	_, err = db.Exec("CREATE TABLE closures(ancestor_id INTEGER, descendant_id INTEGER, depth INTEGER)")
	require.NoError(t, err)
	incompatible, err := ct.NewForest[int](db, sqlite.Dialect{})
	require.NoError(t, err)
	require.ErrorIs(t, incompatible.CreateSchema(ctx), ct.ErrIntegrity)
	require.NoError(t, db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name IN ('nodes','metadata','test_edges','test_payloads')").Scan(&count))
	require.Zero(t, count)
}

func TestSchemaCompatibility(t *testing.T) {
	ctx := context.Background()
	for _, ddl := range []string{
		"CREATE TABLE nodes(id TEXT NOT NULL COLLATE NOCASE PRIMARY KEY,parent_id TEXT REFERENCES nodes(id))",
		"CREATE TABLE nodes(id TEXT NOT NULL PRIMARY KEY,parent_id TEXT COLLATE NOCASE REFERENCES nodes(id))",
		"CREATE TABLE nodes(id TEXT NOT NULL PRIMARY KEY,parent_id TEXT REFERENCES nodes(id),extra TEXT NOT NULL)",
		"CREATE TABLE nodes(id TEXT NOT NULL PRIMARY KEY,parent_id TEXT REFERENCES nodes(id),extra TEXT NOT NULL DEFAULT NULL)",
		"CREATE TABLE nodes(id TEXT NOT NULL PRIMARY KEY,other TEXT REFERENCES nodes(id))",
		"CREATE TABLE nodes(id TEXT NOT NULL,parent_id TEXT REFERENCES nodes(id),PRIMARY KEY(id,parent_id))",
		"CREATE TABLE nodes(id TEXT NOT NULL PRIMARY KEY,parent_id TEXT REFERENCES nodes(id) REFERENCES other(id))",
	} {
		t.Run(ddl, func(t *testing.T) {
			db := setupDB(t)
			_, err := db.Exec(ddl)
			require.NoError(t, err)
			f, err := ct.NewForest[string](db, sqlite.Dialect{})
			require.NoError(t, err)
			require.ErrorIs(t, f.CreateSchema(ctx), ct.ErrIntegrity)
			var created int
			require.NoError(t, db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name IN ('metadata','closures','nodes_parent')").Scan(&created))
			require.Zero(t, created)
		})
	}
	db := setupDB(t)
	_, err := db.Exec("CREATE TABLE nodes(id TEXT NOT NULL PRIMARY KEY,parent_id TEXT REFERENCES nodes(id),extra TEXT COLLATE NOCASE, label TEXT NOT NULL DEFAULT 'ok')")
	require.NoError(t, err)
	f, err := ct.NewForest[string](db, sqlite.Dialect{})
	require.NoError(t, err)
	require.ErrorIs(t, f.WithTx(nil).CreateSchema(ctx), ct.ErrInvalid)
	require.NoError(t, f.CreateSchema(ctx))
	require.NoError(t, f.AddRoot(ctx, "A"))
	require.NoError(t, f.AddNode(ctx, "a", "A"))
	var label string
	require.NoError(t, db.QueryRow("SELECT label FROM nodes WHERE id='a'").Scan(&label))
	require.Equal(t, "ok", label)
}

func TestSchemaLongNames(t *testing.T) {
	ctx := context.Background()
	db := setupDB(t)
	for _, suffix := range []string{"a", "b"} {
		prefix := strings.Repeat("x", 54) + suffix
		graph, err := ct.NewForest[int](db, sqlite.Dialect{}, ct.WithPrefix(prefix))
		require.NoError(t, err)
		require.NoError(t, graph.CreateSchema(ctx))
		require.NoError(t, graph.CreateSchema(ctx))
	}
	var count, longest int
	require.NoError(t, db.QueryRow("SELECT count(*),max(length(name)) FROM sqlite_master WHERE type='index' AND sql IS NOT NULL").Scan(&count, &longest))
	require.Equal(t, 6, count)
	require.LessOrEqual(t, longest, 63)
}

func TestSchemaIndexAndKeyCompatibility(t *testing.T) {
	ctx := context.Background()
	for _, ddl := range []string{
		"CREATE TABLE nodes(id TEXT NOT NULL,parent_id TEXT REFERENCES nodes(id), PRIMARY KEY(id COLLATE NOCASE))",
		"CREATE TABLE nodes(id TEXT NOT NULL PRIMARY KEY,parent_id TEXT REFERENCES nodes(id)); CREATE UNIQUE INDEX nodes_parent ON nodes(parent_id)",
		"CREATE TABLE nodes(id TEXT NOT NULL PRIMARY KEY,parent_id TEXT REFERENCES nodes(id)); CREATE INDEX nodes_parent ON nodes(parent_id COLLATE NOCASE)",
		"CREATE TABLE nodes(id TEXT NOT NULL PRIMARY KEY,parent_id TEXT REFERENCES nodes(id)); CREATE INDEX nodes_parent ON nodes(parent_id) WHERE 0",
		"CREATE TABLE closures(ancestor_id TEXT NOT NULL REFERENCES nodes(id),descendant_id TEXT NOT NULL REFERENCES nodes(id),depth INTEGER NOT NULL, PRIMARY KEY(descendant_id,ancestor_id))",
	} {
		t.Run(ddl, func(t *testing.T) {
			db := setupDB(t)
			_, err := db.Exec(ddl)
			require.NoError(t, err)
			graph, err := ct.NewForest[string](db, sqlite.Dialect{})
			require.NoError(t, err)
			require.ErrorIs(t, graph.CreateSchema(ctx), ct.ErrIntegrity)
		})
	}
}

func TestSchemaForeignKeyTarget(t *testing.T) {
	ctx := context.Background()
	db := setupDB(t)
	f, err := ct.NewForest[int](db, sqlite.Dialect{})
	require.NoError(t, err)
	require.NoError(t, f.CreateSchema(ctx))
	db.SetMaxOpenConns(1)
	_, err = db.Exec("ATTACH DATABASE ':memory:' AS other")
	require.NoError(t, err)
	other, err := ct.NewForest[int](db, sqlite.Dialect{}, ct.WithTable("nodes", "other.nodes"))
	require.NoError(t, err)
	require.ErrorIs(t, other.CreateSchema(ctx), ct.ErrIntegrity)
}

func TestSchemaRejectsCrossDatabaseSQLiteFK(t *testing.T) {
	ctx := context.Background()
	db := setupDB(t)
	db.SetMaxOpenConns(1)
	_, err := db.Exec("ATTACH DATABASE ':memory:' AS other")
	require.NoError(t, err)
	graph, err := ct.NewForest[int](db, sqlite.Dialect{}, ct.WithTable("nodes", "other.nodes"))
	require.NoError(t, err)
	require.ErrorIs(t, graph.CreateSchema(ctx), ct.ErrIntegrity)
	var created int
	require.NoError(t, db.QueryRow("SELECT (SELECT count(*) FROM main.sqlite_master)+(SELECT count(*) FROM other.sqlite_master)").Scan(&created))
	require.Zero(t, created)
}
