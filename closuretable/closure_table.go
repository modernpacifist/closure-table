// Package uniclosuretree предоставляет реализацию универсальной древовидной структуры данных
// с использованием метода Closure Table для хранения иерархии в SQL базе данных.
package closuretable

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// Tree представляет иерархическую структуру данных с использованием Closure Table.
type Tree[T any] struct {
	db           *sql.DB
	nodeTable    string
	closureTable string
}

// Node представляет узел в дереве.
type Node[T any] struct {
	ID       int64
	ParentID sql.NullInt64
	Data     T
}

// NewTree создает новый экземпляр дерева.
func NewTree[T any](db *sql.DB, nodeTable, closureTable string) (*Tree[T], error) {
	if db == nil {
		return nil, errors.New("database connection is nil")
	}

	if nodeTable == "" || closureTable == "" {
		return nil, errors.New("table names cannot be empty")
	}

	return &Tree[T]{
		db:           db,
		nodeTable:    nodeTable,
		closureTable: closureTable,
	}, nil
}

// InitializeTables создает необходимые таблицы в базе данных.
func (t *Tree[T]) InitializeTables(ctx context.Context) error {
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}

	defer func() {
		if err != nil {
			if rbErr := tx.Rollback(); rbErr != nil {
				err = fmt.Errorf("rollback failed: %v, original error: %w", rbErr, err)
			}
		}
	}()

	// Создаем таблицу узлов с синтаксисом, совместимым со всеми БД
	_, err = tx.ExecContext(ctx, fmt.Sprintf(`
		CREATE TABLE IF NOT EXISTS %s (
			id INTEGER PRIMARY KEY,
			parent_id INTEGER NULL,
			data TEXT NOT NULL
		)
	`, t.nodeTable))

	if err != nil {
		return fmt.Errorf("failed to create node table: %w", err)
	}

	// Создаем таблицу связей (closure table)
	_, err = tx.ExecContext(ctx, fmt.Sprintf(`
		CREATE TABLE IF NOT EXISTS %s (
			ancestor_id INTEGER NOT NULL,
			descendant_id INTEGER NOT NULL,
			depth INTEGER NOT NULL,
			PRIMARY KEY (ancestor_id, descendant_id)
		)
	`, t.closureTable))

	if err != nil {
		return fmt.Errorf("failed to create closure table: %w", err)
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	return nil
}

// AddNode добавляет новый узел в дерево.
func (t *Tree[T]) AddNode(ctx context.Context, parentID *int64, data T) (int64, error) {
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("failed to begin transaction: %w", err)
	}

	defer func() {
		if err != nil {
			if rbErr := tx.Rollback(); rbErr != nil {
				err = fmt.Errorf("rollback failed: %v, original error: %w", rbErr, err)
			}
		}
	}()

	var nodeID int64

	// Вставляем новый узел
	var result sql.Result
	if parentID == nil {
		result, err = tx.ExecContext(ctx, fmt.Sprintf(
			"INSERT INTO %s (parent_id, data) VALUES (NULL, ?)",
			t.nodeTable,
		), toJSON(data))
	} else {
		// Проверяем существование родительского узла
		var exists bool
		err = tx.QueryRowContext(ctx, fmt.Sprintf(
			"SELECT EXISTS(SELECT 1 FROM %s WHERE id = ?)",
			t.nodeTable,
		), *parentID).Scan(&exists)

		if err != nil {
			return 0, fmt.Errorf("failed to check parent existence: %w", err)
		}

		if !exists {
			return 0, errors.New("parent node does not exist")
		}

		result, err = tx.ExecContext(ctx, fmt.Sprintf(
			"INSERT INTO %s (parent_id, data) VALUES (?, ?)",
			t.nodeTable,
		), *parentID, toJSON(data))
	}

	if err != nil {
		return 0, fmt.Errorf("failed to insert node: %w", err)
	}

	nodeID, err = result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("failed to get last insert ID: %w", err)
	}

	// Вставляем запись о связи узла с самим собой (глубина 0)
	_, err = tx.ExecContext(ctx, fmt.Sprintf(
		"INSERT INTO %s (ancestor_id, descendant_id, depth) VALUES (?, ?, 0)",
		t.closureTable,
	), nodeID, nodeID)

	if err != nil {
		return 0, fmt.Errorf("failed to insert self-referencing closure: %w", err)
	}

	// Если есть родительский узел, добавляем связи с предками
	if parentID != nil {
		_, err = tx.ExecContext(ctx, fmt.Sprintf(`
			INSERT INTO %s (ancestor_id, descendant_id, depth)
			SELECT ancestor_id, ?, depth + 1
			FROM %s
			WHERE descendant_id = ?
		`, t.closureTable, t.closureTable), nodeID, *parentID)

		if err != nil {
			return 0, fmt.Errorf("failed to insert ancestor closures: %w", err)
		}
	}

	if err = tx.Commit(); err != nil {
		return 0, fmt.Errorf("failed to commit transaction: %w", err)
	}

	return nodeID, nil
}

// GetNode получает узел по его ID.
func (t *Tree[T]) GetNode(ctx context.Context, id int64) (*Node[T], error) {
	var node Node[T]
	var dataJSON []byte

	err := t.db.QueryRowContext(ctx, fmt.Sprintf(
		"SELECT id, parent_id, data FROM %s WHERE id = ?",
		t.nodeTable,
	), id).Scan(&node.ID, &node.ParentID, &dataJSON)

	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errors.New("node not found")
		}
		return nil, fmt.Errorf("failed to get node: %w", err)
	}

	// Преобразуем JSON данные в тип T
	node.Data, err = fromJSON[T](dataJSON)
	if err != nil {
		return nil, fmt.Errorf("failed to parse node data: %w", err)
	}

	return &node, nil
}

// UpdateNode обновляет данные узла.
func (t *Tree[T]) UpdateNode(ctx context.Context, id int64, data T) error {
	result, err := t.db.ExecContext(ctx, fmt.Sprintf(
		"UPDATE %s SET data = ? WHERE id = ?",
		t.nodeTable,
	), toJSON(data), id)

	if err != nil {
		return fmt.Errorf("failed to update node: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}

	if rowsAffected == 0 {
		return errors.New("node not found")
	}

	return nil
}

// MoveNode перемещает узел (и его поддерево) к новому родительскому узлу.
func (t *Tree[T]) MoveNode(ctx context.Context, nodeID, newParentID int64) error {
	// Проверяем, что новый родитель не является потомком перемещаемого узла
	var isDescendant bool
	err := t.db.QueryRowContext(ctx, fmt.Sprintf(
		"SELECT EXISTS(SELECT 1 FROM %s WHERE ancestor_id = ? AND descendant_id = ?)",
		t.closureTable,
	), nodeID, newParentID).Scan(&isDescendant)

	if err != nil {
		return fmt.Errorf("failed to check descendant relationship: %w", err)
	}

	if isDescendant {
		return errors.New("cannot move node to its own descendant")
	}

	// Проверяем существование узлов
	var nodeExists, parentExists bool
	err = t.db.QueryRowContext(ctx, fmt.Sprintf(
		"SELECT EXISTS(SELECT 1 FROM %s WHERE id = ?)",
		t.nodeTable,
	), nodeID).Scan(&nodeExists)

	if err != nil {
		return fmt.Errorf("failed to check node existence: %w", err)
	}

	if !nodeExists {
		return errors.New("node does not exist")
	}

	err = t.db.QueryRowContext(ctx, fmt.Sprintf(
		"SELECT EXISTS(SELECT 1 FROM %s WHERE id = ?)",
		t.nodeTable,
	), newParentID).Scan(&parentExists)

	if err != nil {
		return fmt.Errorf("failed to check parent existence: %w", err)
	}

	if !parentExists {
		return errors.New("new parent node does not exist")
	}

	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}

	defer func() {
		if err != nil {
			if rbErr := tx.Rollback(); rbErr != nil {
				err = fmt.Errorf("rollback failed: %v, original error: %w", rbErr, err)
			}
		}
	}()

	// Обновляем родителя узла
	_, err = tx.ExecContext(ctx, fmt.Sprintf(
		"UPDATE %s SET parent_id = ? WHERE id = ?",
		t.nodeTable,
	), newParentID, nodeID)

	if err != nil {
		return fmt.Errorf("failed to update parent: %w", err)
	}

	// Удаляем старые связи для поддерева, сохраняя самореференцию
	_, err = tx.ExecContext(ctx, fmt.Sprintf(`
		DELETE FROM %s
		WHERE descendant_id IN (
			SELECT descendant_id
			FROM %s
			WHERE ancestor_id = ?
		)
		AND ancestor_id IN (
			SELECT ancestor_id
			FROM %s
			WHERE descendant_id = ?
			AND ancestor_id <> descendant_id
		)
	`, t.closureTable, t.closureTable, t.closureTable), nodeID, nodeID)

	if err != nil {
		return fmt.Errorf("failed to delete old closure records: %w", err)
	}

	// Добавляем новые связи
	_, err = tx.ExecContext(ctx, fmt.Sprintf(`
		INSERT INTO %s (ancestor_id, descendant_id, depth)
		SELECT a.ancestor_id, d.descendant_id, a.depth + d.depth + 1
		FROM %s a
		CROSS JOIN %s d
		WHERE a.descendant_id = ?
		AND d.ancestor_id = ?
	`, t.closureTable, t.closureTable, t.closureTable), newParentID, nodeID)

	if err != nil {
		return fmt.Errorf("failed to insert new closure records: %w", err)
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	return nil
}

// DeleteNode удаляет узел и все его поддерево.
func (t *Tree[T]) DeleteNode(ctx context.Context, id int64) error {
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}

	defer func() {
		if err != nil {
			if rbErr := tx.Rollback(); rbErr != nil {
				err = fmt.Errorf("rollback failed: %v, original error: %w", rbErr, err)
			}
		}
	}()

	// Получаем список всех узлов в поддереве для удаления
	rows, err := tx.QueryContext(ctx, fmt.Sprintf(
		"SELECT descendant_id FROM %s WHERE ancestor_id = ?",
		t.closureTable,
	), id)

	if err != nil {
		return fmt.Errorf("failed to query descendants: %w", err)
	}

	var descendants []int64
	for rows.Next() {
		var descendantID int64
		if err := rows.Scan(&descendantID); err != nil {
			rows.Close()
			return fmt.Errorf("failed to scan descendant ID: %w", err)
		}
		descendants = append(descendants, descendantID)
	}

	rows.Close()

	if err = rows.Err(); err != nil {
		return fmt.Errorf("error iterating over rows: %w", err)
	}

	if len(descendants) == 0 {
		return errors.New("node not found")
	}

	// Удаляем записи из таблицы связей
	for _, descendantID := range descendants {
		_, err = tx.ExecContext(ctx, fmt.Sprintf(
			"DELETE FROM %s WHERE descendant_id = ? OR ancestor_id = ?",
			t.closureTable,
		), descendantID, descendantID)

		if err != nil {
			return fmt.Errorf("failed to delete closure records: %w", err)
		}

		// Удаляем сам узел
		_, err = tx.ExecContext(ctx, fmt.Sprintf(
			"DELETE FROM %s WHERE id = ?",
			t.nodeTable,
		), descendantID)

		if err != nil {
			return fmt.Errorf("failed to delete node: %w", err)
		}
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	return nil
}

// GetChildren получает непосредственных потомков узла.
func (t *Tree[T]) GetChildren(ctx context.Context, parentID int64) ([]*Node[T], error) {
	rows, err := t.db.QueryContext(ctx, fmt.Sprintf(`
		SELECT n.id, n.parent_id, n.data
		FROM %s n
		WHERE n.parent_id = ?
	`, t.nodeTable), parentID)

	if err != nil {
		return nil, fmt.Errorf("failed to query children: %w", err)
	}
	defer rows.Close()

	var nodes []*Node[T]
	for rows.Next() {
		var node Node[T]
		var dataJSON []byte

		if err := rows.Scan(&node.ID, &node.ParentID, &dataJSON); err != nil {
			return nil, fmt.Errorf("failed to scan node: %w", err)
		}

		node.Data, err = fromJSON[T](dataJSON)
		if err != nil {
			return nil, fmt.Errorf("failed to parse node data: %w", err)
		}

		nodes = append(nodes, &node)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating over rows: %w", err)
	}

	return nodes, nil
}

// GetDescendants получает всех потомков узла.
func (t *Tree[T]) GetDescendants(ctx context.Context, ancestorID int64) ([]*Node[T], error) {
	rows, err := t.db.QueryContext(ctx, fmt.Sprintf(`
		SELECT n.id, n.parent_id, n.data
		FROM %s n
		JOIN %s c ON n.id = c.descendant_id
		WHERE c.ancestor_id = ? AND c.descendant_id <> ?
		ORDER BY c.depth ASC
	`, t.nodeTable, t.closureTable), ancestorID, ancestorID)

	if err != nil {
		return nil, fmt.Errorf("failed to query descendants: %w", err)
	}
	defer rows.Close()

	var nodes []*Node[T]
	for rows.Next() {
		var node Node[T]
		var dataJSON []byte

		if err := rows.Scan(&node.ID, &node.ParentID, &dataJSON); err != nil {
			return nil, fmt.Errorf("failed to scan node: %w", err)
		}

		node.Data, err = fromJSON[T](dataJSON)
		if err != nil {
			return nil, fmt.Errorf("failed to parse node data: %w", err)
		}

		nodes = append(nodes, &node)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating over rows: %w", err)
	}

	return nodes, nil
}

// GetAncestors получает всех предков узла.
func (t *Tree[T]) GetAncestors(ctx context.Context, descendantID int64) ([]*Node[T], error) {
	// Проверяем существование узла
	var exists bool
	err := t.db.QueryRowContext(ctx, fmt.Sprintf("SELECT EXISTS(SELECT 1 FROM %s WHERE id = ?)", t.nodeTable),
		descendantID).Scan(&exists)

	if err != nil {
		return nil, fmt.Errorf("failed to check node existence: %w", err)
	}

	if !exists {
		return nil, errors.New("node not found")
	}

	rows, err := t.db.QueryContext(ctx, fmt.Sprintf(`
		SELECT n.id, n.parent_id, n.data
		FROM %s n
		JOIN %s c ON n.id = c.ancestor_id
		WHERE c.descendant_id = ? AND c.ancestor_id <> ?
		ORDER BY c.depth ASC
	`, t.nodeTable, t.closureTable), descendantID, descendantID)

	if err != nil {
		return nil, fmt.Errorf("failed to query ancestors: %w", err)
	}
	defer rows.Close()

	var nodes []*Node[T]
	for rows.Next() {
		var node Node[T]
		var dataJSON []byte

		if err := rows.Scan(&node.ID, &node.ParentID, &dataJSON); err != nil {
			return nil, fmt.Errorf("failed to scan node: %w", err)
		}

		node.Data, err = fromJSON[T](dataJSON)
		if err != nil {
			return nil, fmt.Errorf("failed to parse node data: %w", err)
		}

		nodes = append(nodes, &node)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating over rows: %w", err)
	}

	return nodes, nil
}

// GetPath получает путь от корня до указанного узла.
func (t *Tree[T]) GetPath(ctx context.Context, nodeID int64) ([]*Node[T], error) {
	// Получение узла для проверки его существования
	node, err := t.GetNode(ctx, nodeID)
	if err != nil {
		return nil, err
	}

	// Получаем предков в порядке от корня к узлу
	ancestors, err := t.GetAncestors(ctx, nodeID)
	if err != nil {
		return nil, err
	}

	// Добавляем сам узел в конец пути
	return append(ancestors, node), nil
}

// GetRoots получает все корневые узлы.
func (t *Tree[T]) GetRoots(ctx context.Context) ([]*Node[T], error) {
	rows, err := t.db.QueryContext(ctx, fmt.Sprintf(`
		SELECT id, parent_id, data
		FROM %s
		WHERE parent_id IS NULL
	`, t.nodeTable))

	if err != nil {
		return nil, fmt.Errorf("failed to query roots: %w", err)
	}
	defer rows.Close()

	var nodes []*Node[T]
	for rows.Next() {
		var node Node[T]
		var dataJSON []byte

		if err := rows.Scan(&node.ID, &node.ParentID, &dataJSON); err != nil {
			return nil, fmt.Errorf("failed to scan node: %w", err)
		}

		node.Data, err = fromJSON[T](dataJSON)
		if err != nil {
			return nil, fmt.Errorf("failed to parse node data: %w", err)
		}

		nodes = append(nodes, &node)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating over rows: %w", err)
	}

	return nodes, nil
}

func toJSON(data interface{}) string {
	jsonData, err := json.Marshal(data)
	if err != nil {
		return "{}"
	}
	return string(jsonData)
}

func fromJSON[T any](data []byte) (T, error) {
	var result T
	if len(data) == 0 {
		return result, nil
	}
	err := json.Unmarshal(data, &result)
	return result, err
}
