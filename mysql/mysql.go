// Package mysql provides a MySQL dialect. Text and binary IDs use VARBINARY
// for bytewise comparisons including significant trailing spaces.
package mysql

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	ct "github.com/modernpacifist/closure-table"
	"github.com/modernpacifist/closure-table/internal/catalog"
)

type Dialect struct{}

func (Dialect) Quote(s string) string {
	return "\x60" + strings.ReplaceAll(s, "\x60", "\x60\x60") + "\x60"
}
func (Dialect) Bind(int) string { return "?" }
func (Dialect) Type(k ct.Kind) (string, error) {
	switch k {
	case ct.Integer:
		return "BIGINT", nil
	case ct.Text, ct.Binary:
		return "VARBINARY(1024)", nil
	case ct.Payload:
		return "LONGBLOB", nil
	default:
		return "", fmt.Errorf("%w: MySQL type %q", ct.ErrInvalid, k)
	}
}
func (Dialect) Limit() int { return 65535 }
func (Dialect) LockSQL(table string) string {
	return "UPDATE " + table + " SET revision=revision+1 WHERE id=1"
}
func (Dialect) Classify(err error) error { return catalog.Classify(err) }
func (Dialect) Inspect(ctx context.Context, db *sql.DB, s ct.Schema) error {
	const relation = `c.table_name=? AND c.table_schema=coalesce(nullif(?,''),database())`
	return catalog.Queries{
		Columns: `SELECT c.column_name,replace(column_type,'bigint(20)','bigint'),is_nullable='YES',coalesce(k.ordinal_position,0),
 column_default IS NOT NULL OR extra LIKE '%auto_increment%' OR generation_expression<>''
 FROM information_schema.columns c
 LEFT JOIN information_schema.key_column_usage k
 ON k.table_schema=c.table_schema AND k.table_name=c.table_name AND k.column_name=c.column_name AND k.constraint_name='PRIMARY'
 WHERE ` + relation,
		ForeignKeys: `SELECT column_name,referenced_table_name,referenced_column_name,referenced_table_schema,database()
 FROM information_schema.key_column_usage c WHERE referenced_table_name IS NOT NULL AND ` + relation,
		Indexes: `SELECT index_name,CASE WHEN non_unique=0 OR sub_part IS NOT NULL THEN '' ELSE coalesce(column_name,'') END
 FROM information_schema.statistics c
 WHERE ` + relation + ` ORDER BY index_name,seq_in_index`,
	}.Inspect(ctx, db, s)
}
