// Package dialecttest exercises a closuretable dialect against a live SQL database.
package dialecttest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	randv2 "math/rand/v2"
	"testing"
	"time"

	ct "github.com/modernpacifist/closure-table"
	"github.com/stretchr/testify/require"
)

// Run tests a dialect using a disposable database. open must arrange cleanup
// of the pool and allow two concurrent connections and a writer alongside a
// reader (use WAL on SQLite). Run creates and drops randomly prefixed tables.
func Run(t *testing.T, open func(*testing.T) (*sql.DB, ct.Dialect)) {
	db, d := open(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	require.NoError(t, db.PingContext(ctx))

	prefix := func(t *testing.T) string {
		var token [10]byte
		_, err := rand.Read(token[:])
		require.NoError(t, err)
		p := fmt.Sprintf("ct_%x_", token)
		t.Cleanup(func() {
			cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			for _, name := range []string{"payloads", "closures", "edges", "nodes", "metadata"} {
				_, err := db.ExecContext(cleanup, "DROP TABLE IF EXISTS "+d.Quote(p+name))
				if err != nil {
					t.Error(err)
				}
			}
		})
		return p
	}

	t.Run("queries", func(t *testing.T) {
		p := prefix(t)
		g, err := ct.NewDAG[int](db, d, ct.WithPrefix(p))
		require.NoError(t, err)
		require.NoError(t, g.CreateSchema(ctx))
		require.NoError(t, g.AddNodes(ctx, roots(6)))
		require.NoError(t, g.AddEdges(ctx, []ct.Edge[int]{
			{Parent: 1, Child: 2}, {Parent: 1, Child: 3}, {Parent: 2, Child: 4},
			{Parent: 3, Child: 4}, {Parent: 1, Child: 4}, {Parent: 4, Child: 0},
		}))
		require.NoError(t, g.CreateSchema(ctx))
		check := func(want ...int) func([]int, error) {
			return func(got []int, err error) {
				t.Helper()
				require.NoError(t, err)
				require.Equal(t, want, got)
			}
		}
		check(1, 5)(g.Roots(ctx))
		check(5)(g.Siblings(ctx, 1))
		check(2, 3)(g.Siblings(ctx, 4))
		check(1, 2, 3)(g.Parents(ctx, 4))
		check(2, 3, 4)(g.Children(ctx, 1))
		check(4, 1, 2, 3)(g.Ancestors(ctx, 0))
		check(4, 0)(g.Descendants(ctx, 1, ct.Query{Offset: 2, Limit: 2}))
		check(0)(g.Descendants(ctx, 1, ct.Query{Offset: 3}))
		check(3, 2)(g.Subtree(ctx, 1, ct.Query{MaxDepth: 1, Order: ct.ByID, Descending: true, Limit: 2, Offset: 1}))
		check(0)(g.Leaves(ctx, 1))
		n, err := g.PathCount(ctx, 1, 4)
		require.NoError(t, err)
		require.Equal(t, int64(3), n)
		require.NoError(t, g.RemoveEdge(ctx, 2, 4))
		n, err = g.PathCount(ctx, 1, 4)
		require.NoError(t, err)
		require.Equal(t, int64(2), n)

		canceled, stop := context.WithCancel(ctx)
		defer stop()
		err = g.Stream(canceled, 1, ct.Query{}, func(int) error { stop(); return nil })
		require.ErrorIs(t, err, context.Canceled)
		_, err = db.ExecContext(ctx, "DELETE FROM "+d.Quote(p+"closures")+" WHERE depth = 1")
		require.NoError(t, err)
		report, err := g.Validate(ctx)
		require.NoError(t, err)
		require.False(t, report.Valid)
		require.NoError(t, g.Repair(ctx))
		check(1, 3)(g.Parents(ctx, 4))
		report, err = g.Validate(ctx)
		require.NoError(t, err)
		require.True(t, report.Valid)
	})

	t.Run("names", func(t *testing.T) {
		f, err := ct.NewForest[string](db, d, ct.WithPrefix(prefix(t)), ct.WithColumn("id", "key"), ct.WithColumn("depth", "order"))
		require.NoError(t, err)
		require.NoError(t, f.CreateSchema(ctx))
		require.NoError(t, f.AddRoot(ctx, "a'b"))
		for _, id := range []string{"A", "a ", "a"} {
			require.NoError(t, f.AddNode(ctx, id, "a'b"))
		}
		require.NoError(t, f.CreateSchema(ctx))
		children, err := f.Children(ctx, "a'b")
		require.NoError(t, err)
		require.Equal(t, []string{"A", "a", "a "}, children)
	})

	t.Run("batch", func(t *testing.T) {
		limited := batchDialect{Dialect: d, t: t}
		g, err := ct.NewForest[int](db, limited, ct.WithPrefix(prefix(t)))
		require.NoError(t, err)
		store, err := ct.NewStore[int, int](g, nil)
		require.NoError(t, err)
		require.NoError(t, store.CreateSchema(ctx))
		n := limited.Limit()
		nodes := roots(n + 1)
		values := make([]int, len(nodes))
		for i := range nodes {
			values[i] = n - i
			if i != 0 {
				nodes[i].Parent = &nodes[i-1].ID
			}
		}
		require.NoError(t, store.AddNodes(ctx, nodes, values))
		require.ErrorIs(t, g.DeleteSubtree(ctx, 0), ct.ErrOwnership)
		snap, err := store.Snapshot(ctx)
		require.NoError(t, err)
		require.NoError(t, store.DeleteSubtree(ctx, 0))
		require.NoError(t, store.Restore(ctx, snap, true))
		restored, err := store.Snapshot(ctx)
		require.NoError(t, err)
		require.Equal(t, snap, restored)
		for _, k := range []int{n - 1, n, n + 1} {
			got, err := store.GetMany(ctx, snap.IDs[:k])
			require.NoError(t, err)
			require.Equal(t, values[:k], got)
		}
	})

	t.Run("transactions", func(t *testing.T) {
		p := prefix(t)
		f, err := ct.NewForest[int](db, d, ct.WithPrefix(p))
		require.NoError(t, err)
		require.NoError(t, f.CreateSchema(ctx))
		tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		require.NoError(t, err)
		defer tx.Rollback()
		require.NoError(t, f.WithTx(tx).AddRoot(ctx, 0))
		require.NoError(t, tx.Rollback())
		err = f.Transaction(ctx, func(tree *ct.Forest[int]) error {
			if err := tree.AddRoot(ctx, 0); err != nil {
				return err
			}
			return tree.AddRoot(ctx, 0)
		})
		require.ErrorIs(t, err, ct.ErrDuplicate)
		canceled, stop := context.WithCancel(ctx)
		defer stop()
		err = f.Transaction(canceled, func(tree *ct.Forest[int]) error {
			if err := tree.AddRoot(canceled, 0); err != nil {
				return err
			}
			stop()
			return nil
		})
		require.ErrorIs(t, err, context.Canceled)

		// Force SQL failure on the second self path, after both node inserts.
		_, err = db.ExecContext(ctx, "CREATE UNIQUE INDEX "+d.Quote(p+"fail")+" ON "+d.Quote(p+"closures")+" (depth)")
		require.NoError(t, err)
		require.ErrorIs(t, f.AddNodes(ctx, roots(2)), ct.ErrDuplicate)
		ids, err := f.Roots(ctx)
		require.NoError(t, err)
		require.Empty(t, ids)
	})

	for _, level := range []sql.IsolationLevel{sql.LevelReadCommitted, sql.LevelRepeatableRead} {
		t.Run("stale/"+level.String(), func(t *testing.T) {
			p := prefix(t)
			f, err := ct.NewForest[int](db, d, ct.WithPrefix(p))
			require.NoError(t, err)
			require.NoError(t, f.CreateSchema(ctx))
			require.NoError(t, f.AddNodes(ctx, roots(2)))
			tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: level})
			require.NoError(t, err)
			defer tx.Rollback()
			// Application SQL establishes a snapshot before WithTx locks the hierarchy.
			var count int
			require.NoError(t, tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+d.Quote(p+"nodes")+" WHERE parent_id IS NULL").Scan(&count))
			require.Equal(t, 2, count)
			writer, stop := context.WithTimeout(ctx, 5*time.Second)
			defer stop()
			require.NoError(t, f.MoveNode(writer, 1, 0))
			rejected(t, f.WithTx(tx).MoveNode(ctx, 0, 1))
		})
	}

	for _, mode := range []string{"forest", "dag"} {
		t.Run(mode, func(t *testing.T) {
			p := prefix(t)
			var graph ct.Graph[int]
			var change func(*sql.Tx, int, int) error
			var add, remove func(int, int) error
			if mode == "forest" {
				f, err := ct.NewForest[int](db, d, ct.WithPrefix(p))
				require.NoError(t, err)
				graph = f
				change = func(tx *sql.Tx, a, b int) error { return f.WithTx(tx).MoveNode(ctx, b, a) }
				add = func(a, b int) error { return f.MoveNode(ctx, b, a) }
				remove = func(_, b int) error { return f.DetachNode(ctx, b) }
			} else {
				g, err := ct.NewDAG[int](db, d, ct.WithPrefix(p))
				require.NoError(t, err)
				graph = g
				change = func(tx *sql.Tx, a, b int) error { return g.WithTx(tx).AddEdge(ctx, a, b) }
				add = func(a, b int) error { return g.AddEdge(ctx, a, b) }
				remove = func(a, b int) error { return g.RemoveEdge(ctx, a, b) }
			}
			require.NoError(t, graph.CreateSchema(ctx))
			require.NoError(t, graph.AddNodes(ctx, roots(size)))
			var edges [size][size]bool
			rng := randv2.New(randv2.NewPCG(1234, 5678))
			for step := range 50 {
				b := 1 + rng.IntN(size-1)
				a := rng.IntN(b)
				if edges[a][b] {
					require.NoError(t, remove(a, b))
					edges[a][b] = false
				} else {
					require.NoError(t, add(a, b))
					if mode == "forest" {
						for i := range edges {
							edges[i][b] = false
						}
					}
					edges[a][b] = true
				}
				got := storedPaths(t, ctx, db, d.Quote(p+"closures"), mode == "dag")
				require.Equal(t, referencePaths(edges), got, "step %d", step)
			}
			// Start both writers with neither direction reachable.
			if edges[0][1] {
				require.NoError(t, remove(0, 1))
			}
			opposite(t, ctx, db, change)
			paths := storedPaths(t, ctx, db, d.Quote(p+"closures"), mode == "dag")
			require.Equal(t, int64(1), paths[path{0, 1, 1}]+paths[path{1, 0, 1}])
			report, err := graph.Validate(ctx)
			require.NoError(t, err)
			require.True(t, report.Valid)
		})
	}
}

// Exercise the parameter boundary without creating thousands of nodes.
type batchDialect struct {
	ct.Dialect
	t *testing.T
}

func (d batchDialect) Limit() int { return min(8, d.Dialect.Limit()) }
func (d batchDialect) Bind(i int) string {
	require.LessOrEqual(d.t, i, d.Limit())
	return d.Dialect.Bind(i)
}

const size = 8

func roots(n int) []ct.Node[int] {
	nodes := make([]ct.Node[int], n)
	for i := range nodes {
		nodes[i].ID = i
	}
	return nodes
}

type path struct{ from, to, depth int }

// Enumerate each path separately. Generated edges always point to larger IDs.
func referencePaths(edges [size][size]bool) map[path]int64 {
	counts := make(map[path]int64)
	var visit func(path)
	visit = func(p path) {
		counts[p]++
		for c, linked := range edges[p.to] {
			if linked {
				visit(path{p.from, c, p.depth + 1})
			}
		}
	}
	for i := range edges {
		visit(path{i, i, 0})
	}
	return counts
}

func storedPaths(t *testing.T, ctx context.Context, db *sql.DB, table string, dag bool) map[path]int64 {
	t.Helper()
	count := "1"
	if dag {
		count = "path_count"
	}
	rows, err := db.QueryContext(ctx, "SELECT ancestor_id, descendant_id, depth, "+count+" FROM "+table)
	require.NoError(t, err)
	defer rows.Close()
	got := make(map[path]int64)
	for rows.Next() {
		var p path
		var n int64
		require.NoError(t, rows.Scan(&p.from, &p.to, &p.depth, &n))
		got[p] = n
	}
	require.NoError(t, rows.Err())
	return got
}

func rejected(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, ct.ErrConflict) {
		require.ErrorIs(t, err, ct.ErrCycle)
	}
}

func opposite(t *testing.T, ctx context.Context, db *sql.DB, change func(*sql.Tx, int, int) error) {
	t.Helper()
	start := make(chan struct{})
	done := make(chan error, 2)
	var txs [2]*sql.Tx
	for i := range txs {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		require.NoError(t, err)
		defer tx.Rollback()
		txs[i] = tx
	}
	for i, tx := range txs {
		go func() {
			<-start
			if err := change(tx, i, 1-i); err != nil {
				tx.Rollback()
				done <- err
				return
			}
			done <- tx.Commit()
		}()
	}
	close(start)
	a, b := <-done, <-done
	if a != nil {
		a, b = b, a
	}
	require.NoError(t, a)
	rejected(t, b)
}
