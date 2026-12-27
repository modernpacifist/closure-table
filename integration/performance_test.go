package integration_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	ct "github.com/modernpacifist/closure-table"
	"github.com/modernpacifist/closure-table/mysql"
	"github.com/modernpacifist/closure-table/postgres"
	"github.com/modernpacifist/closure-table/sqlite"
)

// TestPerformance is an opt-in fixed-workload run. Keep correctness checks
// outside the timed interval when they require extra SQL.
func TestPerformance(t *testing.T) {
	if os.Getenv("CT_PERF") != "1" {
		t.Skip("set CT_PERF=1 to run load tests")
	}
	for _, tc := range []struct {
		name, env string
		dialect   ct.Dialect
	}{
		{"sqlite3", "", sqlite.Dialect{}}, {"postgres", "PG_DSN", postgres.Dialect{}}, {"mysql", "MYSQL_DSN", mysql.Dialect{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dsn := os.Getenv(tc.env)
			if tc.env == "" {
				dsn = t.TempDir() + "/load.db?_foreign_keys=on&_journal_mode=WAL&_busy_timeout=5000&_synchronous=FULL"
			}
			if dsn == "" {
				t.Fatalf("missing %s", tc.env)
			}
			db, e := sql.Open(tc.name, dsn)
			check(t, e)
			defer db.Close()
			db.SetMaxOpenConns(8)
			db.SetMaxIdleConns(8)
			version := "SELECT version()"
			if tc.env == "" {
				version = "SELECT sqlite_version()"
			}
			var v string
			check(t, db.QueryRow(version).Scan(&v))
			t.Log(v)
			for _, n := range []int{1000, 10000, 256} {
				t.Run(fmt.Sprintf("forest%d", n), func(t *testing.T) { loadForest(t, db, tc.dialect, n) })
			}
			t.Run("store", func(t *testing.T) { loadStore(t, db, tc.dialect) })
			t.Run("dag", func(t *testing.T) { loadDAG(t, db, tc.dialect) })
		})
	}
}

func check(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

func perfSchema(t *testing.T, db *sql.DB, d ct.Dialect) (context.Context, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	prefix := fmt.Sprintf("perf_%x_", time.Now().UnixNano())
	t.Cleanup(func() {
		for _, table := range []string{"payloads", "closures", "edges", "nodes", "metadata"} {
			if _, err := db.Exec("DROP TABLE IF EXISTS " + d.Quote(prefix+table)); err != nil {
				t.Error(err)
			}
		}
	})
	return ctx, prefix
}

func measure(t *testing.T, name string, workers, n int, op func(int) error) {
	samples := make([]time.Duration, n)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := w; i < n; i += workers {
				now := time.Now()
				if e := op(i); e != nil {
					errs[w] = e
					return
				}
				samples[i] = time.Since(now)
			}
		}()
	}
	wg.Wait()
	elapsed := time.Since(start)
	runtime.ReadMemStats(&after)
	for _, e := range errs {
		check(t, e)
	}
	slices.Sort(samples)
	t.Logf("PERF %s %s workers=%d n=%d p50_us=%.2f p95_us=%.2f ops_s=%.1f bytes_op=%d", t.Name(), name, workers, n, float64(samples[(n-1)/2])/1e3, float64(samples[(95*n-1)/100])/1e3, float64(n)/elapsed.Seconds(), (after.TotalAlloc-before.TotalAlloc)/uint64(n))
}

func validate(t *testing.T, ctx context.Context, g ct.Graph[int]) {
	r, e := g.Validate(ctx)
	check(t, e)
	if !r.Valid {
		t.Fatalf("invalid closure: %+v", r)
	}
}

func loadForest(t *testing.T, db *sql.DB, d ct.Dialect, n int) {
	ctx, p := perfSchema(t, db, d)
	f, e := ct.NewForest[int](db, d, ct.WithPrefix(p))
	check(t, e)
	check(t, f.CreateSchema(ctx))
	nodes := make([]ct.Node[int], n)
	depth := make([]int, n)
	rows := n
	fanout := 8
	if n == 256 {
		fanout = 1
	}
	for i := range nodes {
		nodes[i].ID = i
		if i > 0 {
			parent := (i - 1) / fanout
			nodes[i].Parent = &nodes[parent].ID
			depth[i] = depth[parent] + 1
			rows += depth[i]
		}
	}
	measure(t, "build", 1, 1, func(int) error { return f.AddNodes(ctx, nodes) })
	var got int
	check(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+d.Quote(p+"closures")).Scan(&got))
	if got != rows {
		t.Fatalf("closure rows %d want %d", got, rows)
	}
	t.Logf("nodes=%d rows=%d depth=%d", n, rows, depth[n-1])
	validate(t, ctx, f)
	path := func(i int) error {
		id := n - 1 - i%(n/2)
		ids, e := f.Path(ctx, id)
		if e != nil {
			return e
		}
		if len(ids) != depth[id]+1 || ids[0] != 0 || ids[len(ids)-1] != id {
			return fmt.Errorf("bad path for %d", id)
		}
		return nil
	}
	check(t, path(0))
	measure(t, "path", 1, 500, path)
	measure(t, "parallel_path", 8, 2000, path)
	measure(t, "page", 1, 100, func(int) error {
		ids, e := f.Descendants(ctx, 0, ct.Query{Limit: 50})
		if e == nil && len(ids) != 50 {
			return fmt.Errorf("page size %d", len(ids))
		}
		return e
	})
	measure(t, "descendants", 1, 30, func(int) error {
		ids, e := f.Descendants(ctx, 0)
		if e == nil && len(ids) != n-1 {
			return fmt.Errorf("descendants %d", len(ids))
		}
		return e
	})
	measure(t, "stream", 1, 30, func(int) error {
		count := 0
		e := f.Stream(ctx, 0, ct.Query{}, func(int) error { count++; return nil })
		if e == nil && count != n-1 {
			return fmt.Errorf("stream size %d", count)
		}
		return e
	})
	measure(t, "move_leaf", 1, 20, func(i int) error {
		parent := 0
		if i%2 == 1 {
			parent = *nodes[n-1].Parent
		}
		return f.MoveNode(ctx, n-1, parent)
	})
	validate(t, ctx, f)
	check(t, path(0))
	if fanout == 1 {
		return
	}
	measure(t, "add", 1, 100, func(i int) error { return f.AddNode(ctx, n+i, n-1) })
	measure(t, "mixed", 8, 2000, func(i int) error {
		// Each worker inserts once every ten operations, staggered by worker.
		if (i/8+i%8)%10 == 0 {
			return f.AddNode(ctx, n+100+i, n-1)
		}
		return path(i)
	})
	measure(t, "parallel_add", 8, 400, func(i int) error { return f.AddNode(ctx, n+2100+i, n-1) })
	count, e := f.CountDescendants(ctx, 0)
	check(t, e)
	if count != n+699 {
		t.Fatal(count)
	}
	validate(t, ctx, f)
	if n == 1000 {
		measure(t, "rebuild", 1, 1, func(int) error { return f.Rebuild(ctx) })
		validate(t, ctx, f)
	}
}

func loadDAG(t *testing.T, db *sql.DB, d ct.Dialect) {
	ctx, p := perfSchema(t, db, d)
	g, e := ct.NewDAG[int](db, d, ct.WithPrefix(p))
	check(t, e)
	check(t, g.CreateSchema(ctx))
	var s ct.Structure[int]
	for i := 0; i < 80; i++ {
		s.IDs = append(s.IDs, i)
		if i >= 8 {
			for j := 0; j < 8; j++ {
				s.Edges = append(s.Edges, ct.Edge[int]{Parent: (i/8-1)*8 + j, Child: i})
			}
		}
	}
	measure(t, "import", 1, 1, func(int) error { return g.Import(ctx, s) })
	validate(t, ctx, g)
	count := func(_ int) error {
		n, e := g.PathCount(ctx, 0, 79)
		if e == nil && n != 1<<24 {
			return fmt.Errorf("paths %d", n)
		}
		return e
	}
	check(t, count(0))
	measure(t, "count", 1, 500, count)
	measure(t, "shortest", 1, 50, func(int) error {
		path, e := g.ShortestPath(ctx, 0, 79)
		if e == nil && len(path) != 10 {
			return fmt.Errorf("path length %d", len(path))
		}
		return e
	})
	measure(t, "edge", 1, 40, func(i int) error {
		if i%2 == 0 {
			return g.RemoveEdge(ctx, 32, 40)
		}
		return g.AddEdge(ctx, 32, 40)
	})
	check(t, count(0))
	validate(t, ctx, g)
}

// A typed store with ten disjoint branches of 100 nodes each.
func loadStore(t *testing.T, db *sql.DB, d ct.Dialect) {
	ctx, p := perfSchema(t, db, d)
	f, e := ct.NewForest[int](db, d, ct.WithPrefix(p))
	check(t, e)
	store, e := ct.NewStore[int, string](f, nil)
	check(t, e)
	check(t, store.CreateSchema(ctx))
	nodes := make([]ct.Node[int], 1001)
	values := make([]string, len(nodes))
	ids := make([]int, 100)
	for i := range nodes {
		nodes[i].ID = i
		values[i] = fmt.Sprintf("%0128d", i)
		if i == 0 {
			continue
		}
		parent := 1 + 100*((i-1)/100)
		if parent == i {
			parent = 0
		}
		nodes[i].Parent = &nodes[parent].ID
		if i <= 100 {
			ids[i-1] = i
		}
	}
	check(t, store.AddNodes(ctx, nodes, values))
	validate(t, ctx, f)
	measure(t, "get100", 1, 100, func(int) error {
		data, e := store.GetMany(ctx, ids)
		if e == nil && !slices.Equal(data, values[1:101]) {
			return fmt.Errorf("wrong batch")
		}
		return e
	})
	measure(t, "update", 1, 100, func(i int) error { return store.Update(ctx, 0, values[i+1]) })
	v, e := store.Get(ctx, 0)
	check(t, e)
	if v != values[100] {
		t.Fatal("lost update")
	}
	measure(t, "move_branch", 1, 20, func(i int) error {
		parent := 101
		if i%2 == 1 {
			parent = 0
		}
		return store.MoveNode(ctx, 1, parent)
	})
	validate(t, ctx, f)
	measure(t, "cascade", 1, 1, func(int) error { return store.DeleteSubtree(ctx, 1) })
	n, e := store.CountDescendants(ctx, 0)
	check(t, e)
	if n != 900 {
		t.Fatal(n)
	}
	validate(t, ctx, f)
	var count int
	check(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+d.Quote(p+"payloads")).Scan(&count))
	if count != 901 {
		t.Fatal(count)
	}
}
