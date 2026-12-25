// Package catalog compares vendor catalogs with the expected graph schema.
package catalog

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	ct "github.com/modernpacifist/closure-table"
)

type Queries struct {
	Columns, ForeignKeys, Indexes string
}

func (q Queries) Inspect(ctx context.Context, db *sql.DB, s ct.Schema) error {
	for i := range s.Tables {
		table := &s.Tables[i]
		schema, name := split(table.Name)
		query := func(stmt string, visit func(*sql.Rows) error) error {
			rows, err := db.QueryContext(ctx, stmt, name, schema)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				if err := visit(rows); err != nil {
					return err
				}
			}
			return rows.Err()
		}
		columns := map[string]ct.Column{}
		primary := make([]string, len(table.PrimaryKey))
		err := query(q.Columns, func(r *sql.Rows) error {
			var col ct.Column
			var pos int
			var hasDefault bool
			if err := r.Scan(&col.Name, &col.SQLType, &col.Nullable, &pos, &hasDefault); err != nil {
				return err
			}
			if _, duplicate := columns[col.Name]; duplicate {
				return fmt.Errorf("%w: %s repeated column %s", ct.ErrIntegrity, table.Name, col.Name)
			}
			if !table.External && !col.Nullable && !hasDefault && !slices.ContainsFunc(table.Columns, func(want ct.Column) bool { return want.Name == col.Name }) {
				return fmt.Errorf("%w: additional required column %s.%s", ct.ErrIntegrity, table.Name, col.Name)
			}
			columns[col.Name] = col
			if pos < 0 || pos > len(primary) || pos > 0 && primary[pos-1] != "" {
				return fmt.Errorf("%w: %s primary key", ct.ErrIntegrity, table.Name)
			}
			if pos > 0 {
				primary[pos-1] = col.Name
			}
			return nil
		})
		if err != nil {
			return err
		}
		if len(columns) == 0 {
			continue
		}
		table.Exists = true
		if !slices.Equal(primary, table.PrimaryKey) {
			return fmt.Errorf("%w: %s primary key", ct.ErrIntegrity, table.Name)
		}
		var defaultSchema string
		err = query(q.ForeignKeys, func(r *sql.Rows) error {
			var name, target, key, targetSchema string
			if err := r.Scan(&name, &target, &key, &targetSchema, &defaultSchema); err != nil {
				return err
			}
			col, ok := columns[name]
			if !ok || col.RefTable != "" {
				return fmt.Errorf("%w: incompatible foreign key %s.%s", ct.ErrIntegrity, table.Name, name)
			}
			col.RefTable, col.RefColumn = targetSchema+"."+target, key
			columns[name] = col
			return nil
		})
		if err != nil {
			return err
		}
		for _, want := range table.Columns {
			got, ok := columns[want.Name]
			if want.RefTable != "" && !strings.Contains(want.RefTable, ".") {
				want.RefTable = defaultSchema + "." + want.RefTable
			}
			if !ok || !strings.EqualFold(got.SQLType, want.SQLType) || got.Nullable != want.Nullable || got.RefTable != want.RefTable || got.RefColumn != want.RefColumn {
				return fmt.Errorf("%w: incompatible column %s.%s", ct.ErrIntegrity, table.Name, want.Name)
			}
		}
		indexes := map[string][]string{}
		err = query(q.Indexes, func(r *sql.Rows) error {
			var name, col string
			if err := r.Scan(&name, &col); err != nil {
				return err
			}
			indexes[name] = append(indexes[name], col)
			return nil
		})
		if err != nil {
			return err
		}
		for j := range table.Indexes {
			idx := &table.Indexes[j]
			// The ancestor index identifies which metadata row serializes this closure.
			if strings.HasPrefix(idx.Name, "ct_ancestor_") {
				for name := range indexes {
					if len(name) == len(idx.Name) && strings.HasPrefix(name, "ct_ancestor_") && name != idx.Name {
						return ct.ErrOwnership
					}
				}
			}
			if cols, ok := indexes[idx.Name]; ok {
				if !slices.Equal(cols, idx.Columns) {
					return fmt.Errorf("%w: incompatible index %s", ct.ErrIntegrity, idx.Name)
				}
				idx.Exists = true
			}
		}
	}
	return nil
}

func split(name string) (string, string) {
	if schema, table, ok := strings.Cut(name, "."); ok {
		return schema, table
	}
	return "", name
}

// Classify retains driver errors and does not require a specific driver.
func Classify(err error) error {
	if err == nil {
		return nil
	}
	msg := strings.ToLower(err.Error())
	var kind error
	switch {
	case strings.Contains(msg, "duplicate key"), strings.Contains(msg, "duplicate entry"), strings.Contains(msg, "unique constraint failed"):
		kind = ct.ErrDuplicate
	case strings.Contains(msg, "foreign key constraint"), strings.Contains(msg, "not null constraint failed"):
		kind = ct.ErrIntegrity
	case strings.Contains(msg, "deadlock"), strings.Contains(msg, "could not serialize"), strings.Contains(msg, "lock wait timeout"), strings.Contains(msg, "database is locked"), strings.Contains(msg, "database table is locked"):
		kind = ct.ErrConflict
	default:
		return err
	}
	return fmt.Errorf("%w: %w", kind, err)
}
