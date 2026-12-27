package closuretable

import (
	"context"
	"database/sql"
	"fmt"
	"math"
)

type pathKey struct {
	a, b  string
	depth int
}

// closure derives all paths from direct links, independently of the stored closure.
func (m *model[I]) closure() (map[pathKey]int64, error) {
	order, err := m.topo()
	if err != nil {
		return nil, err
	}
	paths := make(map[pathKey]int64, len(order))
	endingAt := make(map[string][]pathKey)
	for _, id := range order {
		self := pathKey{id, id, 0}
		paths[self] = 1
		endingAt[id] = append(endingAt[id], self)
		// All parents have contributed before we extend these paths by one edge.
		for child := range m.out[id] {
			for _, p := range endingAt[id] {
				next := pathKey{p.a, child, p.depth + 1}
				current, add := paths[next], paths[p]
				if current == 0 {
					endingAt[child] = append(endingAt[child], next)
				}
				if current > math.MaxInt64-add {
					return nil, ErrOverflow
				}
				paths[next] = current + add
			}
		}
		delete(endingAt, id)
	}
	return paths, nil
}

// Report compares stored and expected rows keyed by ancestor, descendant and depth.
// An incorrect depth counts as one missing and one extra row. Mismatched counts
// rows with the correct key but a different path count.
type Report struct {
	Valid                      bool
	Missing, Extra, Mismatched int
}

// Validate checks direct links and compares the stored closure to a fresh calculation.
// Invalid direct links prevent the calculation and return an error.
func (b *base[I]) Validate(ctx context.Context) (Report, error) {
	var report Report
	err := b.run(ctx, false, func(tx *sql.Tx) error {
		got, want, err := b.checkPaths(ctx, tx)
		if err != nil {
			return err
		}
		for k, count := range want {
			if actual, ok := got[k]; !ok {
				report.Missing++
			} else if count != actual {
				report.Mismatched++
			}
		}
		report.Extra = len(got) - len(want) + report.Missing
		report.Valid = report.Missing == 0 && report.Extra == 0 && report.Mismatched == 0
		return nil
	})
	return report, err
}

func (b *base[I]) checkPaths(ctx context.Context, tx *sql.Tx) (got, want map[pathKey]int64, err error) {
	m, err := b.load(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	want, err = m.closure()
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrIntegrity, err)
	}
	got, err = b.paths(ctx, tx)
	return got, want, err
}

// Rebuild recomputes the entire closure, without reading damaged derived rows.
func (b *base[I]) Rebuild(ctx context.Context) error {
	return b.run(ctx, true, func(tx *sql.Tx) error {
		m, err := b.load(ctx, tx)
		if err != nil {
			return err
		}
		want, err := m.closure()
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM "+b.table("closures")); err != nil {
			return err
		}
		return b.pathChanges(ctx, tx, m, nil, want, false)
	})
}

// Repair restores derived rows while preserving direct links and node data.
func (b *base[I]) Repair(ctx context.Context) error { return b.Rebuild(ctx) }
