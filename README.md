# closure-table

Maintain forests and directed acyclic graphs (DAGs) in PostgreSQL, MySQL or SQLite with Go 1.23.2+ and `database/sql`. The library stores direct links and indexes every reachable ancestor–descendant pair. Your application supplies the IDs, connection pool and SQL driver.

## Start with a forest

Import `github.com/modernpacifist/closure-table` as `ct`. Until this version is published, point your application's module at a local checkout. Run these commands in the application module and adjust the checkout path.

```sh
go mod edit -replace=github.com/modernpacifist/closure-table=../closure-table
go get github.com/modernpacifist/closure-table@v0.0.0 github.com/mattn/go-sqlite3@v1.14.24
```

This example uses SQLite in memory. The example driver needs CGO and a C compiler. Each connection gets a separate in-memory database, so the example keeps a single connection.

```go
package main

import (
    "context"
    "database/sql"
    "fmt"

    _ "github.com/mattn/go-sqlite3"
    ct "github.com/modernpacifist/closure-table"
    "github.com/modernpacifist/closure-table/sqlite"
)

func main() {
    ctx := context.Background()
    db, err := sql.Open("sqlite3", ":memory:?_foreign_keys=on")
    if err != nil { panic(err) }
    defer db.Close()
    db.SetMaxOpenConns(1)

    tree, err := ct.NewForest[int64](db, sqlite.Dialect{}, ct.WithPrefix("catalog_"))
    if err != nil { panic(err) }
    if err := tree.CreateSchema(ctx); err != nil { panic(err) }

    err = tree.Transaction(ctx, func(tx *ct.Forest[int64]) error {
        if err := tx.AddRoot(ctx, 0); err != nil { return err }
        return tx.AddNode(ctx, 42, 0)
    })
    if err != nil { panic(err) }
    path, err := tree.Path(ctx, 42)
    if err != nil { panic(err) }
    fmt.Println(path) // [0 42]
}
```

See [runnable examples](example_test.go) for a forest, a DAG with two paths to one node, and a typed store.

## Choose a graph and ownership model

| Graph | Direct links | Operations specific to the graph |
| --- | --- | --- |
| `NewForest[I]` | Each row in `nodes` has a nullable `parent_id`. Multiple roots are allowed. | `Parent`, `MoveNode`, `MoveNodes`, `Path`, `PathBetween`, `LowestCommonAncestor`, `SwapNodes`, `Reroot`, `MergeSubtrees` |
| `NewDAG[I]` | `edges(parent_id, child_id)` permits multiple parents. | `Parents`, `AddEdge`, `AddEdges`, `RemoveEdge`, `AllPaths`, `ShortestPath`, `LongestPath`, `PathCount`, `CommonAncestors`, `TopologicalSort`, `ConnectedComponents`, `TransitiveReduction` |

Both implement [Graph](store.go). `AddNode(ctx, id, parent)` creates a new child. `AddEdge(ctx, parent, child)` connects existing DAG nodes. `DetachNode` removes all incoming links. `InsertBetween` replaces a direct link with two links through a new ID. Batches such as `AddNodes` accept children before parents and commit as a unit.

Choose ownership **before** calling `CreateSchema`. The hierarchy's mode and ownership are recorded in `metadata`.

* **ID registry** (default). The library owns the node IDs and links. Your application stores its own business records. Removing a node leaves those records intact.
* **Typed values**. Wrap a fresh forest or DAG with `store, err := ct.NewStore[int64, Folder](tree, nil)` and call `store.CreateSchema(ctx)`. Alternatively, pass `ct.WithManaged()` to the graph constructor if you need to call `tree.CreateSchema(ctx)` first. The original graph can query the structure. Use the store for all writes and for snapshots containing values. A bare graph write returns `ErrOwnership`.
* **Direct binding**. Use `WithTable("nodes", "your_table")` and `WithBinding[I](create, remove)` to use compatible application rows as the node set. A forest requires a nullable self-referencing parent column. For a populated table with valid direct links, run `Rebuild` after schema creation to populate the closure before querying or mutating the graph. Use a separate registry if only a subset of your rows belongs to the graph. Binding and typed values are mutually exclusive.

A store maintains one value per node in `payloads`. `Create(ctx, id, parent, value)` takes a pointer to a parent ID or nil for a root. `AddRoot`, `AddNode` and `InsertBetween` take a final value. `GetMany` preserves request order and duplicates. `Update` replaces a value. `MergeSubtrees` requires a function that combines the source and target values in that order. Calling a graph-specific method on the wrong kind of store returns `ErrInvalid`. The default codec uses JSON. A custom `Codec[T]` supplies `Encode(T) ([]byte, error)` and `Decode([]byte) (T, error)`. Encoding must return non-nil bytes. Codec errors abort the operation.

## IDs, schema and drivers

Zero is a valid ID. Only a missing parent is represented by SQL NULL. Use integers in the signed 64-bit range, strings, byte IDs or types such as UUIDs that implement `driver.Valuer` and `sql.Scanner`. For custom conversions use `WithCodec[I]` with a deterministic `IDCodec[I]`. Its `Key` must match database equality. Encoded values must use the same ordering as the database, including collation. Set `WithIDType(ct.Integer)`, `WithIDType(ct.Text)` or `WithIDType(ct.Binary)` explicitly when the zero value cannot be used to infer the type.

Constructors issue no DDL. Serialize migrations and run `CreateSchema` outside transactions. It inspects existing objects and creates missing tables and indexes. Incompatible schemas require a migration. DDL can partially succeed, particularly on MySQL. Use a unique `WithPrefix("catalog_")` per hierarchy. Keep each hierarchy’s tables disjoint and use the same table and column mappings on all handles. The metadata and ancestor index identify that layout. `WithTable` accepts an optional schema qualifier. `WithColumn` renames a logical graph column everywhere it occurs. Names are checked and quoted by part. Pass plain identifiers, with no SQL fragments.

| Dialect subpackage | Example driver | Requirements |
| --- | --- | --- |
| `postgres` | `github.com/lib/pq` | Text IDs use the C collation. Binary IDs use `BYTEA`. |
| `mysql` | `github.com/go-sql-driver/mysql` | Use InnoDB and strict SQL mode. Text and binary IDs use `VARBINARY(1024)` for bytewise comparisons. |
| `sqlite` | `github.com/mattn/go-sqlite3` | Enable foreign keys on every connection. For concurrent access use a file database, WAL and a busy timeout. SQLite permits one writer at a time. |

## Atomic changes and binding

Single writes run in transactions. Writers serialize on the hierarchy's metadata row. `Transaction` locks before calling your function. Use the callback handle throughout and return the first error. Errors and panics roll back, panics propagate, and commit errors are returned. Nested `Transaction` calls return `ErrNested`.

To combine graph changes with application SQL, use a **writable** transaction from the same pool. On PostgreSQL and MySQL request **read committed** explicitly. Start with the bound graph operation so the library can lock the metadata row before any hierarchy reads. Even a read through `WithTx` takes this lock. On SQLite start with the library operation before opening a read snapshot. The application owns the transaction and must roll it back after any failure.

```go
func move(ctx context.Context, db *sql.DB, tree *ct.Forest[int64], id, parent int64) error {
    tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
    if err != nil { return err }
    defer tx.Rollback()
    if err := tree.WithTx(tx).MoveNode(ctx, id, parent); err != nil { return err }
    // Execute related application SQL through tx here.
    return tx.Commit()
}
```

For direct binding, every change to the set of IDs requires `WithTx`. The application callbacks have signature `func(context.Context, *sql.Tx, []I) error`. Each receives the complete set of IDs to create or remove, including bulk changes during cascade or restore. Insert new rows without parents in the create callback. The remove callback deletes rows after the library has cleared their links. Use the supplied transaction for both. The library checks the resulting IDs. Missing required callbacks cause `ErrOwnership`. See [TestBinding](ownership_test.go).

Use `errors.Is` with `ErrNotFound`, `ErrEdgeNotFound`, `ErrDuplicate`, `ErrCycle`, `ErrRestricted`, `ErrNoPath`, `ErrInvalid`, `ErrOverflow` and `ErrIntegrity`. For a transaction conflict (`ErrConflict`), roll back, recheck the operation's preconditions and retry the whole transaction only if safe. A nonempty import target also returns `ErrConflict`.

## Read and change the hierarchy

* `Roots`, `Children`, `Siblings`, `Ancestors`, `Descendants`, `Subtree` and `Leaves` return IDs. A missing start yields `ErrNotFound`. An existing node may have an empty result. Ancestors and descendants exclude self by default. Subtree includes self. A leaf counts as a leaf of its own subtree.
* `ct.Query{MaxDepth: 3, Limit: 20, Offset: 40}` pages unique IDs by nearest depth then ascending ID. Zero depth and limit mean unrestricted. Set `Order: ct.ByID`, `Descending: true` or `IncludeSelf: true` as needed. DAG queries use minimum depth. `Stream(ctx, id, q, yield)` reads SQL rows downwards by default or upwards with `Direction: ct.Up`. Return an error to stop. Avoid reusing the transaction inside the callback. `Explain` returns the SQL and parameters without execution.
* `BFS` and `DFS` visit each ID once. Relationship predicates are strict. `Depth` uses the nearest root and `Height` the farthest leaf. `Distance` follows a forest path through the common ancestor or a shortest directed DAG path.
* In a DAG, each node has one zero-length path to itself. For unreachable nodes `PathCount` returns zero and a single-path lookup returns `ErrNoPath`. `AllPaths(ctx, from, to, limit)` needs a positive limit and returns paths, a truncation flag and an error. `TransitiveReduction` preserves reachability but can change path counts and distances.

Use `Delete(ctx, id)` or `DeleteNodes(ctx, ids, strategy)`. The store also removes values for deleted IDs.

| Strategy | Effect |
| --- | --- |
| `Restrict` (default) | Reject deletion of a node with children. |
| `Cascade` or `DeleteSubtree` | Delete all reachable descendants, **including shared DAG nodes**. |
| `PreserveShared` (DAG) | Delete descendants only when they lose their last parent. |
| `PromoteChildren` or `DeleteNode` | Link children to the nearest surviving parents. |
| `DetachChildren` | Remove incident links and preserve other parents. |
| `Reparent(target)` | Link surviving children to the target, preserving other parents. |

## Copy, restore and repair

`Export` produces IDs and direct edges. `Import` requires an empty destination. Store imports take values in ID slice order. `CopySubtree` copies each reachable node once, without incoming links from outside the subtree. `Clone` requires an empty target on the same `*sql.DB`. Supply a mapping function for new IDs. Collisions abort the copy.

`Snapshot` captures the format version, mode and structure, plus encoded values for a store. `Diff` compares IDs, direct links and encoded bytes. After deserializing a snapshot with custom IDs, set its `IDCodec` before comparing. `Restore(ctx, snapshot, true)` explicitly authorizes replacement. A bound snapshot contains no application data. Your callbacks must supply any new records.

Check both the error and `report.Valid` from `Validate`. `Repair` and `Rebuild` recompute and replace the entire closure from direct links, without reading damaged closure rows. Invalid source links, cycles and missing references require correction first.

### Storage and memory costs

A forest stores a row in `closures` for every reachable pair including self, so a chain of n nodes takes n(n+1)/2 rows. A DAG stores one row per reachable pair **and depth**, with a signed 64-bit count of paths of that length. Storage can grow cubically in the number of DAG nodes. Path counts and the cost of enumerating all paths can grow exponentially. Overflow returns `ErrOverflow`.

Registry `AddRoot` and `AddNode` use direct SQL. A new child inherits its parent's closure rows via `INSERT … SELECT`. Model-based changes can load all direct links, closure rows and managed values into memory, even for a small edit. Model-based reads such as BFS and DFS can load the entire graph and its managed values. Store.GetMany uses bounded SQL batches and Store.Update targets one value. Prefer batches for related changes and `Stream` for large ID selections.

## Performance

**Moving a leaf was the main bottleneck in the forest tests.** Increasing the tree from 1,000 to 10,000 nodes made the median move 11.7–13.4 times slower across the three databases. At 10,000 nodes, a path lookup took 0.019–0.405 ms and a leaf move took 139–192 ms. Moving one leaf required loading the direct graph and 54,651 closure rows. The [write path](storage.go) computes a delta in memory even when only a few rows change. Use a single batch for related moves. Measure your own hierarchy before placing a large move or rebuild on a latency-sensitive request path.

### Forest latency

Each cell is **p50 / p95 in milliseconds** for one caller, including the library transaction. The 8-way tree contains 10,000 integer IDs, with a maximum depth of 5. The page starts at the root. Both full scans visit 9,999 descendants.

| Operation (samples per run) | SQLite | PostgreSQL | MySQL |
| --- | ---: | ---: | ---: |
| Root-to-node path (500) | 0.019 / 0.036 | 0.328 / 0.469 | 0.405 / 0.547 |
| First 50 descendants (100) | 0.048 / 0.067 | 0.314 / 0.421 | 0.508 / 0.722 |
| All descendants as a slice (30) | 7.92 / 8.75 | 5.34 / 5.95 | 2.49 / 3.12 |
| Stream and count descendants (30) | 7.83 / 8.35 | 4.89 / 5.67 | 2.19 / 2.81 |
| Move a leaf between two parents (20) | 191.9 / 205.3 | 143.1 / 149.4 | 139.3 / 143.6 |
| Insert one child (100) | 0.124 / 0.243 | 1.05 / 1.33 | 1.26 / 1.70 |

For the full traversal, `Stream` saved about 349 KiB of Go allocations per call on each driver compared with returning a slice. For a UI that needs only the first 50 results, passing `Query{Limit: 50}` reduced median latency to under 0.51 ms on all three engines.

### Concurrency

Cells show **completed calls/s / p95 milliseconds**. Eight goroutines share one hierarchy and a pool capped at eight connections. The tree starts at 10,000 nodes. The serial insert test adds 100 nodes before the mixed phase. Each mixed worker makes 225 path reads and 25 inserts. Its p95 combines both types of call. The final phase adds 400 more children. Writers acquire the same metadata lock, so concurrent inserts can spend most of their time waiting.

| Workload | SQLite | PostgreSQL | MySQL |
| --- | ---: | ---: | ---: |
| Path, 1 caller | 46,391 / 0.036 | 2,928 / 0.469 | 2,357 / 0.547 |
| Path, 8 callers | 63,916 / 0.361 | 14,274 / 0.860 | 12,217 / 0.971 |
| 90% path, 10% insert, 8 callers | 27,831 / 0.188 | 7,112 / 5.40 | 7,397 / 5.46 |
| Insert, 1 caller | 7,265 / 0.243 | 938 / 1.33 | 742 / 1.70 |
| Insert, 8 callers | 2,939 / 0.236 | 915 / 20.3 | 948 / 9.66 |

On PostgreSQL, eight callers raised path throughput from 2,928 to 14,274 calls/s. The same increase in callers left insert throughput near 900 calls/s and raised insert p95 from 1.33 to 20.3 ms. These short, closed-loop runs measure completed library calls on one machine. They do not establish sustainable production capacity.

### Shape and allocation cost

Each cell is **median time in ms / cumulative Go allocation in MiB per call**. The build uses one `AddNodes` call on empty tables. The move alternates the last node between the root and its original parent. Even a small chain can have more closure rows than a much larger, shallow tree.

| Tree and closure rows | SQLite | PostgreSQL | MySQL |
| --- | ---: | ---: | ---: |
| Build · 1,000 nodes, 4,332 rows | 25.9 / 8.0 | 676.4 / 8.2 | 600.8 / 6.9 |
| Move leaf · 1,000 nodes, 4,332 rows | 14.4 / 7.6 | 12.0 / 6.7 | 11.9 / 6.7 |
| Build · 10,000 nodes, 54,651 rows | 359.1 / 96.1 | 6,969.2 / 98.6 | 6,769.4 / 83.9 |
| Move leaf · 10,000 nodes, 54,651 rows | 191.9 / 90.8 | 143.1 / 80.9 | 139.3 / 80.9 |
| Build · 256-node chain, 32,896 rows | 109.5 / 25.9 | 2,667.5 / 26.7 | 2,280.0 / 20.8 |
| Move leaf · 256-node chain, 32,896 rows | 57.1 / 20.9 | 46.3 / 15.9 | 52.6 / 15.8 |

### Typed values and DAG

**p50 / p95 in milliseconds** for one caller. The typed store holds ten 100-node branches under a single root, each node carrying a JSON-encoded 128-character string. The DAG contains ten layers of eight nodes, with every node linked to all eight nodes in the next layer. Its 576 edges produce 2,960 closure rows. The first and last nodes have 16,777,216 paths between them. `PathCount` sums stored counts without enumerating paths.

| Operation (samples per run) | SQLite | PostgreSQL | MySQL |
| --- | ---: | ---: | ---: |
| Read 100 values (100) | 0.175 / 0.385 | 0.556 / 0.757 | 0.695 / 0.946 |
| Update one value (100) | 0.025 / 0.039 | 0.556 / 0.713 | 0.715 / 1.02 |
| Move a 100-node branch (20) | 15.8 / 16.7 | 30.1 / 34.2 | 34.9 / 36.4 |
| Count DAG paths (500) | 0.015 / 0.023 | 0.342 / 0.461 | 0.452 / 0.660 |
| Shortest DAG path (50) | 1.02 / 1.55 | 0.964 / 1.40 | 1.10 / 1.58 |
| Alternate removing and adding one middle edge (40) | 11.8 / 12.8 | 139.3 / 177.7 | 164.4 / 225.0 |

Median elapsed time in **milliseconds** for operations executed once per run.

| Operation | SQLite | PostgreSQL | MySQL |
| --- | ---: | ---: | ---: |
| Rebuild after growth to 1,700 nodes | 42.4 | 611.3 | 645.9 |
| Delete a 100-node branch with values | 18.9 | 66.6 | 80.5 |
| Import the layered DAG | 12.5 | 304.1 | 277.4 |

### Method and reproduction

Measured on 2026-12-25 with Go 1.27.5, Linux amd64 under WSL2, an Intel Core Ultra 7 255H, 16 logical CPUs and 15 GiB RAM. SQLite 3.46.1 used a temporary file with WAL, FULL synchronization and a 5 s busy timeout. PostgreSQL 18.7 used fsync and synchronous commits. MySQL 8.4.13 used InnoDB with flush-on-commit and binary logging disabled. Both servers ran locally over TCP. SQLite runs in process. Deployment latency and durability settings affect these results.

The [workload](integration/performance_test.go) completed 124,704 timed calls over three runs without retries or errors. Timings include result consumption and lightweight assertions. Schema setup and separate `Validate` checks are outside the timed sections. Each table reports the median of three runs for each statistic. Percentiles use nearest ranks within a run. Short samples give approximate tails. Allocation is the process-wide Go `TotalAlloc` delta divided by completed calls, excluding native SQLite and database server memory. It does not measure peak RAM. The suite does not flush OS or database caches. [Per-run measurements](integration/performance.csv) include sample counts and the inputs used to compute these tables.

Use disposable databases. Follow [Run the tests](#run-the-tests) to set both DSNs and run the command below before stopping the servers. To match the measured PostgreSQL version, use 18.7 instead of the Compose default of 16. Run without the race detector for timing.

```sh
(cd integration && CT_PERF=1 go test -timeout 15m -count=3 -run '^TestPerformance$' -v .)
```

## Migrate from the legacy SQLite Tree

Replace the old import `github.com/modernpacifist/closuretable/closuretable` with `github.com/modernpacifist/closure-table`. Use a forest and a typed store in place of `Tree[T]`. The new API uses caller-assigned IDs. The old cascading `DeleteNode` maps to **`DeleteSubtree`**. The new `DeleteNode` promotes children. Queries for children or descendants of a missing node now return `ErrNotFound`.

1. Back up the database and stop writes to the old tables. Read `SELECT id, parent_id, data FROM nodes ORDER BY id` using your legacy table name. Keep IDs as `int64`, scan parents into `sql.NullInt64` and collect the JSON bytes in ID order.
2. Build a `ct.Structure[int64]` containing every ID and one direct edge per valid parent. Ignore the old derived closure. Close the cursor before importing.
3. Create an empty `NewForest[int64]` with a fresh prefix, wrap it in `NewStore` and run `store.CreateSchema(ctx)`. Use a validating byte-preserving codec when the original JSON representation matters.
4. In a store transaction, call `Import`, check `Validate` and compare the snapshot's IDs, direct links and values against the source. Return an error on any mismatch. Switch readers and writers only after a successful commit. Keep the old tables intact.

[The migration test](integration/consumer_test.go) runs this procedure from a separate Go module and checks that later edits leave both legacy tables unchanged.

## Run the tests

The root tests and examples require SQLite via CGO. The integration module also tests both servers. Use disposable databases. The contract creates and drops tables. The supplied Compose file binds PostgreSQL 16 and MySQL 8.4 to loopback.

```sh
go test -race -count=1 ./...
go vet ./...
(cd integration && go test -count=1 -run '^TestConsumer$' .)

docker compose up -d --wait
export PG_DSN='postgres://closure:closure@127.0.0.1:5432/closure?sslmode=disable'
export MYSQL_DSN='closure:closure@tcp(127.0.0.1:3306)/closure'
(cd integration && go test -race -count=1 ./... && go vet ./...)
docker compose down
```

For another database, implement [Dialect](dialect.go) and run `dialecttest.Run(t, open)` with a disposable pool supporting at least two concurrent connections. See [the integration suite](integration/contract_test.go) for the factory signature and cleanup.
