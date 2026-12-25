package mysql

import (
	"context"
	"database/sql"
	ct "github.com/modernpacifist/closure-table"
)

// LockSnapshot detects an older consistent read in a caller's InnoDB transaction.
// A locking read alone would see the newest revision but leave the stale view intact.
func (Dialect) LockSnapshot(ctx context.Context, tx *sql.Tx, table string) error {
	q := "SELECT revision FROM " + table + " WHERE id=1"
	var current, visible int64
	if err := tx.QueryRowContext(ctx, q+" FOR UPDATE").Scan(&current); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, q).Scan(&visible); err != nil {
		return err
	}
	if current != visible {
		return ct.ErrConflict
	}
	return nil
}
