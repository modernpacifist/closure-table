package closuretable

import (
	"context"
	"database/sql"
	"errors"
	"sort"
)

// Forest is a collection of rooted trees with at most one parent per node.
type Forest[I any] struct{ *base[I] }

// DAG stores a directed acyclic graph with path counts per depth.
type DAG[I any] struct{ *base[I] }
type base[I any] struct {
	db                     *sql.DB
	tx                     *sql.Tx
	d                      Dialect
	cfg                    config
	dag, trusted, internal bool
}

// Edge denotes a direct link from Parent to Child.
type Edge[I any] struct{ Parent, Child I }

// Node describes a batch insertion. A nil parent creates a root.
type Node[I any] struct {
	ID     I
	Parent *I
}

var (
	ErrInvalid      = errors.New("invalid input")
	ErrNotFound     = errors.New("node not found")
	ErrDuplicate    = errors.New("duplicate node or edge")
	ErrCycle        = errors.New("cycle")
	ErrRestricted   = errors.New("deletion restricted")
	ErrNoPath       = errors.New("no path")
	ErrConflict     = errors.New("transaction conflict")
	ErrOverflow     = errors.New("path count overflow")
	ErrIntegrity    = errors.New("inconsistent hierarchy")
	ErrNested       = errors.New("nested transaction")
	ErrOwnership    = errors.New("incompatible ownership")
	ErrEdgeNotFound = errors.New("edge not found")
)

type model[I any] struct {
	ids      map[string]I
	out, in  map[string]map[string]bool
	payload  map[string][]byte
	dag      bool
	replace  bool
	key      func(I) string
	less     func(I, I) bool
	validate func(I) error
}

func (b *base[I]) empty() *model[I] {
	return &model[I]{
		ids:     make(map[string]I),
		out:     make(map[string]map[string]bool),
		in:      make(map[string]map[string]bool),
		payload: make(map[string][]byte),
		dag:     b.dag, key: b.key, less: b.less,
		validate: func(id I) error { _, err := b.encode(id); return err },
	}
}

func (m *model[I]) require(id I) (string, error) {
	if e := m.validate(id); e != nil {
		return "", e
	}
	k := m.key(id)
	if _, ok := m.ids[k]; !ok {
		return "", ErrNotFound
	}
	return k, nil
}

func (m *model[I]) add(id I) error {
	if e := m.validate(id); e != nil {
		return e
	}
	k := m.key(id)
	if _, ok := m.ids[k]; ok {
		return ErrDuplicate
	}
	m.ids[k] = id
	m.out[k] = map[string]bool{}
	m.in[k] = map[string]bool{}
	return nil
}

func (m *model[I]) link(p, c string) error {
	if m.out[p] == nil || m.in[c] == nil {
		return ErrNotFound
	}
	if m.out[p][c] {
		return ErrDuplicate
	}
	if !m.dag && len(m.in[c]) != 0 {
		return ErrConflict
	}
	if m.reachable(c, p) {
		return ErrCycle
	}
	m.out[p][c] = true
	m.in[c][p] = true
	return nil
}

func (m *model[I]) unlink(p, c string) { delete(m.out[p], c); delete(m.in[c], p) }

func (m *model[I]) drop(k string) {
	for p := range m.in[k] {
		m.unlink(p, k)
	}
	for c := range m.out[k] {
		m.unlink(k, c)
	}
	delete(m.out, k)
	delete(m.in, k)
	delete(m.ids, k)
	delete(m.payload, k)
}

func (m *model[I]) reachable(a, b string) bool {
	q := []string{a}
	seen := map[string]bool{a: true}
	for len(q) > 0 {
		k := q[0]
		q = q[1:]
		if k == b {
			return true
		}
		for c := range m.out[k] {
			if !seen[c] {
				q = append(q, c)
				seen[c] = true
			}
		}
	}
	return false
}

func (m *model[I]) sorted(set map[string]bool) []string {
	r := make([]string, 0, len(set))
	for k, v := range set {
		if v {
			r = append(r, k)
		}
	}
	sort.Slice(r, func(i, j int) bool { return m.less(m.ids[r[i]], m.ids[r[j]]) })
	return r
}

func (m *model[I]) keys() []string {
	s := map[string]bool{}
	for k := range m.ids {
		s[k] = true
	}
	return m.sorted(s)
}

func (m *model[I]) topo() ([]string, error) {
	n := map[string]int{}
	var q []string
	for _, k := range m.keys() {
		n[k] = len(m.in[k])
		if n[k] == 0 {
			q = append(q, k)
		}
	}
	for i := 0; i < len(q); i++ {
		for _, c := range m.sorted(m.out[q[i]]) {
			n[c]--
			if n[c] == 0 {
				q = append(q, c)
			}
		}
	}
	if len(q) != len(m.ids) {
		return nil, ErrCycle
	}
	return q, nil
}

func (b *base[I]) read(ctx context.Context, fn func(*model[I]) error) error {
	return b.run(ctx, false, func(tx *sql.Tx) error {
		m, e := b.load(ctx, tx)
		if e != nil {
			return e
		}
		return fn(m)
	})
}
