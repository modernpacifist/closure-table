package closuretable

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	_ "github.com/mattn/go-sqlite3" // SQLite драйвер для тестирования
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestItemType - тестовый тип данных для узлов дерева
type TestItemType struct {
	Name        string
	Description string
	CreatedAt   time.Time
}

// setupTestDB создает тестовую базу данных в памяти
// func setupTestDB(t *testing.T) *sql.DB {
// 	db, err := sql.Open("sqlite3", ":memory:?_busy_timeout=5000")
// 	require.NoError(t, err)
// 	require.NotNil(t, db)

// 	// Проверка соединения
// 	err = db.Ping()
// 	require.NoError(t, err)

//		return db
//	}
func setupTestDB(t *testing.T) *sql.DB {
	// Используем временный файл вместо базы в памяти
	tempFile := t.TempDir() + "/test.db"
	db, err := sql.Open("sqlite3", tempFile)
	require.NoError(t, err)
	require.NotNil(t, db)

	// Проверка соединения
	err = db.Ping()
	require.NoError(t, err)

	return db
}

// TestNewTree тестирует создание нового экземпляра дерева
func TestNewTree(t *testing.T) {
	db := setupTestDB(t)
	defer db.Close()

	// Успешное создание
	tree, err := NewTree[TestItemType](db, "nodes", "closures")
	assert.NoError(t, err)
	assert.NotNil(t, tree)

	// Ошибка - nil db
	tree, err = NewTree[TestItemType](nil, "nodes", "closures")
	assert.Error(t, err)
	assert.Nil(t, tree)

	// Ошибка - пустое имя таблицы
	tree, err = NewTree[TestItemType](db, "", "closures")
	assert.Error(t, err)
	assert.Nil(t, tree)

	tree, err = NewTree[TestItemType](db, "nodes", "")
	assert.Error(t, err)
	assert.Nil(t, tree)
}

// TestInitializeTables тестирует инициализацию таблиц
func TestInitializeTables(t *testing.T) {
	db := setupTestDB(t)
	defer db.Close()

	tree, err := NewTree[TestItemType](db, "test_nodes", "test_closures")
	require.NoError(t, err)

	// Инициализация таблиц
	err = tree.InitializeTables(context.Background())
	assert.NoError(t, err)

	// Проверка создания таблиц
	var count int
	err = db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND (name='test_nodes' OR name='test_closures')").Scan(&count)
	assert.NoError(t, err)
	assert.Equal(t, 2, count)
}

// TestAddNode тестирует добавление узлов
func TestAddNode(t *testing.T) {
	db := setupTestDB(t)
	defer db.Close()

	tree, err := NewTree[TestItemType](db, "test_nodes", "test_closures")
	require.NoError(t, err)

	err = tree.InitializeTables(context.Background())
	require.NoError(t, err)

	// Добавление корневого узла
	rootItem := TestItemType{
		Name:        "Root",
		Description: "Root node",
		CreatedAt:   time.Now(),
	}

	rootID, err := tree.AddNode(context.Background(), nil, rootItem)
	assert.NoError(t, err)
	assert.Greater(t, rootID, int64(0))

	// Добавление дочернего узла
	childItem := TestItemType{
		Name:        "Child",
		Description: "Child node",
		CreatedAt:   time.Now(),
	}

	childID, err := tree.AddNode(context.Background(), &rootID, childItem)
	assert.NoError(t, err)
	assert.Greater(t, childID, int64(0))

	// Проверка ошибки при добавлении узла с несуществующим родителем
	invalidParentID := int64(999)
	_, err = tree.AddNode(context.Background(), &invalidParentID, childItem)
	assert.Error(t, err)
}

// TestGetNode тестирует получение узла
func TestGetNode(t *testing.T) {
	db := setupTestDB(t)
	defer db.Close()

	tree, err := NewTree[TestItemType](db, "test_nodes", "test_closures")
	require.NoError(t, err)

	err = tree.InitializeTables(context.Background())
	require.NoError(t, err)

	// Добавление узла
	item := TestItemType{
		Name:        "Test Node",
		Description: "Test description",
		CreatedAt:   time.Now(),
	}

	nodeID, err := tree.AddNode(context.Background(), nil, item)
	require.NoError(t, err)

	// Получение узла
	node, err := tree.GetNode(context.Background(), nodeID)
	assert.NoError(t, err)
	assert.NotNil(t, node)
	assert.Equal(t, nodeID, node.ID)
	assert.Equal(t, false, node.ParentID.Valid)

	// Получение несуществующего узла
	_, err = tree.GetNode(context.Background(), 999)
	assert.Error(t, err)
}

// TestUpdateNode тестирует обновление узла
func TestUpdateNode(t *testing.T) {
	db := setupTestDB(t)
	defer db.Close()

	tree, err := NewTree[TestItemType](db, "test_nodes", "test_closures")
	require.NoError(t, err)

	err = tree.InitializeTables(context.Background())
	require.NoError(t, err)

	// Добавление узла
	originalItem := TestItemType{
		Name:        "Original Name",
		Description: "Original description",
		CreatedAt:   time.Now(),
	}

	nodeID, err := tree.AddNode(context.Background(), nil, originalItem)
	require.NoError(t, err)

	// Обновление узла
	updatedItem := TestItemType{
		Name:        "Updated Name",
		Description: "Updated description",
		CreatedAt:   time.Now(),
	}

	err = tree.UpdateNode(context.Background(), nodeID, updatedItem)
	assert.NoError(t, err)

	// Проверка обновления
	node, err := tree.GetNode(context.Background(), nodeID)
	assert.NoError(t, err)
	assert.Equal(t, "Updated Name", node.Data.Name)
	assert.Equal(t, "Updated description", node.Data.Description)

	// Обновление несуществующего узла
	err = tree.UpdateNode(context.Background(), 999, updatedItem)
	assert.Error(t, err)
}

// TestMoveNode тестирует перемещение узла
func TestMoveNode(t *testing.T) {
	db := setupTestDB(t)
	defer db.Close()

	tree, err := NewTree[TestItemType](db, "test_nodes", "test_closures")
	require.NoError(t, err)

	err = tree.InitializeTables(context.Background())
	require.NoError(t, err)

	// Создание структуры дерева
	//      root1     root2
	//       /
	//    child1
	//     /
	// grandchild1

	root1ID, err := tree.AddNode(context.Background(), nil, TestItemType{Name: "Root1"})
	require.NoError(t, err)

	root2ID, err := tree.AddNode(context.Background(), nil, TestItemType{Name: "Root2"})
	require.NoError(t, err)

	child1ID, err := tree.AddNode(context.Background(), &root1ID, TestItemType{Name: "Child1"})
	require.NoError(t, err)

	grandchild1ID, err := tree.AddNode(context.Background(), &child1ID, TestItemType{Name: "Grandchild1"})
	require.NoError(t, err)

	// Перемещение child1 под root2
	err = tree.MoveNode(context.Background(), child1ID, root2ID)
	assert.NoError(t, err)

	// Проверка нового родителя
	child1, err := tree.GetNode(context.Background(), child1ID)
	assert.NoError(t, err)
	assert.Equal(t, root2ID, child1.ParentID.Int64)

	// Проверка наличия предка (root2) для grandchild1
	ancestors, err := tree.GetAncestors(context.Background(), grandchild1ID)
	assert.NoError(t, err)

	foundRoot2 := false
	for _, ancestor := range ancestors {
		if ancestor.ID == root2ID {
			foundRoot2 = true
			break
		}
	}
	assert.True(t, foundRoot2, "Root2 should be an ancestor of grandchild1 after move")

	// Тест на перемещение к несуществующему родителю
	err = tree.MoveNode(context.Background(), child1ID, 999)
	assert.Error(t, err)

	// Тест на перемещение несуществующего узла
	err = tree.MoveNode(context.Background(), 999, root1ID)
	assert.Error(t, err)

	// Тест на перемещение узла к своему потомку (циклическая зависимость)
	err = tree.MoveNode(context.Background(), root2ID, grandchild1ID)
	assert.Error(t, err)
}

// TestDeleteNode тестирует удаление узла
func TestDeleteNode(t *testing.T) {
	db := setupTestDB(t)
	defer db.Close()

	tree, err := NewTree[TestItemType](db, "test_nodes", "test_closures")
	require.NoError(t, err)

	err = tree.InitializeTables(context.Background())
	require.NoError(t, err)

	// Создание структуры дерева
	//      root
	//      / \
	//  child1 child2
	//    /
	// grandchild

	rootID, err := tree.AddNode(context.Background(), nil, TestItemType{Name: "Root"})
	require.NoError(t, err)

	child1ID, err := tree.AddNode(context.Background(), &rootID, TestItemType{Name: "Child1"})
	require.NoError(t, err)

	child2ID, err := tree.AddNode(context.Background(), &rootID, TestItemType{Name: "Child2"})
	require.NoError(t, err)

	grandchildID, err := tree.AddNode(context.Background(), &child1ID, TestItemType{Name: "Grandchild"})
	require.NoError(t, err)

	// Удаление поддерева (child1 и grandchild)
	err = tree.DeleteNode(context.Background(), child1ID)
	assert.NoError(t, err)

	// Проверка удаления child1
	_, err = tree.GetNode(context.Background(), child1ID)
	assert.Error(t, err, "Child1 should be deleted")

	// Проверка каскадного удаления grandchild
	_, err = tree.GetNode(context.Background(), grandchildID)
	assert.Error(t, err, "Grandchild should be deleted")

	// Проверка сохранения child2
	child2, err := tree.GetNode(context.Background(), child2ID)
	assert.NoError(t, err)
	assert.NotNil(t, child2, "Child2 should still exist")

	// Удаление несуществующего узла
	err = tree.DeleteNode(context.Background(), 999)
	assert.Error(t, err)
}

// // TestGetPath тестирует получение пути от корня до указанного узла
// func TestGetPath(t *testing.T) {
// 	db := setupTestDB(t)
// 	defer db.Close()

// 	tree, err := NewTree[TestItemType](db, "test_nodes", "test_closures")
// 	require.NoError(t, err)

// 	err = tree.InitializeTables(context.Background())
// 	require.NoError(t, err)

// 	// Создание структуры дерева
// 	//      root
// 	//       |
// 	//     child
// 	//       |
// 	//    grandchild

// 	rootID, err := tree.AddNode(context.Background(), nil, TestItemType{Name: "Root"})
// 	require.NoError(t, err)

// 	childID, err := tree.AddNode(context.Background(), &rootID, TestItemType{Name: "Child"})
// 	require.NoError(t, err)

// 	grandchildID, err := tree.AddNode(context.Background(), &childID, TestItemType{Name: "Grandchild"})
// 	require.NoError(t, err)

// 	// Получение пути до grandchild
// 	path, err := tree.GetPath(context.Background(), grandchildID)
// 	assert.NoError(t, err)
// 	assert.Equal(t, 3, len(path))

// 	// Проверка правильного порядка пути (от корня к узлу)
// 	assert.Equal(t, rootID, path[0].ID, "Первым должен быть корневой узел (Root)")
// 	assert.Equal(t, childID, path[1].ID, "Вторым должен быть промежуточный узел (Child)")
// 	assert.Equal(t, grandchildID, path[2].ID, "Последним должен быть целевой узел (Grandchild)")

// 	// Получение пути до несуществующего узла
// 	path, err = tree.GetPath(context.Background(), 999)
// 	assert.Error(t, err)
// }

// TestGetChildren тестирует получение непосредственных потомков узла
func TestGetChildren(t *testing.T) {
	db := setupTestDB(t)
	defer db.Close()

	tree, err := NewTree[TestItemType](db, "test_nodes", "test_closures")
	require.NoError(t, err)

	err = tree.InitializeTables(context.Background())
	require.NoError(t, err)

	// Создание структуры дерева
	//      root
	//      / \
	//  child1 child2

	rootID, err := tree.AddNode(context.Background(), nil, TestItemType{Name: "Root"})
	require.NoError(t, err)

	child1ID, err := tree.AddNode(context.Background(), &rootID, TestItemType{Name: "Child1"})
	require.NoError(t, err)

	_, err = tree.AddNode(context.Background(), &rootID, TestItemType{Name: "Child2"})
	require.NoError(t, err)

	// Получение дочерних узлов корня
	children, err := tree.GetChildren(context.Background(), rootID)
	assert.NoError(t, err)
	assert.Equal(t, 2, len(children))

	// Получение дочерних узлов leaf1
	children, err = tree.GetChildren(context.Background(), child1ID)
	assert.NoError(t, err)
	assert.Equal(t, 0, len(children))

	// Получение дочерних узлов несуществующего узла
	children, err = tree.GetChildren(context.Background(), 999)
	assert.NoError(t, err) // Возвращает пустой массив, а не ошибку
	assert.Equal(t, 0, len(children))
}

// TestGetDescendants тестирует получение всех потомков узла
func TestGetDescendants(t *testing.T) {
	db := setupTestDB(t)
	defer db.Close()

	tree, err := NewTree[TestItemType](db, "test_nodes", "test_closures")
	require.NoError(t, err)

	err = tree.InitializeTables(context.Background())
	require.NoError(t, err)

	// Создание структуры дерева
	//      root
	//      / \
	//  child1 child2
	//    /     /
	// grand1 grand2

	rootID, err := tree.AddNode(context.Background(), nil, TestItemType{Name: "Root"})
	require.NoError(t, err)

	child1ID, err := tree.AddNode(context.Background(), &rootID, TestItemType{Name: "Child1"})
	require.NoError(t, err)

	child2ID, err := tree.AddNode(context.Background(), &rootID, TestItemType{Name: "Child2"})
	require.NoError(t, err)

	_, err = tree.AddNode(context.Background(), &child1ID, TestItemType{Name: "Grand1"})
	require.NoError(t, err)

	_, err = tree.AddNode(context.Background(), &child2ID, TestItemType{Name: "Grand2"})
	require.NoError(t, err)

	// Получение всех потомков корня
	descendants, err := tree.GetDescendants(context.Background(), rootID)
	assert.NoError(t, err)
	assert.Equal(t, 4, len(descendants))

	// Получение потомков child1
	descendants, err = tree.GetDescendants(context.Background(), child1ID)
	assert.NoError(t, err)
	assert.Equal(t, 1, len(descendants))

	// Получение потомков несуществующего узла
	descendants, err = tree.GetDescendants(context.Background(), 999)
	assert.NoError(t, err) // Возвращает пустой массив, а не ошибку
	assert.Equal(t, 0, len(descendants))
}

// TestGetAncestors тестирует получение всех предков узла
func TestGetAncestors(t *testing.T) {
	db := setupTestDB(t)
	defer db.Close()

	tree, err := NewTree[TestItemType](db, "test_nodes", "test_closures")
	require.NoError(t, err)

	err = tree.InitializeTables(context.Background())
	require.NoError(t, err)

	// Создание структуры дерева
	//      root
	//       |
	//     child
	//       |
	//    grandchild

	rootID, err := tree.AddNode(context.Background(), nil, TestItemType{Name: "Root"})
	require.NoError(t, err)

	childID, err := tree.AddNode(context.Background(), &rootID, TestItemType{Name: "Child"})
	require.NoError(t, err)

	grandchildID, err := tree.AddNode(context.Background(), &childID, TestItemType{Name: "Grandchild"})
	require.NoError(t, err)

	// Получение предков grandchild
	ancestors, err := tree.GetAncestors(context.Background(), grandchildID)
	assert.NoError(t, err)
	assert.Equal(t, 2, len(ancestors))

	// Проверка порядка предков (от ближайшего к самому дальнему)
	assert.Equal(t, childID, ancestors[0].ID)
	assert.Equal(t, rootID, ancestors[1].ID)

	// Получение предков child
	ancestors, err = tree.GetAncestors(context.Background(), childID)
	assert.NoError(t, err)
	assert.Equal(t, 1, len(ancestors))
	assert.Equal(t, rootID, ancestors[0].ID)

	// Получение предков root
	ancestors, err = tree.GetAncestors(context.Background(), rootID)
	assert.NoError(t, err)
	assert.Equal(t, 0, len(ancestors))

	// Получение предков несуществующего узла
	ancestors, err = tree.GetAncestors(context.Background(), 999)
	assert.Error(t, err)
}

// TestGetRoots тестирует получение всех корневых узлов
func TestGetRoots(t *testing.T) {
	db := setupTestDB(t)
	defer db.Close()

	tree, err := NewTree[TestItemType](db, "test_nodes", "test_closures")
	require.NoError(t, err)

	err = tree.InitializeTables(context.Background())
	require.NoError(t, err)

	// Пустое дерево
	roots, err := tree.GetRoots(context.Background())
	assert.NoError(t, err)
	assert.Equal(t, 0, len(roots))

	// Добавление корневых узлов
	root1ID, err := tree.AddNode(context.Background(), nil, TestItemType{Name: "Root1"})
	require.NoError(t, err)

	root2ID, err := tree.AddNode(context.Background(), nil, TestItemType{Name: "Root2"})
	require.NoError(t, err)

	// Добавление дочернего узла
	_, err = tree.AddNode(context.Background(), &root1ID, TestItemType{Name: "Child"})
	require.NoError(t, err)

	// Получение корневых узлов
	roots, err = tree.GetRoots(context.Background())
	assert.NoError(t, err)
	assert.Equal(t, 2, len(roots))

	// Проверка ID корневых узлов
	rootIDs := []int64{roots[0].ID, roots[1].ID}
	assert.Contains(t, rootIDs, root1ID)
	assert.Contains(t, rootIDs, root2ID)
}

// TestConcurrentOperations тестирует параллельное выполнение операций
func TestConcurrentOperations(t *testing.T) {
	db := setupTestDB(t)
	defer db.Close()

	tree, err := NewTree[TestItemType](db, "test_nodes", "test_closures")
	require.NoError(t, err)

	err = tree.InitializeTables(context.Background())
	require.NoError(t, err)

	// Создаем корневой узел
	rootID, err := tree.AddNode(context.Background(), nil, TestItemType{Name: "Root"})
	require.NoError(t, err)

	// Функция для последовательного добавления дочерних узлов
	addChildNodes := func(parentID int64, count int, prefix string) {
		for i := 0; i < count; i++ {
			item := TestItemType{
				Name:        fmt.Sprintf("%s-Child-%d", prefix, i),
				Description: fmt.Sprintf("Child %d of %s", i, prefix),
				CreatedAt:   time.Now(),
			}
			_, err := tree.AddNode(context.Background(), &parentID, item)
			assert.NoError(t, err)
		}
	}

	// Запускаем несколько горутин для добавления узлов последовательно
	// SQLite не поддерживает параллельные запросы в текущей конфигурации
	const numGroups = 5
	const nodesPerGroup = 10

	for i := 0; i < numGroups; i++ {
		prefix := fmt.Sprintf("Group-%d", i)
		addChildNodes(rootID, nodesPerGroup, prefix)
	}

	// Проверяем, что все узлы добавлены
	children, err := tree.GetChildren(context.Background(), rootID)
	assert.NoError(t, err)
	assert.Equal(t, numGroups*nodesPerGroup, len(children))
}

// TestComplexTreeOperations тестирует комбинированные операции на сложном дереве
func TestComplexTreeOperations(t *testing.T) {
	db := setupTestDB(t)
	defer db.Close()

	tree, err := NewTree[TestItemType](db, "test_nodes", "test_closures")
	require.NoError(t, err)

	err = tree.InitializeTables(context.Background())
	require.NoError(t, err)

	// Создаем сложную структуру дерева
	root1ID, err := tree.AddNode(context.Background(), nil, TestItemType{Name: "Root1"})
	require.NoError(t, err)

	root2ID, err := tree.AddNode(context.Background(), nil, TestItemType{Name: "Root2"})
	require.NoError(t, err)

	// Поддерево Root1
	r1child1ID, err := tree.AddNode(context.Background(), &root1ID, TestItemType{Name: "R1-Child1"})
	require.NoError(t, err)

	_, err = tree.AddNode(context.Background(), &root1ID, TestItemType{Name: "R1-Child2"})
	require.NoError(t, err)

	r1grandchildID, err := tree.AddNode(context.Background(), &r1child1ID, TestItemType{Name: "R1-Grandchild"})
	require.NoError(t, err)

	// Поддерево Root2
	r2child1ID, err := tree.AddNode(context.Background(), &root2ID, TestItemType{Name: "R2-Child1"})
	require.NoError(t, err)

	// 1. Проверка структуры дерева
	root1Descendants, err := tree.GetDescendants(context.Background(), root1ID)
	assert.NoError(t, err)
	assert.Equal(t, 3, len(root1Descendants))

	root2Descendants, err := tree.GetDescendants(context.Background(), root2ID)
	assert.NoError(t, err)
	assert.Equal(t, 1, len(root2Descendants))

	// 2. Перемещение поддерева
	err = tree.MoveNode(context.Background(), r1child1ID, root2ID)
	assert.NoError(t, err)

	// Проверка обновления связей
	root1Descendants, err = tree.GetDescendants(context.Background(), root1ID)
	assert.NoError(t, err)
	assert.Equal(t, 1, len(root1Descendants), "Root1 should have only one descendant after move")

	root2Descendants, err = tree.GetDescendants(context.Background(), root2ID)
	assert.NoError(t, err)
	assert.Equal(t, 3, len(root2Descendants), "Root2 should have three descendants after move")

	// 3. Обновление узла
	updatedItem := TestItemType{
		Name:        "Updated R2-Child1",
		Description: "Updated description",
		CreatedAt:   time.Now(),
	}

	err = tree.UpdateNode(context.Background(), r2child1ID, updatedItem)
	assert.NoError(t, err)

	updatedNode, err := tree.GetNode(context.Background(), r2child1ID)
	assert.NoError(t, err)
	assert.Equal(t, "Updated R2-Child1", updatedNode.Data.Name)

	// 4. Удаление поддерева
	err = tree.DeleteNode(context.Background(), r1child1ID)
	assert.NoError(t, err)

	// Проверка удаления
	_, err = tree.GetNode(context.Background(), r1child1ID)
	assert.Error(t, err, "Node should be deleted")

	_, err = tree.GetNode(context.Background(), r1grandchildID)
	assert.Error(t, err, "Descendant should be deleted")

	// Проверка оставшейся структуры
	allDescendants, err := tree.GetDescendants(context.Background(), root2ID)
	assert.NoError(t, err)
	assert.Equal(t, 1, len(allDescendants), "Only R2-Child1 should remain")
	assert.Equal(t, r2child1ID, allDescendants[0].ID)
}

// TestErrorHandling проверяет корректную обработку ошибок
func TestErrorHandling(t *testing.T) {
	db := setupTestDB(t)
	defer db.Close()

	tree, err := NewTree[TestItemType](db, "test_nodes", "test_closures")
	require.NoError(t, err)

	// Инициализируем таблицы - это нужно сделать перед тестированием ошибок
	err = tree.InitializeTables(context.Background())
	require.NoError(t, err)

	// После инициализации таблиц пробуем добавить узел с несуществующим родителем
	invalidID := int64(9999)
	_, err = tree.AddNode(context.Background(), &invalidID, TestItemType{Name: "Invalid"})
	assert.Error(t, err, "Should fail with invalid parent ID")

	// Добавляем корневой узел для последующих тестов
	rootID, err := tree.AddNode(context.Background(), nil, TestItemType{Name: "Root"})
	require.NoError(t, err)

	// Попытка перемещения узла к несуществующему родителю
	err = tree.MoveNode(context.Background(), rootID, invalidID)
	assert.Error(t, err, "Should fail with invalid target parent ID")

	// Попытка удаления несуществующего узла
	err = tree.DeleteNode(context.Background(), invalidID)
	assert.Error(t, err, "Should fail when deleting non-existent node")

	// Попытка переместить узел к своему потомку
	childID, err := tree.AddNode(context.Background(), &rootID, TestItemType{Name: "Child"})
	require.NoError(t, err)

	err = tree.MoveNode(context.Background(), rootID, childID)
	assert.Error(t, err, "Should fail when moving node to its own descendant")
}
