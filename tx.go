package closuretable

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// WithTx binds operations to tx. The caller must commit or roll back tx and
// must roll it back if an operation fails. Use a writable read-committed
// transaction. Even reads take the hierarchy lock until the caller finishes.
func (f *Forest[I]) WithTx(tx *sql.Tx) *Forest[I] {
	return &Forest[I]{base: f.bound(tx)}
}

// WithTx binds operations to a caller-owned transaction as for Forest.WithTx.
func (g *DAG[I]) WithTx(tx *sql.Tx) *DAG[I] {
	return &DAG[I]{base: g.bound(tx)}
}

func (b *base[I]) bound(tx *sql.Tx) *base[I] {
	copy := *b
	copy.tx = tx
	if tx == nil {
		copy.db = nil
	}
	return &copy
}

// Transaction locks this hierarchy and commits if fn succeeds. An error or
// panic rolls back all changes. The original panic propagates to the caller.
func (f *Forest[I]) Transaction(ctx context.Context, fn func(*Forest[I]) error) error {
	if fn == nil {
		return fmt.Errorf("%w: nil transaction callback", ErrInvalid)
	}
	return f.transaction(ctx, func(tx *sql.Tx) error {
		child := f.WithTx(tx)
		child.internal = true
		return fn(child)
	})
}

// Transaction runs fn atomically with the same guarantees as Forest.Transaction.
func (g *DAG[I]) Transaction(ctx context.Context, fn func(*DAG[I]) error) error {
	if fn == nil {
		return fmt.Errorf("%w: nil transaction callback", ErrInvalid)
	}
	return g.transaction(ctx, func(tx *sql.Tx) error {
		child := g.WithTx(tx)
		child.internal = true
		return fn(child)
	})
}

func (b *base[I]) transaction(ctx context.Context, fn func(*sql.Tx) error) error {
	if b.tx != nil {
		return ErrNested
	}
	// The callback may only read a managed hierarchy. Its actual mutations
	// are checked individually, even when it uses this transaction.
	return b.runTx(ctx, true, false, fn)
}

func (b *base[I]) run(ctx context.Context, write bool, fn func(*sql.Tx) error) error {
	return b.runTx(ctx, write || (b.tx != nil && !b.internal), write, fn)
}

func (b *base[I]) runTx(ctx context.Context, lock, mutate bool, fn func(*sql.Tx) error) (result error) {
	defer func() {
		if result != nil && ctx != nil && ctx.Err() != nil && !errors.Is(result, ctx.Err()) {
			result = errors.Join(result, ctx.Err())
		}
	}()
	if ctx == nil || b.db == nil {
		return fmt.Errorf("%w: nil context, database or transaction", ErrInvalid)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	tx := b.tx
	if tx == nil {
		opts := sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}
		if lock {
			opts = sql.TxOptions{Isolation: sql.LevelReadCommitted}
		}
		var err error
		tx, err = b.db.BeginTx(ctx, &opts)
		if err != nil {
			return b.d.Classify(err)
		}
		defer tx.Rollback() // Also releases the lock on panic.
	}

	meta := b.table("metadata")
	if lock {
		if checker, ok := b.d.(interface {
			LockSnapshot(context.Context, *sql.Tx, string) error
		}); ok && b.tx != nil && !b.internal {
			if err := checker.LockSnapshot(ctx, tx, meta); err != nil {
				return b.d.Classify(err)
			}
		}
		if _, err := tx.ExecContext(ctx, b.d.LockSQL(meta)); err != nil {
			return b.d.Classify(err)
		}
	}
	var mode, owner, layout string
	err := tx.QueryRowContext(ctx, "SELECT mode, ownership,layout FROM "+meta+" WHERE id=1").Scan(&mode, &owner, &layout)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: missing hierarchy metadata: %w", ErrIntegrity, err)
	}
	if err != nil {
		return b.d.Classify(err)
	}
	if layout != b.cfg.layout {
		return ErrOwnership
	}
	if mode != b.mode() {
		return fmt.Errorf("%w: expected %s hierarchy, found %s", ErrIntegrity, b.mode(), mode)
	}
	if owner != b.ownership() && !(owner == "managed" && b.ownership() == "registry" && !mutate) {
		return fmt.Errorf("%w: hierarchy ownership is %s", ErrOwnership, owner)
	}
	if mutate && owner == "managed" && !b.trusted {
		return ErrOwnership
	}
	if err := fn(tx); err != nil {
		return b.d.Classify(err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if b.tx != nil {
		return nil
	}
	if err := tx.Commit(); err != nil {
		return b.d.Classify(err)
	}
	return nil
}
