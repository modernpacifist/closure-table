// Package closuretable maintains SQL closure tables for rooted forests and
// directed acyclic graphs. Applications provide a database/sql connection pool,
// a driver and a Dialect from the sqlite, postgres or mysql subpackage.
//
// # Choosing a hierarchy
//
// Use [NewForest] for at most one parent per node, or [NewDAG] for multiple
// parents. Both implement [Graph]. IDs are supplied by the caller. Zero is a
// valid ID. A nil [Node.Parent] denotes a root. Use [WithPrefix] to keep
// independent hierarchies in the same database.
//
// Constructors perform no DDL. Choose ownership before calling CreateSchema.
// By default the library owns a registry of IDs and leaves application data
// alone. [NewStore] adds a typed payload per node, using JSON by default.
// Call CreateSchema and perform all mutations through the store. Alternatively,
// [WithBinding] delegates row creation and deletion to the application in a
// caller-owned transaction. This mode cannot be combined with a store.
//
// # Transactions
//
// Each write locks the hierarchy metadata row. Transaction groups operations
// and rolls back on a returned error or panic. Use only its callback handle
// inside the callback. WithTx accepts a writable transaction from the same
// pool. Use sql.LevelReadCommitted on PostgreSQL and MySQL and access the
// hierarchy through the bound handle first. Even bound reads take the lock.
// The caller must roll back on every error and check commit errors.
// Run CreateSchema separately, with no concurrent migrations.
//
// # Queries and costs
//
// Ancestors and Descendants exclude the start by default. [Query] controls
// ordering and pagination. Stream reads SQL rows and stops on a callback error.
// A forest stores one row per reachable pair, including self. A DAG stores one
// row per reachable pair and depth, with an int64 path count. Long chains need
// quadratic space. Registry AddRoot and AddNode use direct SQL. Model-based
// writes can load the entire graph, closure and managed values into memory.
//
// Delete defaults to [Restrict]. DeleteNode promotes children. DeleteSubtree
// cascades even to shared DAG descendants. Use [PreserveShared] to keep nodes
// with surviving parents. Check sentinel errors with [errors.Is].
package closuretable
