# EP-007 — LINORIAN Research: источники, доказательства, документы, места и приватность

Статус: в работе · Автор: lead · Дата: 2026-12-09 · Релиз: v2.0.0 (Phase 2)
Связанные требования: FR-018…FR-022, FR-024, FR-026, FR-032 (SRS v1.0)

## 1. Цель

Перевести LINORIAN из «дерева с карточками» в исследовательскую систему: каждое утверждение о персоне можно проследить до цитаты и скана, места имеют историю названий и координаты, живые персоны скрыты от чужих глаз, а исследователь видит доказательства рядом с фактом.

**Вне границ:** публичные страницы и книги (Phase 4), GEDCOM, Telegram, OCR/HTR, Immich-коннектор (только интерфейс адаптера), мастер-ветви, согласия как отдельный workflow.

## 2. Решения владельца (опрос 2026-12-09)

| Вопрос | Решение |
|---|---|
| Состав v2.0.0 | источники/цитаты/утверждения/доказательства + документы + места и карта + приватность живых + исследовательский UI |
| Модель фактов | утверждения отдельным слоем; поля `person`/`genealogy_event` не ломаем |
| Живые персоны | скрыты в поиске, графе и экспорте для всех, кроме `tree_admin`; карточка доступна участникам по прямой ссылке |
| Медиа | локальный том + Storage Adapter (S3 позже) |

По умолчанию (не спрашивалось, зафиксировано): карта — MapLibre GL JS с настраиваемым raster-провайдером, по умолчанию OSM; координаты вводятся вручную (без массового геокодинга); загрузка файлов до 50 МБ; SVG/PDF-экспорт не расширяется в этом релизе.

## 3. Модель данных (миграции 00010–00013)

Стиль — как в 00006–00009: goose, `tree_id` на всех доменных таблицах, мягкое удаление где нужно, `created_at/updated_at`, комментарии по-русски.

### 3.1 Архивы и источники (`00010_sources.sql`)

- `repository`: id, tree_id, parent_id (self-FK, on delete restrict), kind (`archive|fond|opis|delo|library|registry|museum|website|other`), name, reference_code, place_id (nullable, FK добавить в 00012 после place), notes, created_at, updated_at, deleted_at. Индексы (tree_id), (parent_id).
- `source`: id, tree_id, repository_id nullable FK, kind (`document|book|article|website|interview|record|photograph|other`), title not null, author, publication, year int, url, archive_reference, license, access_terms, notes, created_at, updated_at, deleted_at.
- `citation`: id, tree_id, source_id FK cascade, page, sheet, quote text, interpretation text, fragment jsonb, created_at, updated_at, deleted_at. Индекс (source_id).
- `assertion`: id, tree_id, subject_type (`person|event|union|place`), subject_id uuid, predicate (`name|birth|death|sex|parent|partner|event|residence|occupation|religion|education|military|property|burial|other`), value jsonb not null, display_text text not null default '', status (`unverified|hypothesis|probable|confirmed|disputed|refuted`) not null default 'unverified', author_user_id uuid, version bigint default 1, created_at, updated_at, deleted_at. Индексы (tree_id, subject_type, subject_id), (tree_id, status).
- `assertion_evidence`: assertion_id FK cascade, citation_id FK cascade, direction (`supports|refutes`), note text default '', created_at, PK (assertion_id, citation_id, direction).

### 3.2 Медиа (`00011_media.sql`)

- `media_object`: id, tree_id, kind (`document|photo|audio|video|other`), storage_key text unique, original_name, mime, size_bytes bigint, sha256 char(64), width int, height int, caption, source_id nullable FK set null, uploaded_by uuid, created_at, updated_at, deleted_at.
- `media_link`: media_id FK cascade, target_type (`person|event|union|source|citation|place`), target_id uuid, role (`portrait|document|illustration|other`), position int default 0, PK (media_id, target_type, target_id, role).

### 3.3 Места (`00012_places.sql`)

- `place`: id, tree_id, parent_id self-FK null, kind (`country|region|district|city|town|village|church|cemetery|estate|other`), latitude double precision null CHECK (-90..90), longitude double precision null CHECK (-180..180), coord_source (`manual|wikidata|osm|other`), license, notes, created_at, updated_at, deleted_at.
- `place_name`: id, tree_id, place_id FK cascade, name not null, language default '', transliteration default '', period_start year int null, period_end year int null, is_preferred bool default false, created_at, updated_at.
- `ALTER TABLE genealogy_event ADD COLUMN place_id uuid REFERENCES place(id) ON DELETE SET NULL` — существующий `place_text` остаётся.
- `ALTER TABLE repository ADD CONSTRAINT ... FOREIGN KEY (place_id) REFERENCES place(id) ON DELETE SET NULL` (если FK не добавлен в 00012).

### 3.4 Индексы поиска и истории (`00013_research_indexes.sql`)

- GIN trgm по `source.title`, `citation.quote`, `place_name.name` (pg_trgm уже есть).
- Индекс `assertion_evidence(citation_id)`, `media_link(target_type, target_id)`, `place(tree_id, parent_id)`.

## 4. Приватность живых персон

Пакет `apps/api/internal/platform/privacy`:
```go
type RoleLookup interface{ RoleOf(ctx, userID, treeID uuid.UUID) (authz.Role, error) }
type Viewer struct { ... }
func New(roles RoleLookup) *Viewer
func (v *Viewer) SeesLiving(ctx, userID, treeID uuid.UUID) (bool, error) // true только tree_admin
func (v *Viewer) HiddenFromLiving(role authz.Role) bool
```
Правила:
- `treeview.Search` и `treeview.Graph`: для `SeesLiving=false` добавляют `AND (p.living_status <> 'living' OR p.visibility = 'tree' AND p.living_status = 'unknown')` — точная формула: скрывать `living_status = 'living'`; `unknown` показывать (иначе исчезнут исторические персоны без статуса).
- `archive.Export`: для не-админа исключает живых персон, их имена, ссылки, события с их участием (participants) и медиа, привязанные только к ним; в архив добавляется `privacy: {livingExcluded: true}`.
- Прямая карточка (`GET /persons/{id}`) остаётся доступной участнику дерева — это решение владельца.
- Тесты: живые не находятся поиском и не попадают в граф/архив у editor/researcher/viewer; у tree_admin находятся; мёртвые и unknown видны всем.

## 5. API (OpenAPI 0.7.0)

Все маршруты под сессией, префикс `/api/v1`, ошибки `httpx.ErrorResponse`.

| Метод | Путь | Право |
|---|---|---|
| GET/POST | `/trees/{treeId}/repositories` | source.read / source.create |
| GET/PATCH/DELETE | `/repositories/{id}` | source.read / source.update / source.delete |
| GET/POST | `/trees/{treeId}/sources` | source.read / source.create |
| GET/PATCH/DELETE | `/sources/{id}` | source.read / source.update / source.delete |
| GET/POST | `/sources/{sourceId}/citations` | source.read / source.create |
| GET/PATCH/DELETE | `/citations/{id}` | source.read / source.update / source.delete |
| GET/POST | `/trees/{treeId}/assertions?subjectType=&subjectId=` | assertion.read / assertion.create |
| GET/PATCH/DELETE | `/assertions/{id}` | assertion.read / assertion.update / assertion.delete |
| GET/POST | `/assertions/{id}/evidence` | assertion.read / assertion.update |
| DELETE | `/assertions/{id}/evidence/{citationId}?direction=` | assertion.update |
| GET/POST | `/trees/{treeId}/media` (POST multipart) | media.read / media.create |
| GET/DELETE | `/media/{id}` | media.read / media.delete |
| GET | `/media/{id}/content` | media.read |
| POST/DELETE | `/media/{id}/links` | media.update / media.update |
| GET/POST | `/trees/{treeId}/places` | place.read / place.create |
| GET/PATCH/DELETE | `/places/{id}` | place.read / place.update / place.delete |
| GET/POST | `/places/{id}/names` | place.read / place.update |
| PATCH/DELETE | `/place-names/{id}` | place.update |
| GET | `/trees/{treeId}/map` | place.read — места с координатами для карты |

Правила:
- `researcher` может создавать источники, цитаты, утверждения и медиа; менять статус на `confirmed|disputed|refuted` — только `tree_admin`/`editor`; `viewer` только читает.
- `assertion` с `predicate=parent|partner` проверяет существование связи/персоны в дереве; `subject_id` обязателен и принадлежит дереву.
- Медиа: `POST` multipart, поле `file`, лимит 50 МБ, sha256, дедупликация по (tree_id, sha256) — повторный файл возвращает существующий объект с 200 вместо 201.
- Загрузка/скачивание через Storage Adapter; `MEDIA_ROOT` (по умолчанию `./media`), при старте создаётся.
- История: `revision` для source/citation/assertion/place/media (create/update/delete).
- Поиск: `GET /trees/{treeId}/search` расширяется типами `person|source|place`? Нет — отдельный `GET /trees/{treeId}/research/search?q=` не делаем; поиск источников и мест — фильтры списков (`?q=`).

## 6. Веб-интерфейс

- **Карточка персоны:** блок «Утверждения и доказательства» — список утверждений с статусом, кнопка «Добавить утверждение», привязка цитат (поддерживающие/опровергающие), переход к источнику.
- **Источники:** список с поиском, карточка источника с иерархией архива, цитатами и привязанными документами.
- **Документы:** галерея, загрузка drag-and-drop, просмотр оригинала, привязка к персоне/событию/источнику, SHA-256 и размер в карточке.
- **Места:** список с иерархией, карточка с историческими названиями и координатами, карта MapLibre на странице дерева (маркеры мест, попап с переходом).
- **Приватность:** живые персоны без метки в поиске/графе для не-админов; в карточке — бейдж «живой» для админов.

## 7. Части и владение

| Часть | Ветка | Worktree | Файлы |
|---|---|---|---|
| migrations | `ep/007/migrations` | `wt\007-migrations` | `infrastructure/migrations/0001{0,1,2,3}_*.sql` |
| research | `ep/007/research` | `wt\007-research` | `apps/api/internal/{source,assertion}/**` |
| media | `ep/007/media` | `wt\007-media` | `apps/api/internal/media/**`, `apps/api/internal/platform/storage/**` |
| places | `ep/007/places` | `wt\007-places` | `apps/api/internal/place/**` |
| privacy | `ep/007/privacy` | `wt\007-privacy` | `apps/api/internal/platform/privacy/**`, правки `treeview/**`, `archive/**` |
| web | `ep/007/web` | `wt\007-web` | `apps/web/src/**` (страницы источников, медиа, мест, карты, панель утверждений) |
| wiring | `ep/007/wiring` | `wt\007-wiring` | `apps/api/internal/api/**`, `apps/api/cmd/api/main.go` |
| docs | `ep/007/docs` | `wt\007-docs` | `docs/api/**`, `docs/architecture/**`, `docs/VERSIONS.md`, `CHANGELOG.md`, `README.md` |

Порядок: migrations → (research, media, places, privacy) → wiring → web/docs. Миграции вливаются первыми, чтобы DB-тесты остальных шли на реальной схеме.

## 8. Критерии готовности

- [ ] Утверждение о персоне можно создать, привязать к двум цитатам (поддержка/опровержение) и увидеть в карточке.
- [ ] Цитата ссылается на источник, источник — на дело в иерархии архива.
- [ ] Скан загружается, SHA-256 совпадает, файл скачивается, привязывается к персоне и источнику.
- [ ] Место с историческими названиями и координатами видно на карте, событие ссылается на место.
- [ ] Живые персоны не находятся поиском, не попадают в граф и архив у editor/researcher/viewer; у tree_admin — находятся.
- [ ] Все новые маршруты в OpenAPI 0.7.0 и покрыты тестами; гейт зелёный; миграции обратимы.
- [ ] ТЗ обновлено до v2.0, CHANGELOG и релизные заметки v2.0.0, тег и GitHub Release.

## 9. Риски

1. Объём: пять новых модулей; части идут волнами, миграции первыми.
2. Приватность: фильтрация живых должна быть в одном месте (`privacy.Viewer`), иначе разъедется по запросам.
3. Медиа: файлы на диске и БД могут разойтись при сбое; импорт/удаление — только через сервис, контрольные суммы.
4. Карта: OSM tiles имеют policy; для self-hosted документируем замену провайдера.
5. Утверждения и существующие поля персоны могут противоречить; UI показывает оба, конфликт не скрывается.
