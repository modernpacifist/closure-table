package closuretable

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

type config struct {
	tables, columns  map[string]string
	kind             Kind
	layout           string
	codec, callbacks any
	binding, managed bool
}

// Option configures a graph without accessing the database.
type Option func(*config) error

// WithTable replaces one of nodes, edges, closures, metadata or payloads.
// The physical name may include a schema qualifier.
func WithTable(logical, physical string) Option {
	return func(c *config) error {
		if _, ok := c.tables[logical]; !ok {
			return fmt.Errorf("%w: table %q", ErrInvalid, logical)
		}
		c.tables[logical] = physical
		return nil
	}
}

// WithPrefix prepends a prefix to all table names, e.g. "app.tree_".
func WithPrefix(prefix string) Option {
	return func(c *config) error {
		for k, v := range c.tables {
			c.tables[k] = prefix + v
		}
		return nil
	}
}

// WithColumn renames a logical graph column in every table that uses it.
// Metadata columns have fixed names.
func WithColumn(logical, physical string) Option {
	return func(c *config) error {
		if _, ok := c.columns[logical]; !ok {
			return fmt.Errorf("%w: column %q", ErrInvalid, logical)
		}
		c.columns[logical] = physical
		return nil
	}
}

// WithIDType overrides the inferred SQL kind. Raw SQL is never accepted.
func WithIDType(kind Kind) Option {
	return func(c *config) error {
		if kind == "" || kind == Payload {
			return ErrInvalid
		}
		c.kind = kind
		return nil
	}
}

// WithManaged selects typed storage. Use NewStore to mutate this graph.
func WithManaged() Option {
	return func(c *config) error { c.managed = true; return nil }
}

// NewForest configures a forest with at most one parent per node.
func NewForest[I any](db *sql.DB, d Dialect, opts ...Option) (*Forest[I], error) {
	b, err := newBase[I](db, d, false, opts)
	if err != nil {
		return nil, err
	}
	return &Forest[I]{base: b}, nil
}

// NewDAG configures a directed acyclic graph with multiple parents.
func NewDAG[I any](db *sql.DB, d Dialect, opts ...Option) (*DAG[I], error) {
	b, err := newBase[I](db, d, true, opts)
	if err != nil {
		return nil, err
	}
	return &DAG[I]{base: b}, nil
}

var identifier = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,62}$`)

func newBase[I any](db *sql.DB, d Dialect, dag bool, opts []Option) (*base[I], error) {
	if db == nil || d == nil || (reflect.ValueOf(d).Kind() == reflect.Ptr && reflect.ValueOf(d).IsNil()) || d.Limit() < 1 {
		return nil, ErrInvalid
	}
	c := config{tables: map[string]string{}, columns: map[string]string{}}
	for _, name := range []string{"nodes", "edges", "closures", "metadata", "payloads"} {
		c.tables[name] = name
	}
	for _, name := range []string{"id", "parent_id", "child_id", "ancestor_id", "descendant_id", "depth", "path_count", "data"} {
		c.columns[name] = name
	}
	for _, opt := range opts {
		if opt == nil {
			return nil, ErrInvalid
		}
		if err := opt(&c); err != nil {
			return nil, err
		}
	}
	if c.binding && c.managed {
		return nil, ErrOwnership
	}
	for _, names := range []map[string]string{c.tables, c.columns} {
		used := map[string]bool{}
		for _, name := range names {
			lower := strings.ToLower(name)
			if used[lower] {
				return nil, fmt.Errorf("%w: repeated name %q", ErrInvalid, name)
			}
			used[lower] = true
			for _, part := range strings.Split(name, ".") {
				if !identifier.MatchString(part) {
					return nil, fmt.Errorf("%w: identifier %q", ErrInvalid, name)
				}
			}
		}
	}
	for _, name := range c.tables {
		if strings.Count(name, ".") > 1 {
			return nil, ErrInvalid
		}
	}
	for _, name := range c.columns {
		if strings.Contains(name, ".") {
			return nil, ErrInvalid
		}
	}
	kind, err := idKind[I](c)
	if err != nil {
		return nil, err
	}
	if _, err = d.Type(kind); err != nil {
		return nil, err
	}
	c.kind = kind
	// Bind the hierarchy lock to a stable, ordered description of its physical tables.
	h := sha256.New()
	for _, names := range []map[string]string{c.tables, c.columns} {
		for _, key := range slices.Sorted(maps.Keys(names)) {
			fmt.Fprintf(h, "%s=%s;", key, names[key])
		}
	}
	fmt.Fprint(h, kind)
	c.layout = fmt.Sprintf("%x", h.Sum(nil)[:16])
	return &base[I]{db: db, d: d, cfg: c, dag: dag}, nil
}

func quoted(d Dialect, name string) string {
	schema, table, ok := strings.Cut(name, ".")
	if ok {
		return d.Quote(schema) + "." + d.Quote(table)
	}
	return d.Quote(name)
}

func (b *base[I]) table(logical string) string { return quoted(b.d, b.cfg.tables[logical]) }
func (b *base[I]) col(logical string) string   { return b.d.Quote(b.cfg.columns[logical]) }
func (b *base[I]) mode() string {
	if b.dag {
		return "dag"
	}
	return "forest"
}
func (b *base[I]) ownership() string {
	if b.cfg.binding {
		return "binding"
	}
	if b.cfg.managed {
		return "managed"
	}
	return "registry"
}

func (b *base[I]) schema() (Schema, error) {
	c, t := b.cfg.columns, b.cfg.tables
	id, err := b.d.Type(b.cfg.kind)
	if err != nil {
		return Schema{}, err
	}
	integer, err := b.d.Type(Integer)
	if err != nil {
		return Schema{}, err
	}
	label, err := b.d.Type(Text)
	if err != nil {
		return Schema{}, err
	}
	meta := Table{Name: t["metadata"], Columns: []Column{{Name: "id", SQLType: integer}, {Name: "mode", SQLType: label}, {Name: "ownership", SQLType: label}, {Name: "revision", SQLType: integer}, {Name: "layout", SQLType: label}}, PrimaryKey: []string{"id"}}
	ref := func(name string) Column {
		return Column{Name: c[name], SQLType: id, RefTable: t["nodes"], RefColumn: c["id"]}
	}
	nodes := Table{Name: t["nodes"], External: b.cfg.binding, Columns: []Column{{Name: c["id"], SQLType: id}}, PrimaryKey: []string{c["id"]}}
	edges := Table{Name: t["edges"], Columns: []Column{ref("parent_id"), ref("child_id")}, PrimaryKey: []string{c["parent_id"], c["child_id"]}}
	paths := Table{Name: t["closures"], Columns: []Column{ref("ancestor_id"), ref("descendant_id"), {Name: c["depth"], SQLType: integer}}, PrimaryKey: []string{c["ancestor_id"], c["descendant_id"]}}
	paths.Indexes = append(paths.Indexes, Index{Name: "ct_ancestor_" + b.cfg.layout, Columns: []string{c["ancestor_id"], c["depth"], c["descendant_id"]}})
	paths.addIndex("_descendant", c["descendant_id"], c["depth"], c["ancestor_id"])
	if b.dag {
		edges.addIndex("_child", c["child_id"], c["parent_id"])
		paths.Columns = append(paths.Columns, Column{Name: c["path_count"], SQLType: integer})
		paths.PrimaryKey = append(paths.PrimaryKey, c["depth"])
	} else {
		parent := ref("parent_id")
		parent.Nullable = true
		nodes.Columns = append(nodes.Columns, parent)
		nodes.addIndex("_parent", c["parent_id"])
	}
	s := Schema{Tables: []Table{meta, nodes}}
	if b.dag {
		s.Tables = append(s.Tables, edges)
	}
	s.Tables = append(s.Tables, paths)
	if b.cfg.managed {
		data, err := b.d.Type(Payload)
		if err != nil {
			return Schema{}, err
		}
		s.Tables = append(s.Tables, Table{Name: t["payloads"], Columns: []Column{ref("id"), {Name: c["data"], SQLType: data}}, PrimaryKey: []string{c["id"]}})
	}
	return s, nil
}

// Keep generated identifiers within PostgreSQL and MySQL limits.
func (t *Table) objectName(suffix string) string {
	name := t.Name[strings.LastIndex(t.Name, ".")+1:] + suffix
	if len(name) > 63 {
		digest := sha256.Sum256([]byte(name))
		name = fmt.Sprintf("%s_%x", name[:46], digest[:8])
	}
	return name
}

func (t *Table) addIndex(suffix string, cols ...string) {
	t.Indexes = append(t.Indexes, Index{Name: t.objectName(suffix), Columns: cols})
}

// CreateSchema inspects existing objects before creating missing ones.
// Run it outside transactions, with migrations serialized by the caller.
func (b *base[I]) CreateSchema(ctx context.Context) error {
	if ctx == nil || b.db == nil {
		return ErrInvalid
	}
	if b.tx != nil {
		return ErrNested
	}
	s, err := b.schema()
	if err != nil {
		return err
	}
	d := b.d
	if err = d.Inspect(ctx, b.db, s); err != nil {
		return d.Classify(err)
	}
	meta := b.table("metadata")
	seed := true
	if s.Tables[0].Exists {
		var mode, ownership, layout string
		err = b.db.QueryRowContext(ctx, "SELECT mode,ownership,layout FROM "+meta+" WHERE id=1").Scan(&mode, &ownership, &layout)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return d.Classify(err)
		case ownership != b.ownership() || layout != b.cfg.layout:
			return ErrOwnership
		case mode != b.mode():
			return fmt.Errorf("%w: existing mode %s", ErrIntegrity, mode)
		default:
			seed = false
		}
	}
	names := func(cols []string) string {
		parts := make([]string, len(cols))
		for i, name := range cols {
			parts[i] = d.Quote(name)
		}
		return "(" + strings.Join(parts, ",") + ")"
	}
	// SQLite qualifies index names instead of table names and requires local FK targets.
	_, local := d.(interface{ LocalDDL() })
	for _, table := range s.Tables {
		tableName := quoted(d, table.Name)
		if !table.Exists {
			var definitions []string
			for _, col := range table.Columns {
				def := d.Quote(col.Name) + " " + col.SQLType
				if !col.Nullable {
					def += " NOT NULL"
				}
				definitions = append(definitions, def)
			}
			definitions = append(definitions, "PRIMARY KEY "+names(table.PrimaryKey))
			for i, col := range table.Columns {
				if col.RefTable == "" {
					continue
				}
				target := col.RefTable
				if local {
					target = target[strings.LastIndex(target, ".")+1:]
				}
				constraint := d.Quote(table.objectName(fmt.Sprintf("_fk%d", i+1)))
				definitions = append(definitions, "CONSTRAINT "+constraint+" FOREIGN KEY ("+d.Quote(col.Name)+") REFERENCES "+quoted(d, target)+" ("+d.Quote(col.RefColumn)+")")
			}
			if _, err = b.db.ExecContext(ctx, "CREATE TABLE "+tableName+" ("+strings.Join(definitions, ",")+")"); err != nil {
				return d.Classify(err)
			}
		}
		for _, idx := range table.Indexes {
			if idx.Exists {
				continue
			}
			indexName := d.Quote(idx.Name)
			if schema, name, qualified := strings.Cut(table.Name, "."); local && qualified {
				indexName = d.Quote(schema) + "." + indexName
				tableName = d.Quote(name)
			}
			if _, err = b.db.ExecContext(ctx, "CREATE INDEX "+indexName+" ON "+tableName+names(idx.Columns)); err != nil {
				return d.Classify(err)
			}
		}
	}
	if seed {
		_, err = b.db.ExecContext(ctx, "INSERT INTO "+meta+" (id,mode,ownership,revision,layout) VALUES (1,"+d.Bind(1)+","+d.Bind(2)+",0,"+d.Bind(3)+")", b.mode(), b.ownership(), b.cfg.layout)
		if err != nil {
			return d.Classify(err)
		}
	}
	return nil
}
