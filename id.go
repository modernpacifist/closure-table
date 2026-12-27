package closuretable

import (
	"database/sql"
	"database/sql/driver"
	"encoding/binary"
	"fmt"
	"reflect"
)

// IDCodec maps an application ID to a non-NULL int64, string or []byte.
// Key must implement the same equality as the encoded SQL value, including
// the database collation. Each method must be deterministic.
type IDCodec[I any] interface {
	Encode(I) (driver.Value, error)
	Decode(any) (I, error)
	Key(I) string
}

func WithCodec[I any](c IDCodec[I]) Option {
	return func(cfg *config) error {
		if isNilID(reflect.ValueOf(c)) {
			return fmt.Errorf("%w: nil ID codec", ErrInvalid)
		}
		cfg.codec = c
		return nil
	}
}

func isNilID(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Invalid:
		return true
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface, reflect.Func, reflect.Chan:
		return v.IsNil()
	}
	return false
}

func idKind[I any](cfg config) (Kind, error) {
	var zero I
	if cfg.codec != nil {
		if _, ok := cfg.codec.(IDCodec[I]); !ok {
			return "", fmt.Errorf("%w: ID codec has wrong type", ErrInvalid)
		}
	}
	if cfg.kind != "" {
		switch cfg.kind {
		case Integer, Text, Binary:
			return cfg.kind, nil
		}
		return "", fmt.Errorf("%w: unsupported ID kind %q", ErrInvalid, cfg.kind)
	}
	t := reflect.TypeOf((*I)(nil)).Elem()
	if t.Kind() == reflect.Pointer {
		zero = reflect.New(t.Elem()).Interface().(I)
	}
	if t.Kind() == reflect.Slice {
		zero = reflect.MakeSlice(t, 0, 0).Interface().(I)
	}
	b := base[I]{cfg: cfg}
	v, err := b.encode(zero)
	if err != nil {
		return "", fmt.Errorf("cannot infer SQL type for %s (use WithIDType): %w", t, err)
	}
	return valueKind(v), nil
}

func valueKind(v driver.Value) Kind {
	switch v := v.(type) {
	case int64:
		return Integer
	case string:
		return Text
	case []byte:
		if v != nil {
			return Binary
		}
	}
	return ""
}

func (b *base[I]) encode(id I) (driver.Value, error) {
	r := reflect.ValueOf(&id).Elem()
	if isNilID(r) {
		return nil, fmt.Errorf("%w: NULL ID", ErrInvalid)
	}
	var value driver.Value
	var err error
	if b.cfg.codec != nil {
		value, err = b.cfg.codec.(IDCodec[I]).Encode(id)
	} else if v, ok := any(&id).(driver.Valuer); ok {
		value, err = v.Value()
	} else if v, ok := any(id).(driver.Valuer); ok {
		value, err = v.Value()
	} else {
		for r.Kind() == reflect.Pointer && !r.IsNil() {
			r = r.Elem()
		}
		switch {
		case r.Kind() == reflect.Array && r.Type().Elem().Kind() == reflect.Uint8:
			value = r.Bytes()
		case (r.Kind() == reflect.Uint || r.Kind() == reflect.Uint64) && r.Uint() > 1<<63-1:
			return nil, fmt.Errorf("%w: ID %d exceeds SQL BIGINT", ErrInvalid, r.Uint())
		default:
			value, err = driver.DefaultParameterConverter.ConvertValue(id)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%w: encoding ID: %w", ErrInvalid, err)
	}
	kind := valueKind(value)
	if kind == "" || (b.cfg.kind != "" && b.cfg.kind != kind) {
		return nil, fmt.Errorf("%w: ID %T encoded as unsupported SQL value %T for kind %q", ErrInvalid, id, value, b.cfg.kind)
	}
	return value, nil
}

func (b *base[I]) decode(src any) (I, error) {
	var id I
	if isNilID(reflect.ValueOf(src)) {
		return id, fmt.Errorf("%w: NULL ID in database", ErrInvalid)
	}
	if b.cfg.codec != nil {
		id, err := b.cfg.codec.(IDCodec[I]).Decode(src)
		if err != nil {
			return id, fmt.Errorf("%w: decoding ID: %w", ErrInvalid, err)
		}
		return id, nil
	}
	r := reflect.ValueOf(&id).Elem()
	for r.Kind() == reflect.Pointer {
		r.Set(reflect.New(r.Type().Elem()))
		r = r.Elem()
	}
	if s, ok := r.Addr().Interface().(sql.Scanner); ok {
		if err := s.Scan(src); err != nil {
			return id, fmt.Errorf("%w: scanning ID: %w", ErrInvalid, err)
		}
		return id, nil
	}
	if r.Kind() == reflect.Array && r.Type().Elem().Kind() == reflect.Uint8 {
		var data []byte
		switch v := src.(type) {
		case []byte:
			data = v
		case string:
			data = []byte(v)
		}
		if data == nil || len(data) != r.Len() {
			return id, fmt.Errorf("%w: incompatible binary ID", ErrInvalid)
		}
		copy(r.Bytes(), data)
		return id, nil
	}
	var scanned sql.Null[I]
	if err := scanned.Scan(src); err != nil {
		return id, fmt.Errorf("%w: decoding ID into %T: %w", ErrInvalid, id, err)
	}
	return scanned.V, nil
}

// Flipping the sign bit makes byte ordering agree with signed SQL ordering.
func orderedIDKey(value driver.Value) string {
	switch v := value.(type) {
	case int64:
		return string(binary.BigEndian.AppendUint64(nil, uint64(v)^(1<<63)))
	case string:
		return v
	case []byte:
		return string(v)
	}
	return ""
}

func (b *base[I]) key(id I) string {
	if b.cfg.codec != nil {
		return b.cfg.codec.(IDCodec[I]).Key(id)
	}
	v, _ := b.encode(id)
	return orderedIDKey(v)
}

func (b *base[I]) less(a, c I) bool {
	x, _ := b.encode(a)
	y, _ := b.encode(c)
	return orderedIDKey(x) < orderedIDKey(y)
}
