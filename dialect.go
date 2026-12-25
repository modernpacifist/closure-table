package closuretable

import (
	"context"
	"database/sql"
)

// Kind denotes a logical SQL type. Dialects must reject unknown kinds.
type Kind string

const (
	Integer Kind = "integer" // signed 64-bit
	Text    Kind = "text"    // bytewise, case-sensitive equality and ordering
	Binary  Kind = "binary"  // indexable bytes
	Payload Kind = "payload" // opaque, potentially large bytes
)

// Dialect supplies driver-independent SQL syntax and catalog access.
// Quote receives one identifier part. Bind is one-based. LockSQL receives
// the quoted metadata table. Classify must preserve the original error.
type Dialect interface {
	Quote(string) string
	Bind(int) string
	Type(Kind) (string, error)
	LockSQL(string) string
	Limit() int
	Classify(error) error
	Inspect(context.Context, *sql.DB, Schema) error
}

// Schema describes tables in dependency order. Inspect must mark existing
// tables and indexes and reject incompatible objects before DDL runs.
type Schema struct {
	Tables []Table
}

// Table contains unquoted names. Name may have one schema qualifier.
type Table struct {
	Name       string
	Columns    []Column
	PrimaryKey []string
	Indexes    []Index
	External   bool // Application inserts rows and may provide additional required columns.
	Exists     bool
}

// Column references a single-column primary key if RefTable is set.
type Column struct {
	Name, SQLType       string
	Nullable            bool
	RefTable, RefColumn string
}

// Index describes a non-unique secondary index.
type Index struct {
	Name    string
	Columns []string
	Exists  bool
}
