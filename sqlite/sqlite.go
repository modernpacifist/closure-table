// Package sqlite provides a SQLite dialect. Enable foreign keys on every
// connection, for example via _foreign_keys=on in go-sqlite3.
package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	ct "github.com/modernpacifist/closure-table"
	"github.com/modernpacifist/closure-table/internal/catalog"
)

type Dialect struct{}

func (Dialect) Quote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
func (Dialect) Bind(int) string       { return "?" }
func (Dialect) Type(k ct.Kind) (string, error) {
	switch k {
	case ct.Integer:
		return "INTEGER", nil
	case ct.Text:
		return "TEXT", nil
	case ct.Binary, ct.Payload:
		return "BLOB", nil
	default:
		return "", fmt.Errorf("%w: SQLite type %q", ct.ErrInvalid, k)
	}
}
func (Dialect) Limit() int                  { return 999 }
func (Dialect) LockSQL(table string) string { return "UPDATE " + table + " SET id=id WHERE id=1" }
func (Dialect) Classify(err error) error    { return catalog.Classify(err) }
func (Dialect) LocalDDL()                   {}
func (d Dialect) Inspect(ctx context.Context, db *sql.DB, s ct.Schema) error {
	err := catalog.Queries{
		Columns: `SELECT c.name,CASE WHEN EXISTS(
 SELECT 1 FROM pragma_index_list(?1,coalesce(nullif(?2,''),'main')) i
 JOIN pragma_index_xinfo(i.name,coalesce(nullif(?2,''),'main')) x
 WHERE i.origin='pk' AND x.name=c.name AND upper(x.coll)<>'BINARY'
 ) THEN 'non-binary primary key' ELSE type END,NOT "notnull" AND NOT (pk=1 AND upper(type)='INTEGER' AND
 NOT EXISTS(SELECT 1 FROM pragma_index_list(?1,coalesce(nullif(?2,''),'main')) WHERE origin='pk')),pk,
 coalesce(upper(trim(dflt_value,' ()'))<>'NULL',0)
 FROM pragma_table_info(?1,coalesce(nullif(?2,''),'main')) c`,
		ForeignKeys: `SELECT "from","table",coalesce("to",''),coalesce(nullif(?2,''),'main'),'main' FROM pragma_foreign_key_list(?1,coalesce(nullif(?2,''),'main'))`,
		Indexes: `SELECT i.name,CASE WHEN i."unique" OR i.partial OR upper(c.coll)<>'BINARY' THEN '' ELSE coalesce(c.name,'') END
 FROM pragma_index_list(?1,coalesce(nullif(?2,''),'main')) i
 JOIN pragma_index_xinfo(i.name,coalesce(nullif(?2,''),'main')) c WHERE c."key" ORDER BY i.name,c.seqno`,
	}.Inspect(ctx, db, s)
	if err != nil {
		return err
	}
	for _, table := range s.Tables {
		schema, t := localName(table.Name)
		name := d.Quote(schema) + "." + d.Quote(t)
		for _, col := range table.Columns {
			if target, _ := localName(col.RefTable); col.RefTable != "" && target != schema {
				return fmt.Errorf("%w: SQLite foreign key crosses databases %s -> %s", ct.ErrIntegrity, table.Name, col.RefTable)
			}
			if !table.Exists || col.SQLType != "TEXT" {
				continue
			}
			// Inherit the column collation without reading data, including unindexed parent IDs.
			stmt := "SELECT v='A' OR v='a ' FROM (SELECT " + d.Quote(col.Name) + " AS v FROM " + name + " WHERE 0 UNION ALL SELECT 'a')"
			var folds bool
			if err := db.QueryRowContext(ctx, stmt).Scan(&folds); err != nil {
				return err
			}
			if folds {
				return fmt.Errorf("%w: incompatible collation %s.%s", ct.ErrIntegrity, table.Name, col.Name)
			}
		}
	}
	return nil
}

func localName(name string) (string, string) {
	if schema, table, ok := strings.Cut(name, "."); ok {
		return schema, table
	}
	return "main", name
}
