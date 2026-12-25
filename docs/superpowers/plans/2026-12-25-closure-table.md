# Closure Table Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [x]`) syntax for tracking.

**Goal:** Подключаемая Go-библиотека для лесов и DAG с полным набором операций из спецификации.

**Architecture:** Общее SQL-ядро и отдельные Forest и DAG. Типизированное хранилище и привязка к таблицам приложения используют общий транзакционный механизм.

**Tech Stack:** Go 1.23.2, database/sql, PostgreSQL, MySQL, SQLite.

**Spec:** [Утверждённый контракт](../specs/2026-12-25-closure-table-design.md)

## Global Constraints

- github.com/modernpacifist/closure-table, имя пакета closuretable. Без обязательного ORM или драйвера.
- ctx означает context.Context, I имеет ограничение any. Для методов без указанного режима реализовать оба.
- Ни одна ошибка не должна оставлять частично зафиксированную запись. Внешнюю транзакцию завершает приложение.
- По AGENTS.md коммиты запрещены. Проверять diff после каждого этапа.

## Review Focus

- Нулевой ID отличается от NULL (IDs).
- Паника освобождает блокировку (Transaction).
- Ранняя остановка чтения закрывает курсор (Query).
- Пересекающиеся удаления обрабатываются однократно (Delete).
- Коллизия ID при копировании сохраняет исходное состояние (Snapshot).

---

## Подготовка

- [x] Проверить go env CGO_ENABLED, доступность C-компилятора для старого sqlite3 и race, доступность тестовых серверов. При отсутствии Docker использовать изолированные локальные процессы PostgreSQL и MySQL. Зафиксировать исходный результат go test ./... .
- [x] Для каждого теста ниже создать указанную фикстуру в тестовом файле. Имена в проверках обозначают локальные функции теста, выполняющие указанный сценарий через публичный API или прямую проверку БД. Тесты корня используют внешний пакет closuretable_test.

### Task 1 — Schema

**Files:** schema.go, dialect.go, sqlite/sqlite.go, mysql/mysql.go, postgres/postgres.go, go.mod. Тест в `schema_test.go`.

**Interfaces:** `NewForest[I any](db *sql.DB,d Dialect,opts ...Option)(*Forest[I],error), NewDAG[I any](db *sql.DB,d Dialect,opts ...Option)(*DAG[I],error), CreateSchema(ctx) error`

- [x] Написать TestSchema с проверками `require.ErrorIs(t, badIdentifier(), ErrInvalid); require.NoError(t, createTwice())`.
- [x] Выполнить `go test -count=1 -run '^TestSchema$' .`. Ожидается FAIL из-за отсутствующего API или нарушенного инварианта.
- [x] Исправить module, создать PK/FK и индексы по спецификации, метаданные режима и владения. Проверить несовместимый DDL без изменений, имена со схемой, запрещённые разделители, SQL-типы из списка диалекта. Dialect с Quote(string) string, Bind(int) string, Type(Kind)(string,error), LockSQL(string) string, Limit() int, Classify(error) error и проверкой схемы через Inspect(ctx,*sql.DB,Schema) error.
- [x] Повторить `go test -count=1 -run '^TestSchema$' .` до PASS и проверить `git diff --check`.

### Task 2 — Transaction

**Files:** tx.go, errors.go. Тест в `transaction_test.go`.

**Interfaces:** `CreateSchema → WithTx(tx *sql.Tx) *Forest[I], Transaction(ctx,fn func(*Forest[I])error) error и аналоги DAG`

- [x] Написать TestTransaction с проверками `require.ErrorIs(t, nested(), ErrNested); require.Zero(t, committedAfterPanic())`.
- [x] Выполнить `go test -count=1 -run '^TestTransaction$' .`. Ожидается FAIL из-за отсутствующего API или нарушенного инварианта.
- [x] Служебную строку обновлять первой, читать после блокировки при ReadCommitted на серверах, SQLite начинает с UPDATE. Проверить отмену, ошибку commit, повторную панику и rollback владельцем. Ошибки оборачивать с сохранением причин.
- [x] Повторить `go test -count=1 -run '^TestTransaction$' .` до PASS и проверить `git diff --check`.

### Task 3 — IDs

**Files:** id.go, nodes.go. Тест в `ids_test.go`.

**Interfaces:** `Transaction → AddRoot(ctx,id I) error, Exists(ctx,id I)(bool,error), WithCodec[I any](c IDCodec[I]) Option`

- [x] Написать TestIDs с проверками `require.True(t, exists(0)); require.Equal(t, uuidID, roundTrip(uuidID))`.
- [x] Выполнить `go test -count=1 -run '^TestIDs$' .`. Ожидается FAIL из-за отсутствующего API или нарушенного инварианта.
- [x] Хранить самосвязь вместе с узлом. Кодек Encode(I)(driver.Value,error), Decode(any)(I,error), Key(I) string. Проверить именованный int64, строки разного регистра, Scanner/Valuer, NULL, некорректный диапазон и совпадение ключей.
- [x] Повторить `go test -count=1 -run '^TestIDs$' .` до PASS и проверить `git diff --check`.

### Task 4 — Forest

**Files:** forest.go. Тест в `forest_test.go`.

**Interfaces:** `AddRoot → AddNode(ctx,id,parent I) error, MoveNode(ctx,id,parent I) error, DetachNode(ctx,id I) error`

- [x] Написать TestForest с проверками `require.Equal(t, 2, depth(4,3)); require.ErrorIs(t, move(4,3), ErrCycle)`.
- [x] Выполнить `go test -count=1 -run '^TestForest$' .`. Ожидается FAIL из-за отсутствующего API или нарушенного инварианта.
- [x] На 1→2→3 и корне 4 переместить 2 под 4. Сверить SQL напрямую, исключить 1→3, сохранить 2→3. Реализовать разностное обновление путей из спецификации, перенос к прежнему родителю и отсоединение.
- [x] Повторить `go test -count=1 -run '^TestForest$' .` до PASS и проверить `git diff --check`.

### Task 5 — DAG

**Files:** dag.go, counts.go. Тест в `dag_test.go`.

**Interfaces:** `AddRoot → AddEdge(ctx,p,c I) error, RemoveEdge(ctx,p,c I) error, AddNode(ctx,id,parent I) error, DetachNode(ctx,id I) error`

- [x] Написать TestDAG с проверками `require.Equal(t, int64(2), count(1,4,2)); require.ErrorIs(t, overflow(), ErrOverflow)`.
- [x] Выполнить `go test -count=1 -run '^TestDAG$' .`. Ожидается FAIL из-за отсутствующего API или нарушенного инварианта.
- [x] В ромбе с прямым ребром 1→4 хранить отдельно глубины 1 и 2. Сгруппировать произведения до записи, проверять сумму и произведение int64. Удалять только вклад ребра. Удвоение на 63 последовательных ромбах должно откатить последнюю запись.
- [x] Повторить `go test -count=1 -run '^TestDAG$' .` до PASS и проверить `git diff --check`.

### Task 6 — Query

**Files:** query.go, traversal.go. Тест в `query_test.go`.

**Interfaces:** `Exists → Ancestors(ctx,id I,q ...Query)([]I,error), Stream(ctx,id I,q Query,yield func(I)error) error, Explain(ctx,id I,q Query)(string,[]any,error)`

- [x] Написать TestQuery с проверками `require.Equal(t, []int{2,3,4}, descendants(1)); require.ErrorIs(t, stopAfter(1), stop)`.
- [x] Выполнить `go test -count=1 -run '^TestQuery$' .`. Ожидается FAIL из-за отсутствующего API или нарушенного инварианта.
- [x] Реализовать Roots, Children, Parents DAG, Siblings, Leaves, Descendants, Subtree с тем же результатом, Parent(ctx,id I)(I,bool,error) леса. Для Roots убрать id. Query задаёт направление, глубину, включение старта, сортировку, limit/offset. Группировать до пагинации. Проверить BFS/DFS на ромбе, отмену и закрытие rows при выходе, отсутствие исполнения Explain.
- [x] Повторить `go test -count=1 -run '^TestQuery$' .` до PASS и проверить `git diff --check`.

### Task 7 — Metrics

**Files:** metrics.go, paths.go. Тест в `metrics_test.go`.

**Interfaces:** `Ancestors → Depth(ctx,id I)(int,error), Distance(ctx,a,b I)(int,error), Path(ctx,id I)([]I,error), LowestCommonAncestor(ctx,a,b I)(I,error)`

- [x] Написать TestMetrics с проверками `require.Equal(t, []int{1,2,3}, path(3)); require.ErrorIs(t, acrossRoots(), ErrNoPath)`.
- [x] Выполнить `go test -count=1 -run '^TestMetrics$' .`. Ожидается FAIL из-за отсутствующего API или нарушенного инварианта.
- [x] Добавить Height, CountChildren/Descendants/Ancestors/Leaves с результатом int, PathBetween через LCA. IsRoot, IsLeaf, HasChildren принимают id, IsAncestor, IsDescendant, IsParent, IsSibling, WouldCreateCycle пару и возвращают (bool,error). Проверить лист, строгие отношения, разные корни и минимум глубины DAG.
- [x] Повторить `go test -count=1 -run '^TestMetrics$' .` до PASS и проверить `git diff --check`.

### Task 8 — Routes

**Files:** routes.go. Тест в `routes_test.go`.

**Interfaces:** `Parents → AllPaths(ctx,a,b I,limit int)([][]I,bool,error), PathCount(ctx,a,b I)(int64,error), TopologicalSort(ctx)([]I,error)`

- [x] Написать TestRoutes с проверками `require.True(t, truncated(1,4,1)); require.Equal(t, int64(1), paths(1,1))`.
- [x] Выполнить `go test -count=1 -run '^TestRoutes$' .`. Ожидается FAIL из-за отсутствующего API или нарушенного инварианта.
- [x] ShortestPath, LongestPath, CommonAncestors принимают пару и возвращают ([]I,error). ConnectedComponents(ctx)([][]I,error) по слабым компонентам. Обходить итеративно, проверить ничьи, недостижимость, общий строгий предок и предел limit+1.
- [x] Повторить `go test -count=1 -run '^TestRoutes$' .` до PASS и проверить `git diff --check`.

### Task 9 — Rebuild

**Files:** model.go, maintenance.go. Тест в `rebuild_test.go`.

**Interfaces:** `TopologicalSort и counts → Validate(ctx)(Report,error), Rebuild(ctx) error, Repair(ctx) error`

- [x] Написать TestRebuild с проверками `require.False(t, validAfterCorruption()); require.True(t, validAfterRepair())`.
- [x] Выполнить `go test -count=1 -run '^TestRebuild$' .`. Ожидается FAIL из-за отсутствующего API или нарушенного инварианта.
- [x] Создать внутреннюю модель прямых связей для обоих режимов, вычислять замыкание в топологическом порядке. Сравнить все строки, включая лишние. При цикле или сироте запретить запись. Проверить повторное восстановление и глубокую цепочку.
- [x] Повторить `go test -count=1 -run '^TestRebuild$' .` до PASS и проверить `git diff --check`.

### Task 10 — Delete

**Files:** delete.go. Тест в `delete_test.go`.

**Interfaces:** `Rebuild → Delete(ctx,id I,s ...Strategy) error, DeleteNodes(ctx,ids []I,s ...Strategy) error, Reparent[I any](id I) Strategy`

- [x] Написать TestDelete с проверками `require.ErrorIs(t, remove(1), ErrRestricted); require.True(t, sharedSurvives())`.
- [x] Выполнить `go test -count=1 -run '^TestDelete$' .`. Ожидается FAIL из-за отсутствующего API или нарушенного инварианта.
- [x] Рассчитать итоговый набор узлов до записи, проверить Restrict, Cascade, PromoteChildren, DetachChildren, Reparent и PreserveShared по отдельности и для пересечений. DeleteNode вызывает PromoteChildren, DeleteSubtree вызывает Cascade. Сверить наборы через Validate.
- [x] Повторить `go test -count=1 -run '^TestDelete$' .` до PASS и проверить `git diff --check`.

### Task 11 — Batch

**Files:** batch.go, transforms.go. Тест в `batch_test.go`.

**Interfaces:** `Rebuild → AddNodes(ctx,n []Node[I]) error, AddEdges(ctx,e []Edge[I]) error, MoveNodes(ctx,e []Edge[I]) error`

- [x] Написать TestBatch с проверками `require.NoError(t, reverseInput()); require.ErrorIs(t, cyclicBatch(), ErrCycle)`.
- [x] Выполнить `go test -count=1 -run '^TestBatch$' .`. Ожидается FAIL из-за отсутствующего API или нарушенного инварианта.
- [x] Node содержит ID I и Parent *I, Edge содержит Parent, Child I. Проверять конечный граф. Оба режима InsertBetween(ctx,p,c,id I) error. Forest.SwapNodes и MergeSubtrees принимают пару, Reroot один ID. DAG.TransitiveReduction(ctx) error. Проверить встречный перенос, запрет обмена с предком и неизменность достижимости после редукции.
- [x] Повторить `go test -count=1 -run '^TestBatch$' .` до PASS и проверить `git diff --check`.

### Task 12 — Snapshot

**Files:** snapshot.go, copy.go. Тест в `snapshot_test.go`.

**Interfaces:** `AddNodes → Export(ctx)(Structure[I],error), Import(ctx,s Structure[I]) error, Snapshot(ctx)(Snapshot[I],error), Restore(ctx,s Snapshot[I],replace bool) error`

- [x] Написать TestSnapshot с проверками `require.Empty(t, diffAfterRoundTrip()); require.ErrorIs(t, duplicateCopy(), ErrDuplicate)`.
- [x] Выполнить `go test -count=1 -run '^TestSnapshot$' .`. Ожидается FAIL из-за отсутствующего API или нарушенного инварианта.
- [x] Structure хранит IDs и Edges. Snapshot добавляет версию 1, режим и значения. Diff[I any](a,b Snapshot[I])(Changes[I],error). Проверять версию и ссылки до замены. CopySubtree(ctx,id I,parent *I,mapID func(I)(I,error)) error, Clone(ctx,target *Forest[I],mapID func(I)(I,error)) error и аналог DAG. Блокировать цели в порядке имён, проверить один вызов на общий узел.
- [x] Повторить `go test -count=1 -run '^TestSnapshot$' .` до PASS и проверить `git diff --check`.

### Task 13 — Ownership

**Files:** binding.go, store.go. Тест в `ownership_test.go`.

**Interfaces:** `DeleteNodes и Restore → WithBinding[I any](create,remove func(context.Context,*sql.Tx,[]I)error) Option, NewStore[I,T any](g Graph[I],codec Codec[T])(*Store[I,T],error)`

- [x] Написать TestOwnership с проверками `require.ErrorIs(t, bareWrite(), ErrOwnership); require.Zero(t, rowsAfterCodecFailure())`.
- [x] Выполнить `go test -count=1 -run '^TestOwnership$' .`. Ожидается FAIL из-за отсутствующего API или нарушенного инварианта.
- [x] Graph объединяет общие методы Forest и DAG. Режим Store выбрать до DDL. Create(ctx,id I,parent *I,v T) error, Get(ctx,id I)(T,error), GetMany(ctx,ids []I)([]T,error), Update(ctx,id I,v T) error, Delete как в ядре. Делегировать все применимые операции через типизированные обёртки, JSON по умолчанию, MergeSubtrees с func(T,T)(T,error). Проверить callback до вставки связей и после снятия, rollback при отказе, копирование и Restore значений.
- [x] Повторить `go test -count=1 -run '^TestOwnership$' .` до PASS и проверить `git diff --check`.

### Task 14 — Contract

**Files:** dialecttest/contract.go, integration/contract_test.go, integration/go.mod, docker-compose.yaml. Тест в `integration/contract_test.go`.

**Interfaces:** `Dialect → dialecttest.Run(t *testing.T,open func(*testing.T)(*sql.DB,closuretable.Dialect))`

- [x] Написать TestContract с проверками `require.Equal(t, referencePaths, storedPaths); require.False(t, bothMovesCommitted)`.
- [x] Выполнить `cd integration && go test -count=1 -run '^TestContract$' .`. Ожидается FAIL из-за отсутствующего API или нарушенного инварианта.
- [x] Изолировать драйверы в тестовом модуле. На SQLite, PostgreSQL и MySQL запускать общий контракт, сверять с независимым перебором путей на малых случайных графах. Синхронизировать два соединения для встречных перемещений и рёбер. Проверить внешнюю отмену, устаревший снимок и границы размера пакета. Запускать из integration с обязательными DSN.
- [x] Повторить `cd integration && go test -count=1 -run '^TestContract$' .` до PASS и проверить `git diff --check`.

### Task 15 — Consumer

**Files:** README.md, doc.go, example_test.go, closuretable/closure_table.go, closuretable/closure_table_test.go, cmd/main.go, Dockerfile. Тест в `integration/consumer_test.go`.

**Interfaces:** `NewForest, NewDAG → импорт из отдельного модуля`

- [x] Написать TestConsumer с проверками `require.Equal(t, originalIDs, importedIDs); require.Equal(t, originalData, importedData)`.
- [x] Выполнить `cd integration && go test -count=1 -run '^TestConsumer$' .`. Ожидается FAIL из-за отсутствующего API или нарушенного инварианта.
- [x] Перенести полезные проверки старого API до удаления старого пакета, пустой команды и Dockerfile приложения. Проверить пример миграции из SQLite с сохранением исходных таблиц, ID и JSON в integration. В README и GoDoc описать оба API, цены, ограничения транзакций и диалектов, примеры и команды.
- [x] Повторить `cd integration && go test -count=1 -run '^TestConsumer$' .` до PASS и проверить `git diff --check`.

## Финальная проверка

- [x] Выполнить `go test -race -count=1 ./...` и `go vet ./...` отдельно в корне и integration. Требуются PASS всех трёх драйверов без пропуска.
- [x] Проверить `go list -deps .` на отсутствие драйверов и сборку примеров из внешнего модуля с локальным replace.
- [x] Сверить операции со спецификацией, проверить `git status --short`, перечислить фактические версии СУБД и непроверенные условия.
