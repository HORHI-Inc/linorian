# EP-005 — Ядро генеалогии L1 (M2)

Статус: в работе · Автор: lead · Дата: 2026-12-09 · Связанные требования: FR-005…FR-011, FR-015…FR-019, FR-027, NFR-003 (SRS v0.3)

## 1. Цель и границы

Дать дереву полноценные доменные сущности первого уровня: персону с вариантами имён, семейный союз с партнёрами, типизированную связь родитель–ребёнок, событие с датами и участниками, поиск по именам, срез графа для дерева и историю изменений.

**Вне границ:** источники, доказательства, архивные иерархии, медиа и места как сущности (M4/Phase 2), публикация, GEDCOM, импорт, слияние дублей.

## 2. Модель

### 2.1 Таблицы

- `person`: `id uuid pk`, `tree_id uuid fk tree cascade`, `sex text` (`male|female|unknown`), `living_status text` (`living|deceased|unknown`), `visibility text` (`tree|private`), `birth_date_id uuid`, `death_date_id uuid`, `notes text`, `created_at`, `updated_at`, `version bigint` (оптимистичная блокировка), `deleted_at`.
- `person_name`: `id`, `tree_id`, `person_id fk cascade`, `kind text` (`birth|married|alias|patronymic|religious|other`), `given text`, `surname text`, `patronymic text`, `language text`, `script text`, `is_preferred bool`, `full_text text` — заполняется приложением (lowercase конкатенация), для поиска; `created_at`, `updated_at`.
- `family_union`: `id`, `tree_id`, `kind text` (`marriage|partnership|cohabitation|unknown`), `status text` (`current|divorced|widowed|ended|unknown`), `start_date_id`, `end_date_id`, `place_text text`, `notes text`, `created_at`, `updated_at`, `version`, `deleted_at`.
- `family_partner`: `union_id`, `person_id`, `role text` (`partner|spouse|unknown`), `position int`, PK (union_id, person_id).
- `parent_child_link`: `id`, `tree_id`, `parent_id`, `child_id`, `kind text` (`biological|adoptive|step|foster|guardian|donor|social|unknown`), `certainty text` (`confirmed|probable|disputed|unknown`), `notes text`, `created_at`, `updated_at`, `deleted_at`; UNIQUE (tree_id, parent_id, child_id, kind); CHECK parent <> child.
- `date_expression`: `id`, `tree_id`, `raw_text text not null`, `calendar text` (`gregorian|julian|unknown`), `precision text` (`day|month|year|decade|century|unknown`), `qualifier text` (`exact|about|before|after|between|unknown`), `earliest_date date`, `latest_date date`, `comment text`, `created_at`.
- `genealogy_event`: `id`, `tree_id`, `kind text` (`birth|death|marriage|divorce|residence|education|occupation|military|migration|award|custom`), `custom_kind text`, `date_id uuid`, `place_text text`, `description text`, `created_at`, `updated_at`, `version`, `deleted_at`.
- `event_participant`: `event_id`, `person_id`, `role text` (`subject|spouse|child|parent|witness|officiant|other`), `position int`, PK (event_id, person_id, role).
- `revision`: `id bigserial`, `tree_id`, `actor_user_id`, `entity_type text`, `entity_id uuid`, `action text` (`create|update|delete`), `before jsonb`, `after jsonb`, `channel text` (`api`), `created_at`. Индекс (tree_id, entity_type, entity_id, id desc).

Все сущности дерева несут `tree_id`; внешние ключи составные там, где возможна утечка между деревьями. Мягкое удаление — `deleted_at`, из API скрыто.

### 2.2 Даты

Дата хранится только как `date_expression` (raw + точность + календарь + интервал). API принимает `{raw, calendar?, precision?, qualifier?, earliest?, latest?}`; при отсутствии earliest/latest выводит их из raw и precision (день → earliest=latest, год → 01-01/12-31, about → ±1 год, before → latest=дата, after → earliest=дата). Исходная строка сохраняется всегда.

### 2.3 История

Каждое создание/изменение/удаление персоны, имени, союза, связи и события пишет строку в `revision` с before/after JSON и актором. Чтение — `GET /api/v1/revisions?entityType=person&entityId=…`.

## 3. API (v1)

| Метод | Путь | Доступ |
|---|---|---|
| GET/POST | `/trees/{treeId}/persons` | участник; POST — editor+ |
| GET/PATCH/DELETE | `/persons/{personId}` | участник / editor+ |
| GET/POST | `/persons/{personId}/names` | участник / editor+ |
| PATCH/DELETE | `/names/{nameId}` | editor+ |
| GET/POST | `/trees/{treeId}/family-unions` | участник / editor+ |
| GET/PATCH/DELETE | `/family-unions/{unionId}` | участник / editor+ |
| GET/POST/DELETE | `/trees/{treeId}/parent-child-links` | участник / editor+ |
| GET/POST | `/trees/{treeId}/events` | участник / editor+ |
| GET/PATCH/DELETE | `/events/{eventId}` | участник / editor+ |
| GET | `/trees/{treeId}/search?q=` | участник |
| GET | `/trees/{treeId}/graph?centerPersonId=&ancestorDepth=&descendantDepth=` | участник |
| GET | `/revisions?entityType=&entityId=` | участник дерева |

Роли: чтение — все участники; создание и правка — `tree_admin` и `editor`; удаление — `tree_admin` и `editor` (персону окончательно удаляет только `tree_admin`). Действия `person.read/write`, `family.read/write`, `event.read/write`, `tree.search`, `tree.graph` добавляются в `authz`.

Граф: по умолчанию глубина 2 вверх и 2 вниз, максимум 5; ответ — `{nodes, edges, cursor?}`, где nodes — персоны с краткими именами и датами, edges — `parent-child`, `partner`, `event`.

Поиск: по `person_name.full_text` (ILIKE + pg_trgm), лимит 20, только живые записи; возвращает персону, совпавшее имя и оценку.

## 4. Шаги и части

1. `migrations` — `00006_person.sql`, `00007_family.sql`, `00008_events_dates.sql`, `00009_revision_search.sql` (revison, trgm-индексы).
2. `persons` — пакет `internal/person`: сервис и HTTP, имена, история.
3. `family` — пакет `internal/family`: союзы, партнёры, связи родитель–ребёнок.
4. `events` — пакет `internal/event`: события, участники, даты (`internal/platform/dateexpr`).
5. `web` — каркас `apps/web`: Vite + React + TS, вход, список деревьев, страница персоны, клиент API.
6. `graph+search` — пакет `internal/treeview` (срез графа и поиск).
7. `wiring` — роутер, права, OpenAPI 0.5.0, документация.

Волна 1: migrations, persons, family, events, web. Волна 2: graph+search, wiring, docs.

## 5. Критерии готовности

- [ ] Миграции 00006–00009 применяются и откатываются на чистой базе.
- [ ] Персона: создание с именем, варианты имён, предпочтительное имя, мягкое удаление, `version` растёт при правке.
- [ ] Союз: несколько союзов у персоны, партнёры, даты; связь родитель–ребёнок типизирована, дубликаты отклоняются, parent ≠ child.
- [ ] События: типы, даты с raw-строкой и точностью, участники с ролями.
- [ ] Дата: разбор точности, интервалы, «около»/«до»/«после», исходная строка сохраняется.
- [ ] Поиск находит по фамилии, варианту имени, кириллице и латинице; лимит и пустой запрос обработаны.
- [ ] Граф: срез ограничен глубиной и размером, чужие деревья недоступны, циклы не ломают обход.
- [ ] История: create/update/delete дают строки `revision` с before/after и актором.
- [ ] Права: viewer читает, editor правит, посторонний получает 404.
- [ ] `apps/web` собирается, typecheck и тесты проходят, гейт зелёный.
- [ ] С тестовой PostgreSQL 19 все тесты проходят.

## 6. Чего не трогаем

Источники, доказательства, места, медиа, публикацию, импорт, GEDCOM, мобильное приложение. `SPEC.md`, SRS и ADR по существу — только новым решением.

## 7. Владение файлами

| Часть | Ветка | Worktree | Файлы |
|---|---|---|---|
| migrations | `ep/005/migrations` | `wt\005-migrations` | `infrastructure/migrations/00006*.sql`…`00009*.sql` |
| persons | `ep/005/persons` | `wt\005-persons` | `apps/api/internal/person/**` |
| family | `ep/005/family` | `wt\005-family` | `apps/api/internal/family/**` |
| events | `ep/005/events` | `wt\005-events` | `apps/api/internal/event/**`, `apps/api/internal/platform/dateexpr/**` |
| web | `ep/005/web` | `wt\005-web` | `apps/web/**`, `docs/development/web.md` |
| graph | `ep/005/graph` | `wt\005-graph` | `apps/api/internal/treeview/**` |
| wiring | `ep/005/wiring` | `wt\005-wiring` | `apps/api/internal/api/**`, `apps/api/cmd/api/main.go`, `apps/api/internal/platform/authz/**` |

Общий пакет истории — `apps/api/internal/platform/revision` — создаётся до старта частей и не редактируется воркерами.

## 8. Журнал

| Дата | Что | Кто |
|---|---|---|
| 2026-12-09 | создана, запущена волна 1 | lead |
