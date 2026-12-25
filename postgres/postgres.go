// Package postgres provides a PostgreSQL dialect.
package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	ct "github.com/modernpacifist/closure-table"
	"github.com/modernpacifist/closure-table/internal/catalog"
)

type Dialect struct{}

func (Dialect) Quote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
func (Dialect) Bind(i int) string     { return "$" + strconv.Itoa(i) }
func (Dialect) Type(k ct.Kind) (string, error) {
	switch k {
	case ct.Integer:
		return "BIGINT", nil
	case ct.Text:
		return `TEXT COLLATE "C"`, nil
	case ct.Binary, ct.Payload:
		return "BYTEA", nil
	default:
		return "", fmt.Errorf("%w: PostgreSQL type %q", ct.ErrInvalid, k)
	}
}
func (Dialect) Limit() int                  { return 65535 }
func (Dialect) LockSQL(table string) string { return "UPDATE " + table + " SET id=id WHERE id=1" }
func (Dialect) Classify(err error) error    { return catalog.Classify(err) }
func (Dialect) Inspect(ctx context.Context, db *sql.DB, s ct.Schema) error {
	const relation = `t.relname=$1 AND n.nspname=coalesce(nullif($2,''),current_schema())`
	return catalog.Queries{
		Columns: `SELECT a.attname, format_type(a.atttypid,a.atttypmod) ||
 CASE WHEN co.collname='C' THEN ' COLLATE "C"' ELSE '' END,
 NOT a.attnotnull, coalesce(array_position(k.conkey,a.attnum),0),a.atthasdef OR a.attidentity<>''
 FROM pg_class t JOIN pg_namespace n ON n.oid=t.relnamespace
 JOIN pg_attribute a ON a.attrelid=t.oid AND a.attnum>0 AND NOT a.attisdropped
 LEFT JOIN pg_collation co ON co.oid=a.attcollation
 LEFT JOIN pg_constraint k ON k.conrelid=t.oid AND k.contype='p'
 WHERE ` + relation,
		ForeignKeys: `SELECT a.attname, f.relname, CASE WHEN cardinality(k.conkey)=1 THEN b.attname ELSE '' END, fn.nspname, current_schema()
 FROM pg_class t JOIN pg_namespace n ON n.oid=t.relnamespace
 JOIN pg_constraint k ON k.conrelid=t.oid AND k.contype='f'
 JOIN pg_class f ON f.oid=k.confrelid
 JOIN pg_namespace fn ON fn.oid=f.relnamespace
 JOIN pg_attribute a ON a.attrelid=t.oid AND a.attnum=k.conkey[1]
 JOIN pg_attribute b ON b.attrelid=f.oid AND b.attnum=k.confkey[1]
 WHERE ` + relation,
		Indexes: `SELECT i.relname,CASE WHEN k.indisunique OR k.indpred IS NOT NULL OR NOT k.indisvalid
 OR k.indcollation[u.pos::int-1]<>a.attcollation THEN '' ELSE coalesce(a.attname,'') END
 FROM pg_class t JOIN pg_namespace n ON n.oid=t.relnamespace
 JOIN pg_index k ON k.indrelid=t.oid
 JOIN pg_class i ON i.oid=k.indexrelid
 CROSS JOIN LATERAL unnest(k.indkey) WITH ORDINALITY AS u(attnum,pos)
 LEFT JOIN pg_attribute a ON a.attrelid=t.oid AND a.attnum=u.attnum
 WHERE ` + relation + ` ORDER BY i.relname,u.pos`,
	}.Inspect(ctx, db, s)
}
